package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// runnerEnv is a Runner that runs oldTag and is offered newTag.
type runnerEnv struct {
	*Runner
	in       *Installer
	release  *fakeRelease
	stop     context.CancelFunc
	restarts atomic.Int32
	// stateAtRestart is the state the panel saw when the restart began.
	stateAtRestart atomic.Value
}

func newRunnerEnv(t *testing.T) *runnerEnv {
	t.Helper()
	e := &runnerEnv{release: releaseOf(t, newTag, script(newTag))}
	e.in = newInstaller(t, e.release)
	c := &Checker{Current: oldTag, Method: "self", state: savedState{CheckedAt: baseNow, Latest: newTag}}
	ctx, stop := context.WithCancel(context.Background())
	e.stop = stop
	e.Runner = NewRunner(ctx, c, e.in, func() {
		e.stateAtRestart.Store(e.Status().State)
		e.restarts.Add(1)
	})
	e.RestartDelay = time.Millisecond
	t.Cleanup(func() { stop(); e.Wait() })
	return e
}

func (e *runnerEnv) start(t *testing.T) {
	t.Helper()
	if err := e.Start(context.Background(), newTag); err != nil {
		t.Fatalf("Start = %v", err)
	}
}

func (e *runnerEnv) restart(t *testing.T) {
	t.Helper()
	if err := e.Restart(context.Background()); err != nil {
		t.Fatalf("Restart = %v", err)
	}
}

// waitState waits until the panel would see state.
func (e *runnerEnv) waitState(t *testing.T, state string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for e.Status().State != state {
		if time.Now().After(deadline) {
			t.Fatalf("state = %q, want %q", e.Status().State, state)
		}
		time.Sleep(time.Millisecond)
	}
}

func (e *runnerEnv) wantNoRequests(t *testing.T) {
	t.Helper()
	if got := e.release.requests(); len(got) != 0 {
		t.Errorf("requests = %q, want none", got)
	}
}

// The install never restarts the server: that takes a second request.
func TestRunnerInstallsThenRestartsOnRequest(t *testing.T) {
	e := newRunnerEnv(t)
	e.release.hold = make(chan struct{})
	if s := e.Status(); s.State != "" || s.Error != "" || !s.Available || s.Latest != newTag {
		t.Fatalf("status before = %+v", s)
	}
	e.start(t)
	e.waitState(t, "downloading")
	if err := e.Restart(context.Background()); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("Restart during the download = %v, want ErrNotInstalled", err)
	}
	close(e.release.hold)
	e.Wait()
	wantContent(t, e.in.Exe, script(newTag))
	wantContent(t, e.in.Exe+".old", script(oldTag))
	if s := e.Status(); s.State != "installed" || s.Latest != newTag || s.Current != oldTag {
		t.Errorf("after the install: %+v", s)
	}
	if n := e.restarts.Load(); n != 0 {
		t.Fatalf("restarts = %d before anyone asked for one", n)
	}
	if err := e.Start(context.Background(), newTag); !errors.Is(err, ErrBusy) {
		t.Errorf("Start after the install = %v, want ErrBusy", err)
	}

	e.restart(t)
	e.Wait()
	if n := e.restarts.Load(); n != 1 {
		t.Errorf("restarts = %d, want 1", n)
	}
	if s := e.stateAtRestart.Load(); s != "restarting" {
		t.Errorf("state at the restart = %q, want restarting", s)
	}
	if err := e.Start(context.Background(), newTag); !errors.Is(err, ErrBusy) {
		t.Errorf("Start while restarting = %v, want ErrBusy", err)
	}
	if err := e.Restart(context.Background()); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("second Restart = %v, want ErrNotInstalled", err)
	}
	if n := e.restarts.Load(); n != 1 {
		t.Errorf("restarts = %d, want 1", n)
	}
}

func TestRunnerRestartWithoutUpdate(t *testing.T) {
	e := newRunnerEnv(t)
	if err := e.Restart(context.Background()); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("Restart = %v, want ErrNotInstalled", err)
	}
	e.Wait()
	if n := e.restarts.Load(); n != 0 {
		t.Errorf("restarts = %d, want 0", n)
	}
}

// Days can pass between the install and the restart. A server must not stop
// for a binary that is gone, or that a terminal has rolled back since.
func TestRunnerRestartChecksBinary(t *testing.T) {
	for _, tc := range []struct {
		what   string
		change func(t *testing.T, exe string)
		msg    string
	}{
		{"rolled back", func(t *testing.T, exe string) { writeExe(t, exe, script(oldTag)) }, "the installed binary is now " + oldTag},
		{"gone", func(t *testing.T, exe string) {
			if err := os.Remove(exe); err != nil {
				t.Fatal(err)
			}
		}, "cannot run "},
	} {
		t.Run(tc.what, func(t *testing.T) {
			e := newRunnerEnv(t)
			e.start(t)
			e.Wait()
			tc.change(t, e.in.Exe)
			if err := e.Restart(context.Background()); err != nil {
				t.Fatalf("Restart = %v", err)
			}
			e.Wait()
			if s := e.Status(); s.State != "failed" || !strings.Contains(s.Error, tc.msg) {
				t.Errorf("state %q, error %q, want %q", s.State, s.Error, tc.msg)
			}
			if n := e.restarts.Load(); n != 0 {
				t.Errorf("restarts = %d, want 0", n)
			}
		})
	}
}

func TestRunnerOffersOnlyLatest(t *testing.T) {
	e := newRunnerEnv(t)
	for _, tag := range []string{"", "v0.1.9", oldTag, "v0.3.0"} {
		if err := e.Start(context.Background(), tag); !errors.Is(err, ErrNotOffered) {
			t.Errorf("Start(%q) = %v, want ErrNotOffered", tag, err)
		}
	}
	// Nothing newer is known: the empty tag must not match the empty answer.
	e.checker.state = savedState{}
	if err := e.Start(context.Background(), ""); !errors.Is(err, ErrNotOffered) {
		t.Errorf("Start without an offer = %v, want ErrNotOffered", err)
	}
	e.Wait()
	e.wantNoRequests(t)
}

func TestRunnerBusy(t *testing.T) {
	e := newRunnerEnv(t)
	e.release.hold = make(chan struct{})
	defer close(e.release.hold)
	e.start(t)
	if err := e.Start(context.Background(), newTag); !errors.Is(err, ErrBusy) {
		t.Errorf("second Start = %v, want ErrBusy", err)
	}
	e.stop()
	e.Wait()
}

// The daily check can find a newer release while this one is installed: the
// panel must keep showing the version that the user confirmed.
func TestRunnerStatusNamesInstalledRelease(t *testing.T) {
	e := newRunnerEnv(t)
	e.checker.state.Notes, e.checker.state.URL = "notes 1", "url 1"
	e.release.hold = make(chan struct{})
	defer close(e.release.hold)
	e.start(t)
	e.checker.mu.Lock()
	e.checker.state = savedState{CheckedAt: baseNow, Latest: "v0.2.9", Notes: "notes 9", URL: "url 9"}
	e.checker.mu.Unlock()
	if s := e.Status(); s.Latest != newTag || s.Notes != "notes 1" || s.URL != "url 1" {
		t.Errorf("while installing %s: %+v", newTag, s)
	}
	e.stop()
	e.Wait()
	if s := e.Status(); s.State != "failed" || s.Latest != "v0.2.9" {
		t.Errorf("after the failure: %+v, want the newest release offered", s)
	}
}

func TestRunnerBrew(t *testing.T) {
	e := newRunnerEnv(t)
	e.checker.Method = "brew"
	if err := e.Start(context.Background(), newTag); !errors.Is(err, ErrBrew) {
		t.Errorf("Start = %v, want ErrBrew", err)
	}
	e.Wait()
	e.wantNoRequests(t)
}

func TestRunnerFailureAllowsRetry(t *testing.T) {
	e := newRunnerEnv(t)
	sigKey := newTag + "/SHA256SUMS.sig"
	sig := e.release.files[sigKey]
	delete(e.release.files, sigKey)
	e.start(t)
	e.Wait()
	if s := e.Status(); s.State != "failed" || s.Error != "the release is not signed: "+newTag {
		t.Fatalf("state %q, error %q", s.State, s.Error)
	}
	wantFiles(t, e.in, "macharbor")
	wantContent(t, e.in.Exe, script(oldTag))
	if n := e.restarts.Load(); n != 0 {
		t.Fatalf("restarts = %d, want 0", n)
	}

	e.release.files[sigKey] = sig
	e.start(t)
	e.Wait()
	if s := e.Status(); s.State != "installed" || s.Error != "" {
		t.Errorf("after the retry: state %q, error %q", s.State, s.Error)
	}
}

// `macharbor update` in a terminal replaced the binary, but this server still
// runs the old version.
func TestRunnerAlreadyInstalled(t *testing.T) {
	e := newRunnerEnv(t)
	writeExe(t, e.in.Exe, script(newTag))
	writeExe(t, e.in.Exe+".old", script(oldTag))
	e.start(t)
	e.Wait()
	if s := e.Status(); s.State != "installed" {
		t.Errorf("status = %+v, want installed", s)
	}
	e.wantNoRequests(t)
	wantContent(t, e.in.Exe+".old", script(oldTag))
}

func TestRunnerOtherVersionInstalled(t *testing.T) {
	e := newRunnerEnv(t)
	writeExe(t, e.in.Exe, script("v0.1.9"))
	e.start(t)
	e.Wait()
	s := e.Status()
	if s.State != "failed" || !strings.Contains(s.Error, "v0.1.9") || !strings.HasSuffix(s.Error, "Restart MacHarbor and try again.") {
		t.Errorf("state %q, error %q", s.State, s.Error)
	}
	if n := e.restarts.Load(); n != 0 {
		t.Errorf("restarts = %d, want 0", n)
	}
}

func TestRunnerStops(t *testing.T) {
	t.Run("during the download", func(t *testing.T) {
		e := newRunnerEnv(t)
		e.release.hold = make(chan struct{})
		defer close(e.release.hold)
		e.start(t)
		e.waitState(t, "downloading")
		e.stop()
		e.Wait()
		wantFiles(t, e.in, "macharbor")
		wantContent(t, e.in.Exe, script(oldTag))
		if n := e.restarts.Load(); n != 0 {
			t.Errorf("restarts = %d, want 0", n)
		}
		if err := e.Start(context.Background(), newTag); !errors.Is(err, context.Canceled) {
			t.Errorf("Start after the stop = %v, want context.Canceled", err)
		}
	})
	t.Run("with an installed update", func(t *testing.T) {
		e := newRunnerEnv(t)
		e.start(t)
		e.Wait()
		e.stop()
		if err := e.Restart(context.Background()); !errors.Is(err, context.Canceled) {
			t.Errorf("Restart after the stop = %v, want context.Canceled", err)
		}
		if n := e.restarts.Load(); n != 0 {
			t.Errorf("restarts = %d, want 0", n)
		}
	})
	t.Run("before the restart", func(t *testing.T) {
		e := newRunnerEnv(t)
		e.RestartDelay = time.Hour
		e.start(t)
		e.Wait()
		e.restart(t)
		e.waitState(t, "restarting")
		e.stop()
		e.Wait()
		if n := e.restarts.Load(); n != 0 {
			t.Errorf("restarts = %d, want 0", n)
		}
	})
}

func TestRunnerUnwritableDir(t *testing.T) {
	e := newRunnerEnv(t)
	dir := filepath.Dir(e.in.Exe)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755)
	e.start(t)
	e.Wait()
	if s := e.Status(); s.State != "failed" || !strings.Contains(s.Error, "cannot write to "+dir) {
		t.Errorf("state %q, error %q", s.State, s.Error)
	}
	e.wantNoRequests(t)
}

func TestRunnerWithoutExe(t *testing.T) {
	e := newRunnerEnv(t)
	e.in.Exe = ""
	e.start(t)
	e.Wait()
	if s := e.Status(); s.State != "failed" || s.Error != "cannot find the MacHarbor binary" {
		t.Errorf("state %q, error %q", s.State, s.Error)
	}
	e.wantNoRequests(t)
}
