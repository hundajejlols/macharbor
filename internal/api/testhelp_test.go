package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/engine"
)

const (
	testUser = "admin"
	testPass = "correct-horse-1"
)

type testClock struct{ t time.Time }

func (c *testClock) now() time.Time { return c.t }

// tsrv is a real server with auth wired up and a logged-in session.
type tsrv struct {
	t       *testing.T
	h       http.Handler
	clock   *testClock
	store   *auth.Store
	cookie  *http.Cookie
	csrf    string
	sess    *auth.Sessions
	limiter *auth.Limiter
}

// newAuthServer builds a server WITHOUT logging in.
func newAuthServer(t *testing.T, reg *engine.Registry) *tsrv {
	t.Helper()
	return newAuthServerOpts(t, reg, nil)
}

// newAuthServerOpts is newAuthServer with Options tweaks.
func newAuthServerOpts(t *testing.T, reg *engine.Registry, mod func(*Options)) *tsrv {
	t.Helper()
	store, err := auth.OpenStore(filepath.Join(t.TempDir(), "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	store.SetCost(bcrypt.MinCost)
	if err := store.SetPassword(testUser, testPass); err != nil {
		t.Fatal(err)
	}
	clk := &testClock{time.Unix(1_700_000_000, 0)}
	s := &tsrv{t: t, clock: clk, store: store, sess: auth.NewSessions(clk.now), limiter: auth.NewLimiter(clk.now)}
	opts := Options{Auth: store, Sessions: s.sess, Limiter: s.limiter}
	if mod != nil {
		mod(&opts)
	}
	s.h = NewServer(reg, opts)
	return s
}

// newTestServer builds a server and logs in, keeping cookie and CSRF token.
func newTestServer(t *testing.T, reg *engine.Registry) *tsrv {
	t.Helper()
	return newTestServerOpts(t, reg, nil)
}

// newTestServerOpts is newTestServer with Options tweaks.
func newTestServerOpts(t *testing.T, reg *engine.Registry, mod func(*Options)) *tsrv {
	t.Helper()
	s := newAuthServerOpts(t, reg, mod)
	rec := s.login(testUser, testPass, "")
	if rec.Code != 200 {
		t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == "mh_session" {
			s.cookie = c
		}
	}
	s.csrf = jsonField(t, rec.Body.Bytes(), "csrf")
	return s
}

func (s *tsrv) login(user, pass, remote string) *httptest.ResponseRecorder {
	body := `{"username":"` + user + `","password":"` + pass + `"}`
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if remote != "" {
		req.RemoteAddr = remote
	}
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	return rec
}

// do sends an authenticated request (cookie + CSRF header on every method).
func (s *tsrv) do(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.AddCookie(s.cookie)
	req.Header.Set("X-CSRF-Token", s.csrf)
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	return rec
}
