// Package programs finds and installs the programs that MacHarbor works with.
// The list is fixed: callers name an ID, never an address or a command.
package programs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

// States of a program.
const (
	StateMissing     = "missing"
	StateInstalled   = "installed"
	StateWaiting     = "waiting" // for its turn
	StateDownloading = "downloading"
	StateChecking    = "checking" // the signature
	StateInstalling  = "installing"
	StateNeeds       = "needs" // the person at the Mac, see Need
	StateFailed      = "failed"
	StateUnavailable = "unavailable" // on this Mac
)

// What a program in StateNeeds waits for.
const (
	NeedPassword = "password" // of the Mac, in the window that macOS shows
	NeedSetup    = "setup"    // its own first steps or login
)

// Program is a row of the list.
type Program struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
	Need  string `json:"need,omitempty"`
	Done  int64  `json:"done,omitempty"`
	Total int64  `json:"total,omitempty"` // 0: not known
	Unit  string `json:"unit,omitempty"`  // bytes or packages
	Error string `json:"error,omitempty"` // why it failed or is not available
	Link  string `json:"link,omitempty"`  // where to get it by hand
	Final bool   `json:"final,omitempty"` // cannot be canceled any more
}

const (
	brewBin = "/opt/homebrew/bin/brew"
	// Homebrew and OrbStack do not support older versions, and QEMU comes
	// through Homebrew.
	minMacOS = 15

	homebrewURL  = "https://github.com/Homebrew/brew/releases/latest/download/Homebrew.pkg"
	homebrewTeam = "927JGANW46"
	tailscaleURL = "https://pkgs.tailscale.com/stable/Tailscale-latest-macos.pkg"
	tailTeam     = "W5364U7YZB"
	tartURL      = "https://github.com/openai/tart/releases/latest/download/tart.tar.gz"
	tartTeam     = "9M2P8L4D89"

	unitBytes    = "bytes"
	unitPackages = "packages"
)

// System is the Mac; tests replace it.
type System struct {
	Arch  string // arm64 or amd64
	MacOS int    // major version
	Home  string

	Exists   func(path string) bool
	Download func(ctx context.Context, url, file string, progress func(done, total int64)) error
	// CheckPackage fails unless the package is notarized and signed by team.
	CheckPackage func(ctx context.Context, file, team string) error
	// InstallPackage asks for the Mac password on the screen of the Mac, and
	// calls started when it got it.
	InstallPackage func(ctx context.Context, file, team, prompt string, started func()) error
	// UnpackApp puts the app of archive at app, if it is signed by team.
	UnpackApp func(ctx context.Context, archive, app, team string) error
	// Brew runs Homebrew and passes on each line that it prints.
	Brew func(ctx context.Context, line func(string), args ...string) error
	// CaskDownload tells the size of the download of a cask, 0 when it is not
	// known, and returns a function that tells how much of it is there.
	CaskDownload   func(ctx context.Context, cask string) (have func() int64, total int64)
	Open           func(ctx context.Context, app string) error
	OrbStackReady  func(context.Context) bool // its first steps are done
	TailscaleReady func(context.Context) bool // logged in
}

// Options configures New.
type Options struct {
	Dir    string // for downloads and Tart, see Path
	Tasks  *tasklog.Log
	System System
	Poll   time.Duration // default 1 s
}

// Path is the folder of the Tart that Install puts below dir.
func Path(dir string) string { return filepath.Join(dir, "tart.app", "Contents", "MacOS") }

type spec struct {
	id, name string
	paths    []string // any of them means that it is installed
	link     string   // for Macs where MacHarbor cannot install it
	appleCPU bool     // does not exist for Intel
	minMacOS int
	install  func(m *Manager, ctx context.Context, j *job) error
	open     string // app to open afterwards
	ready    func(System) func(context.Context) bool
}

func (m *Manager) specs() []spec {
	home := m.opts.System.Home
	bin := func(name string) []string { return []string{"/opt/homebrew/bin/" + name, "/usr/local/bin/" + name} }
	brew := bin("brew")
	if m.opts.System.Arch == "arm64" {
		brew = []string{brewBin} // not the one that came along from an Intel Mac
	}
	return []spec{
		{id: "homebrew", name: "Homebrew", paths: brew, appleCPU: true, minMacOS: minMacOS,
			install: (*Manager).installHomebrew},
		{id: "orbstack", name: "OrbStack", paths: []string{"/Applications/OrbStack.app", home + "/.orbstack/bin/orb"},
			link: "https://orbstack.dev/download", minMacOS: minMacOS,
			install: (*Manager).installOrbStack, open: "/Applications/OrbStack.app",
			ready: func(s System) func(context.Context) bool { return s.OrbStackReady }},
		{id: "tailscale", name: "Tailscale", paths: append([]string{"/Applications/Tailscale.app"}, bin("tailscale")...),
			link: "https://tailscale.com/download/mac", install: (*Manager).installTailscale, open: "/Applications/Tailscale.app",
			ready: func(s System) func(context.Context) bool { return s.TailscaleReady }},
		{id: "tart", name: "Tart", paths: append([]string{filepath.Join(Path(m.opts.Dir), "tart")}, bin("tart")...), appleCPU: true,
			install: (*Manager).installTart},
		{id: "qemu", name: "QEMU", paths: bin("qemu-system-aarch64"), appleCPU: true, minMacOS: minMacOS,
			install: (*Manager).installQEMU},
	}
}

// job is an installation that runs or failed.
type job struct {
	Program
	cancel   context.CancelFunc
	ended    bool   // failed
	nextTurn func() // lets the next program start
}

// Manager installs one program at a time.
type Manager struct {
	opts Options
	slot chan struct{} // held by the program that is being installed

	mu     sync.Mutex
	jobs   map[string]*job
	closed bool
	wg     sync.WaitGroup
}

// New returns the manager and removes what an interrupted install left.
func New(opts Options) *Manager {
	if opts.Poll <= 0 {
		opts.Poll = time.Second
	}
	m := &Manager{opts: opts, slot: make(chan struct{}, 1), jobs: map[string]*job{}}
	if err := os.RemoveAll(m.downloads()); err != nil {
		slog.Warn("remove old downloads", "err", err)
	}
	return m
}

func (m *Manager) downloads() string { return filepath.Join(m.opts.Dir, "downloads") }

func (m *Manager) installed(s spec) bool { return slices.ContainsFunc(s.paths, m.opts.System.Exists) }

// hindrance tells why MacHarbor cannot install a program on this Mac.
func (m *Manager) hindrance(s spec) string {
	switch sys := m.opts.System; {
	case s.appleCPU && sys.Arch != "arm64":
		return "It needs a Mac with Apple silicon."
	case sys.MacOS < s.minMacOS:
		return fmt.Sprintf("It needs macOS %d or newer.", s.minMacOS)
	}
	return ""
}

// List returns all programs. It looks at the Mac each time, so it also shows
// what was installed or removed by hand.
func (m *Manager) List() []Program {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Program
	for _, s := range m.specs() {
		p := Program{ID: s.id, Name: s.name, State: StateMissing}
		have := m.installed(s)
		if j := m.jobs[s.id]; j != nil && (!j.ended || !have) {
			out = append(out, j.Program)
			continue
		}
		if have {
			p.State = StateInstalled
		} else if why := m.hindrance(s); why != "" {
			p.State, p.Error = StateUnavailable, why
		} else if m.opts.System.Arch != "arm64" {
			p.Link = s.link
		}
		out = append(out, p)
	}
	return out
}

// Install starts the installation of a program. Asking again for one that is
// installed or on its way does nothing.
func (m *Manager) Install(ctx context.Context, id string) error {
	specs := m.specs()
	i := slices.IndexFunc(specs, func(s spec) bool { return s.id == id })
	if i < 0 {
		return fmt.Errorf("%w: unknown program", engine.ErrInvalid)
	}
	s := specs[i]
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errors.New("MacHarbor is stopping")
	}
	if j := m.jobs[id]; j != nil && !j.ended || m.installed(s) {
		return nil
	}
	if why := m.hindrance(s); why != "" {
		return engine.Conflict(why)
	}
	if m.opts.System.Arch != "arm64" {
		return engine.Conflict("Download it from " + s.link)
	}
	if id != "homebrew" && !m.installed(specs[0]) && m.hindrance(specs[0]) == "" {
		return engine.Conflict("Install Homebrew first.")
	}
	task := m.opts.Tasks.Begin(ctx, "install", "program", s.name)
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx)) // it goes on without the browser
	j := &job{Program: Program{ID: id, Name: s.name, State: StateWaiting}, cancel: cancel}
	m.jobs[id] = j
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		m.run(ctx, s, j, task)
	}()
	return nil
}

func (m *Manager) run(ctx context.Context, s spec, j *job, task *tasklog.Handle) {
	err := m.doInstall(ctx, s, j)
	switch {
	case err == nil:
		task.End(tasklog.StateDone, "")
		m.finishSetup(ctx, s, j)
		m.forget(s.id)
	case ctx.Err() != nil:
		task.End(tasklog.StateCanceled, "")
		m.forget(s.id)
	default:
		slog.Warn("install", "program", s.name, "err", err)
		task.End(tasklog.StateFailed, err.Error())
		m.mu.Lock()
		j.Program = Program{ID: s.id, Name: s.name, State: StateFailed, Error: err.Error()}
		j.ended = true
		m.mu.Unlock()
	}
}

func (m *Manager) forget(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.jobs, id)
}

func (m *Manager) doInstall(ctx context.Context, s spec, j *job) error {
	select {
	case m.slot <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	j.nextTurn = sync.OnceFunc(func() { <-m.slot })
	defer j.nextTurn()
	dir := filepath.Join(m.downloads(), s.id)
	defer func() { _ = os.RemoveAll(dir) }()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := s.install(m, ctx, j); err != nil {
		return err
	}
	if !m.installed(s) {
		return fmt.Errorf("%s was installed, but MacHarbor does not find it", s.name)
	}
	return nil
}

// finishSetup opens the app and waits until the user has done its first steps.
// The next program is installed meanwhile.
func (m *Manager) finishSetup(ctx context.Context, s spec, j *job) {
	if s.open == "" {
		return
	}
	if err := m.opts.System.Open(ctx, s.open); err != nil && ctx.Err() == nil {
		slog.Warn("open", "program", s.name, "err", err)
	}
	m.set(j, Program{State: StateNeeds, Need: NeedSetup})
	ready := s.ready(m.opts.System)
	for ctx.Err() == nil && !ready(ctx) {
		sleep(ctx, m.opts.Poll)
	}
}

// set shows a new state of j; the ID and name stay.
func (m *Manager) set(j *job, p Program) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p.ID, p.Name = j.ID, j.Name
	j.Program = p
}

// Cancel stops the installation of a program, or the wait for its first steps.
func (m *Manager) Cancel(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j := m.jobs[id]; j != nil && !j.ended && !j.Final {
		j.cancel()
	}
}

// WaitInstalls returns when nothing is being installed. It does not wait for
// the first steps of a program that is installed already.
func (m *Manager) WaitInstalls(ctx context.Context) {
	for ctx.Err() == nil && m.Installing() {
		sleep(ctx, m.opts.Poll)
	}
}

// Installing tells whether something is being installed.
func (m *Manager) Installing() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if !j.ended && j.Need != NeedSetup {
			return true
		}
	}
	return false
}

// Close stops all installations and waits for them.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	for _, j := range m.jobs {
		j.cancel()
	}
	m.mu.Unlock()
	m.wg.Wait()
}

func (m *Manager) download(ctx context.Context, j *job, url, name string) (string, error) {
	m.set(j, Program{State: StateDownloading, Unit: unitBytes})
	file := filepath.Join(m.downloads(), j.ID, name)
	err := m.opts.System.Download(ctx, url, file, func(done, total int64) {
		m.set(j, Program{State: StateDownloading, Unit: unitBytes, Done: done, Total: total})
	})
	return file, err
}

func (m *Manager) installPackage(ctx context.Context, j *job, url, team string) error {
	file, err := m.download(ctx, j, url, j.ID+".pkg")
	if err != nil {
		return err
	}
	m.set(j, Program{State: StateChecking})
	if err := m.opts.System.CheckPackage(ctx, file, team); err != nil {
		return err
	}
	m.set(j, Program{State: StateNeeds, Need: NeedPassword})
	j.nextTurn() // nobody may be at the Mac for hours

	// Without a screen the user may install it in a terminal instead. Then the
	// window is not needed any more; the pause is for an installer that is
	// still at work after the first files are there.
	id := j.ID // set writes to j while the window is open
	windowCtx, closeWindow := context.WithCancel(ctx)
	defer closeWindow()
	go func() {
		for windowCtx.Err() == nil && !m.has(id) {
			sleep(windowCtx, m.opts.Poll)
		}
		sleep(windowCtx, 60*m.opts.Poll)
		closeWindow()
	}()
	err = m.opts.System.InstallPackage(windowCtx, file, team, "MacHarbor wants to install "+j.Name+".", func() {
		m.set(j, Program{State: StateInstalling, Final: true})
	})
	if err != nil && ctx.Err() == nil && windowCtx.Err() != nil {
		return nil
	}
	return err
}

func (m *Manager) has(id string) bool {
	return slices.ContainsFunc(m.specs(), func(s spec) bool { return s.id == id && m.installed(s) })
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}

func (m *Manager) installHomebrew(ctx context.Context, j *job) error {
	return m.installPackage(ctx, j, homebrewURL, homebrewTeam)
}

func (m *Manager) installTailscale(ctx context.Context, j *job) error {
	return m.installPackage(ctx, j, tailscaleURL, tailTeam)
}

func (m *Manager) installTart(ctx context.Context, j *job) error {
	file, err := m.download(ctx, j, tartURL, "tart.tar.gz")
	if err != nil {
		return err
	}
	m.set(j, Program{State: StateChecking})
	return m.opts.System.UnpackApp(ctx, file, filepath.Join(m.opts.Dir, "tart.app"), tartTeam)
}

func (m *Manager) installOrbStack(ctx context.Context, j *job) error {
	m.set(j, Program{State: StateDownloading, Unit: unitBytes})
	watchCtx, stop := context.WithCancel(ctx)
	var watching sync.WaitGroup
	defer func() { stop(); watching.Wait() }()
	watch := func() {
		have, total := m.opts.System.CaskDownload(watchCtx, "orbstack")
		for watchCtx.Err() == nil {
			m.mu.Lock()
			if j.State == StateDownloading {
				j.Done, j.Total = have(), total
			}
			m.mu.Unlock()
			sleep(watchCtx, m.opts.Poll)
		}
	}
	started := false
	return m.opts.System.Brew(ctx, func(line string) {
		switch {
		// Only now does a fresh Homebrew know the newest version and its size.
		case !started && strings.HasPrefix(line, "==> Fetching downloads for: orbstack"):
			started = true
			watching.Go(watch)
		case strings.HasPrefix(line, "==> Installing Cask"):
			m.set(j, Program{State: StateInstalling})
		}
	}, "install", "--cask", "orbstack")
}

var wouldInstall = regexp.MustCompile(`^==> Would install (\d+) `)

// installQEMU counts the packages in what Homebrew prints.
func (m *Manager) installQEMU(ctx context.Context, j *job) error {
	p := Program{State: StateDownloading, Unit: unitPackages}
	m.set(j, p)
	return m.opts.System.Brew(ctx, func(line string) {
		n := wouldInstall.FindStringSubmatch(line)
		switch {
		case n != nil && strings.Contains(line, "formula"): // a new round, such as git before QEMU
			k, _ := strconv.ParseInt(n[1], 10, 64)
			p = Program{State: StateDownloading, Unit: unitPackages, Total: k}
		case n != nil:
			k, _ := strconv.ParseInt(n[1], 10, 64)
			p.Total += k
		case strings.Contains(line, " Bottle ") && !strings.Contains(line, " Bottle Manifest "):
			p.Done++
		case strings.HasPrefix(line, "==> Installing ") && p.State != StateInstalling:
			p.State, p.Done = StateInstalling, 0
		case strings.Contains(line, "/Cellar/") && p.State == StateInstalling:
			p.Done++
		default:
			return
		}
		if p.Total > 0 {
			p.Done = min(p.Done, p.Total)
		}
		m.set(j, p)
	}, "install", "--formula", "qemu")
}
