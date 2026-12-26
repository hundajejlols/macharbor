package api

import (
	"log/slog"
	"net/http"
	"sync"

	"github.com/hundajejlols/macharbor/internal/netx"
)

// SetupURL is an address of the panel.
type SetupURL struct {
	URL       string `json:"url"`
	Tailscale bool   `json:"tailscale"` // reachable only over Tailscale
}

// FirstRun is the part of the first-run setup that comes after the account.
// It belongs to the logged-in panel, so a closed page loses nothing: the user
// logs in and goes on. All functions are required.
type FirstRun struct {
	URLs func() []SetupURL
	// TailscaleFlag is the --allow-tailscale flag, nil when it was not given.
	TailscaleFlag *bool
	// AllowTailscale is what counts at the moment.
	AllowTailscale func() bool
	// Managed means that launchd already runs this server.
	Managed bool

	Autostart func() error                    // prepares the start at login
	Save      func(allowTailscale bool) error // stores the choice and ends the setup
	// HandOver asks the server to go on under launchd. False means that it
	// happens later, because programs are being installed or
	// the Mac password is asked for.
	HandOver func() (now bool)
	Restart  RestartPlan

	// Finished means that there is nothing to do; Reopen changes that.
	Finished bool

	mu sync.Mutex
}

// Reopen shows the steps after the account again.
func (f *FirstRun) Reopen() {
	f.mu.Lock()
	f.Finished = false
	f.mu.Unlock()
}

// RestartPlan is the restart test at the end of the setup. What was prepared
// and not sent is sent by the server that takes over.
type RestartPlan interface {
	Prepare(local bool) (token string, err error)
	Send()
	Cancel() // drops what was prepared and not sent
}

func (f *FirstRun) pending() bool {
	if f == nil {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.Finished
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
	writeJSON(w, http.StatusOK, map[string]any{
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
	Restart        bool `json:"restart"` // test it all with a restart of the Mac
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
	if f.Finished { // another tab was faster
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
	token := ""
	if req.Restart {
		if !autostart && !f.Managed {
			writeErrMsg(w, http.StatusBadRequest, "MacHarbor must start at login for this test")
			return
		}
		var err error
		if token, err = f.Restart.Prepare(isLocal(r)); err != nil {
			writeError(w, err)
			return
		}
	} else {
		f.Restart.Cancel()
	}
	if err := f.Save(req.AllowTailscale); err != nil {
		if req.Restart {
			f.Restart.Cancel()
		}
		fail("save the settings", err)
		return
	}
	f.Finished = true
	if req.Restart && f.Managed {
		f.Restart.Send()
	}
	handOver := "none"
	if autostart {
		handOver = "later"
		if f.HandOver() {
			handOver = "now"
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"handOver": handOver, "restart": token})
}
