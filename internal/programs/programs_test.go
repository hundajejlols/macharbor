package programs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/tasklog"
)

// mac is a Mac without programs. Each step can be held or fail.
type mac struct {
	mu     sync.Mutex
	files  map[string]bool
	log    []string
	hold   map[string]chan struct{} // the step waits until it is closed
	fail   map[string]error
	output string // of brew
	ready  bool   // OrbStack set up, Tailscale logged in
}

func (m *mac) step(ctx context.Context, name string) error {
	m.mu.Lock()
	m.log = append(m.log, name)
	hold, err := m.hold[name], m.fail[name]
	m.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}

func (m *mac) add(path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[path] = true
}

func (m *mac) steps() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.log)
}

func (m *mac) system() System {
	ready := func(context.Context) bool { m.mu.Lock(); defer m.mu.Unlock(); return m.ready }
	return System{
		Arch: "arm64", MacOS: 26, Home: "/h",
		Exists: func(p string) bool { m.mu.Lock(); defer m.mu.Unlock(); return m.files[p] },
		Download: func(ctx context.Context, url, file string, progress func(done, total int64)) error {
			progress(5, 10)
			return m.step(ctx, "download "+filepath.Base(file))
		},
		CheckPackage: func(ctx context.Context, file, team string) error {
			return m.step(ctx, "check "+filepath.Base(file)+" "+team)
		},
		InstallPackage: func(ctx context.Context, file, team, prompt string, started func()) error {
			err := m.step(ctx, "password "+filepath.Base(file))
			if err == nil {
				started()
				err = m.step(ctx, "root "+filepath.Base(file))
			}
			if err == nil {
				m.add(map[string]string{"homebrew.pkg": brewBin, "tailscale.pkg": "/Applications/Tailscale.app"}[filepath.Base(file)])
			}
			return err
		},
		UnpackApp: func(ctx context.Context, archive, app, team string) error {
			err := m.step(ctx, "unpack "+team)
			if err == nil {
				m.add(filepath.Join(app, "Contents/MacOS/tart"))
			}
			return err
		},
		Brew: func(ctx context.Context, line func(string), args ...string) error {
			for l := range strings.Lines(m.output) {
				line(strings.TrimSpace(l))
			}
			err := m.step(ctx, "brew "+strings.Join(args, " "))
			if err == nil && strings.HasSuffix(strings.Join(args, " "), "orbstack") {
				m.add("/Applications/OrbStack.app")
			}
			if err == nil && strings.HasSuffix(strings.Join(args, " "), "qemu") {
				m.add("/opt/homebrew/bin/qemu-system-aarch64")
			}
			return err
		},
		CaskDownload: func(context.Context, string) (func() int64, int64) {
			return func() int64 { return 7 }, 10
		},
		Open:          func(ctx context.Context, app string) error { return m.step(ctx, "open "+app) },
		OrbStackReady: ready, TailscaleReady: ready,
	}
}

func newMac(files ...string) *mac {
	m := &mac{files: map[string]bool{}, hold: map[string]chan struct{}{}, fail: map[string]error{}, ready: true}
	for _, f := range files {
		m.files[f] = true
	}
	return m
}

func manager(t *testing.T, m *mac, mod func(*System)) (*Manager, *tasklog.Log) {
	t.Helper()
	sys := m.system()
	if mod != nil {
		mod(&sys)
	}
	log := tasklog.Open("")
	mgr := New(Options{Dir: t.TempDir(), Tasks: log, System: sys, Poll: time.Millisecond})
	t.Cleanup(mgr.Close)
	return mgr, log
}

func get(t *testing.T, m *Manager, id string) Program {
	t.Helper()
	for _, p := range m.List() {
		if p.ID == id {
			return p
		}
	}
	t.Fatal("no program", id)
	return Program{}
}

func waitState(t *testing.T, m *Manager, id, state string) Program {
	t.Helper()
	for range 3000 {
		if p := get(t, m, id); p.State == state {
			return p
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("%s: %+v, want %s", id, get(t, m, id), state)
	return Program{}
}

func install(t *testing.T, m *Manager, id string) {
	t.Helper()
	if err := m.Install(context.Background(), id); err != nil {
		t.Fatal(id, err)
	}
}

func states(m *Manager) string {
	var out []string
	for _, p := range m.List() {
		out = append(out, p.ID+":"+p.State)
	}
	return strings.Join(out, " ")
}

func TestListShowsWhatIsThere(t *testing.T) {
	m, _ := manager(t, newMac("/Applications/OrbStack.app", "/opt/homebrew/bin/tart"), nil)
	if got := states(m); got != "homebrew:missing orbstack:installed tailscale:missing tart:installed qemu:missing" {
		t.Fatal(got)
	}
}

func TestListOnOtherMacs(t *testing.T) {
	m, _ := manager(t, newMac(), func(s *System) { s.Arch = "amd64" })
	if got := states(m); got != "homebrew:unavailable orbstack:missing tailscale:missing tart:unavailable qemu:unavailable" {
		t.Fatal(got)
	}
	for _, id := range []string{"orbstack", "tailscale"} {
		if p := get(t, m, id); !strings.HasPrefix(p.Link, "https://") {
			t.Errorf("%s has no link: %+v", id, p)
		}
		if err := m.Install(context.Background(), id); err == nil {
			t.Errorf("%s: installed on Intel", id)
		}
	}
	m, _ = manager(t, newMac(), func(s *System) { s.MacOS = 14 })
	if p := get(t, m, "homebrew"); p.State != StateUnavailable || !strings.Contains(p.Error, "macOS 15") {
		t.Fatal(p)
	}
	// Tart and Tailscale come from their makers, so nothing waits for a
	// Homebrew that can never come.
	if got := states(m); got != "homebrew:unavailable orbstack:unavailable tailscale:missing tart:missing qemu:unavailable" {
		t.Fatal(got)
	}
	install(t, m, "tart")
	waitState(t, m, "tart", StateInstalled)

	// The Homebrew of an Intel Mac, moved to this one, is of no use here.
	m, _ = manager(t, newMac("/usr/local/bin/brew"), nil)
	if p := get(t, m, "homebrew"); p.State != StateMissing {
		t.Fatal(p)
	}
}

// Nobody but root can stop the installer.
func TestNoCancelOnceRootInstalls(t *testing.T) {
	c := newMac()
	c.hold["root homebrew.pkg"] = make(chan struct{})
	m, _ := manager(t, c, nil)
	install(t, m, "homebrew")
	if p := waitState(t, m, "homebrew", StateInstalling); !p.Final {
		t.Fatalf("%+v", p)
	}
	m.Cancel("homebrew")
	time.Sleep(20 * time.Millisecond)
	if p := get(t, m, "homebrew"); p.State != StateInstalling {
		t.Fatalf("%+v", p)
	}
	close(c.hold["root homebrew.pkg"])
	waitState(t, m, "homebrew", StateInstalled)
}

func TestInstallHomebrew(t *testing.T) {
	c := newMac()
	c.hold["download homebrew.pkg"], c.hold["password homebrew.pkg"] = make(chan struct{}), make(chan struct{})
	m, log := manager(t, c, nil)
	install(t, m, "homebrew")
	if p := waitState(t, m, "homebrew", StateDownloading); p.Done != 5 || p.Total != 10 || p.Unit != "bytes" {
		t.Fatalf("%+v", p)
	}
	close(c.hold["download homebrew.pkg"])
	if p := waitState(t, m, "homebrew", StateNeeds); p.Need != NeedPassword {
		t.Fatalf("%+v", p)
	}
	close(c.hold["password homebrew.pkg"])
	waitState(t, m, "homebrew", StateInstalled)
	want := []string{"download homebrew.pkg", "check homebrew.pkg 927JGANW46", "password homebrew.pkg", "root homebrew.pkg"}
	if !slices.Equal(c.steps(), want) {
		t.Fatal(c.steps())
	}
	m.Close()
	if ts := log.Since(0).Tasks; len(ts) != 1 || ts[0].Action != "install" || ts[0].Name != "Homebrew" || ts[0].State != tasklog.StateDone {
		t.Fatalf("%+v", ts)
	}
}

// Nobody may be at the Mac for hours.
func TestPasswordWindowDoesNotBlockOthers(t *testing.T) {
	c := newMac(brewBin)
	c.hold["password tailscale.pkg"] = make(chan struct{})
	m, _ := manager(t, c, nil)
	install(t, m, "tailscale")
	waitState(t, m, "tailscale", StateNeeds)
	install(t, m, "tart")
	waitState(t, m, "tart", StateInstalled)
	m.Cancel("tailscale")
	waitState(t, m, "tailscale", StateMissing)
}

func TestInstalledInATerminalMeanwhile(t *testing.T) {
	c := newMac()
	c.hold["password homebrew.pkg"] = make(chan struct{}) // nobody answers
	m, _ := manager(t, c, nil)
	install(t, m, "homebrew")
	waitState(t, m, "homebrew", StateNeeds)
	c.add(brewBin)
	waitState(t, m, "homebrew", StateInstalled)
}

func TestInstallTart(t *testing.T) {
	m, _ := manager(t, newMac(brewBin), nil)
	install(t, m, "tart")
	waitState(t, m, "tart", StateInstalled)
}

func TestNothingBeforeHomebrew(t *testing.T) {
	c := newMac()
	m, _ := manager(t, c, nil)
	for _, id := range []string{"orbstack", "tailscale", "tart", "qemu", "wget", ""} {
		if err := m.Install(context.Background(), id); err == nil {
			t.Errorf("%q accepted", id)
		}
	}
	if len(c.steps()) != 0 {
		t.Fatal(c.steps())
	}
}

const brewOutput = `==> Would install 1 formula:
==> Would install 1 dependency for git:
✔︎ Bottle git (2.56.1)
🍺  /opt/homebrew/Cellar/git/2.56.1: 1,741 files, 66.4MB
==> Would install 1 formula:
qemu 11.2.0 (112.4MB)
==> Would install 25 dependencies for qemu:
✔︎ Bottle Manifest qemu (11.2.0)
✔︎ Bottle capstone (5.0.9)
✔︎ Bottle libyaml (0.2.7)
`

func TestQEMUCountsPackages(t *testing.T) {
	c := newMac(brewBin)
	c.output = brewOutput
	c.hold["brew install --formula qemu"] = make(chan struct{})
	m, _ := manager(t, c, nil)
	install(t, m, "qemu")
	for get(t, m, "qemu").Done != 2 {
		time.Sleep(time.Millisecond)
	}
	if p := get(t, m, "qemu"); p.State != StateDownloading || p.Total != 26 || p.Unit != "packages" {
		t.Fatalf("%+v", p)
	}
	m.Cancel("qemu")
	waitState(t, m, "qemu", StateMissing)

	c.mu.Lock()
	c.output += "==> Installing dependencies for qemu: capstone\n🍺  /opt/homebrew/Cellar/capstone/5.0.9: 20 files, 1MB\n"
	c.mu.Unlock()
	install(t, m, "qemu")
	for get(t, m, "qemu").State != StateInstalling || get(t, m, "qemu").Done != 1 {
		time.Sleep(time.Millisecond)
	}
	close(c.hold["brew install --formula qemu"])
	waitState(t, m, "qemu", StateInstalled)
}

// A fresh Homebrew knows only old versions until its first install has loaded
// the new list, so the size is asked for after that.
func TestOrbStackSizeIsFromTheNewList(t *testing.T) {
	c := newMac(brewBin)
	hold := make(chan struct{})
	var fresh atomic.Bool
	m, _ := manager(t, c, func(s *System) {
		s.CaskDownload = func(context.Context, string) (func() int64, int64) {
			if !fresh.Load() {
				return func() int64 { return 0 }, 99
			}
			return func() int64 { return 7 }, 10
		}
		s.Brew = func(ctx context.Context, line func(string), args ...string) error {
			time.Sleep(20 * time.Millisecond)
			line("==> Fetching downloads for: git")
			fresh.Store(true)
			line("==> Fetching downloads for: orbstack")
			select {
			case <-hold:
			case <-ctx.Done():
				return ctx.Err()
			}
			c.add("/Applications/OrbStack.app")
			return nil
		}
	})
	install(t, m, "orbstack")
	for {
		p := get(t, m, "orbstack")
		if p.Total == 99 {
			t.Fatal("the size of the old version")
		}
		if p.Done == 7 && p.Total == 10 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	close(hold)
	waitState(t, m, "orbstack", StateInstalled)
}

// A row that waits for the person does not block the next one.
func TestOrbStackNeedsItsFirstStepsAndOthersGoOn(t *testing.T) {
	c := newMac(brewBin)
	c.output = "==> Fetching downloads for: orbstack\n"
	c.ready = false
	c.hold["brew install --cask orbstack"] = make(chan struct{})
	m, _ := manager(t, c, nil)
	install(t, m, "orbstack")
	for get(t, m, "orbstack").Done != 7 {
		time.Sleep(time.Millisecond)
	}
	install(t, m, "tart")
	if p := get(t, m, "tart"); p.State != StateWaiting {
		t.Fatalf("two installs at once: %+v", p)
	}
	close(c.hold["brew install --cask orbstack"])
	if p := waitState(t, m, "orbstack", StateNeeds); p.Need != NeedSetup {
		t.Fatalf("%+v", p)
	}
	waitState(t, m, "tart", StateInstalled)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m.WaitInstalls(ctx) // does not wait for the person
	if ctx.Err() != nil {
		t.Fatal("WaitInstalls waits for the person")
	}
	c.mu.Lock()
	c.ready = true
	c.mu.Unlock()
	waitState(t, m, "orbstack", StateInstalled)
}

func TestFailuresAndTryAgain(t *testing.T) {
	for step, want := range map[string]string{
		"download homebrew.pkg":         "no network",
		"check homebrew.pkg 927JGANW46": "no network",
		"password homebrew.pkg":         "no network",
	} {
		c := newMac()
		c.fail[step] = errors.New("no network")
		m, log := manager(t, c, nil)
		install(t, m, "homebrew")
		if p := waitState(t, m, "homebrew", StateFailed); !strings.Contains(p.Error, want) {
			t.Fatalf("%s: %+v", step, p)
		}
		if got := c.steps(); got[len(got)-1] != step {
			t.Fatalf("went on after %s: %v", step, got)
		}
		if ts := log.Since(0).Tasks; ts[0].State != tasklog.StateFailed {
			t.Fatalf("%+v", ts)
		}
		if left, _ := os.ReadDir(filepath.Join(m.opts.Dir, "downloads")); len(left) != 0 {
			t.Fatal("left behind:", left)
		}
		c.mu.Lock()
		delete(c.fail, step)
		c.mu.Unlock()
		install(t, m, "homebrew")
		waitState(t, m, "homebrew", StateInstalled)
	}
}

func TestCancelAndClose(t *testing.T) {
	c := newMac(brewBin)
	c.hold["download tart.tar.gz"] = make(chan struct{})
	m, log := manager(t, c, nil)
	install(t, m, "tart")
	waitState(t, m, "tart", StateDownloading)
	install(t, m, "qemu")
	if err := m.Install(context.Background(), "tart"); err != nil { // a second click or tab
		t.Fatal(err)
	}
	m.Cancel("qemu") // while it waits
	waitState(t, m, "qemu", StateMissing)
	m.Cancel("tart")
	waitState(t, m, "tart", StateMissing)
	if n := len(c.steps()); n != 1 {
		t.Fatal(c.steps())
	}
	for _, task := range log.Since(0).Tasks {
		if task.State != tasklog.StateCanceled {
			t.Fatalf("%+v", task)
		}
	}
	install(t, m, "tart")
	waitState(t, m, "tart", StateDownloading)
	m.Close() // the server stops: returns only when nothing runs
	if err := m.Install(context.Background(), "tart"); err == nil {
		t.Fatal("installs after Close")
	}
}
