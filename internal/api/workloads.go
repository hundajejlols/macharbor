package api

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/hundajejlols/macharbor/internal/consolelogin"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/vmid"
)

// Payload is the {engines, workloads} document served by the API and SSE.
type Payload struct {
	Engines   []engine.EngineStatus `json:"engines"`
	Workloads []engine.Workload     `json:"workloads"`
}

// WorkloadsPayload builds the payload; both slices are non-nil.
func WorkloadsPayload(ctx context.Context, reg *engine.Registry) (Payload, error) {
	sts, ws, err := reg.Snapshot(ctx)
	if err != nil {
		return Payload{}, err
	}
	return Payload{Engines: sts, Workloads: ws}, nil
}

func (s *server) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/engines", s.handleEngines)
	mux.HandleFunc("GET /api/host", s.handleHost)
	mux.HandleFunc("GET /api/update", s.handleUpdate)
	mux.HandleFunc("POST /api/update", s.handleUpdateStart)
	mux.HandleFunc("POST /api/update/restart", s.handleUpdateRestart)
	mux.HandleFunc("GET /api/host/console", s.handleHostConsole)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("GET /api/metrics", s.handleMetrics)
	mux.HandleFunc("GET /api/workloads", s.handleList)
	mux.HandleFunc("POST /api/workloads/{id...}", s.handleAction)
	mux.HandleFunc("GET /api/workloads/{id...}", s.handleGet)
	mux.HandleFunc("PUT /api/workloads/{id...}", s.handlePut)
	mux.HandleFunc("DELETE /api/workloads/{id...}", s.handleRemove)
	mux.HandleFunc("POST /api/projects/{name}/{action}", s.handleProjectAction)
	mux.HandleFunc("POST /api/containers", s.handleCreateContainer)
	mux.HandleFunc("POST /api/compose", s.handleCreateCompose)
	mux.HandleFunc("POST /api/machines", s.handleCreateMachine)
	mux.HandleFunc("GET /api/machines/distros", s.handleDistros)
}

func (s *server) handleEngines(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.reg.Statuses(r.Context()))
}

func (s *server) handleList(w http.ResponseWriter, r *http.Request) {
	p, err := WorkloadsPayload(r.Context(), s.reg)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// validID requires exactly 3 non-empty "/"-separated segments.
func validID(id string) bool {
	parts := strings.Split(id, "/")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
	}
	return true
}

// splitAction splits a trailing action off the path value.
func splitAction(path string, actions ...string) (id, action string) {
	for _, a := range actions {
		if strings.HasSuffix(path, "/"+a) {
			return strings.TrimSuffix(path, "/"+a), a
		}
	}
	return path, ""
}

// consoleLoginID returns the workload ID of a .../console-login path. A path
// whose remainder is not a workload ID (e.g. a workload named console-login)
// is not the action.
func consoleLoginID(path string) (string, bool) {
	id, action := splitAction(path, "console-login")
	return id, action != "" && validID(id)
}

func (s *server) provider(w http.ResponseWriter, id string) (engine.Provider, bool) {
	if !validID(id) {
		writeErrMsg(w, http.StatusNotFound, "Object not found")
		return nil, false
	}
	p, err := s.reg.Provider(id)
	if err != nil {
		writeError(w, err)
		return nil, false
	}
	return p, true
}

func (s *server) handleAction(w http.ResponseWriter, r *http.Request) {
	id, action := splitAction(r.PathValue("id"), "start", "stop", "restart")
	if action == "" {
		writeErrMsg(w, http.StatusNotFound, "Action not found")
		return
	}
	p, ok := s.provider(w, id)
	if !ok || s.inBackup(w, id) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
	defer cancel()
	var err error
	switch action {
	case "start":
		err = p.Start(ctx, id)
	case "stop":
		err = p.Stop(ctx, id)
	case "restart":
		err = p.Restart(ctx, id)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleRemove(w http.ResponseWriter, r *http.Request) {
	if id, ok := consoleLoginID(r.PathValue("id")); ok {
		s.handleConsoleLoginRemove(w, r, id)
		return
	}
	id := r.PathValue("id")
	p, ok := s.provider(w, id)
	if !ok || s.inBackup(w, id) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
	defer cancel()
	// Learn the name and kind first: console login and VMID are keyed by name.
	consoleKey, vmidKey := s.keysFor(ctx, p, id)
	if err := p.Remove(ctx, id); err != nil {
		writeError(w, err)
		return
	}
	if consoleKey != "" {
		if err := s.opts.ConsoleLogins.Delete(consoleKey); err != nil {
			slog.Error("delete console login", "key", consoleKey, "err", err)
		}
	}
	if s.opts.VMIDs != nil && vmidKey != "" {
		if err := s.opts.VMIDs.Delete(vmidKey); err != nil {
			slog.Error("delete vmid", "key", vmidKey, "err", err)
		}
	}
	s.opts.Metrics.Forget(id)
	w.WriteHeader(http.StatusNoContent)
}

// handlePut serves PUT /api/workloads/<id>/console-login.
func (s *server) handlePut(w http.ResponseWriter, r *http.Request) {
	id, ok := consoleLoginID(r.PathValue("id"))
	if !ok {
		writeErrMsg(w, http.StatusNotFound, "Action not found")
		return
	}
	s.handleConsoleLoginSet(w, r, id)
}

// handleGet serves GET /api/workloads/<id>/logs, /console and /console-login.
func (s *server) handleGet(w http.ResponseWriter, r *http.Request) {
	id, action := splitAction(r.PathValue("id"), "logs", "console", "console-login")
	if action == "console-login" && !validID(id) {
		action = "" // a workload named console-login, not the action
	}
	switch action {
	case "console-login":
		s.handleConsoleLoginGet(w, r, id)
	case "logs":
		s.handleLogs(w, r, id)
	case "console":
		s.handleConsole(w, r, id)
	default:
		writeErrMsg(w, http.StatusNotFound, "Action not found")
	}
}

func (s *server) handleLogs(w http.ResponseWriter, r *http.Request, id string) {
	tail := 200
	if q := r.URL.Query().Get("tail"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n < 1 || n > 5000 {
			writeErrMsg(w, http.StatusBadRequest, "tail must be a number from 1 to 5000")
			return
		}
		tail = n
	}
	p, ok := s.provider(w, id)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
	defer cancel()
	out, err := p.Logs(ctx, id, tail)
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write(out)
}

func (s *server) creator(w http.ResponseWriter) (engine.Creator, bool) {
	c, ok := s.reg.Creator()
	if !ok {
		writeErrMsg(w, http.StatusServiceUnavailable, "No engine that can create objects")
	}
	return c, ok
}

// keysFor returns the console login key and VMID key of workload id
// ("" when absent or lookup fails) in a single List call.
func (s *server) keysFor(ctx context.Context, p engine.Provider, id string) (consoleKey, vmidKey string) {
	ws, err := p.List(ctx)
	if err != nil {
		slog.Warn("workload key lookup failed", "workload", id, "err", err)
		return "", ""
	}
	for _, w := range ws {
		if w.ID != id {
			continue
		}
		switch w.Kind {
		case engine.KindContainer:
			consoleKey = consolelogin.ContainerKey(w.Name)
		case engine.KindMachine:
			consoleKey = consolelogin.MachineKey(w.Name)
		}
		return consoleKey, vmid.Key(w.Engine, w.Kind, w.Name)
	}
	return "", ""
}

// consoleLoginReq is the optional "console" object of create requests.
type consoleLoginReq struct {
	User     string `json:"user"`
	Password string `json:"password"`
}

// validate checks a present console login; nil means none was requested.
func (c *consoleLoginReq) validate() error {
	if c == nil {
		return nil
	}
	if err := consolelogin.ValidateUser(c.User); err != nil {
		return err
	}
	return consolelogin.ValidatePassword(c.Password)
}

const machineEngine = "orbstack"

func (s *server) handleCreateContainer(w http.ResponseWriter, r *http.Request) {
	c, ok := s.creator(w)
	if !ok {
		return
	}
	var body struct {
		engine.ContainerSpec
		Console *consoleLoginReq `json:"console"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if err := body.Console.validate(); err != nil {
		writeError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.CreateTimeout)
	defer cancel()
	id, err := c.CreateContainer(ctx, body.ContainerSpec)
	if err != nil {
		writeError(w, err)
		return
	}
	if body.Console != nil {
		key := consolelogin.ContainerKey(body.Name)
		if err := s.opts.ConsoleLogins.SetHashed(key, body.Console.User, body.Console.Password); err != nil {
			slog.Error("save console login", "key", key, "err", err)
			s.rollback(id)
			writeErrMsg(w, http.StatusInternalServerError, "Console login could not be saved; the container was removed")
			return
		}
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

// rollback removes a just-created workload, best effort.
func (s *server) rollback(id string) {
	p, err := s.reg.Provider(id)
	if err != nil {
		slog.Error("rollback create", "id", id, "err", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.ActionTimeout)
	defer cancel()
	if err := p.Remove(ctx, id); err != nil {
		slog.Error("rollback create", "id", id, "err", err)
	}
}

func (s *server) handleCreateCompose(w http.ResponseWriter, r *http.Request) {
	c, ok := s.creator(w)
	if !ok {
		return
	}
	var body struct {
		Project string           `json:"project"`
		YAML    string           `json:"yaml"`
		Console *consoleLoginReq `json:"console"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if err := body.Console.validate(); err != nil {
		writeError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.CreateTimeout)
	defer cancel()
	if err := c.CreateCompose(ctx, body.Project, []byte(body.YAML)); err != nil {
		writeError(w, err)
		return
	}
	if body.Console != nil {
		key := consolelogin.ComposeKey(body.Project)
		if err := s.opts.ConsoleLogins.SetHashed(key, body.Console.User, body.Console.Password); err != nil {
			slog.Error("save console login", "key", key, "err", err)
			writeErrMsg(w, http.StatusInternalServerError, "Console login could not be saved; the project was created and its console uses the panel account")
			return
		}
	}
	writeJSON(w, http.StatusCreated, map[string]string{"project": body.Project})
}

func (s *server) handleCreateMachine(w http.ResponseWriter, r *http.Request) {
	c, ok := s.creator(w)
	if !ok {
		return
	}
	var body struct {
		Distro  string           `json:"distro"`
		Name    string           `json:"name"`
		Console *consoleLoginReq `json:"console"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if err := body.Console.validate(); err != nil {
		writeError(w, err)
		return
	}
	var user, password string
	if body.Console != nil {
		user, password = body.Console.User, body.Console.Password
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.CreateTimeout)
	defer cancel()
	if err := c.CreateMachine(ctx, body.Distro, body.Name, user, password); err != nil {
		writeError(w, err)
		return
	}
	if body.Console != nil {
		key := consolelogin.MachineKey(body.Name)
		if err := s.opts.ConsoleLogins.SetLinux(key, user); err != nil {
			slog.Error("save console login", "key", key, "err", err)
			s.rollback(machineEngine + "/" + string(engine.KindMachine) + "/" + body.Name)
			writeErrMsg(w, http.StatusInternalServerError, "Console login could not be saved; the machine was removed")
			return
		}
	}
	writeJSON(w, http.StatusCreated, map[string]string{"name": body.Name})
}

func (s *server) handleDistros(w http.ResponseWriter, r *http.Request) {
	c, ok := s.creator(w)
	if !ok {
		return
	}
	d := c.Distros()
	if d == nil {
		d = []string{}
	}
	writeJSON(w, http.StatusOK, d)
}
