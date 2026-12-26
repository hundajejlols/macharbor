package api

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/programs"
)

type programsFake struct{ log []string }

func (f *programsFake) List() []programs.Program {
	return []programs.Program{{ID: "tart", Name: "Tart", State: programs.StateMissing}}
}
func (f *programsFake) Install(_ context.Context, id string) error {
	f.log = append(f.log, "install "+id)
	if id != "tart" {
		return engine.Conflict("Install Homebrew first.")
	}
	return nil
}
func (f *programsFake) Cancel(id string) { f.log = append(f.log, "cancel "+id) }

func TestPrograms(t *testing.T) {
	f := &programsFake{}
	s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.Programs = f })
	if rec := s.do("GET", "/api/programs", ""); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"programs":[{"id":"tart","name":"Tart","state":"missing"}]}` {
		t.Fatal(rec.Code, rec.Body)
	}
	for path, want := range map[string]int{"tart/install": 202, "qemu/install": 409, "tart/cancel": 204} {
		if rec := s.do("POST", "/api/programs/"+path, ""); rec.Code != want {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	slices.Sort(f.log)
	if !slices.Equal(f.log, []string{"cancel tart", "install qemu", "install tart"}) {
		t.Fatal(f.log)
	}
	if rec := unauthenticated(s, "/api/programs"); rec.Code != 401 {
		t.Fatal(rec.Code)
	}
}
