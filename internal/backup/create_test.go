package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/dockerapi"
	"github.com/hundajejlols/macharbor/internal/engine"
)

func TestBackupStopsCopiesAndStarts(t *testing.T) {
	e := newEnv(t)
	cfg := e.folderWith("config", files{"a.conf": "v1"})
	e.d.volumes["db"] = files{"rows": "abc"}
	id := e.d.add(spec{name: "app", image: "web:1", running: true, binds: []string{cfg + ":/config", "db:/db"}, changed: files{"/srv/x": "inner"}})
	m := e.mustBackup(cid(id), cfg)
	var got []string
	for _, l := range e.d.log {
		if !strings.Contains(l, "macharbor-loader") {
			got = append(got, l)
		}
	}
	if want := []string{"stop app", "archive db", "archive " + realPath(cfg), "start app"}; !reflect.DeepEqual(got, want) {
		t.Errorf("log = %q", got)
	}
	if m.Kind != "container" || m.Name != "app" || m.Trigger != "manual" || m.Bytes == 0 || len(m.Skipped) != 0 || m.ID != "app-20260102-030406" {
		t.Errorf("%+v", m)
	}
	dir := filepath.Join(e.folder, m.ID)
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %v", fi.Mode())
	}
	names, _ := os.ReadDir(dir)
	for _, n := range names {
		if fi, _ := n.Info(); fi.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %v", n.Name(), fi.Mode())
		}
	}
	if len(e.d.containers) != 1 {
		t.Error("the loader was left behind")
	}
}

func TestBackupTellsWhatWasLeftOut(t *testing.T) {
	e := newEnv(t)
	movies := e.folderWith("movies", files{"film": "x"})
	id := e.d.add(spec{name: "app", image: "web:1", binds: []string{movies + ":/media"}})
	m := e.mustBackup(cid(id))
	if !reflect.DeepEqual(m.Skipped, []string{movies}) {
		t.Errorf("%q", m.Skipped)
	}
	if slices.Contains(e.d.log, "archive "+realPath(movies)) {
		t.Error("an unticked folder was read")
	}
	if slices.Contains(e.d.log, "start app") {
		t.Error("a stopped container was started")
	}
}

func TestBackupStopsAProjectInDependencyOrder(t *testing.T) {
	e := newEnv(t)
	l := func(svc, deps string) map[string]string {
		return map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.service": svc, "com.docker.compose.depends_on": deps}
	}
	web := e.d.add(spec{name: "a-web", image: "web:1", running: true, labels: l("web", "db:service_healthy:false,cache:service_started:true")})
	e.d.add(spec{name: "b-db", image: "web:1", running: true, labels: l("db", "")})
	e.d.add(spec{name: "c-cache", image: "web:1", running: true, labels: l("cache", "db:service_started:false")})
	e.mustBackup(cid(web))
	var got []string
	for _, l := range e.d.log {
		if strings.HasPrefix(l, "st") {
			got = append(got, l)
		}
	}
	want := []string{"stop a-web", "stop c-cache", "stop b-db", "start b-db", "start c-cache", "start a-web"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
}

func TestLocalImageIsSavedAndADownloadableOneIsNot(t *testing.T) {
	e := newEnv(t)
	e.d.images["sha256:mine"] = dockerapi.Image{ID: "sha256:mine", RepoTags: []string{"mine:latest"}, RepoDigests: []string{"mine@sha256:mine"}}
	a := e.d.add(spec{name: "a", image: "mine:latest"})
	b := e.d.add(spec{name: "b", image: "web:1"})
	if m := e.mustBackup(cid(a)); m.Images[0].File == nil {
		t.Errorf("%+v", m.Images)
	}
	if m := e.mustBackup(cid(b)); m.Images[0].File != nil || m.Images[0].Digest != "web@sha256:web" {
		t.Errorf("%+v", m.Images)
	}
}

func TestFailedBackupStartsTheAppAndLeavesNothing(t *testing.T) {
	e := newEnv(t)
	e.d.volumes["db"] = files{"rows": "abc"}
	id := e.d.add(spec{name: "app", image: "web:1", running: true, binds: []string{"db:/db"}})
	e.d.fail["archive db"] = errors.New("read error")
	j := e.backup(cid(id))
	if j.State != "failed" || !strings.Contains(j.Error, "read error") {
		t.Errorf("%+v", j)
	}
	if !e.d.find(id).running {
		t.Error("the app stayed stopped")
	}
	if l, _ := os.ReadDir(e.folder); len(l) != 0 || len(e.d.containers) != 1 {
		t.Errorf("left behind: %v, %d containers", l, len(e.d.containers))
	}
}

func TestCancelStartsTheApp(t *testing.T) {
	e := newEnv(t)
	e.d.volumes["db"] = files{"rows": "abc"}
	id := e.d.add(spec{name: "app", image: "web:1", running: true, binds: []string{"db:/db"}})
	reached := make(chan struct{})
	e.d.onArchive = func(ctx context.Context) error { close(reached); <-ctx.Done(); return ctx.Err() }
	if err := e.m.StartBackup(context.Background(), cid(id), nil); err != nil {
		t.Fatal(err)
	}
	<-reached
	if j := e.m.Status(context.Background()).Job; j.State != "running" || !j.CanCancel {
		t.Errorf("%+v", j)
	}
	if err := e.m.Cancel(); err != nil {
		t.Fatal(err)
	}
	e.m.Wait()
	if j := e.m.Status(context.Background()).Job; j.State != "canceled" || !e.d.find(id).running {
		t.Errorf("%+v running=%v", j, e.d.find(id).running)
	}
	if l, _ := os.ReadDir(e.folder); len(l) != 0 {
		t.Errorf("left behind: %v", l)
	}
	if err := e.m.Cancel(); err == nil {
		t.Error("nothing is running, but Cancel succeeded")
	}
}

func TestOneJobAtATimeAndItsObjectsAreBlocked(t *testing.T) {
	e := newEnv(t)
	e.d.volumes["db"] = files{"rows": "abc"}
	id := e.d.add(spec{name: "app", image: "web:1", running: true, binds: []string{"db:/db"}})
	other := e.d.add(spec{name: "other", image: "web:1"})
	reached, release := make(chan struct{}), make(chan struct{})
	e.d.onArchive = func(context.Context) error { close(reached); <-release; return nil }
	if err := e.m.StartBackup(context.Background(), cid(id), nil); err != nil {
		t.Fatal(err)
	}
	<-reached
	var ce *engine.ConflictError
	if err := e.m.StartBackup(context.Background(), cid(other), nil); !errors.As(err, &ce) {
		t.Errorf("second job: %v", err)
	}
	if !e.m.Blocks(cid(id)) || e.m.Blocks(cid(other)) || !e.m.Running() {
		t.Error("wrong objects blocked")
	}
	close(release)
	e.m.Wait()
	if e.m.Blocks(cid(id)) || e.m.Running() {
		t.Error("still blocked")
	}
}

func TestInterruptedBackupIsFinishedAtTheNextStart(t *testing.T) {
	e := newEnv(t)
	id := e.d.add(spec{name: "app", image: "web:1"}) // stopped by the backup that never ended
	partial := filepath.Join(e.folder, ".partial-app-1")
	os.MkdirAll(partial, 0o700)
	loader := e.d.add(spec{name: "macharbor-loader-1", image: "web:1", labels: map[string]string{InternalLabel: "true"}})
	if err := e.m.saveJournal(journal{Action: "backup", Name: "app", Stopped: []string{id, "gone"}, Partial: ".partial-app-1"}); err != nil {
		t.Fatal(err)
	}
	e.open()
	if err := e.m.StartBackup(context.Background(), cid(id), nil); err == nil {
		t.Error("a new job started before the recovery")
	}
	if err := e.m.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !e.d.find(id).running || e.d.find(loader) != nil {
		t.Error("the app was not started, or the loader stayed")
	}
	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Error("the partial backup stayed")
	}
	if j := e.m.Status(context.Background()).Job; j == nil || j.State != "failed" || !strings.Contains(j.Error, "stopped") {
		t.Errorf("%+v", j)
	}
	e.open()
	if err := e.m.StartBackup(context.Background(), cid(id), nil); err != nil {
		t.Errorf("after the recovery: %v", err)
	}
	e.m.Wait()
}

func TestNotEnoughSpaceIsNoticedBeforeAnythingStops(t *testing.T) {
	e := newEnv(t)
	big := e.folderWith("big", files{"x": ""})
	if err := os.Truncate(filepath.Join(big, "x"), 1<<50); err != nil {
		t.Fatal(err)
	}
	id := e.d.add(spec{name: "app", image: "web:1", running: true, binds: []string{big + ":/big"}})
	err := e.m.StartBackup(context.Background(), cid(id), []string{big})
	var ce *engine.ConflictError
	if !errors.As(err, &ce) || !strings.Contains(ce.Detail, "Not enough space") || len(e.d.log) != 0 {
		t.Errorf("%v %q", err, e.d.log)
	}
}
