package api

import (
	"net/http"

	"github.com/hundajejlols/macharbor/internal/update"
)

// UpdateSource reports whether a newer release exists (update.Checker).
type UpdateSource interface {
	Status() update.Status
}

// handleUpdate answers GET /api/update. Without a source (serve
// --no-update-check) the check is reported as disabled.
func (s *server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	if s.opts.Update == nil {
		writeJSON(w, http.StatusOK, update.Status{Current: s.opts.Version, Method: "self"})
		return
	}
	writeJSON(w, http.StatusOK, s.opts.Update.Status())
}
