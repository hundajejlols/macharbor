package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/hundajejlols/macharbor/internal/backup"
	"github.com/hundajejlols/macharbor/internal/engine"
)

// Backups makes, lists and restores backups (backup.Manager).
type Backups interface {
	Status(ctx context.Context) backup.Status
	Plan(ctx context.Context, id string) (backup.Plan, error)
	StartBackup(ctx context.Context, id string, include []string) error
	StartRestore(ctx context.Context, id, mode string) error
	SetFolder(dir string) error
	SetAuto(a backup.Auto) error
	Delete(id string) error
	Cancel() error
	Blocks(id string) bool
	Running() bool
}

func (s *server) backupRoutes(mux *http.ServeMux) {
	handle := func(pattern string, h func(b Backups, w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if s.opts.Backups == nil {
				writeErrMsg(w, http.StatusServiceUnavailable, "Backups are not available")
				return
			}
			h(s.opts.Backups, w, r)
		})
	}
	handle("GET /api/backups", s.handleBackups)
	handle("POST /api/backups", s.handleBackupStart)
	handle("GET /api/backups/plan", s.handleBackupPlan)
	handle("PUT /api/backups/settings", s.handleBackupSettings)
	handle("POST /api/backups/cancel", s.handleBackupCancel)
	handle("POST /api/backups/{id}/restore", s.handleBackupRestore)
	handle("DELETE /api/backups/{id}", s.handleBackupDelete)
}

// backupRow is a backup in the list. The manifest itself is not sent: options
// of a network volume may hold a password.
type backupRow struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
	Trigger string    `json:"trigger"`
	Bytes   int64     `json:"bytes"`
	Skipped []string  `json:"skipped"`
}

type backupList struct {
	Folder    string            `json:"folder"`
	Available bool              `json:"available"`
	Error     string            `json:"error"`
	FreeBytes int64             `json:"freeBytes"`
	SameDisk  bool              `json:"sameDisk"`
	Backups   []backupRow       `json:"backups"`
	Job       *backup.Job       `json:"job"`
	Auto      backup.AutoStatus `json:"auto"`
}

func (s *server) handleBackups(b Backups, w http.ResponseWriter, r *http.Request) {
	st := b.Status(r.Context())
	out := backupList{Folder: st.Folder, Available: st.Available, Error: st.Error, FreeBytes: st.FreeBytes, SameDisk: st.SameDisk,
		Backups: []backupRow{}, Job: st.Job, Auto: st.Auto}
	for _, m := range st.Backups {
		out.Backups = append(out.Backups, backupRow{ID: m.ID, Kind: m.Kind, Name: m.Name, Created: m.Created, Trigger: m.Trigger,
			Bytes: m.Bytes, Skipped: append([]string{}, m.Skipped...)})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleBackupPlan(b Backups, w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
	defer cancel()
	p, err := b.Plan(ctx, r.URL.Query().Get("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *server) handleBackupStart(b Backups, w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID      string   `json:"id"`
		Include []string `json:"include"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
	defer cancel()
	if err := b.StartBackup(ctx, req.ID, req.Include); err != nil {
		writeError(w, err)
		return
	}
	slog.Info("backup requested", "user", current(r).session.Username, "remote", clientIP(r), "id", req.ID)
	w.WriteHeader(http.StatusAccepted)
}

func (s *server) handleBackupRestore(b Backups, w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	id := r.PathValue("id")
	if err := b.StartRestore(r.Context(), id, req.Mode); err != nil {
		writeError(w, err)
		return
	}
	slog.Info("restore requested", "user", current(r).session.Username, "remote", clientIP(r), "backup", id, "mode", req.Mode)
	w.WriteHeader(http.StatusAccepted)
}

func (s *server) handleBackupSettings(b Backups, w http.ResponseWriter, r *http.Request) {
	var req struct { // one of them
		Folder *string      `json:"folder"`
		Auto   *backup.Auto `json:"auto"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if (req.Folder == nil) == (req.Auto == nil) {
		writeErrMsg(w, http.StatusBadRequest, "Send either folder or auto")
		return
	}
	var err error
	if req.Folder != nil {
		err = b.SetFolder(*req.Folder)
	} else {
		err = b.SetAuto(*req.Auto)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	s.handleBackups(b, w, r)
}

func (s *server) handleBackupCancel(b Backups, w http.ResponseWriter, _ *http.Request) {
	if err := b.Cancel(); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *server) handleBackupDelete(b Backups, w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.run(r.Context(), w, "delete", "backup", id, func() error { return b.Delete(id) }) {
		return
	}
	slog.Info("backup deleted", "user", current(r).session.Username, "remote", clientIP(r), "backup", id)
	w.WriteHeader(http.StatusNoContent)
}

var errInBackup = engine.Conflict("This object is being backed up or restored. Wait until that ends.")

// inBackup answers 409 when a running backup or restore works on id.
func (s *server) inBackup(w http.ResponseWriter, id string) bool {
	if s.opts.Backups == nil || !s.opts.Backups.Blocks(id) {
		return false
	}
	writeError(w, errInBackup)
	return true
}
