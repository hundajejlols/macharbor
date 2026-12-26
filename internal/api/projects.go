package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/hundajejlols/macharbor/internal/consolelogin"
	"github.com/hundajejlols/macharbor/internal/engine"
)

// handleProjectAction serves POST /api/projects/<name>/start, /stop and
// /restart: one action for all containers of a Compose project.
func (s *server) handleProjectAction(w http.ResponseWriter, r *http.Request) {
	p, ok := s.reg.Projects()
	if !ok {
		writeError(w, engine.ErrUnsupported)
		return
	}
	run := map[string]func(context.Context, string) error{
		"start": p.StartProject, "stop": p.StopProject, "restart": p.RestartProject,
	}[r.PathValue("action")]
	if run == nil {
		writeErrMsg(w, http.StatusNotFound, "Action not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
	defer cancel()
	project := r.PathValue("name")
	if _, ok := s.freeProject(ctx, w, p, project); !ok {
		return
	}
	if !s.run(ctx, w, r.PathValue("action"), kindCompose, project, func() error { return run(ctx, project) }) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// freeProject returns the containers of a project that no backup holds, or
// answers the request itself.
func (s *server) freeProject(ctx context.Context, w http.ResponseWriter, p engine.Projects, project string) ([]string, bool) {
	ids, err := p.ProjectContainers(ctx, project)
	if err != nil {
		writeError(w, err)
		return nil, false
	}
	for _, id := range ids {
		if s.inBackup(w, id) {
			return nil, false
		}
	}
	return ids, true
}

// handleProjectRemove serves DELETE /api/projects/<name>.
func (s *server) handleProjectRemove(w http.ResponseWriter, r *http.Request) {
	p, ok := s.reg.Projects()
	if !ok {
		writeError(w, engine.ErrUnsupported)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
	defer cancel()
	project := r.PathValue("name")
	ids, ok := s.freeProject(ctx, w, p, project)
	if !ok {
		return
	}
	forget := s.forgetter(ctx, ids)
	if !s.run(ctx, w, "delete", kindCompose, project, func() error { return p.RemoveProject(ctx, project) }) {
		return
	}
	forget()
	if err := s.opts.ConsoleLogins.Delete(consolelogin.ComposeKey(project)); err != nil {
		slog.Error("delete console login", "project", project, "err", err)
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleProjectGet serves GET /api/projects/<name>: the engine.Details of its
// containers.
func (s *server) handleProjectGet(w http.ResponseWriter, r *http.Request) {
	p, ok := s.reg.Projects()
	if !ok {
		writeError(w, engine.ErrUnsupported)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
	defer cancel()
	ids, err := p.ProjectContainers(ctx, r.PathValue("name"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeDetails(ctx, w, p, ids)
}

// writeDetails answers with the Details of containers; p is their provider.
func writeDetails(ctx context.Context, w http.ResponseWriter, p any, ids []string) {
	d, ok := p.(engine.Detailer)
	if !ok {
		writeError(w, engine.ErrUnsupported)
		return
	}
	out, err := d.Details(ctx, ids)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
