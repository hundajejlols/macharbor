package api

import (
	"context"
	"net/http"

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
	ids, err := p.ProjectContainers(ctx, project)
	if err != nil {
		writeError(w, err)
		return
	}
	for _, id := range ids {
		if s.inBackup(w, id) {
			return
		}
	}
	if err := run(ctx, project); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
