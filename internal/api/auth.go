package api

import (
	"context"
	"crypto/subtle"
	"mime"
	"net"
	"net/http"
	"strings"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

const cookieName = "mh_session"

type ctxKey struct{}

type authCtx struct {
	token   string
	session auth.Session
}

func (s *server) authRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", s.handleLogout)
	mux.HandleFunc("GET /api/me", s.handleMe)
}

// clientIP is the TCP peer address; X-Forwarded-For is deliberately ignored.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func sessionCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     cookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	}
}

// requireAuth enforces session + CSRF on every /api/* route except login and
// the result of the restart test.
func (s *server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		// API answers carry private data; never let a browser or proxy keep them.
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path == "/api/login" || r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, restartPath) {
			next.ServeHTTP(w, r)
			return
		}
		var sess auth.Session
		var token string
		ok := false
		if c, err := r.Cookie(cookieName); err == nil {
			token = c.Value
			sess, ok = s.opts.Sessions.Get(token)
		}
		if !ok {
			writeErrMsg(w, http.StatusUnauthorized, "Login required")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			got := r.Header.Get("X-CSRF-Token")
			if subtle.ConstantTimeCompare([]byte(got), []byte(sess.CSRF)) != 1 {
				writeErrMsg(w, http.StatusForbidden, "Invalid CSRF token")
				return
			}
		}
		ctx := context.WithValue(r.Context(), ctxKey{}, authCtx{token: token, session: sess})
		defer s.changed(r)
		next.ServeHTTP(w, r.WithContext(tasklog.WithUser(ctx, sess.Username)))
	})
}

// changed notes the end of a request that may have changed something, so that
// handleEvents drops a list read before it.
func (s *server) changed(r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		s.changes.Add(1)
	}
}

func current(r *http.Request) authCtx {
	a, _ := r.Context().Value(ctxKey{}).(authCtx)
	return a
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// handleLogin checks the credentials and starts a session. requireAuth has
// already set Cache-Control: no-store, as for every /api/* answer.
func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	// A page on another site can send text/plain or form posts here without a
	// CORS preflight. Refusing them before the limiter stops such a page from
	// locking the administrator out; a browser always sends Origin on them.
	if !isJSONRequest(r) {
		writeErrMsg(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	if r.Header.Get("Origin") != "" && !sameOrigin(r) {
		writeErrMsg(w, http.StatusForbidden, "Invalid origin")
		return
	}
	var req loginRequest
	if !decodeBody(w, r, &req) { // body is read before any slot is taken
		return
	}
	// Reserve counts this attempt before the slow check, so parallel
	// requests cannot exceed the per-IP limit (at most 5 in flight per IP).
	release, ok := s.opts.Limiter.Reserve(clientIP(r))
	if !ok {
		writeErrMsg(w, http.StatusTooManyRequests, "Too many attempts, try again in a few minutes")
		return
	}
	defer release(false) // no-op after release(true); covers panics/early exits
	if !s.checkLimited(r, req) {
		release(false)
		writeErrMsg(w, http.StatusUnauthorized, "Invalid username or password")
		return
	}
	release(true)
	token, csrf := s.opts.Sessions.New(req.Username)
	// Browser-session cookie (no Max-Age/Expires): the server-side sliding
	// 12 h expiry is the authority.
	http.SetCookie(w, sessionCookie(token, 0))
	writeJSON(w, http.StatusOK, map[string]string{"csrf": csrf})
}

// isJSONRequest reports whether the request body is declared as JSON.
func isJSONRequest(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mt == "application/json"
}

func (s *server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.opts.Sessions.Delete(current(r).token)
	http.SetCookie(w, sessionCookie("", -1))
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleMe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	a := current(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"username":     a.session.Username,
		"csrf":         a.session.CSRF,
		"version":      s.opts.Version,
		"setupPending": s.opts.FirstRun.pending(),
	})
}

// checkLimited runs the bcrypt check holding a global slot for just that
// comparison; it waits for a slot (bounded by the per-IP reservations).
func (s *server) checkLimited(r *http.Request, req loginRequest) bool {
	select {
	case s.bcryptSem <- struct{}{}:
		defer func() { <-s.bcryptSem }()
	case <-r.Context().Done():
		return false
	}
	return s.opts.Auth.Check(req.Username, req.Password)
}
