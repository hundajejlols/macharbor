package api

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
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
	for _, path := range []string{"/api/projects/nosuch/stop", "/api/projects/media/explode", "/api/projects/media"} {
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
