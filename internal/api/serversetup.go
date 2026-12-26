package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/hundajejlols/macharbor/internal/macsetup"
)

// ServerSetup turns the Mac into a server; macsetup.Manager is one.
type ServerSetup interface {
	View() macsetup.View
	Apply(ctx context.Context, ids []string) error
	Skip(id string)
}

func (s *server) serverSetupRoutes(mux *http.ServeMux) {
	m := s.opts.Server
	if m == nil {
		return
	}
	mux.HandleFunc("GET /api/server", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, m.View())
	})
	mux.HandleFunc("POST /api/server/apply", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Items []string `json:"items"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		if err := m.Apply(r.Context(), req.Items); err != nil {
			writeError(w, err)
			return
		}
		slog.Info("server setup requested", "user", current(r).session.Username, "remote", clientIP(r), "items", req.Items)
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("POST /api/server/{id}/skip", func(w http.ResponseWriter, r *http.Request) {
		m.Skip(r.PathValue("id"))
		w.WriteHeader(http.StatusNoContent)
	})
}
