package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

func jsonField(t *testing.T, b []byte, key string) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("body %q: %v", b, err)
	}
	v, _ := m[key].(string)
	return v
}

func TestUnauthenticatedIs401(t *testing.T) {
	s := newAuthServer(t, engine.NewRegistry(&fake{}))
	for _, p := range []string{"/api/workloads", "/api/me", "/api/engines"} {
		rec := httptest.NewRecorder()
		s.h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != 401 || errText(t, rec) != "Login required" {
			t.Fatalf("%s: %d %s", p, rec.Code, rec.Body.String())
		}
	}
	// bogus cookie
	req := httptest.NewRequest("GET", "/api/workloads", nil)
	req.AddCookie(&http.Cookie{Name: "mh_session", Value: "bogus"})
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatal(rec.Code)
	}
}

func TestLoginSetsSecureCookie(t *testing.T) {
	s := newAuthServer(t, engine.NewRegistry(&fake{}))
	rec := s.login(testUser, testPass, "")
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	hdr := rec.Header().Get("Set-Cookie")
	for _, want := range []string{"mh_session=", "HttpOnly", "Secure", "SameSite=Strict", "Path=/"} {
		if !strings.Contains(hdr, want) {
			t.Fatalf("missing %q in %q", want, hdr)
		}
	}
	if jsonField(t, rec.Body.Bytes(), "csrf") == "" {
		t.Fatal("no csrf in body")
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == "mh_session" && (c.MaxAge != 0 || !c.Expires.IsZero()) {
			t.Fatalf("session cookie must not carry Max-Age/Expires: %q", hdr)
		}
	}
}

func TestConcurrentWrongLoginsAreLimited(t *testing.T) {
	s := newAuthServer(t, engine.NewRegistry(&fake{}))
	const n = 24
	codes := make(chan int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- s.login(testUser, "wrong-password", "5.5.5.5:1").Code
		}()
	}
	wg.Wait()
	close(codes)
	n401, n429 := 0, 0
	for c := range codes {
		switch c {
		case 401:
			n401++
		case 429:
			n429++
		default:
			t.Fatalf("unexpected %d", c)
		}
	}
	if n401 > 5 || n401+n429 != n {
		t.Fatalf("401=%d 429=%d", n401, n429)
	}
	// Semaphore rejections are not counted, so top up sequentially: total
	// counted failures must be exactly 5, after which even the right password is refused.
	for i := 0; n401 < 5 && i < 10; i++ {
		if s.login(testUser, "wrong-password", "5.5.5.5:3").Code == 401 {
			n401++
		}
	}
	if n401 != 5 {
		t.Fatalf("total 401 = %d", n401)
	}
	if rec := s.login(testUser, testPass, "5.5.5.5:2"); rec.Code != 429 {
		t.Fatal(rec.Code)
	}
}

func TestLoginBadCredentialsIs401(t *testing.T) {
	s := newAuthServer(t, engine.NewRegistry(&fake{}))
	rec := s.login(testUser, "wrong-password", "")
	if rec.Code != 401 || errText(t, rec) != "Invalid username or password" {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Set-Cookie") != "" {
		t.Fatal("cookie set on failure")
	}
}

func TestMeAndLogout(t *testing.T) {
	s := newTestServer(t, engine.NewRegistry(&fake{}))
	rec := s.do("GET", "/api/me", "")
	if rec.Code != 200 || jsonField(t, rec.Body.Bytes(), "username") != testUser || jsonField(t, rec.Body.Bytes(), "csrf") != s.csrf ||
		jsonField(t, rec.Body.Bytes(), "version") != "dev" {
		t.Fatal(rec.Code, rec.Body.String())
	}
	rec = s.do("POST", "/api/logout", "")
	if rec.Code != 204 {
		t.Fatal(rec.Code)
	}
	if h := rec.Header().Get("Set-Cookie"); !strings.Contains(h, "Max-Age=0") && !strings.Contains(h, "Max-Age=-1") || !strings.Contains(h, "HttpOnly") {
		t.Fatalf("cookie not cleared: %q", h)
	}
	if rec := s.do("GET", "/api/me", ""); rec.Code != 401 {
		t.Fatalf("session survived logout: %d", rec.Code)
	}
}

func TestMutationWithoutCSRFIs403(t *testing.T) {
	s := newTestServer(t, engine.NewRegistry(&fake{}))
	for _, csrf := range []string{"", "wrong"} {
		for _, m := range []string{"POST", "DELETE"} {
			req := httptest.NewRequest(m, "/api/workloads/orbstack/container/abc/stop", nil)
			req.AddCookie(s.cookie)
			if csrf != "" {
				req.Header.Set("X-CSRF-Token", csrf)
			}
			rec := httptest.NewRecorder()
			s.h.ServeHTTP(rec, req)
			if rec.Code != 403 || errText(t, rec) != "Invalid CSRF token" {
				t.Fatalf("%s csrf=%q: %d %s", m, csrf, rec.Code, rec.Body.String())
			}
		}
	}
	// logout also needs CSRF
	req := httptest.NewRequest("POST", "/api/logout", nil)
	req.AddCookie(s.cookie)
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatal(rec.Code)
	}
	// GET needs no CSRF header
	req = httptest.NewRequest("GET", "/api/engines", nil)
	req.AddCookie(s.cookie)
	rec = httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatal(rec.Code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	s := newAuthServer(t, engine.NewRegistry(&fake{}))
	for i := 0; i < 5; i++ {
		if rec := s.login(testUser, "wrong-password", "9.9.9.9:1000"); rec.Code != 401 {
			t.Fatalf("attempt %d: %d", i, rec.Code)
		}
	}
	rec := s.login(testUser, testPass, "9.9.9.9:1001") // correct password, different port
	if rec.Code != 429 || errText(t, rec) != "Too many attempts, try again in a few minutes" {
		t.Fatal(rec.Code, rec.Body.String())
	}
	// other IP unaffected
	if rec := s.login(testUser, testPass, "8.8.8.8:1"); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	// X-Forwarded-For must not let the attacker dodge the limiter
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"username":"admin","password":"`+testPass+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "9.9.9.9:2000"
	req.Header.Set("X-Forwarded-For", "7.7.7.7")
	r := httptest.NewRecorder()
	s.h.ServeHTTP(r, req)
	if r.Code != 429 {
		t.Fatal(r.Code)
	}
	// window passes
	s.clock.t = s.clock.t.Add(16 * time.Minute)
	if rec := s.login(testUser, testPass, "9.9.9.9:3"); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
}

func TestExpiredSessionIs401(t *testing.T) {
	s := newTestServer(t, engine.NewRegistry(&fake{}))
	s.clock.t = s.clock.t.Add(13 * time.Hour)
	if rec := s.do("GET", "/api/workloads", ""); rec.Code != 401 {
		t.Fatal(rec.Code)
	}
}

func TestSessionRefreshedByUse(t *testing.T) {
	s := newTestServer(t, engine.NewRegistry(&fake{}))
	for i := 0; i < 3; i++ {
		s.clock.t = s.clock.t.Add(8 * time.Hour)
		if rec := s.do("GET", "/api/engines", ""); rec.Code != 200 {
			t.Fatalf("iter %d: %d", i, rec.Code)
		}
	}
}

func TestNewServerRequiresAuth(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic")
		}
	}()
	NewServer(engine.NewRegistry(), Options{})
}

func TestSlowBodyDoesNotBlockLogins(t *testing.T) {
	s := newAuthServer(t, engine.NewRegistry(&fake{}))
	var writers []*io.PipeWriter
	var wg sync.WaitGroup
	for i := 0; i < 2*maxConcurrentLogins; i++ {
		pr, pw := io.Pipe()
		writers = append(writers, pw)
		req := httptest.NewRequest("POST", "/api/login", pr)
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "6.6.6.6:1"
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.h.ServeHTTP(httptest.NewRecorder(), req)
		}()
	}
	if rec := s.login(testUser, testPass, "4.4.4.4:1"); rec.Code != 200 {
		t.Fatalf("login blocked by slow bodies: %d", rec.Code)
	}
	for _, pw := range writers {
		pw.Close()
	}
	wg.Wait()
}

// A page on another site can POST text/plain without a preflight. Such
// attempts must not reach the limiter, or any page could lock the admin out.
func TestLoginCrossSiteAttemptsDoNotLockOut(t *testing.T) {
	s := newAuthServer(t, engine.NewRegistry(&fake{}))
	send := func(ctype, origin string) int {
		req := httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"username":"admin","password":"wrong"}`))
		req.RemoteAddr = "192.168.1.20:1"
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		s.h.ServeHTTP(rec, req)
		return rec.Code
	}
	for i := 0; i < 10; i++ {
		if c := send("text/plain", "https://evil.example"); c != 415 {
			t.Fatalf("text/plain: %d", c)
		}
		if c := send("", ""); c != 415 {
			t.Fatalf("no content type: %d", c)
		}
		if c := send("application/json", "https://evil.example"); c != 403 {
			t.Fatalf("foreign origin: %d", c)
		}
		if c := send("application/json", "https://example.com"); c != 403 { // request is plain HTTP
			t.Fatalf("same host, wrong scheme: %d", c)
		}
	}
	if rec := s.login(testUser, testPass, "192.168.1.20:2"); rec.Code != 200 {
		t.Fatalf("real login after cross-site attempts: %d %s", rec.Code, rec.Body)
	}
}

func TestLoginOverTLSRequiresHTTPSOrigin(t *testing.T) {
	s := newAuthServer(t, engine.NewRegistry(&fake{}))
	try := func(origin string) int {
		req := httptest.NewRequest("POST", "https://example.com/api/login", strings.NewReader(`{"username":"`+testUser+`","password":"`+testPass+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		s.h.ServeHTTP(rec, req)
		return rec.Code
	}
	if c := try("http://example.com"); c != 403 {
		t.Fatalf("http origin over TLS: %d", c)
	}
	if c := try("https://example.com"); c != 200 {
		t.Fatalf("https origin over TLS: %d", c)
	}
}

func TestLoginAcceptsSameOrigin(t *testing.T) {
	s := newAuthServer(t, engine.NewRegistry(&fake{}))
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"username":"`+testUser+`","password":"`+testPass+`"}`))
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Origin", "http://example.com") // httptest's Host, no TLS
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestAPIResponsesAreNotCached(t *testing.T) {
	s := newTestServer(t, engine.NewRegistry(&fake{}))
	for _, rec := range []*httptest.ResponseRecorder{
		s.do("GET", "/api/me", ""),
		s.do("GET", "/api/does-not-exist", ""),
		unauthenticated(newAuthServer(t, engine.NewRegistry(&fake{})), "/api/me"),
		newAuthServer(t, engine.NewRegistry(&fake{})).login(testUser, testPass, ""),         // 200
		newAuthServer(t, engine.NewRegistry(&fake{})).login(testUser, "wrong", "1.2.3.4:5"), // 401
	} {
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%d: Cache-Control = %q", rec.Code, got)
		}
	}
}

func unauthenticated(s *tsrv, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec
}
