package api

import (
	"net/http"
	"time"

	"github.com/hundajejlols/macharbor/internal/metrics"
)

// handleMetrics serves GET /api/metrics?target=host|<workload id>&range=...
func (s *server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rng, ok := metrics.ParseRange(q.Get("range"))
	if !ok {
		writeErrMsg(w, http.StatusBadRequest, "Invalid range: use hour, day, week, month or year")
		return
	}
	res, ok := s.opts.Metrics.Query(q.Get("target"), rng, time.Now())
	if !ok && s.knownTarget(q.Get("target")) {
		res, ok = metrics.EmptyResult(rng, time.Now()), true
	}
	if !ok {
		writeErrMsg(w, http.StatusNotFound, "Metrics series not found")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// knownTarget reports whether target is the host or a well-formed workload id
// of a registered engine; it does not ask the engine.
func (s *server) knownTarget(target string) bool {
	if target == "host" {
		return true
	}
	if !validID(target) {
		return false
	}
	_, err := s.reg.Provider(target)
	return err == nil
}
