package tart

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

const (
	defaultStopGrace = 30 * time.Second
	agentTimeout     = 10 * time.Second
	stopPollInterval = 50 * time.Millisecond
)

// ShutDown asks the guest to shut down and waits until the VM is off. It never
// cuts the power, as `tart stop` does: after limit it returns ErrStillOn, and
// the guest may still shut down later.
func (p *Provider) ShutDown(ctx context.Context, id string, limit time.Duration) error {
	name, err := route(id)
	if err != nil {
		return err
	}
	pid, running, err := p.ownPID(name)
	if err != nil {
		return err
	}
	if !running {
		return nil
	}
	if pid == 0 {
		return engine.Conflict("This VM was started outside MacHarbor. Shut it down there.")
	}
	if err := p.checkVersion(ctx); err != nil {
		return err
	}
	if !p.askAgent(ctx, name) {
		if err := syscall.Kill(pid, syscall.SIGUSR2); err != nil && err != syscall.ESRCH {
			return err
		}
	}
	deadline := time.Now().Add(limit)
	for pidAlive(pid) {
		if time.Now().After(deadline) {
			return engine.ErrStillOn
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(stopPollInterval):
		}
	}
	p.markStopped(name)
	return nil
}

// checkVersion refuses a Tart that cannot ask a guest to shut down: it does not
// know the signal and would end at once.
func (p *Provider) checkVersion(ctx context.Context) error {
	v, err := p.cli.Version(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || !canAskGuest(v) {
		return engine.Conflict("Update Tart to 2.12.0 or newer: this version can only cut the power.")
	}
	return nil
}

// askAgent shuts a macOS guest down from the inside: there the power button
// only opens a question on the screen. It needs the Tart Guest Agent.
func (p *Provider) askAgent(ctx context.Context, name string) bool {
	rec, err := p.cli.Get(ctx, name)
	if err != nil || rec.OS != "darwin" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, agentTimeout)
	defer cancel()
	if err := p.cli.Exec(ctx, name, "sudo", "-n", "shutdown", "-h", "now"); err != nil {
		slog.Warn("shut down a macOS VM from the inside", "vm", name, "err", err)
		return false
	}
	return true
}

func (p *Provider) markStopped(name string) {
	_ = p.runner.removeState(name)
	p.clearCachedIP(name)
}

// ownPID reports whether a VM runs, and its process if MacHarbor started it.
// Tart locks config.json while a VM runs. A saved PID alone proves nothing: it
// can belong to any program by now.
func (p *Provider) ownPID(name string) (pid int, running bool, err error) {
	home, err := tartHome()
	if err != nil {
		return 0, false, err
	}
	f, err := os.Open(filepath.Join(home, "vms", name, "config.json"))
	if err != nil {
		return 0, false, err
	}
	defer f.Close()
	lock := syscall.Flock_t{Type: syscall.F_RDLCK}
	if err := syscall.FcntlFlock(f.Fd(), syscall.F_GETLK, &lock); err != nil {
		return 0, false, err
	}
	if lock.Type == syscall.F_UNLCK {
		return 0, false, nil
	}
	if st, ok, err := p.runner.loadState(name); err == nil && ok && st.PID == int(lock.Pid) {
		pid = st.PID
	}
	return pid, true, nil
}

// tartHome is where Tart keeps its VMs.
func tartHome() (string, error) {
	if dir := os.Getenv("TART_HOME"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".tart"), err
}

// canAskGuest reports whether `tart run` of this version passes a request to
// shut down on to the guest (2.12.0 and newer).
func canAskGuest(version string) bool {
	major, rest, _ := strings.Cut(version, ".")
	minor, _, _ := strings.Cut(rest, ".")
	a, err1 := strconv.Atoi(major)
	b, err2 := strconv.Atoi(minor)
	return err1 == nil && err2 == nil && (a > 2 || a == 2 && b >= 12)
}
