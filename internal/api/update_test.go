package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/update"
)

type fakeUpdate struct{ s update.Status }

func (f fakeUpdate) Status() update.Status { return f.s }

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
	src := fakeUpdate{update.Status{Enabled: true, Current: "v0.1.4", Latest: "v0.1.5", Available: true, Method: "self"}}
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
