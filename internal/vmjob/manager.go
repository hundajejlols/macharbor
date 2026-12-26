// Package vmjob manages asynchronous VM creation jobs, running one at a time.
package vmjob

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

// Job states.
const (
	StateRunning   = "running"
	StateDone      = "done"
	StateFailed    = "failed"
	StateCancelled = "cancelled"
)

// Job describes the active or most recently finished VM creation job.
type Job struct {
	ID         string    `json:"id"`
	Engine     string    `json:"engine"`
	Name       string    `json:"name"`
	State      string    `json:"state"`
	Stage      string    `json:"stage,omitempty"`
	Error      string    `json:"error,omitempty"`
	Login      bool      `json:"login,omitempty"` // the user and password are set too
	Percent    int       `json:"percent"`
	WorkloadID string    `json:"workloadId,omitempty"`
	StartedAt  time.Time `json:"startedAt"`
	EndedAt    time.Time `json:"endedAt,omitzero"`
}

// Manager runs at most one VM creation job at a time.
type Manager struct {
	reg *engine.Registry
	// Tasks records the jobs; set it before Start. nil: not recorded.
	Tasks *tasklog.Log

	mu      sync.Mutex
	seq     int
	job     *Job
	cancel  context.CancelFunc
	closing bool
	wg      sync.WaitGroup
}

// New creates a VM creation job manager backed by reg.
func New(reg *engine.Registry) *Manager {
	return &Manager{reg: reg}
}

// Start validates the target VM engine and launches an asynchronous creation job.
// It returns engine.ErrInvalid if the engine is unknown, or engine.ConflictError
// if another VM creation job is already running or the manager is closing.
// The job outlives ctx, which only names the user.
func (m *Manager) Start(ctx context.Context, spec engine.VMSpec) (Job, error) {
	eng := strings.TrimSpace(spec.Engine)
	if eng == "" {
		return Job{}, engine.Invalid("VM engine is required")
	}
	if m.reg == nil {
		return Job{}, engine.Invalid(fmt.Sprintf("unknown VM engine %q", eng))
	}
	creator, ok := m.reg.VMCreator(eng)
	if !ok {
		return Job{}, engine.Invalid(fmt.Sprintf("unknown VM engine %q", eng))
	}

	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return Job{}, engine.Conflict("The server is shutting down")
	}
	if m.job != nil && m.job.State == StateRunning {
		m.mu.Unlock()
		return Job{}, engine.Conflict("Another VM creation job is already running")
	}

	m.seq++
	id := fmt.Sprintf("vmjob-%d", m.seq)
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	j := &Job{
		ID:        id,
		Engine:    eng,
		Name:      spec.Name,
		Login:     spec.Login != nil,
		State:     StateRunning,
		Stage:     "Starting",
		StartedAt: time.Now().UTC(),
	}
	m.job = j
	m.cancel = cancel
	m.wg.Add(1)
	snap := *j
	m.mu.Unlock()

	spec.Engine = eng
	go m.run(ctx, cancel, id, creator, spec)

	return snap, nil
}

func (m *Manager) run(ctx context.Context, cancel context.CancelFunc, id string, creator engine.VMCreator, spec engine.VMSpec) {
	defer m.wg.Done()
	task := m.Tasks.Begin(ctx, "create", string(engine.KindVM), spec.Name)

	onProgress := func(stage string, pct int) {
		if pct < 0 {
			pct = 0
		} else if pct > 100 {
			pct = 100
		}
		m.mu.Lock()
		if m.job != nil && m.job.ID == id && m.job.State == StateRunning {
			m.job.Stage = stage
			m.job.Percent = pct
			task.Progress(stage, pct)
		}
		m.mu.Unlock()
	}

	workloadID, err := creator.CreateVM(ctx, spec, onProgress)

	m.mu.Lock()
	defer m.mu.Unlock()

	cancelled := ctx.Err() != nil
	cancel()
	m.cancel = nil

	if m.job == nil || m.job.ID != id {
		return
	}

	m.job.EndedAt = time.Now().UTC()
	m.job.Stage = ""

	switch {
	case err == nil:
		m.job.State = StateDone
		m.job.Percent = 100
		m.job.WorkloadID = workloadID
		task.End(tasklog.StateDone, "")
		slog.Info("vm creation job finished", "id", id, "engine", spec.Engine, "name", spec.Name, "workloadId", workloadID)
	case cancelled:
		m.job.State = StateCancelled
		m.job.Error = ""
		task.End(tasklog.StateCanceled, "")
		slog.Info("vm creation job cancelled", "id", id, "engine", spec.Engine, "name", spec.Name)
	default:
		m.job.State = StateFailed
		m.job.Error = userMessage(err)
		task.End(tasklog.StateFailed, m.job.Error)
		slog.Error("vm creation job failed", "id", id, "engine", spec.Engine, "name", spec.Name, "err", err)
	}
}

// Current returns a copy of the active or most recently finished job, or nil
// if no job has been started yet.
func (m *Manager) Current() *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job == nil {
		return nil
	}
	cp := *m.job
	return &cp
}

// Cancel cancels the active VM creation job matching id.
func (m *Manager) Cancel(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job == nil || m.job.ID != id {
		return engine.ErrNotFound
	}
	if m.job.State != StateRunning || m.cancel == nil {
		return engine.Conflict("VM creation job is not running")
	}
	m.cancel()
	return nil
}

// Close prevents new jobs from starting, cancels any active job, and waits up
// to timeout for cleanup to finish.
func (m *Manager) Close(timeout time.Duration) {
	m.mu.Lock()
	m.closing = true
	if m.job != nil && m.job.State == StateRunning && m.cancel != nil {
		m.cancel()
	}
	m.mu.Unlock()

	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()

	if timeout <= 0 {
		<-done
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		slog.Warn("vmjob: timed out waiting for active VM creation cleanup on shutdown")
	}
}

func userMessage(err error) string {
	var ie *engine.InvalidError
	var ce *engine.ConflictError
	switch {
	case errors.As(err, &ie):
		return ie.Detail
	case errors.As(err, &ce):
		return ce.Detail
	default:
		return err.Error()
	}
}
