package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/vmjob"
)

func (s *server) vmRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/vms/engines", s.handleVMEngines)
	mux.HandleFunc("POST /api/vms", s.handleVMCreate)
	mux.HandleFunc("GET /api/vms/jobs", s.handleVMJobs)
	mux.HandleFunc("POST /api/vms/jobs/{id}/cancel", s.handleVMJobCancel)
	mux.HandleFunc("GET /api/vms/isos", s.handleISOList)
	mux.HandleFunc("POST /api/vms/isos", s.handleISOUpload)
	mux.HandleFunc("DELETE /api/vms/isos/{name}", s.handleISODelete)
}

func (s *server) handleVMEngines(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
	defer cancel()
	creators := s.reg.VMCreators()
	out := make([]engine.VMEngineInfo, 0, len(creators))
	for _, c := range creators {
		info := c.VMInfo(ctx)
		if info.Presets == nil {
			info.Presets = []engine.VMPreset{}
		}
		out = append(out, info)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleVMCreate(w http.ResponseWriter, r *http.Request) {
	var spec engine.VMSpec
	if !decodeBody(w, r, &spec) {
		return
	}
	job, err := s.opts.VMJobs.Start(r.Context(), spec)
	if err != nil {
		writeError(w, err)
		return
	}
	slog.Info("vm creation requested",
		"user", current(r).session.Username,
		"remote", clientIP(r),
		"id", job.ID,
		"engine", job.Engine,
		"name", job.Name,
	)
	writeJSON(w, http.StatusAccepted, job)
}

type vmJobResponse struct {
	Job *vmjob.Job `json:"job"`
}

func (s *server) handleVMJobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, vmJobResponse{Job: s.opts.VMJobs.Current()})
}

func (s *server) handleVMJobCancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.opts.VMJobs.Cancel(id); err != nil {
		writeError(w, err)
		return
	}
	slog.Info("vm creation cancel requested",
		"user", current(r).session.Username,
		"remote", clientIP(r),
		"id", id,
	)
	w.WriteHeader(http.StatusNoContent)
}
