package api

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/consolelogin"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/vmid"
)

type projectFake struct{ fake }

func (f *projectFake) ProjectContainers(_ context.Context, name string) ([]string, error) {
	if name != "media" {
		return nil, fmt.Errorf("%w: project", engine.ErrNotFound)
	}
	return []string{"orbstack/container/a", "orbstack/container/b"}, nil
}
func (f *projectFake) StartProject(_ context.Context, n string) error   { return f.rec("start", n) }
func (f *projectFake) StopProject(_ context.Context, n string) error    { return f.rec("stop", n) }
func (f *projectFake) RestartProject(_ context.Context, n string) error { return f.rec("restart", n) }
func (f *projectFake) RemoveProject(_ context.Context, n string) error  { return f.rec("remove", n) }
func (f *projectFake) Details(_ context.Context, ids []string) (engine.Details, error) {
	return engine.Details{Folders: ids}, f.err
}

func TestProjectActionRoutes(t *testing.T) {
	f := &projectFake{}
	ts := newTestServer(t, engine.NewRegistry(f))
	for _, a := range []string{"start", "stop", "restart"} {
		if rec := ts.do("POST", "/api/projects/media/"+a, ""); rec.Code != 204 {
			t.Errorf("%s: %d %s", a, rec.Code, rec.Body)
		}
	}
	if want := []string{"start media", "stop media", "restart media"}; !reflect.DeepEqual(f.calls, want) {
		t.Errorf("calls %q", f.calls)
	}
	for _, path := range []string{"/api/projects/nosuch/stop", "/api/projects/media/explode"} {
		if rec := ts.do("POST", path, ""); rec.Code != 404 {
			t.Errorf("%s: %d, want 404", path, rec.Code)
		}
	}
	if len(f.calls) != 3 {
		t.Errorf("a refused request reached the engine: %q", f.calls)
	}
}

func TestProjectInABackupIsLeftAlone(t *testing.T) {
	f := &projectFake{}
	b := &fakeBackups{busy: true, blocked: "orbstack/container/b"}
	s := newTestServerOpts(t, engine.NewRegistry(f), func(o *Options) { o.Backups = b })
	if rec := s.do("POST", "/api/projects/media/stop", ""); rec.Code != 409 || len(f.calls) != 0 {
		t.Errorf("%d, calls %q", rec.Code, f.calls)
	}
}

func TestProjectActionWithoutSupport(t *testing.T) {
	if rec := do(t, &fake{}, "POST", "/api/projects/media/stop", ""); rec.Code != 501 {
		t.Errorf("%d, want 501", rec.Code)
	}
}

func TestProjectActionReportsTheEngineError(t *testing.T) {
	f := &projectFake{fake{err: &execx.ExitError{Code: 1, Stderr: "boom"}}}
	rec := newTestServer(t, engine.NewRegistry(f)).do("POST", "/api/projects/media/stop", "")
	if rec.Code != 502 || errText(t, rec) == "" {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestProjectRemoveForgetsItsContainers(t *testing.T) {
	f := &projectFake{fake{avail: true, ws: []engine.Workload{
		{ID: "orbstack/container/a", Name: "media-web", Kind: engine.KindContainer, Engine: "orbstack"},
		{ID: "orbstack/container/b", Name: "media-db", Kind: engine.KindContainer, Engine: "orbstack"},
		{ID: "orbstack/container/c", Name: "other", Kind: engine.KindContainer, Engine: "orbstack"},
	}}}
	logins, vmids := memStore(), vmid.NewMemory()
	for _, key := range []string{consolelogin.ComposeKey("media"), consolelogin.ContainerKey("media-db"), consolelogin.ContainerKey("other"), consolelogin.ComposeKey("other")} {
		logins.SetHashed(key, "bob", "s3cret-pass")
	}
	if err := vmids.Assign(f.ws); err != nil {
		t.Fatal(err)
	}
	s := newTestServerOpts(t, engine.NewRegistry(f), func(o *Options) { o.ConsoleLogins, o.VMIDs = logins, vmids })
	if rec := s.do("DELETE", "/api/projects/media", ""); rec.Code != 204 || !reflect.DeepEqual(f.calls, []string{"remove media"}) {
		t.Fatalf("%d %s, calls %q", rec.Code, rec.Body, f.calls)
	}
	for key, want := range map[string]bool{consolelogin.ComposeKey("media"): false, consolelogin.ContainerKey("media-db"): false, consolelogin.ContainerKey("other"): true, consolelogin.ComposeKey("other"): true} {
		if _, ok := logins.Get(key); ok != want {
			t.Errorf("login %s kept = %v, want %v", key, ok, want)
		}
	}
	for name, want := range map[string]bool{"media-web": false, "media-db": false, "other": true} {
		if _, ok := vmids.Lookup(vmid.Key("orbstack", engine.KindContainer, name)); ok != want {
			t.Errorf("number of %s kept = %v, want %v", name, ok, want)
		}
	}
}

func TestProjectRemoveRefused(t *testing.T) {
	f := &projectFake{}
	b := &fakeBackups{busy: true, blocked: "orbstack/container/b"}
	s := newTestServerOpts(t, engine.NewRegistry(f), func(o *Options) { o.Backups = b })
	for path, want := range map[string]int{"/api/projects/media": 409, "/api/projects/nosuch": 404} {
		if rec := s.do("DELETE", path, ""); rec.Code != want {
			t.Errorf("%s: %d, want %d", path, rec.Code, want)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("a refused request reached the engine: %q", f.calls)
	}
	if rec := do(t, &fake{}, "DELETE", "/api/projects/media", ""); rec.Code != 501 {
		t.Errorf("without support: %d", rec.Code)
	}
}

func TestFailedProjectRemoveKeepsTheLogin(t *testing.T) {
	f := &projectFake{fake{err: &execx.ExitError{Code: 1, Stderr: "boom"}}}
	logins := memStore()
	logins.SetHashed(consolelogin.ComposeKey("media"), "bob", "s3cret-pass")
	rec := loginServer(t, engine.NewRegistry(f), logins).do("DELETE", "/api/projects/media", "")
	if _, ok := logins.Get(consolelogin.ComposeKey("media")); rec.Code != 502 || !ok {
		t.Errorf("%d, login kept = %v", rec.Code, ok)
	}
}

func TestDetailsRoutes(t *testing.T) {
	s := newTestServer(t, engine.NewRegistry(&projectFake{}))
	for path, want := range map[string]string{
		"/api/projects/media":                         `{"folders":["orbstack/container/a","orbstack/container/b"]}`,
		"/api/workloads/orbstack/container/a/details": `{"folders":["orbstack/container/a"]}`,
	} {
		if rec := s.do("GET", path, ""); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != want {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	if rec := s.do("GET", "/api/projects/nosuch", ""); rec.Code != 404 {
		t.Errorf("unknown project: %d", rec.Code)
	}
	if rec := do(t, &fake{}, "GET", "/api/workloads/orbstack/container/a/details", ""); rec.Code != 501 {
		t.Errorf("without support: %d", rec.Code)
	}
}

func TestAConflictNamesTheField(t *testing.T) {
	f := &projectFake{fake{err: &engine.ConflictError{Detail: "taken", Field: "ports"}}}
	rec := newTestServer(t, engine.NewRegistry(f)).do("POST", "/api/projects/media/start", "")
	if rec.Code != 409 || strings.TrimSpace(rec.Body.String()) != `{"error":"taken","field":"ports"}` {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}
