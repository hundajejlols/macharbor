package api

import (
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

const (
	cacheImmutable  = "public, max-age=31536000, immutable"
	cacheRevalidate = "no-cache"

	contentSecurityPolicy = "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; " +
		"connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
)

// securityHeaders sets browser hardening headers on every response.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// staticHandler serves the built panel. Paths without a file extension
// that match no file get index.html (client-side routes); missing files
// with an extension are 404. Dotfiles are never served.
func staticHandler(root fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if hasDotSegment(name) {
			http.NotFound(w, r)
			return
		}
		if serveFile(w, r, root, name) {
			return
		}
		if path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		if !serveFile(w, r, root, "index.html") {
			http.Error(w, "The panel has not been built (run make web)", http.StatusNotFound)
		}
	}
}

func hasDotSegment(name string) bool {
	for _, seg := range strings.Split(name, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

// serveFile writes a regular file from root; false means it does not exist.
func serveFile(w http.ResponseWriter, r *http.Request, root fs.FS, name string) bool {
	f, err := root.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	var rs io.ReadSeeker
	if s, ok := f.(io.ReadSeeker); ok {
		rs = s
	} else {
		b, err := io.ReadAll(f)
		if err != nil {
			return false
		}
		rs = bytes.NewReader(b)
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", cacheImmutable)
	} else {
		w.Header().Set("Cache-Control", cacheRevalidate)
	}
	if path.Ext(name) == ".webmanifest" { // unknown to Go, and we send nosniff
		w.Header().Set("Content-Type", "application/manifest+json")
	}
	// Embedded files have no modification time; ServeContent then skips
	// Last-Modified, and no-cache makes the browser revalidate index.html.
	http.ServeContent(w, r, name, time.Time{}, rs)
	return true
}

// apiNotFound answers unknown /api/* routes with JSON, never the SPA shell.
func apiNotFound(w http.ResponseWriter, _ *http.Request) {
	writeErrMsg(w, http.StatusNotFound, "Not found")
}
