package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/hoststats"
)

// HostSampler reads host statistics.
type HostSampler interface {
	Sample(ctx context.Context) (hoststats.Snapshot, error)
}

const (
	sseWriteTimeout = 10 * time.Second
	ssePingInterval = 15 * time.Second
)

func (s *server) handleHost(w http.ResponseWriter, r *http.Request) {
	snap, err := s.opts.Host.Sample(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

// errorMessage is the client-facing text of an error (no internals).
func errorMessage(err error) string {
	var ee *execx.ExitError
	if errors.As(err, &ee) {
		return ee.Error()
	}
	return "Internal error"
}

func (s *server) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErrMsg(w, http.StatusInternalServerError, "Event streaming is not supported")
		return
	}
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// write sends raw bytes with a fresh deadline; false means stop.
	write := func(format string, args ...any) bool {
		if err := rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return false
		}
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return false
		}
		fl.Flush()
		return true
	}
	send := func(event string, v any) bool {
		b, err := json.Marshal(v)
		if err != nil {
			slog.Error("sse marshal", "event", event, "err", err)
			b, _ = json.Marshal(map[string]string{"error": "Internal error"})
			event = "error"
		}
		return write("event: %s\ndata: %s\n\n", event, b)
	}
	sendErr := func(err error) bool {
		if r.Context().Err() != nil {
			return false
		}
		slog.Error("sse sample", "err", err)
		return send("error", map[string]string{"error": errorMessage(err)})
	}
	sendHost := func() bool {
		snap, err := s.opts.Host.Sample(r.Context())
		if err != nil {
			return sendErr(err)
		}
		return send("host", snap)
	}

	// Workloads are fetched off the main loop so a hung engine CLI cannot
	// stall host events or pings. At most one fetch runs per stream.
	type result struct {
		p   Payload
		err error
	}
	results := make(chan result, 1)
	fetching := false
	startFetch := func() {
		if fetching {
			return
		}
		fetching = true
		go func() {
			ctx, cancel := context.WithTimeout(r.Context(), s.opts.WorkloadsTimeout)
			defer cancel()
			p, err := s.payload(ctx)
			results <- result{p, err} // buffered(1), at most one in flight
		}()
	}

	changed, stopWatch := s.opts.Tasks.Watch()
	defer stopWatch()
	var seen int64
	sendTasks := func() bool {
		c := s.opts.Tasks.Since(seen)
		seen = c.Rev
		return send("tasks", c)
	}

	if !sendHost() || !sendTasks() {
		return
	}
	startFetch()
	hostT := time.NewTicker(s.opts.HostInterval)
	defer hostT.Stop()
	wlT := time.NewTicker(s.opts.WorkloadsInterval)
	defer wlT.Stop()
	pingT := time.NewTicker(ssePingInterval)
	defer pingT.Stop()
	checkT := time.NewTicker(s.opts.SessionCheck)
	defer checkT.Stop()
	token := current(r).token
	for {
		select {
		case <-r.Context().Done():
			return
		case <-hostT.C:
			if !sendHost() {
				return
			}
		case <-changed:
			if !sendTasks() {
				return
			}
		case <-wlT.C:
			startFetch()
		case res := <-results:
			fetching = false
			if res.err != nil {
				if !sendErr(res.err) {
					return
				}
			} else if !send("workloads", res.p) {
				return
			}
		case <-pingT.C:
			if !write(": ping\n\n") {
				return
			}
		case <-checkT.C:
			if !s.opts.Sessions.Valid(token) {
				return // logged out or expired; the browser's retry gets 401
			}
		}
	}
}
