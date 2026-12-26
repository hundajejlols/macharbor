package update

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/hundajejlols/macharbor/internal/tasklog"
)

// The states of a Runner besides the Installer's steps ("downloading",
// "verifying", "installing"); "" means nothing was started yet.
const (
	stateInstalled  = "installed" // waits for Restart
	stateRestarting = "restarting"
	stateFailed     = "failed"
)

// defaultRestartDelay gives the panel, which asks every second, time to see
// that the server is about to restart.
const defaultRestartDelay = 2 * time.Second

var (
	// ErrNotOffered means the requested release is not the one offered now.
	ErrNotOffered = errors.New("update: this version is not offered")
	// ErrNotInstalled means no installed update waits for a restart.
	ErrNotInstalled = errors.New("update: no installed update is waiting for a restart")
	// ErrBrew means Homebrew manages the binary; see BrewCommand.
	ErrBrew = errors.New("update: MacHarbor was installed with Homebrew")
)

// Runner installs the offered release in the background, one at a time, and
// restarts the server into it. Both happen only on request: Start installs, and
// the old version keeps running until Restart is called.
type Runner struct {
	RestartDelay time.Duration // default 2s; set it before Start
	Tasks        *tasklog.Log  // records updates and restarts; set it before Start

	ctx     context.Context
	checker *Checker
	in      *Installer
	restart func()
	wg      sync.WaitGroup

	mu    sync.Mutex
	state string
	err   string
	offer Status // what the user confirmed
	task  *tasklog.Handle
}

// NewRunner returns a Runner for the release that c offers. Cancelling ctx
// stops a running update. restart is called at most once, after Restart; it must
// make the server shut down and start again. in belongs to the Runner.
func NewRunner(ctx context.Context, c *Checker, in *Installer, restart func()) *Runner {
	r := &Runner{ctx: ctx, checker: c, in: in, restart: restart}
	in.Progress = r.setState
	return r
}

// Status is the checker's status together with the running update. From Start
// to the restart, Latest is the release that the user confirmed, even if the
// checker has found a newer one since.
func (r *Runner) Status() Status {
	s := r.checker.Status()
	r.mu.Lock()
	defer r.mu.Unlock()
	s.State, s.Error = r.state, r.err
	if r.running() {
		s.Available, s.Latest, s.Notes, s.URL = true, r.offer.Latest, r.offer.Notes, r.offer.URL
	}
	return s
}

// Start begins to install release tag and returns at once; Status tells how
// it goes. tag must be the release that is offered now, so that a page opened
// long ago cannot install something the user did not see. ctx only names the user.
func (r *Runner) Start(ctx context.Context, tag string) error {
	offer := r.checker.Status()
	if offer.Method == "brew" {
		return ErrBrew
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if r.running() {
		return ErrBusy
	}
	if !offer.Available || tag != offer.Latest {
		return ErrNotOffered
	}
	r.state, r.err, r.offer = "downloading", "", offer
	r.task = r.Tasks.Begin(ctx, "update", "panel", tag)
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.run(tag)
	}()
	return nil
}

// Restart restarts the server into the update that Start installed. It returns
// before the restart; Status tells when there is none after all, because the
// binary was changed since the install. ctx only names the user.
func (r *Runner) Restart(ctx context.Context) error {
	if err := r.waiting(); err != nil {
		return err
	}
	v, err := binaryVersion(r.ctx, r.in.Exe)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.waitingLocked(); err != nil { // another request was faster
		return err
	}
	r.task = r.Tasks.Begin(ctx, "restart", "panel", r.offer.Latest)
	if err == nil && v != r.offer.Latest {
		err = fmt.Errorf("the installed binary is now %s. Try again.", v)
	}
	if err != nil {
		r.fail(r.offer.Latest, err)
		return nil
	}
	r.state = stateRestarting
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.restartSoon()
	}()
	return nil
}

// Check asks GitHub for the latest release now.
func (r *Runner) Check(ctx context.Context) error { return r.checker.Check(ctx) }

// Previous is the version that Rollback puts back, "" when there is none.
func (r *Runner) Previous(ctx context.Context) (string, error) {
	if r.in.Exe == "" || r.checker.Method == "brew" {
		return "", nil
	}
	v, err := r.in.Previous(ctx)
	if errors.Is(err, ErrNoPrevious) {
		return "", nil
	}
	return v, err
}

// Rollback puts back version want, the one the user agreed to, and restarts the
// server into it soon. ctx only names the user.
func (r *Runner) Rollback(ctx context.Context, want string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if r.checker.Method == "brew" {
		return ErrBrew
	}
	if r.running() {
		return ErrBusy
	}
	task := r.Tasks.Begin(ctx, "update", "panel", want)
	if err := r.in.Rollback(r.ctx, want); err != nil {
		task.End(tasklog.StateFailed, strings.TrimPrefix(err.Error(), "update: "))
		return err
	}
	r.task = task
	r.state, r.err, r.offer = stateRestarting, "", Status{Latest: want}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.restartSoon()
	}()
	return nil
}

// waiting returns nil when an installed update waits for the restart.
func (r *Runner) waiting() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.waitingLocked()
}

func (r *Runner) waitingLocked() error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if r.state != stateInstalled {
		return ErrNotInstalled
	}
	return nil
}

// running reports whether an update is under way, from Start to the restart.
// The caller holds mu.
func (r *Runner) running() bool { return r.state != "" && r.state != stateFailed }

// Wait returns when nothing runs in the background.
func (r *Runner) Wait() { r.wg.Wait() }

func (r *Runner) setState(state string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state = state
	r.task.Progress(state, -1)
}

// fail records why the update to tag ended. The caller holds mu.
func (r *Runner) fail(tag string, err error) {
	slog.Warn("update failed", "to", tag, "err", err)
	r.state, r.err = stateFailed, strings.TrimPrefix(err.Error(), "update: ")
	if r.ctx.Err() != nil {
		r.task.End(tasklog.StateCanceled, "")
		return
	}
	r.task.End(tasklog.StateFailed, r.err)
}

func (r *Runner) run(tag string) {
	err := r.install(tag)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.fail(tag, err)
		return
	}
	slog.Info("update installed, waiting for a restart", "from", r.in.Current, "to", tag)
	r.state, r.err = stateInstalled, ""
	r.task.End(tasklog.StateDone, "")
}

func (r *Runner) restartSoon() {
	delay := r.RestartDelay
	if delay <= 0 {
		delay = defaultRestartDelay
	}
	select {
	case <-time.After(delay):
	case <-r.ctx.Done():
	}
	if r.ctx.Err() != nil { // the user's own stop wins
		r.task.End(tasklog.StateCanceled, "")
		return
	}
	r.task.End(tasklog.StateDone, "")
	r.restart()
}

func (r *Runner) install(tag string) error {
	if r.in.Exe == "" {
		return errors.New("cannot find the MacHarbor binary")
	}
	if err := r.in.CheckWritable(); err != nil {
		return err
	}
	err := r.in.Install(r.ctx, tag)
	if !errors.Is(err, ErrExeChanged) {
		return err
	}
	// `macharbor update` in a terminal was faster: only the restart is missing.
	if v, verr := binaryVersion(r.ctx, r.in.Exe); verr == nil && v == tag {
		return nil
	}
	return fmt.Errorf("%w. Restart MacHarbor and try again.", err)
}
