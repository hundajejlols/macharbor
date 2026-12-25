package api

import (
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/hundajejlols/macharbor/internal/engine"
)

const testIndex = "<!doctype html><title>MacHarbor</title>"

func staticFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":           {Data: []byte(testIndex)},
		"assets/app-abc123.js": {Data: []byte("console.log(1)")},
		"favicon.svg":          {Data: []byte("<svg/>")},
	}
}

func newStaticServer(t *testing.T) *tsrv {
	t.Helper()
	return newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.Static = staticFS() })
}

// get sends an unauthenticated GET.
func (s *tsrv) get(path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec
}

func assertSecurityHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	h := rec.Header()
	csp := h.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'self'", "frame-ancestors 'none'", "base-uri 'none'", "connect-src 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q lacks %q", csp, want)
		}
	}
	if h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", h.Get("X-Content-Type-Options"))
	}
	if h.Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("Referrer-Policy = %q", h.Get("Referrer-Policy"))
	}
}

func TestServesIndexAndSPAFallback(t *testing.T) {
	s := newStaticServer(t)
	for _, p := range []string{"/", "/container/xyz", "/w/orbstack/container/abc", "/new/compose", "/index.html"} {
		rec := s.get(p) // no session: the login page must load
		if rec.Code != 200 {
			t.Fatalf("%s: code %d", p, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Fatalf("%s: content-type %q", p, ct)
		}
		if rec.Body.String() != testIndex {
			t.Fatalf("%s: body %q", p, rec.Body.String())
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Fatalf("%s: cache-control %q", p, cc)
		}
		assertSecurityHeaders(t, rec)
	}

	rec := s.do("GET", "/api/does-not-exist", "")
	if rec.Code != 404 {
		t.Fatalf("api unknown: code %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "<title>") {
		t.Fatal("api unknown served index.html")
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("api unknown content-type %q", ct)
	}
	if jsonField(t, rec.Body.Bytes(), "error") == "" {
		t.Fatal("no error message")
	}
	assertSecurityHeaders(t, rec)
}

func TestStaticAssetsAndMissingFiles(t *testing.T) {
	s := newStaticServer(t)
	rec := s.get("/assets/app-abc123.js")
	if rec.Code != 200 || rec.Body.String() != "console.log(1)" {
		t.Fatalf("asset: %d %q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("asset cache-control %q", cc)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("asset content-type %q", ct)
	}
	assertSecurityHeaders(t, rec)

	if rec := s.get("/favicon.svg"); rec.Code != 200 || rec.Header().Get("Cache-Control") == "public, max-age=31536000, immutable" {
		t.Fatalf("favicon: %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	// Missing files with an extension are real 404s, not the SPA shell.
	for _, p := range []string{"/assets/missing.js", "/robots.txt"} {
		if rec := s.get(p); rec.Code != 404 || strings.Contains(rec.Body.String(), "<title>") {
			t.Fatalf("%s: %d %q", p, rec.Code, rec.Body.String())
		}
	}
	// Static GET only.
	req := httptest.NewRequest("POST", "/", nil)
	rec = httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	if rec.Code != 405 {
		t.Fatalf("POST /: %d", rec.Code)
	}
}

func TestAPIRequiresAuthEvenUnknown(t *testing.T) {
	s := newStaticServer(t)
	rec := s.get("/api/does-not-exist")
	if rec.Code != 401 || strings.Contains(rec.Body.String(), "<title>") {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
	assertSecurityHeaders(t, rec)
}

func TestDefaultStaticIsEmbedded(t *testing.T) {
	// With Options.Static nil the embedded web.Dist is used; without a Node
	// build it holds only .keep, so "/" is a 404 rather than a panic.
	s := newTestServer(t, engine.NewRegistry(&fake{}))
	rec := s.get("/")
	if rec.Code != 200 && rec.Code != 404 {
		t.Fatalf("code %d", rec.Code)
	}
}

// Browsers refuse a manifest of an unknown type because of nosniff, and Go
// knows none for it.
func TestIconFilesHaveATypeBrowsersAccept(t *testing.T) {
	fs := staticFS()
	for _, f := range []string{"site.webmanifest", "favicon.ico", "apple-touch-icon.png"} {
		fs[f] = &fstest.MapFile{Data: []byte("{}")}
	}
	s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.Static = fs })
	for path, want := range map[string]string{
		"/site.webmanifest":     "application/manifest+json",
		"/favicon.ico":          "image/x-icon",
		"/favicon.svg":          "image/svg+xml",
		"/apple-touch-icon.png": "image/png",
	} {
		if rec := s.get(path); rec.Code != 200 || rec.Header().Get("Content-Type") != want {
			t.Errorf("%s: %d %q, want %q", path, rec.Code, rec.Header().Get("Content-Type"), want)
		}
	}
}
