package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

const kindCompose = "compose" // a Compose project in the task log

// run does fn as a task of the log. If fn fails, it answers the request and
// returns false. ctx is the one that fn works with.
func (s *server) run(ctx context.Context, w http.ResponseWriter, action, kind, name string, fn func() error) bool {
	if err := RunTask(ctx, s.opts.Tasks, action, kind, name, fn); err != nil {
		writeError(w, err)
		return false
	}
	return true
}

// RunTask does fn as a task of the log, for the user of ctx. What the engine
// refuses before it does anything is not kept.
func RunTask(ctx context.Context, log *tasklog.Log, action, kind, name string, fn func() error) error {
	task := log.Begin(ctx, action, kind, name)
	err := fn()
	var ce *engine.ConflictError
	switch {
	case err == nil:
		task.End(tasklog.StateDone, "")
	case errors.Is(err, engine.ErrInvalid), errors.Is(err, engine.ErrNotFound), errors.Is(err, engine.ErrUnsupported),
		// Shown at a field of the form; or a backup that is in use.
		errors.As(err, &ce) && (action == "create" && ce.Field != "" || kind == "backup"):
		task.Drop()
	default:
		task.End(tasklog.StateFailed, taskError(ctx, err))
	}
	return err
}

// taskError is the reason shown in the log for the error of a task run for ctx.
func taskError(ctx context.Context, err error) string {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
		return "This took too long, so MacHarbor stopped waiting."
	case ctx.Err() != nil:
		return "The connection to the browser was closed, or MacHarbor was stopped, before this ended."
	}
	_, body := errorAnswer(err)
	return body["error"]
}

// payload is WorkloadsPayload; it also remembers the names for the task log.
func (s *server) payload(ctx context.Context) (Payload, error) {
	p, err := WorkloadsPayload(ctx, s.reg)
	if err == nil {
		names := make(map[string]string, len(p.Workloads))
		for _, w := range p.Workloads {
			names[w.ID] = w.Name
		}
		s.names.Store(&names)
	}
	return p, err
}

// kindOf returns the kind in a workload ID: <engine>/<kind>/<name>.
func kindOf(id string) string { return strings.Split(id, "/")[1] }

// nameOf returns the name of a workload for the log. Only containers have an
// ID that does not tell it.
func (s *server) nameOf(ctx context.Context, p engine.Provider, id string) string {
	short := id[strings.LastIndex(id, "/")+1:]
	if kindOf(id) != string(engine.KindContainer) {
		return short
	}
	if names := s.names.Load(); names != nil && (*names)[id] != "" {
		return (*names)[id]
	}
	ws, _ := p.List(ctx) // without an answer the ID has to do
	for _, w := range ws {
		if w.ID == id {
			return w.Name
		}
	}
	return short
}
