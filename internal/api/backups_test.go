package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/backup"
	"github.com/hundajejlols/macharbor/internal/dockerapi"
	"github.com/hundajejlols/macharbor/internal/engine"
)

type fakeBackups struct {
	calls   []string
	err     error
	st      backup.Status
	busy    bool
	blocked string
}

func (f *fakeBackups) rec(s string) error                   { f.calls = append(f.calls, s); return f.err }
func (f *fakeBackups) Status(context.Context) backup.Status { return f.st }
func (f *fakeBackups) Plan(_ context.Context, id string) (backup.Plan, error) {
	return backup.Plan{Kind: "container", Name: "app"}, f.rec("plan " + id)
}
func (f *fakeBackups) StartBackup(_ context.Context, id string, include []string) error {
	return f.rec("backup " + id + " " + strings.Join(include, ","))
}
func (f *fakeBackups) StartRestore(_ context.Context, id, mode string) error {
	return f.rec("restore " + id + " " + mode)
}
func (f *fakeBackups) SetFolder(dir string) error { return f.rec("folder " + dir) }
func (f *fakeBackups) SetAuto(a backup.Auto) error {
	return f.rec(fmt.Sprintf("auto %v %s %d", a.Enabled, a.Time, a.Keep))
}
func (f *fakeBackups) Delete(id string) error { return f.rec("delete " + id) }
func (f *fakeBackups) Cancel() error          { return f.rec("cancel") }
func (f *fakeBackups) Blocks(id string) bool  { return f.busy && id == f.blocked }
func (f *fakeBackups) Running() bool          { return f.busy }

func backupServer(t *testing.T, b *fakeBackups, p *fake) *tsrv {
	return newTestServerOpts(t, engine.NewRegistry(p), func(o *Options) { o.Backups = b })
}

func TestBackupRoutes(t *testing.T) {
	const id = "orbstack/container/abc"
	for _, c := range []struct {
		method, path, body string
		code               int
		call               string
	}{
		{"GET", "/api/backups/plan?id=" + id, "", 200, "plan " + id},
		{"POST", "/api/backups", `{"id":"` + id + `","include":["/a","/b"]}`, 202, "backup " + id + " /a,/b"},
		{"POST", "/api/backups/app-1/restore", `{"mode":"copy"}`, 202, "restore app-1 copy"},
		{"PUT", "/api/backups/settings", `{"folder":"/x"}`, 200, "folder /x"},
		{"PUT", "/api/backups/settings", `{"auto":{"enabled":true,"time":"03:00","keep":7}}`, 200, "auto true 03:00 7"},
		{"DELETE", "/api/backups/app-1", "", 204, "delete app-1"},
		{"POST", "/api/backups/cancel", "", 202, "cancel"},
	} {
		b := &fakeBackups{}
		rec := backupServer(t, b, &fake{avail: true}).do(c.method, c.path, c.body)
		if rec.Code != c.code || len(b.calls) != 1 || b.calls[0] != c.call {
			t.Errorf("%s %s: %d %s %q", c.method, c.path, rec.Code, rec.Body, b.calls)
		}
	}
}

func TestBackupSettingsNeedOneSetting(t *testing.T) {
	for _, body := range []string{`{}`, `{"folder":"/x","auto":{"enabled":true,"time":"03:00","keep":7}}`} {
		b := &fakeBackups{}
		if rec := backupServer(t, b, &fake{}).do("PUT", "/api/backups/settings", body); rec.Code != 400 || len(b.calls) != 0 {
			t.Errorf("%s: %d %q", body, rec.Code, b.calls)
		}
	}
}

func TestBackupErrorsReachTheUser(t *testing.T) {
	b := &fakeBackups{err: engine.Conflict("Another backup is running")}
	rec := backupServer(t, b, &fake{}).do("POST", "/api/backups", `{"id":"x"}`)
	if rec.Code != 409 || errText(t, rec) != "Another backup is running" {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestBackupListShowsNoSecrets(t *testing.T) {
	b := &fakeBackups{st: backup.Status{Folder: "/b", Available: true, FreeBytes: 5, SameDisk: true, Auto: backup.AutoStatus{Auto: backup.Auto{Enabled: true, Time: "03:00", Keep: 7}},
		Backups: []backup.Manifest{{ID: "app-1", Kind: "container", Name: "app", Trigger: "manual", Bytes: 7, Created: time.Unix(0, 0).UTC(),
			Volumes: []dockerapi.Volume{{Name: "nas", Options: map[string]string{"o": "password=hunter2"}}}, Skipped: []string{"/movies"}}},
		Job: &backup.Job{Action: "backup", State: "running", Notes: []string{}}}}
	rec := backupServer(t, b, &fake{}).do("GET", "/api/backups", "")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "hunter2") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var got map[string]any
	json.Unmarshal(rec.Body.Bytes(), &got)
	row := got["backups"].([]any)[0].(map[string]any)
	if got["folder"] != "/b" || got["sameDisk"] != true || row["id"] != "app-1" || row["created"] != "1970-01-01T00:00:00Z" ||
		got["auto"].(map[string]any)["time"] != "03:00" || row["skipped"].([]any)[0] != "/movies" || got["job"].(map[string]any)["state"] != "running" {
		t.Errorf("%s", rec.Body)
	}
}

func TestObjectsOfTheRunningJobAreLeftAlone(t *testing.T) {
	const id = "orbstack/container/abc"
	b := &fakeBackups{busy: true, blocked: id}
	p := &fake{avail: true}
	s := backupServer(t, b, p)
	for _, c := range [][2]string{{"POST", "/api/workloads/" + id + "/start"}, {"POST", "/api/workloads/" + id + "/stop"}, {"DELETE", "/api/workloads/" + id}} {
		if rec := s.do(c[0], c[1], ""); rec.Code != 409 || !strings.Contains(errText(t, rec), "back") {
			t.Errorf("%v: %d %s", c, rec.Code, rec.Body)
		}
	}
	if len(p.calls) != 0 {
		t.Errorf("%q", p.calls)
	}
	if rec := s.do("POST", "/api/workloads/orbstack/container/other/start", ""); rec.Code != 204 {
		t.Errorf("another object: %d %s", rec.Code, rec.Body)
	}
}

func TestUpdateRestartWaitsForTheBackup(t *testing.T) {
	s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) {
		o.Backups = &fakeBackups{busy: true}
		o.Update = fakeUpdate{}
	})
	if rec := s.do("POST", "/api/update/restart", ""); rec.Code != 409 || !strings.Contains(errText(t, rec), "back") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestBackupsWithoutAManager(t *testing.T) {
	s := newTestServer(t, engine.NewRegistry(&fake{avail: true}))
	if rec := s.do("GET", "/api/backups", ""); rec.Code != 503 {
		t.Errorf("%d", rec.Code)
	}
	if rec := s.do("POST", "/api/workloads/orbstack/container/a/start", ""); rec.Code != 204 {
		t.Errorf("%d", rec.Code)
	}
}
