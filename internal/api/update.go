package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/hundajejlols/macharbor/internal/update"
)

// UpdateSource reports whether a newer release exists; on request it installs
// it, and on another request it restarts the server into it (update.Runner).
type UpdateSource interface {
	Status() update.Status
	Start(ctx context.Context, tag string) error
	Restart(ctx context.Context) error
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

// handleUpdateStart answers POST /api/update: it starts the update to the
// release the user confirmed. GET /api/update then tells how it goes.
func (s *server) handleUpdateStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tag string `json:"tag"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if s.opts.Update == nil {
		writeErrMsg(w, http.StatusConflict, "The update check is turned off")
		return
	}
	if err := s.opts.Update.Start(r.Context(), req.Tag); err != nil {
		writeUpdateError(w, err)
		return
	}
	slog.Info("update requested", "user", current(r).session.Username, "remote", clientIP(r), "tag", req.Tag)
	writeJSON(w, http.StatusAccepted, s.opts.Update.Status())
}

// handleUpdateRestart answers POST /api/update/restart: it restarts the server
// into the installed update. This signs everyone out and closes open consoles,
// so the user asks for it separately.
func (s *server) handleUpdateRestart(w http.ResponseWriter, r *http.Request) {
	if s.opts.Update == nil {
		writeErrMsg(w, http.StatusConflict, "The update check is turned off")
		return
	}
	if s.opts.Backups != nil && s.opts.Backups.Running() {
		writeErrMsg(w, http.StatusConflict, "A backup or restore is running. Restart when it has finished.")
		return
	}
	if s.opts.Library != nil && s.opts.Library.Installing() {
		writeErrMsg(w, http.StatusConflict, "An app is being installed. Restart when it is ready.")
		return
	}
	if err := s.opts.Update.Restart(r.Context()); err != nil {
		writeUpdateError(w, err)
		return
	}
	slog.Info("update restart requested", "user", current(r).session.Username, "remote", clientIP(r))
	writeJSON(w, http.StatusAccepted, s.opts.Update.Status())
}

func writeUpdateError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, update.ErrBusy):
		writeErrMsg(w, http.StatusConflict, "An update is already running")
	case errors.Is(err, update.ErrNotOffered):
		writeErrMsg(w, http.StatusConflict, "This version is no longer offered. Reload the page.")
	case errors.Is(err, update.ErrNotInstalled):
		writeErrMsg(w, http.StatusConflict, "No installed update is waiting for a restart")
	case errors.Is(err, update.ErrBrew):
		writeErrMsg(w, http.StatusConflict, "MacHarbor was installed with Homebrew. Run: "+update.BrewCommand)
	case errors.Is(err, context.Canceled):
		writeErrMsg(w, http.StatusServiceUnavailable, "The server is shutting down")
	default:
		writeError(w, err)
	}
}
