package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/hundajejlols/macharbor/internal/consolelogin"
	"github.com/hundajejlols/macharbor/internal/engine"
)

// consoleLoginSetReq is the body of PUT .../console-login.
type consoleLoginSetReq struct {
	User          string `json:"user"`
	Password      string `json:"password"`
	PanelPassword string `json:"panelPassword"`
}

// consoleLoginRemoveReq is the body of DELETE .../console-login.
type consoleLoginRemoveReq struct {
	PanelPassword string `json:"panelPassword"`
}

// findWorkload returns the listed workload with ID id; it writes a 404 or the
// provider's error and returns false otherwise.
func (s *server) findWorkload(w http.ResponseWriter, ctx context.Context, p engine.Provider, id string) (engine.Workload, bool) {
	ws, err := p.List(ctx)
	if err != nil {
		writeError(w, err)
		return engine.Workload{}, false
	}
	for _, wl := range ws {
		if wl.ID == id {
			return wl, true
		}
	}
	writeErrMsg(w, http.StatusNotFound, "Object not found")
	return engine.Workload{}, false
}

// lookupConsoleLogin finds the console login that applies to wl, in the order
// the console uses: the container's own key, then its Compose project's;
// the machine's key. It returns the entry, its source and the project.
func (s *server) lookupConsoleLogin(wl engine.Workload) (e consolelogin.Entry, source, project string, ok bool) {
	logins := s.opts.ConsoleLogins
	switch wl.Kind {
	case engine.KindContainer:
		if e, ok = logins.Get(consolelogin.ContainerKey(wl.Name)); ok {
			return e, "container", "", e.Hash != ""
		}
		if wl.ComposeProject != "" {
			if e, ok = logins.Get(consolelogin.ComposeKey(wl.ComposeProject)); ok {
				return e, "compose", wl.ComposeProject, e.Hash != ""
			}
		}
	case engine.KindMachine:
		if e, ok = logins.Get(consolelogin.MachineKey(wl.Name)); ok {
			return e, "machine", "", e.Mode == consolelogin.ModeLinux
		}
	}
	return consolelogin.Entry{}, "", "", false
}

// ownConsoleKey is the store key set and removed through the API. A VM has
// none: its console asks for the login of the VM itself.
func ownConsoleKey(wl engine.Workload) (string, bool) {
	switch wl.Kind {
	case engine.KindContainer:
		return consolelogin.ContainerKey(wl.Name), true
	case engine.KindMachine:
		return consolelogin.MachineKey(wl.Name), true
	}
	return "", false
}

// confirmPanelPassword checks pass against the session user's panel password,
// through the panel's login limiter and the bcrypt semaphore. It writes the
// 429 or 403 response and returns false on failure.
func (s *server) confirmPanelPassword(w http.ResponseWriter, r *http.Request, pass string) bool {
	release, ok := s.opts.Limiter.Reserve(clientIP(r))
	if !ok {
		writeErrMsg(w, http.StatusTooManyRequests, "Too many attempts, try again in a few minutes")
		return false
	}
	defer release(false) // no-op after release(true)
	good := s.checkLimited(r, loginRequest{Username: current(r).session.Username, Password: pass})
	if !good {
		writeErrMsg(w, http.StatusForbidden, "Wrong panel password")
		return false
	}
	release(true)
	return true
}

func (s *server) handleConsoleLoginGet(w http.ResponseWriter, r *http.Request, id string) {
	p, ok := s.provider(w, id)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
	defer cancel()
	wl, ok := s.findWorkload(w, ctx, p, id)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if wl.Kind == engine.KindVM {
		writeJSON(w, http.StatusOK, map[string]any{"set": true, "mode": loginVM, "source": "vm"})
		return
	}
	e, source, project, ok := s.lookupConsoleLogin(wl)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"set": false})
		return
	}
	mode := "console"
	if e.Mode == consolelogin.ModeLinux {
		mode = consolelogin.ModeLinux
	}
	resp := map[string]any{"set": true, "user": e.User, "mode": mode, "source": source}
	if project != "" {
		resp["project"] = project
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *server) handleConsoleLoginSet(w http.ResponseWriter, r *http.Request, id string) {
	var req consoleLoginSetReq
	if !decodeBody(w, r, &req) {
		return
	}
	if err := consolelogin.ValidateUser(req.User); err != nil {
		writeError(w, err)
		return
	}
	if err := consolelogin.ValidatePassword(req.Password); err != nil {
		writeError(w, err)
		return
	}
	p, ok := s.provider(w, id)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
	defer cancel()
	wl, ok := s.findWorkload(w, ctx, p, id)
	if !ok {
		return
	}
	key, ok := ownConsoleKey(wl)
	if !ok {
		writeError(w, engine.ErrUnsupported)
		return
	}
	var lc engine.LoginConsoler
	if wl.Kind == engine.KindMachine {
		if lc, ok = p.(engine.LoginConsoler); !ok {
			writeError(w, engine.ErrUnsupported)
			return
		}
	}
	if !s.confirmPanelPassword(w, r, req.PanelPassword) {
		return
	}
	logins := s.opts.ConsoleLogins
	var err error
	if lc != nil {
		var has bool
		if has, err = lc.HasUser(ctx, id, req.User); err == nil && !has {
			writeErrMsg(w, http.StatusBadRequest, "user "+req.User+" does not exist in the machine")
			return
		}
		if err == nil {
			err = lc.SetUserPassword(ctx, id, req.User, req.Password)
		}
		if err == nil {
			err = lc.CheckLoginSafe(ctx, id)
		}
		if err == nil {
			err = logins.SetLinux(key, req.User)
		}
	} else {
		err = logins.SetHashed(key, req.User, req.Password)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	slog.Info("console login set", "user", current(r).session.Username, "workload", id,
		"remote", clientIP(r), "console_user", req.User)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleConsoleLoginRemove(w http.ResponseWriter, r *http.Request, id string) {
	var req consoleLoginRemoveReq
	if !decodeBody(w, r, &req) {
		return
	}
	p, ok := s.provider(w, id)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
	defer cancel()
	wl, ok := s.findWorkload(w, ctx, p, id)
	if !ok {
		return
	}
	key, ok := ownConsoleKey(wl)
	if !ok {
		writeError(w, engine.ErrUnsupported)
		return
	}
	if !s.confirmPanelPassword(w, r, req.PanelPassword) {
		return
	}
	prev, had := s.opts.ConsoleLogins.Get(key)
	if err := s.opts.ConsoleLogins.Delete(key); err != nil {
		writeError(w, err)
		return
	}
	if had {
		slog.Info("console login removed", "user", current(r).session.Username, "workload", id,
			"remote", clientIP(r), "console_user", prev.User)
	}
	w.WriteHeader(http.StatusNoContent)
}
