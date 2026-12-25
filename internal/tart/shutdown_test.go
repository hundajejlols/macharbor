package tart

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

const testVM = "tart/vm/mhbtest-vm"

// TestMain lets the test binary play the `tart run` process of a VM.
func TestMain(m *testing.M) {
	if mode := os.Getenv("MHB_FAKE_TART_RUN"); mode != "" {
		fakeTartRun(mode, os.Getenv("MHB_FAKE_TART_DIR"))
		return
	}
	os.Exit(m.Run())
}

// fakeTartRun holds the lock of the VM in dir, as Tart does, and notes in
// "asked" that the guest was asked to shut down. Mode "ok" then ends, mode
// "stubborn" goes on.
func fakeTartRun(mode, dir string) {
	asked := make(chan os.Signal, 1)
	signal.Notify(asked, syscall.SIGUSR2)
	f, err := os.OpenFile(filepath.Join(dir, "config.json"), os.O_RDWR, 0)
	if err != nil {
		panic(err)
	}
	if err := syscall.FcntlFlock(f.Fd(), syscall.F_SETLK, &syscall.Flock_t{Type: syscall.F_WRLCK}); err != nil {
		panic(err)
	}
	os.WriteFile(filepath.Join(dir, "ready"), nil, 0o600)
	for {
		select {
		case <-asked:
			os.WriteFile(filepath.Join(dir, "asked"), nil, 0o600)
			if mode == "ok" {
				return
			}
		case <-time.After(30 * time.Second):
			return
		}
	}
}

type shutdownEnv struct {
	t    *testing.T
	p    *Provider
	f    *execx.FakeRunner
	dir  string
	proc *exec.Cmd
	done chan struct{}
}

func (e *shutdownEnv) exists(name string) bool {
	_, err := os.Stat(filepath.Join(e.dir, name))
	return err == nil
}

func (e *shutdownEnv) alive() bool {
	select {
	case <-e.done:
		return false
	default:
		return true
	}
}

func (e *shutdownEnv) stopped() bool { return slices.Contains(e.f.Calls, "tart stop -- mhbtest-vm") }

// newShutdownEnv makes a VM; mode "" leaves it off.
func newShutdownEnv(t *testing.T, mode, version, osName string) *shutdownEnv {
	t.Helper()
	home := t.TempDir()
	t.Setenv("TART_HOME", home)
	e := &shutdownEnv{t: t, f: execx.NewFake(), dir: filepath.Join(home, "vms", "mhbtest-vm"), done: make(chan struct{})}
	if err := os.MkdirAll(e.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(e.dir, "config.json"), []byte("{}"), 0o600)
	e.f.Set("tart --version", []byte(version+"\n"), nil)
	e.f.Set("tart get --format json -- mhbtest-vm", []byte(`{"OS":"`+osName+`","State":"running","Running":true}`), nil)
	e.f.Set("tart stop -- mhbtest-vm", nil, nil)
	e.p = New(e.f, "", t.TempDir())
	e.p.stopGrace = 200 * time.Millisecond
	if mode == "" {
		close(e.done)
		return e
	}
	e.proc = exec.Command(os.Args[0])
	e.proc.Env = append(os.Environ(), "MHB_FAKE_TART_RUN="+mode, "MHB_FAKE_TART_DIR="+e.dir)
	if err := e.proc.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { e.proc.Wait(); close(e.done) }()
	t.Cleanup(func() { e.proc.Process.Kill(); <-e.done })
	for i := 0; !e.exists("ready"); i++ {
		if i > 500 {
			t.Fatal("the fake tart run is not ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.saveState(e.proc.Process.Pid)
	return e
}

func (e *shutdownEnv) saveState(pid int) {
	if err := e.p.runner.saveState("mhbtest-vm", runState{PID: pid}); err != nil {
		e.t.Fatal(err)
	}
}

func TestShutDownAsksTheGuest(t *testing.T) {
	e := newShutdownEnv(t, "ok", "2.12.0", "linux")
	if err := e.p.ShutDown(context.Background(), testVM, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if !e.exists("asked") || e.stopped() {
		t.Fatalf("asked = %v, calls = %v", e.exists("asked"), e.f.Calls)
	}
	if _, ok, _ := e.p.runner.loadState("mhbtest-vm"); ok {
		t.Error("the run state is still there")
	}
}

func TestShutDownNeverForces(t *testing.T) {
	e := newShutdownEnv(t, "stubborn", "2.43.0", "linux")
	err := e.p.ShutDown(context.Background(), testVM, 200*time.Millisecond)
	if !errors.Is(err, engine.ErrStillOn) || !e.exists("asked") || !e.alive() || e.stopped() {
		t.Fatalf("err = %v, asked = %v, alive = %v, calls = %v", err, e.exists("asked"), e.alive(), e.f.Calls)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := e.p.ShutDown(ctx, testVM, time.Minute); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("after the end of ctx: %v", err)
	}
}

func TestShutDownOfAStoppedVM(t *testing.T) {
	e := newShutdownEnv(t, "", "2.43.0", "linux")
	if err := e.p.ShutDown(context.Background(), testVM, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := e.p.ShutDown(context.Background(), "tart/vm/mhbtest-gone", time.Second); err == nil {
		t.Fatal("a VM that does not exist was shut down")
	}
}

func TestShutDownNeverSignalsAForeignProcess(t *testing.T) {
	for _, mode := range []string{"", "ok"} { // the VM is off, or runs in another process
		e := newShutdownEnv(t, mode, "2.43.0", "linux")
		other := exec.Command("sleep", "30")
		if err := other.Start(); err != nil {
			t.Fatal(err)
		}
		e.saveState(other.Process.Pid)
		err := e.p.ShutDown(context.Background(), testVM, 100*time.Millisecond)
		var conflict *engine.ConflictError
		if mode == "" && err != nil || mode == "ok" && !errors.As(err, &conflict) {
			t.Errorf("mode %q: err = %v", mode, err)
		}
		if e.exists("asked") {
			t.Errorf("mode %q: a VM started elsewhere was asked", mode)
		}
		if err := other.Process.Kill(); err != nil {
			t.Errorf("mode %q: the other process is gone", mode)
		}
		if st, _ := other.Process.Wait(); st.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
			t.Errorf("mode %q: the other process got %v", mode, st)
		}
	}
}

func TestShutDownRefusesOldTart(t *testing.T) {
	for _, v := range []string{"2.11.0", "2.9.1", "1.99.0", "unknown"} {
		e := newShutdownEnv(t, "ok", v, "linux")
		err := e.p.ShutDown(context.Background(), testVM, time.Second)
		if err == nil || err.Error() != "Update Tart to 2.12.0 or newer: this version can only cut the power." || !e.alive() {
			t.Errorf("version %s: %v", v, err)
		}
	}
}

func TestShutDownOfMacOSUsesTheGuestAgent(t *testing.T) {
	const call = "tart exec mhbtest-vm sudo -n shutdown -h now"
	e := newShutdownEnv(t, "stubborn", "2.43.0", "darwin")
	e.f.Set(call, nil, nil)
	_ = e.p.ShutDown(context.Background(), testVM, 200*time.Millisecond)
	if !slices.Contains(e.f.Calls, call) || e.exists("asked") {
		t.Fatalf("asked = %v, calls = %v", e.exists("asked"), e.f.Calls)
	}
	e = newShutdownEnv(t, "ok", "2.43.0", "darwin")
	e.f.Set(call, nil, &execx.ExitError{Code: 1, Stderr: "no agent"})
	if err := e.p.ShutDown(context.Background(), testVM, 10*time.Second); err != nil || !e.exists("asked") {
		t.Fatalf("without the agent: err = %v, asked = %v", err, e.exists("asked"))
	}
}

func TestStopForcesOnlyAfterTheGrace(t *testing.T) {
	e := newShutdownEnv(t, "ok", "2.43.0", "linux")
	e.p.stopGrace = 10 * time.Second // enough on a busy computer
	if err := e.p.Stop(context.Background(), testVM); err != nil || e.stopped() || !e.exists("asked") {
		t.Fatalf("a guest that shuts down: err = %v, calls = %v", err, e.f.Calls)
	}
	e = newShutdownEnv(t, "stubborn", "2.43.0", "linux")
	start := time.Now()
	if err := e.p.Stop(context.Background(), testVM); err != nil {
		t.Fatal(err)
	}
	if !e.exists("asked") || !e.stopped() || time.Since(start) < e.p.stopGrace {
		t.Fatalf("asked = %v, calls = %v, after %v", e.exists("asked"), e.f.Calls, time.Since(start))
	}
	e = newShutdownEnv(t, "stubborn", "2.43.0", "linux")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := e.p.Stop(ctx, testVM); err == nil || e.stopped() {
		t.Fatalf("canceled: err = %v, calls = %v", err, e.f.Calls)
	}
}

func TestStopWorksWithOldTartAndForeignVMs(t *testing.T) {
	e := newShutdownEnv(t, "ok", "2.11.0", "linux")
	if err := e.p.Stop(context.Background(), testVM); err != nil || !e.stopped() || e.exists("asked") {
		t.Fatalf("old tart: err = %v, calls = %v", err, e.f.Calls)
	}
	e = newShutdownEnv(t, "ok", "2.43.0", "linux")
	e.p.runner.removeState("mhbtest-vm")
	if err := e.p.Stop(context.Background(), testVM); err != nil || !e.stopped() || e.exists("asked") {
		t.Fatalf("started elsewhere: err = %v, calls = %v", err, strings.Join(e.f.Calls, "; "))
	}
}
