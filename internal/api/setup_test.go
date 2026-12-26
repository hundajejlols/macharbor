package api

import (
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/hundajejlols/macharbor/internal/auth"
)

type setupFix struct {
	*Setup
	path  string
	saved []bool
}

func newSetupFix(t *testing.T, mod func(*SetupOptions)) *setupFix {
	t.Helper()
	f := &setupFix{path: filepath.Join(t.TempDir(), "admin.json")}
	opts := SetupOptions{
		AuthPath: f.path,
		Save:     func(ts bool) error { f.saved = append(f.saved, ts); return nil },
		Static:   fstest.MapFS{"index.html": {Data: []byte("panel")}},
	}
	if mod != nil {
		mod(&opts)
	}
	f.Setup = NewSetup(opts)
	return f
}

func (f *setupFix) call(method, path, code, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if code != "" {
		req.Header.Set("X-Setup-Code", code)
	}
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, req)
	return rec
}

func (f *setupFix) finished() bool {
	select {
	case <-f.Done():
		return true
	default:
		return false
	}
}

const goodSetup = `{"username":" admin ","password":"correct-horse-1"}`

func TestSetupNeedsTheCode(t *testing.T) {
	f := newSetupFix(t, nil)
	for _, code := range []string{"", "wrong", "aaaa-aaaa-aaaa-aaaa"} {
		if rec := f.call("GET", "/api/setup", code, ""); rec.Code != 403 {
			t.Errorf("GET with %q: %d", code, rec.Code)
		}
		if rec := f.call("POST", "/api/setup", code, goodSetup); rec.Code != 403 {
			t.Errorf("POST with %q: %d", code, rec.Code)
		}
	}
	if st, _ := auth.OpenStore(f.path); st.Configured() {
		t.Fatal("password stored without the code")
	}
}

func TestSetupCodeIsRandomAndForgiving(t *testing.T) {
	f := newSetupFix(t, nil)
	if g := newSetupFix(t, nil); g.Code() == f.Code() {
		t.Fatal("the same code twice")
	}
	if len(strings.ReplaceAll(f.Code(), "-", "")) != 16 {
		t.Fatal(f.Code())
	}
	typed := " " + strings.ToUpper(strings.ReplaceAll(f.Code(), "-", " "))
	if rec := f.call("GET", "/api/setup", typed, ""); rec.Code != 204 {
		t.Fatal(rec.Code)
	}
}

func TestSetupAccount(t *testing.T) {
	f := newSetupFix(t, nil)
	rec := f.call("GET", "/api/setup", f.Code(), "")
	if rec.Code != 204 || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Security-Policy") == "" {
		t.Fatal(rec.Code, rec.Header())
	}
	if rec := f.call("POST", "/api/setup", f.Code(), goodSetup); rec.Code != 204 {
		t.Fatal(rec.Code, rec.Body)
	}
	if !f.finished() || len(f.saved) != 1 || f.saved[0] {
		t.Fatal(f.saved)
	}
	st, err := auth.OpenStore(f.path)
	if err != nil || !st.Check("admin", "correct-horse-1") {
		t.Fatal("password not stored", err)
	}
	// The code is spent.
	for _, method := range []string{"GET", "POST"} {
		if rec := f.call(method, "/api/setup", f.Code(), goodSetup); rec.Code != 503 {
			t.Fatal(method, rec.Code)
		}
	}
}

// Someone who came over Tailscale must still reach the panel for the next steps.
func TestSetupKeepsTailscaleForWhoCameOverIt(t *testing.T) {
	f := newSetupFix(t, nil)
	req := httptest.NewRequest("POST", "/api/setup", strings.NewReader(goodSetup))
	req.Header.Set("X-Setup-Code", f.Code())
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "100.64.0.9:1234"
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, req)
	if rec.Code != 204 || len(f.saved) != 1 || !f.saved[0] {
		t.Fatal(rec.Code, f.saved)
	}
}

func TestSetupRejectsWithoutChanges(t *testing.T) {
	for name, body := range map[string]string{
		"short password": `{"username":"admin","password":"short"}`,
		"blank user":     `{"username":"  ","password":"correct-horse-1"}`,
		"unknown field":  `{"username":"admin","password":"correct-horse-1","x":1}`,
	} {
		f := newSetupFix(t, nil)
		if rec := f.call("POST", "/api/setup", f.Code(), body); rec.Code != 400 {
			t.Errorf("%s: %d", name, rec.Code)
		}
		if f.finished() || len(f.saved) != 0 {
			t.Errorf("%s: something was saved", name)
		}
	}
}

func TestSetupSaveErrorCanBeRetried(t *testing.T) {
	err := errors.New("read-only folder")
	f := newSetupFix(t, func(o *SetupOptions) { o.Save = func(bool) error { return err } })
	rec := f.call("POST", "/api/setup", f.Code(), goodSetup)
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "read-only folder") {
		t.Fatal(rec.Code, rec.Body)
	}
	if st, _ := auth.OpenStore(f.path); st.Configured() || f.finished() {
		t.Fatal("password stored although the setup failed")
	}
	err = nil
	if rec := f.call("POST", "/api/setup", f.Code(), goodSetup); rec.Code != 204 {
		t.Fatal(rec.Code, rec.Body)
	}
}

// A password set in the terminal meanwhile must not be replaced.
func TestSetupKeepsPasswordSetElsewhere(t *testing.T) {
	f := newSetupFix(t, nil)
	st, _ := auth.OpenStore(f.path)
	st.SetCost(4)
	if err := st.SetPassword("owner", "another-password"); err != nil {
		t.Fatal(err)
	}
	if rec := f.call("POST", "/api/setup", f.Code(), goodSetup); rec.Code != 409 {
		t.Fatal(rec.Code)
	}
	st, _ = auth.OpenStore(f.path)
	if !st.Check("owner", "another-password") {
		t.Fatal("password replaced")
	}
}

func TestSetupOtherRoutes(t *testing.T) {
	f := newSetupFix(t, nil)
	// 409 on /api/me is how the panel learns that setup is needed.
	for _, p := range []string{"/api/me", "/api/login", "/api/workloads"} {
		if rec := f.call("GET", p, "", ""); rec.Code != 409 {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	if rec := f.call("GET", "/setup", "", ""); rec.Code != 200 || rec.Body.String() != "panel" {
		t.Fatal(rec.Code, rec.Body)
	}
	req := httptest.NewRequest("POST", "/api/setup", strings.NewReader(goodSetup))
	req.Header.Set("X-Setup-Code", f.Code())
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, req)
	if rec.Code != 415 {
		t.Fatal(rec.Code)
	}
}
