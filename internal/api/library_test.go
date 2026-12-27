package api

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/library"
)

type libraryFake struct {
	busy bool
	log  []string
	last library.Request
}

func (f *libraryFake) List(context.Context) (library.List, error) {
	return library.List{Reason: "OrbStack is not running", Apps: []library.Row{{App: library.App{ID: "a", Name: "A"}}}}, nil
}
func (f *libraryFake) Suggest(_ context.Context, id string) (library.Suggestion, error) {
	if id != "a" {
		return library.Suggestion{}, engine.ErrNotFound
	}
	return library.Suggestion{Name: "a", Port: 8081, PortUsedBy: "b"}, nil
}
func (f *libraryFake) Login(_ context.Context, id string) (library.Login, error) {
	if id != "a" {
		return library.Login{}, engine.ErrNotFound
	}
	return library.Login{User: "admin", Password: "abcd"}, nil
}
func (f *libraryFake) Install(_ context.Context, id string, r library.Request) error {
	f.last = r
	if r.Port == 1 {
		return &engine.ConflictError{Field: "port", Detail: "Taken."}
	}
	f.log = append(f.log, "install "+id)
	return nil
}
func (f *libraryFake) Cancel(id string)  { f.log = append(f.log, "cancel "+id) }
func (f *libraryFake) Dismiss(id string) { f.log = append(f.log, "dismiss "+id) }
func (f *libraryFake) Installing() bool  { return f.busy }

func TestLibrary(t *testing.T) {
	f := &libraryFake{}
	s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.Library = f })
	for _, c := range []struct {
		method, path, body string
		code               int
		want               string
	}{
		{"GET", "/api/library", "", 200, `"reason":"OrbStack is not running"`},
		{"GET", "/api/library/a", "", 200, `{"name":"a","port":8081,"portUsedBy":"b"}`},
		{"GET", "/api/library/zz", "", 404, "not found"},
		{"GET", "/api/library/a/login", "", 200, `{"user":"admin","password":"abcd"}`},
		{"GET", "/api/library/zz/login", "", 404, "not found"},
		{"POST", "/api/library/a/install", `{"name":"x","port":8081,"folder":"/f","license":true}`, 202, ""},
		{"POST", "/api/library/a/install", `{"name":"x","port":1}`, 409, `"field":"port"`},
		{"POST", "/api/library/a/install", `{"image":"evil"}`, 400, ""},
		{"POST", "/api/library/a/cancel", "", 204, ""},
		{"POST", "/api/library/a/dismiss", "", 204, ""},
		{"GET", "/api/library-folders?path=" + url.QueryEscape(t.TempDir()), "", 200, `"folders":[]`},
		{"GET", "/api/library-folders?path=x", "", 409, `"field":"folder"`},
	} {
		if rec := s.do(c.method, c.path, c.body); rec.Code != c.code || !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
	if !slices.Equal(f.log, []string{"install a", "cancel a", "dismiss a"}) {
		t.Fatal(f.log)
	}
	for _, path := range []string{"/api/library", "/api/library/a", "/api/library/a/login", "/api/library-folders"} {
		if rec := unauthenticated(s, path); rec.Code != 401 {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
}
