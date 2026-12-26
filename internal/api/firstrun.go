package api

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/netx"
)

const firstRunEngineTimeout = 10 * time.Second

// SetupURL is an address of the panel.
type SetupURL struct {
	URL       string `json:"url"`
	Tailscale bool   `json:"tailscale"` // reachable only over Tailscale
}

// FirstRun is the part of the first-run setup that comes after the account.
// It belongs to the logged-in panel, so a closed page loses nothing: the user
// logs in and goes on. All functions are required.
type FirstRun struct {
	Engine func(context.Context) engine.EngineStatus
	URLs   func() []SetupURL
	// TailscaleFlag is the --allow-tailscale flag, nil when it was not given.
	TailscaleFlag *bool
	// AllowTailscale is what counts at the moment.
	AllowTailscale func() bool
	// Managed means that launchd already runs this server.
	Managed bool

	Autostart func() error                    // prepares the start at login
	Save      func(allowTailscale bool) error // stores the choice and ends the setup
	HandOver  func()                          // asks the server to go on under launchd

	mu   sync.Mutex
	done bool
}

func (f *FirstRun) pending() bool {
	if f == nil {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.done
}

func (s *server) firstRunRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/first-run", s.handleFirstRun)
	mux.HandleFunc("POST /api/first-run", s.handleFinishFirstRun)
}

func noFirstRun(w http.ResponseWriter) {
	writeErrMsg(w, http.StatusConflict, "The setup is already finished")
}

func (s *server) handleFirstRun(w http.ResponseWriter, r *http.Request) {
	f := s.opts.FirstRun
	if !f.pending() {
		noFirstRun(w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), firstRunEngineTimeout)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{
		"engine":         f.Engine(ctx),
		"urls":           f.URLs(),
		"tailscaleFlag":  f.TailscaleFlag,
		"allowTailscale": f.AllowTailscale(),
		"viaTailscale":   netx.IsTailscalePeer(r.RemoteAddr),
		"managed":        f.Managed,
	})
}

type firstRunRequest struct {
	AllowTailscale bool `json:"allowTailscale"`
	Autostart      bool `json:"autostart"`
}

// handleFinishFirstRun stores the choices. Saving comes last: it is what ends
// the setup, so a failure before it can be corrected and sent again.
func (s *server) handleFinishFirstRun(w http.ResponseWriter, r *http.Request) {
	f := s.opts.FirstRun
	if !f.pending() {
		noFirstRun(w)
		return
	}
	var req firstRunRequest
	if !decodeBody(w, r, &req) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.done { // another tab was faster
		noFirstRun(w)
		return
	}
	fail := func(what string, err error) {
		slog.Error("setup: "+what, "err", err)
		writeErrMsg(w, http.StatusInternalServerError, "Could not "+what+": "+err.Error())
	}
	autostart := req.Autostart && !f.Managed
	if autostart {
		if err := f.Autostart(); err != nil {
			fail("set up the start at login", err)
			return
		}
	}
	if err := f.Save(req.AllowTailscale); err != nil {
		fail("save the settings", err)
		return
	}
	f.done = true
	w.WriteHeader(http.StatusNoContent)
	if autostart {
		f.HandOver()
	}
}
