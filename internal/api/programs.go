package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/hundajejlols/macharbor/internal/programs"
)

// Programs installs the programs that MacHarbor works with; programs.Manager
// is one.
type Programs interface {
	List() []programs.Program
	Install(ctx context.Context, id string) error
	Cancel(id string)
}

func (s *server) programRoutes(mux *http.ServeMux) {
	p := s.opts.Programs
	if p == nil {
		return
	}
	mux.HandleFunc("GET /api/programs", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"programs": p.List()})
	})
	mux.HandleFunc("POST /api/programs/{id}/install", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := p.Install(r.Context(), id); err != nil {
			writeError(w, err)
			return
		}
		slog.Info("program install requested", "user", current(r).session.Username, "remote", clientIP(r), "program", id)
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("POST /api/programs/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		p.Cancel(r.PathValue("id"))
		w.WriteHeader(http.StatusNoContent)
	})
}
