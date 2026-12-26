package vmjob

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

type fakeVMProvider struct {
	name     string
	createFn func(ctx context.Context, spec engine.VMSpec, onProgress func(stage string, pct int)) (string, error)
}

func (f *fakeVMProvider) Name() string { return f.name }
func (f *fakeVMProvider) Status(context.Context) engine.EngineStatus {
	return engine.EngineStatus{Engine: f.name, Available: true}
}
func (f *fakeVMProvider) List(context.Context) ([]engine.Workload, error)   { return nil, nil }
func (f *fakeVMProvider) Start(context.Context, string) error               { return nil }
func (f *fakeVMProvider) Stop(context.Context, string) error                { return nil }
func (f *fakeVMProvider) Restart(context.Context, string) error             { return nil }
func (f *fakeVMProvider) Remove(context.Context, string) error              { return nil }
func (f *fakeVMProvider) Logs(context.Context, string, int) ([]byte, error) { return nil, nil }
func (f *fakeVMProvider) VMInfo(context.Context) engine.VMEngineInfo {
	return engine.VMEngineInfo{Engine: f.name, Available: true}
}
func (f *fakeVMProvider) CreateVM(ctx context.Context, spec engine.VMSpec, onProgress func(stage string, pct int)) (string, error) {
	return f.createFn(ctx, spec, onProgress)
}

func waitForJobState(t *testing.T, m *Manager, want string) *Job {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if j := m.Current(); j != nil && j.State == want {
			return j
		}
		time.Sleep(5 * time.Millisecond)
	}
	got := "<nil>"
	if j := m.Current(); j != nil {
		got = j.State
	}
	t.Fatalf("timed out waiting for job state %q, got %q", want, got)
	return nil
}

func TestManagerStartProgressDone(t *testing.T) {
	progressed := make(chan struct{})
	release := make(chan struct{})

	p := &fakeVMProvider{
		name: "tart",
		createFn: func(ctx context.Context, spec engine.VMSpec, onProgress func(stage string, pct int)) (string, error) {
			onProgress("Cloning image", 40)
			close(progressed)
			<-release
			onProgress("Configuring VM", 85)
			return "tart/vm/" + spec.Name, nil
		},
	}
	m := New(engine.NewRegistry(p))
	defer m.Close(time.Second)

	if cur := m.Current(); cur != nil {
		t.Fatalf("expected nil Current() before any job, got %+v", cur)
	}

	started, err := m.Start(context.Background(), engine.VMSpec{
		Engine: "tart",
		Name:   "mhbtest-ubuntu",
		Source: "ghcr.io/cirruslabs/ubuntu:latest",
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if started.ID == "" {
		t.Fatalf("expected non-empty job ID")
	}
	if started.State != StateRunning {
		t.Fatalf("expected initial state %q, got %q", StateRunning, started.State)
	}
	if started.Engine != "tart" || started.Name != "mhbtest-ubuntu" {
		t.Fatalf("unexpected job metadata: %+v", started)
	}
	if started.StartedAt.IsZero() {
		t.Fatalf("expected non-zero StartedAt")
	}

	<-progressed

	mid := m.Current()
	if mid == nil {
		t.Fatalf("expected non-nil Current() while running")
	}
	if mid.Stage != "Cloning image" || mid.Percent != 40 {
		t.Fatalf("expected progress (Cloning image, 40), got (%q, %d)", mid.Stage, mid.Percent)
	}

	// Mutating the returned copy must not affect internal state.
	mid.Stage = "mutated"
	mid.Percent = 99
	if check := m.Current(); check.Stage != "Cloning image" || check.Percent != 40 {
		t.Fatalf("Current() returned aliased mutable state: %+v", check)
	}

	// Second concurrent Start must fail with ConflictError.
	_, err = m.Start(context.Background(), engine.VMSpec{Engine: "tart", Name: "mhbtest-second"})
	var ce *engine.ConflictError
	if !errors.As(err, &ce) {
		t.Fatalf("expected ConflictError on concurrent Start, got %v", err)
	}

	close(release)

	done := waitForJobState(t, m, StateDone)
	if done.WorkloadID != "tart/vm/mhbtest-ubuntu" {
		t.Fatalf("expected WorkloadID tart/vm/mhbtest-ubuntu, got %q", done.WorkloadID)
	}
	if done.Percent != 100 {
		t.Fatalf("expected final percent 100, got %d", done.Percent)
	}
	if done.EndedAt.IsZero() {
		t.Fatalf("expected non-zero EndedAt")
	}
	if done.Error != "" {
		t.Fatalf("expected empty Error on done job, got %q", done.Error)
	}

	// Verify camelCase JSON serialization.
	raw, err := json.Marshal(done)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	for _, key := range []string{"id", "engine", "name", "state", "percent", "workloadId", "startedAt", "endedAt"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("expected JSON field %q in %s", key, string(raw))
		}
	}
}

func TestManagerCancelTriggersRollback(t *testing.T) {
	inFlight := make(chan struct{})
	var rolledBack atomic.Bool
	var calls atomic.Int32

	p := &fakeVMProvider{
		name: "tart",
		createFn: func(ctx context.Context, spec engine.VMSpec, onProgress func(stage string, pct int)) (string, error) {
			if calls.Add(1) == 1 {
				onProgress("Cloning image", 25)
				close(inFlight)
				<-ctx.Done()
				// Simulate rollback cleanup with context.WithoutCancel.
				cleanupCtx := context.WithoutCancel(ctx)
				if cleanupCtx.Err() == nil {
					rolledBack.Store(true)
				}
				return "", ctx.Err()
			}
			return "tart/vm/" + spec.Name, nil
		},
	}
	m := New(engine.NewRegistry(p))
	defer m.Close(time.Second)

	job1, err := m.Start(context.Background(), engine.VMSpec{Engine: "tart", Name: "mhbtest-cancel"})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	<-inFlight

	if err := m.Cancel(job1.ID); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}

	cancelled := waitForJobState(t, m, StateCancelled)
	if !rolledBack.Load() {
		t.Fatalf("expected rollback cleanup to run after context cancellation")
	}
	if cancelled.EndedAt.IsZero() {
		t.Fatalf("expected non-zero EndedAt after cancellation")
	}
	if cancelled.WorkloadID != "" {
		t.Fatalf("expected empty WorkloadID on cancelled job, got %q", cancelled.WorkloadID)
	}

	// A new job must be allowed to start after cancellation completes.
	job2, err := m.Start(context.Background(), engine.VMSpec{Engine: "tart", Name: "mhbtest-after-cancel"})
	if err != nil {
		t.Fatalf("expected new Start to succeed after cancel, got %v", err)
	}
	if job2.ID == job1.ID {
		t.Fatalf("expected distinct job ID for second job, got %q", job2.ID)
	}
	done := waitForJobState(t, m, StateDone)
	if done.WorkloadID != "tart/vm/mhbtest-after-cancel" {
		t.Fatalf("unexpected WorkloadID: %q", done.WorkloadID)
	}
}

// The page shows the step for the login also after a reload.
func TestJobSaysThatItSetsALogin(t *testing.T) {
	m := New(engine.NewRegistry(&fakeVMProvider{name: "tart", createFn: func(context.Context, engine.VMSpec, func(string, int)) (string, error) { return "x", nil }}))
	j, err := m.Start(context.Background(), engine.VMSpec{Engine: "tart", Name: "a", Login: &engine.VMLogin{User: "bob", Password: "Own-secret-9"}})
	if err != nil || !j.Login {
		t.Fatalf("job = %+v, %v", j, err)
	}
	m.Close(time.Second)
}

func TestManagerUnknownEngineInvalid(t *testing.T) {
	m := New(engine.NewRegistry())
	defer m.Close(time.Second)

	_, err := m.Start(context.Background(), engine.VMSpec{Engine: "nonexistent", Name: "mhbtest-bad"})
	if !errors.Is(err, engine.ErrInvalid) {
		t.Fatalf("expected engine.ErrInvalid for unknown engine, got %v", err)
	}
	if cur := m.Current(); cur != nil {
		t.Fatalf("expected nil Current() after invalid Start, got %+v", cur)
	}
}

func TestManagerFailureState(t *testing.T) {
	p := &fakeVMProvider{
		name: "tart",
		createFn: func(ctx context.Context, spec engine.VMSpec, onProgress func(stage string, pct int)) (string, error) {
			return "", engine.Invalid("disk size must be between 1 GB and 4096 GB")
		},
	}
	m := New(engine.NewRegistry(p))
	defer m.Close(time.Second)

	if _, err := m.Start(context.Background(), engine.VMSpec{Engine: "tart", Name: "mhbtest-fail"}); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	failed := waitForJobState(t, m, StateFailed)
	if failed.Error != "disk size must be between 1 GB and 4096 GB" {
		t.Fatalf("unexpected error detail: %q", failed.Error)
	}
	if failed.EndedAt.IsZero() {
		t.Fatalf("expected non-zero EndedAt on failed job")
	}
}

func TestManagerCancelErrors(t *testing.T) {
	p := &fakeVMProvider{
		name: "tart",
		createFn: func(ctx context.Context, spec engine.VMSpec, onProgress func(stage string, pct int)) (string, error) {
			return "tart/vm/" + spec.Name, nil
		},
	}
	m := New(engine.NewRegistry(p))
	defer m.Close(time.Second)

	if err := m.Cancel("vmjob-999"); !errors.Is(err, engine.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for unknown job ID, got %v", err)
	}

	job, err := m.Start(context.Background(), engine.VMSpec{Engine: "tart", Name: "mhbtest-quick"})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	waitForJobState(t, m, StateDone)

	err = m.Cancel(job.ID)
	var ce *engine.ConflictError
	if !errors.As(err, &ce) {
		t.Fatalf("expected ConflictError cancelling finished job, got %v", err)
	}
}

func TestManagerCloseCancelsAndWaits(t *testing.T) {
	inFlight := make(chan struct{})
	var cleanupDone atomic.Bool

	p := &fakeVMProvider{
		name: "tart",
		createFn: func(ctx context.Context, spec engine.VMSpec, onProgress func(stage string, pct int)) (string, error) {
			close(inFlight)
			<-ctx.Done()
			time.Sleep(25 * time.Millisecond)
			cleanupDone.Store(true)
			return "", ctx.Err()
		},
	}
	m := New(engine.NewRegistry(p))

	if _, err := m.Start(context.Background(), engine.VMSpec{Engine: "tart", Name: "mhbtest-close"}); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	<-inFlight

	m.Close(2 * time.Second)
	if !cleanupDone.Load() {
		t.Fatalf("expected Close to wait for active job cleanup")
	}
	if cur := m.Current(); cur == nil || cur.State != StateCancelled {
		t.Fatalf("expected state %q after Close, got %+v", StateCancelled, cur)
	}

	_, err := m.Start(context.Background(), engine.VMSpec{Engine: "tart", Name: "mhbtest-after-close"})
	var ce *engine.ConflictError
	if !errors.As(err, &ce) {
		t.Fatalf("expected ConflictError after Close, got %v", err)
	}
}
