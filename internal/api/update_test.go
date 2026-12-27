package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/update"
)

// fakeUpdate answers Start and Restart with err and records the requests: the
// tags, and "restart".
type fakeUpdate struct {
	s       update.Status
	err     error
	started *[]string
}

func (f fakeUpdate) Status() update.Status { return f.s }

func (f fakeUpdate) Start(_ context.Context, tag string) error {
	if f.started != nil {
		*f.started = append(*f.started, tag)
	}
	return f.err
}

func (f fakeUpdate) Restart(ctx context.Context) error { return f.Start(ctx, "restart") }

func decodeStatus(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	return m
}

func TestUpdateStatusRequiresLogin(t *testing.T) {
	s := newAuthServer(t, engine.NewRegistry(&fake{}))
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/update", nil))
	if rec.Code != 401 {
		t.Fatalf("code = %d, want 401", rec.Code)
	}
}

func TestUpdateStatusDisabled(t *testing.T) {
	s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.Version = "v0.1.4" })
	rec := s.do("GET", "/api/update", "")
	if rec.Code != 200 {
		t.Fatalf("code = %d: %s", rec.Code, rec.Body.String())
	}
	m := decodeStatus(t, rec.Body.Bytes())
	if m["enabled"] != false || m["current"] != "v0.1.4" || m["available"] != false || m["method"] != "self" {
		t.Errorf("body = %v", m)
	}
}

func TestUpdateStatusFromSource(t *testing.T) {
	src := fakeUpdate{s: update.Status{Enabled: true, Current: "v0.1.4", Latest: "v0.1.5", Available: true, Method: "self"}}
	s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.Update = src })
	rec := s.do("GET", "/api/update", "")
	if rec.Code != 200 {
		t.Fatalf("code = %d: %s", rec.Code, rec.Body.String())
	}
	m := decodeStatus(t, rec.Body.Bytes())
	if m["enabled"] != true || m["available"] != true || m["latest"] != "v0.1.5" || m["method"] != "self" {
		t.Errorf("body = %v", m)
	}
}

func TestUpdateStartRequiresLoginAndCSRF(t *testing.T) {
	var started []string
	s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.Update = fakeUpdate{started: &started} })
	for _, tc := range []struct {
		what   string
		path   string
		cookie bool
		want   int
	}{
		{"no session", "/api/update", false, 401},
		{"no CSRF token", "/api/update", true, 403},
		{"restart, no session", "/api/update/restart", false, 401},
		{"restart, no CSRF token", "/api/update/restart", true, 403},
	} {
		req := httptest.NewRequest("POST", tc.path, strings.NewReader(`{"tag":"v0.1.5"}`))
		if tc.cookie {
			req.AddCookie(s.cookie)
		}
		rec := httptest.NewRecorder()
		s.h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s: code = %d, want %d", tc.what, rec.Code, tc.want)
		}
	}
	if len(started) != 0 {
		t.Errorf("started = %q, want none", started)
	}
}

func TestUpdateStart(t *testing.T) {
	var started []string
	src := fakeUpdate{s: update.Status{Enabled: true, Current: "v0.1.4", State: "downloading"}, started: &started}
	s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.Update = src })
	rec := s.do("POST", "/api/update", `{"tag":"v0.1.5"}`)
	if rec.Code != 202 {
		t.Fatalf("code = %d: %s", rec.Code, rec.Body.String())
	}
	if m := decodeStatus(t, rec.Body.Bytes()); m["state"] != "downloading" || m["current"] != "v0.1.4" {
		t.Errorf("body = %v", m)
	}
	if !slices.Equal(started, []string{"v0.1.5"}) {
		t.Errorf("started = %q", started)
	}
}

func TestUpdateStartErrors(t *testing.T) {
	for _, tc := range []struct {
		what string
		src  UpdateSource
		body string
		code int
		msg  string
	}{
		{"busy", fakeUpdate{err: update.ErrBusy}, `{"tag":"v0.1.5"}`, 409, "An update is already running"},
		{"stale tag", fakeUpdate{err: update.ErrNotOffered}, `{"tag":"v0.1.5"}`, 409, "This version is no longer offered. Reload the page."},
		{"brew", fakeUpdate{err: update.ErrBrew}, `{"tag":"v0.1.5"}`, 409, "MacHarbor was installed with Homebrew. Run: brew upgrade hundajejlols/macharbor/macharbor"},
		{"check off", nil, `{"tag":"v0.1.5"}`, 409, "The update check is turned off"},
		{"stopping", fakeUpdate{err: context.Canceled}, `{"tag":"v0.1.5"}`, 503, "The server is shutting down"},
		{"unknown field", fakeUpdate{}, `{"tag":"v0.1.5","url":"x"}`, 400, "Invalid data"},
		{"not JSON", fakeUpdate{}, `v0.1.5`, 400, "Invalid data"},
	} {
		t.Run(tc.what, func(t *testing.T) {
			s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.Update = tc.src })
			rec := s.do("POST", "/api/update", tc.body)
			if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.msg) {
				t.Errorf("got %d %s, want %d %q", rec.Code, rec.Body.String(), tc.code, tc.msg)
			}
		})
	}
}

func TestUpdateRestart(t *testing.T) {
	var requests []string
	src := fakeUpdate{s: update.Status{Enabled: true, Current: "v0.1.4", State: "restarting"}, started: &requests}
	s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.Update = src })
	rec := s.do("POST", "/api/update/restart", "")
	if rec.Code != 202 {
		t.Fatalf("code = %d: %s", rec.Code, rec.Body.String())
	}
	if m := decodeStatus(t, rec.Body.Bytes()); m["state"] != "restarting" {
		t.Errorf("body = %v", m)
	}
	if !slices.Equal(requests, []string{"restart"}) {
		t.Errorf("requests = %q", requests)
	}
}

func TestUpdateRestartErrors(t *testing.T) {
	for _, tc := range []struct {
		what string
		src  UpdateSource
		code int
		msg  string
	}{
		{"nothing installed", fakeUpdate{err: update.ErrNotInstalled}, 409, "No installed update is waiting for a restart"},
		{"check off", nil, 409, "The update check is turned off"},
		{"stopping", fakeUpdate{err: context.Canceled}, 503, "The server is shutting down"},
	} {
		t.Run(tc.what, func(t *testing.T) {
			s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.Update = tc.src })
			rec := s.do("POST", "/api/update/restart", "")
			if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.msg) {
				t.Errorf("got %d %s, want %d %q", rec.Code, rec.Body.String(), tc.code, tc.msg)
			}
		})
	}
}

func TestUpdateRestartWaitsForAnInstall(t *testing.T) {
	var requests []string
	s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) {
		o.Update, o.Library = fakeUpdate{started: &requests}, &libraryFake{busy: true}
	})
	if rec := s.do("POST", "/api/update/restart", ""); rec.Code != 409 || !strings.Contains(rec.Body.String(), "being installed") || len(requests) != 0 {
		t.Fatal(rec.Code, rec.Body, requests)
	}
}
