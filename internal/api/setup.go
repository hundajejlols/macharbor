package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/netx"
	"github.com/hundajejlols/macharbor/web"
)

// SetupOptions configures the first step of the setup.
type SetupOptions struct {
	AuthPath string // credential file, see auth.OpenStore
	// Save notes that the rest of the setup is still to do, see FirstRun.
	Save func(allowTailscale bool) error

	Static fs.FS // nil means the embedded web.Dist
}

// Setup serves the panel and the creation of the account until an
// administrator exists; the normal server does the rest of the setup. The panel
// account is as powerful as the Mac user, so every setup call needs the code
// that only the person who started the server has seen.
type Setup struct {
	opts    SetupOptions
	code    string
	done    chan struct{}
	handler http.Handler

	mu       sync.Mutex
	finished bool
}

// NewSetup builds the setup handler with a fresh code.
func NewSetup(opts SetupOptions) *Setup {
	if opts.Static == nil {
		opts.Static = web.Dist
	}
	s := &Setup{opts: opts, code: newSetupCode(), done: make(chan struct{}, 1)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/setup", s.guard(s.handleCheck))
	mux.HandleFunc("POST /api/setup", s.guard(s.handleAccount))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		writeErrMsg(w, http.StatusConflict, "MacHarbor is not set up yet")
	})
	mux.HandleFunc("/", staticHandler(opts.Static))
	s.handler = securityHeaders(mux)
	return s
}

func (s *Setup) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

// Code is the one-time code, in groups of four characters.
func (s *Setup) Code() string { return s.code }

// Done delivers once the account is stored.
func (s *Setup) Done() <-chan struct{} { return s.done }

// newSetupCode returns 80 random bits that are easy to type.
func newSetupCode() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b) // never fails
	c := strings.ToLower(base32.StdEncoding.EncodeToString(b))
	return c[:4] + "-" + c[4:8] + "-" + c[8:12] + "-" + c[12:]
}

func plainCode(c string) []byte {
	return []byte(strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(c)))
}

// guard checks the code. The custom header also keeps other web sites out: a
// browser sends it across origins only after a preflight, which fails here.
func (s *Setup) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if subtle.ConstantTimeCompare(plainCode(r.Header.Get("X-Setup-Code")), plainCode(s.code)) != 1 {
			writeErrMsg(w, http.StatusForbidden, "Wrong setup code")
			return
		}
		next(w, r)
	}
}

// ended answers calls that come after the account was stored.
func ended(w http.ResponseWriter) {
	writeErrMsg(w, http.StatusServiceUnavailable, "The account exists, MacHarbor is starting")
}

// handleCheck lets the panel check the code before it shows the first step.
func (s *Setup) handleCheck(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finished {
		ended(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type setupRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// handleAccount stores the account. The password comes last: it is what ends
// this step, so a failure before it can be corrected and sent again.
func (s *Setup) handleAccount(w http.ResponseWriter, r *http.Request) {
	if !isJSONRequest(r) {
		writeErrMsg(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	var req setupRequest
	if !decodeBody(w, r, &req) {
		return
	}
	req.Username = strings.TrimSpace(req.Username) // the login form trims it too
	if err := auth.CheckNew(req.Username, req.Password); err != nil {
		writeErrMsg(w, http.StatusBadRequest, "Invalid data: "+err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finished {
		ended(w)
		return
	}
	fail := func(what string, err error) {
		slog.Error("setup: "+what, "err", err)
		writeErrMsg(w, http.StatusInternalServerError, "Could not "+what+": "+err.Error())
	}
	store, err := auth.OpenStore(s.opts.AuthPath)
	if err != nil {
		fail("read the password file", err)
		return
	}
	if store.Configured() {
		writeErrMsg(w, http.StatusConflict, "A password was already set in the terminal. Restart MacHarbor and log in with it.")
		return
	}
	// Someone who came over Tailscale must reach the next steps too.
	if err := s.opts.Save(netx.IsTailscalePeer(r.RemoteAddr)); err != nil {
		fail("save the settings", err)
		return
	}
	if err := store.SetPassword(req.Username, req.Password); err != nil {
		fail("save the password", err)
		return
	}
	s.finished = true
	w.WriteHeader(http.StatusNoContent)
	s.done <- struct{}{}
}
