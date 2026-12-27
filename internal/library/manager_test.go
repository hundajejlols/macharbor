package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/dockerapi"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

// mac is OrbStack and the programs of a Mac.
type mac struct {
	mu       sync.Mutex
	reason   string // why OrbStack is not available
	list     []engine.Workload
	volumes  []string
	ports    []int
	files    []string // projects with a file
	images   []string
	log      []string
	pull     func(ctx context.Context, progress func(done, total int64)) error
	up       error
	discard  error
	answered bool
}

func (f *mac) note(s string) { f.mu.Lock(); f.log = append(f.log, s); f.mu.Unlock() }
func (f *mac) did(s string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.log, s)
}
func (f *mac) with(fn func()) { f.mu.Lock(); defer f.mu.Unlock(); fn() }
func (f *mac) Status(context.Context) engine.EngineStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return engine.EngineStatus{Available: f.reason == "", Reason: f.reason}
}
func (f *mac) ContainerList(context.Context) ([]engine.Workload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.list), nil
}
func (f *mac) VolumeNames(context.Context) ([]string, error) { return f.volumes, nil }
func (f *mac) PortTaken(p int) bool                          { return slices.Contains(f.ports, p) }
func (f *mac) HasProjectFile(n string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.files, n)
}
func (f *mac) ReserveProject(_ context.Context, n string, _ []byte) error {
	if f.HasProjectFile(n) {
		return engine.Invalid("a project with this name already exists")
	}
	f.note("reserve " + n)
	f.with(func() { f.files = append(f.files, n) })
	return nil
}
func (f *mac) UpProject(_ context.Context, n string) error { f.note("up " + n); return f.up }
func (f *mac) DiscardProject(_ context.Context, n, install string) error {
	if len(install) != 24 {
		return errors.New("no install")
	}
	f.note("discard " + n)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.discard == nil {
		f.files = slices.DeleteFunc(f.files, func(x string) bool { return x == n })
	}
	return f.discard
}
func (f *mac) Image(_ context.Context, ref string) (dockerapi.Image, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Contains(f.images, ref) {
		return dockerapi.Image{}, &dockerapi.Error{Status: 404, Message: "no such image"}
	}
	return dockerapi.Image{}, nil
}
func (f *mac) PullImageProgress(ctx context.Context, ref string, p func(done, total int64)) error {
	f.note("pull " + ref)
	if f.pull != nil {
		return f.pull(ctx, p)
	}
	return nil
}
func (f *mac) RemoveImage(_ context.Context, ref string) error { f.note("rmi " + ref); return nil }

func newManager(t *testing.T, f *mac) (*Manager, string, *tasklog.Log) {
	dir, tasks := filepath.Join(t.TempDir(), "library"), tasklog.Open("")
	m := New(Options{Dir: dir, Engine: f, Images: f, Tasks: tasks, Poll: time.Millisecond, StartTimeout: 50 * time.Millisecond,
		Answers: func(context.Context, int) bool { f.mu.Lock(); defer f.mu.Unlock(); return f.answered }})
	t.Cleanup(m.Close)
	return m, dir, tasks
}

func row(t *testing.T, m *Manager, id string) Row {
	t.Helper()
	l, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(l.Apps, func(r Row) bool { return r.ID == id })
	return l.Apps[i]
}

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timeout: ", what)
		}
	}
}

func notes(dir string) int { es, _ := filepath.Glob(filepath.Join(dir, "[0-9a-f]*")); return len(es) }

const kuma = "louislam/uptime-kuma:2.5.13-slim"

func TestSuggestTakesTheNextFreeNameAndPort(t *testing.T) {
	f := &mac{
		list: []engine.Workload{
			{Name: "jellyfin", Ports: []string{"[::]:8096->8096/tcp"}, State: engine.StateStopped},
			{Name: "x-1", ComposeProject: "films", Ports: []string{"127.0.0.1:8097->1/tcp"}},
		},
		ports: []int{8098}, volumes: []string{"jellyfin-2_config", "jellyfin-33_x"}, files: []string{"jellyfin-3"},
	}
	m, _, _ := newManager(t, f)
	s, err := m.Suggest(context.Background(), "jellyfin")
	if want := (Suggestion{Name: "jellyfin-4", Port: 8099, PortUsedBy: "jellyfin", NameUsedBy: "app"}); err != nil || s != want {
		t.Fatalf("%+v %v", s, err)
	}
	if s, _ = m.Suggest(context.Background(), "uptime-kuma"); s != (Suggestion{Name: "uptime-kuma", Port: 3001}) {
		t.Fatalf("%+v", s)
	}
	f.volumes, f.ports = []string{"uptime-kuma_data"}, []int{3001}
	if s, _ = m.Suggest(context.Background(), "uptime-kuma"); s != (Suggestion{Name: "uptime-kuma-2", Port: 3002, PortUsedBy: "another program", NameUsedBy: "data"}) {
		t.Fatalf("%+v", s)
	}
	if _, err = m.Suggest(context.Background(), "nosuch"); !errors.Is(err, engine.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestListKnowsInstalledAndOwnApps(t *testing.T) {
	f := &mac{list: []engine.Workload{
		{Name: "jellyfin", Image: "jellyfin/jellyfin:latest", Ports: []string{"0.0.0.0:8096->8096/tcp"}, State: engine.StateRunning},
		{Name: "k-1", App: "uptime-kuma", ComposeProject: "k", Image: kuma, Ports: []string{"0.0.0.0:3005->3001/tcp"}, State: engine.StateStopped},
	}}
	m, _, _ := newManager(t, f)
	if r := row(t, m, "jellyfin"); r.Installed != nil || r.Own == nil || *r.Own != (Copy{Name: "jellyfin", Port: 8096, Running: true}) {
		t.Errorf("%+v", r)
	}
	if r := row(t, m, "uptime-kuma"); r.Own != nil || r.Installed == nil || *r.Installed != (Copy{Name: "k", Project: "k", Port: 3005}) {
		t.Errorf("%+v", r)
	}
	if err := m.Install(context.Background(), "uptime-kuma", Request{Name: "b", Port: 3009}); err == nil {
		t.Error("installed twice")
	}
	f.with(func() { f.reason = "OrbStack is not running" })
	l, err := m.List(context.Background())
	if err != nil || l.Reason != "OrbStack is not running" || len(l.Apps) != len(apps) {
		t.Errorf("%+v %v", l, err)
	}
}

func TestInstall(t *testing.T) {
	goOn := make(chan struct{})
	f := &mac{pull: func(_ context.Context, p func(int64, int64)) error { p(100e6, 120e6); <-goOn; return nil }}
	m, dir, tasks := newManager(t, f)
	ctx := tasklog.WithUser(context.Background(), "admin")
	if err := m.Install(ctx, "uptime-kuma", Request{Name: "kuma", Port: 3007}); err != nil {
		t.Fatal(err)
	}
	wait(t, "progress", func() bool { j := row(t, m, "uptime-kuma").Job; return j.Done == 100e6 })
	if j := row(t, m, "uptime-kuma").Job; j.State != StateDownloading || j.Total != apps[1].Size || j.Name != "kuma" || j.Port != 3007 {
		t.Fatalf("%+v", j)
	}
	if !m.Installing() || notes(dir) != 1 {
		t.Fatal("not noted as unfinished")
	}
	close(goOn)
	wait(t, "start", func() bool { return row(t, m, "uptime-kuma").Job.State == StateStarting })
	f.with(func() { f.answered = true })
	wait(t, "end", func() bool { return !m.Installing() })
	if f.did("discard kuma") || !f.did("up kuma") || notes(dir) != 0 || row(t, m, "uptime-kuma").Job != nil {
		t.Fatal(f.log)
	}
	if e := tasks.Since(0).Tasks[0]; e.State != tasklog.StateDone || e.Kind != "app" || e.Name != "Uptime Kuma" || e.User != "admin" {
		t.Fatalf("%+v", e)
	}
}

func TestAFailedInstallRemovesOnlyWhatItMade(t *testing.T) {
	for name, c := range map[string]struct {
		pull, up error
		had      []string
		want     string
		rmi      bool
	}{
		"disk full":      {pull: errors.New("write: no space left on device"), want: "disk space", rmi: true},
		"no network":     {pull: errors.New("dial tcp: lookup registry-1.docker.io: no such host"), want: "internet", rmi: true},
		"never answers":  {want: "did not answer", rmi: true},
		"does not start": {up: errors.New("odd"), had: []string{kuma}, want: "did not start"},
	} {
		f := &mac{up: c.up, images: c.had}
		if c.pull != nil {
			f.pull = func(context.Context, func(int64, int64)) error { return c.pull }
		}
		m, dir, tasks := newManager(t, f)
		if err := m.Install(context.Background(), "uptime-kuma", Request{Name: "kuma", Port: 3001}); err != nil {
			t.Fatal(err)
		}
		wait(t, name, func() bool { return !m.Installing() })
		j := row(t, m, "uptime-kuma").Job
		if j == nil || j.State != StateFailed || !strings.Contains(j.Error, c.want) || j.Name != "kuma" || j.Port != 3001 {
			t.Errorf("%s: %+v", name, j)
		}
		if !f.did("discard kuma") || f.did("rmi "+kuma) != c.rmi || f.did("pull "+kuma) == (c.had != nil) || j.Leftover || notes(dir) != 0 {
			t.Errorf("%s: %q", name, f.log)
		}
		if e := tasks.Since(0).Tasks[0]; e.State != tasklog.StateFailed || !strings.Contains(e.Error, c.want) {
			t.Errorf("%s: %+v", name, e)
		}
		m.Cancel("uptime-kuma") // from a tab that still shows it running
		if row(t, m, "uptime-kuma").Job == nil {
			t.Errorf("%s: gone", name)
		}
		m.Dismiss("uptime-kuma") // the user has read it
		if row(t, m, "uptime-kuma").Job != nil {
			t.Errorf("%s: still shown", name)
		}
	}
}

func TestCancel(t *testing.T) {
	f := &mac{pull: func(ctx context.Context, _ func(int64, int64)) error { <-ctx.Done(); return ctx.Err() }}
	m, dir, tasks := newManager(t, f)
	ctx := context.Background()
	if err := m.Install(ctx, "uptime-kuma", Request{Name: "kuma", Port: 3001}); err != nil {
		t.Fatal(err)
	}
	wait(t, "pull", func() bool { return f.did("pull " + kuma) })
	// The next one waits, and its name and port count as taken.
	if err := m.Install(ctx, "freshrss", Request{Name: "news", Port: 8080}); err != nil {
		t.Fatal(err)
	}
	if s, _ := m.Suggest(ctx, "jellyfin"); s.Port != 8096 {
		t.Error(s)
	}
	for _, r := range []Request{{Name: "news", Port: 8096}, {Name: "j", Port: 8080}} {
		r.Folder = t.TempDir()
		if err := m.Install(ctx, "jellyfin", r); err == nil {
			t.Errorf("%+v was accepted", r)
		}
	}
	if s := row(t, m, "freshrss").Job.State; s != StateWaiting {
		t.Error(s)
	}
	m.Dismiss("uptime-kuma") // from a tab that still shows an old failure
	m.Cancel("freshrss")
	m.Cancel("uptime-kuma")
	wait(t, "end", func() bool { return !m.Installing() })
	if !f.did("discard kuma") || !f.did("discard news") || f.did("up kuma") || notes(dir) != 0 {
		t.Error(f.log)
	}
	for _, e := range tasks.Since(0).Tasks {
		if e.State != tasklog.StateCanceled {
			t.Errorf("%+v", e)
		}
	}
	if row(t, m, "uptime-kuma").Job != nil {
		t.Error("still shown")
	}
}

func TestInstallRefusesWrongValuesAndTouchesNothing(t *testing.T) {
	file := filepath.Join(t.TempDir(), "film.mkv")
	_ = os.WriteFile(file, nil, 0o600)
	ok := t.TempDir()
	f := &mac{list: []engine.Workload{{Name: "films", Ports: []string{"0.0.0.0:9000->1/tcp"}}}, ports: []int{9001}, volumes: []string{"old_config"}, files: []string{"kept"}}
	m, dir, tasks := newManager(t, f)
	for _, c := range []struct {
		r     Request
		field string
	}{
		{Request{Name: "Films!", Port: 8096, Folder: ok}, "name"},
		{Request{Name: "films", Port: 8096, Folder: ok}, "name"},
		{Request{Name: "old", Port: 8096, Folder: ok}, "name"},
		{Request{Name: "kept", Port: 8096, Folder: ok}, "name"},
		{Request{Name: "j", Port: 9000, Folder: ok}, "port"},
		{Request{Name: "j", Port: 9001, Folder: ok}, "port"},
		{Request{Name: "j", Port: 80, Folder: ok}, "port"},
		{Request{Name: "j", Port: 65536, Folder: ok}, "port"},
		{Request{Name: "j", Port: 8096}, "folder"},
		{Request{Name: "j", Port: 8096, Folder: "films"}, "folder"},
		{Request{Name: "j", Port: 8096, Folder: "/"}, "folder"},
		{Request{Name: "j", Port: 8096, Folder: file}, "folder"},
		{Request{Name: "j", Port: 8096, Folder: ok + "/gone"}, "folder"},
	} {
		var ce *engine.ConflictError
		if err := m.Install(context.Background(), "jellyfin", c.r); !errors.As(err, &ce) || ce.Field != c.field || ce.Detail == "" {
			t.Errorf("%+v: %v", c.r, err)
		}
	}
	f.with(func() { f.reason = "OrbStack is not running" })
	if err := m.Install(context.Background(), "jellyfin", Request{Name: "j", Port: 8096, Folder: ok}); err == nil {
		t.Error("without OrbStack")
	}
	if len(f.log) != 0 || len(tasks.Since(0).Tasks) != 0 || notes(dir) != 0 || m.Installing() {
		t.Error(f.log)
	}
}

func TestRecoverRemovesWhatACrashLeft(t *testing.T) {
	f := &mac{reason: "OrbStack is not running", files: []string{"kuma", "mine"}, list: []engine.Workload{
		{Name: "k-1", App: "uptime-kuma", ComposeProject: "kuma", State: engine.StateRunning}}}
	m, dir, _ := newManager(t, f)
	_ = os.MkdirAll(dir, 0o700)
	if err := m.note(unfinished{Install: newInstall(), App: "uptime-kuma", Project: "kuma", Images: []string{kuma}}); err != nil {
		t.Fatal(err)
	}
	m.Recover(context.Background())
	if len(f.log) != 0 || notes(dir) != 1 {
		t.Fatal("tried without OrbStack", f.log)
	}
	f.with(func() { f.reason, f.discard = "", errors.New("busy") })
	m.Recover(context.Background())
	if notes(dir) != 1 {
		t.Fatal("forgotten")
	}
	// It runs, but it will be deleted: nobody may start to use it.
	if r := row(t, m, "uptime-kuma"); r.Installed != nil || r.Job == nil || r.Job.State != StateRemoving {
		t.Fatalf("%+v", r)
	}
	if err := m.Install(context.Background(), "uptime-kuma", Request{Name: "b", Port: 3009}); err == nil {
		t.Fatal("a second one next to it")
	}
	f.with(func() { f.discard = nil })
	m.Recover(context.Background())
	if !f.did("discard kuma") || !f.did("rmi "+kuma) || f.did("discard mine") || notes(dir) != 0 {
		t.Fatal(f.log)
	}
}

func TestOrbStackStopsDuringTheInstall(t *testing.T) {
	f := &mac{}
	f.pull = func(context.Context, func(int64, int64)) error {
		f.with(func() { f.reason, f.discard = "OrbStack is not running", errors.New("no OrbStack") })
		return errors.New("unexpected EOF")
	}
	m, dir, _ := newManager(t, f)
	try := func() error {
		return m.Install(context.Background(), "uptime-kuma", Request{Name: "kuma", Port: 3001})
	}
	if err := try(); err != nil {
		t.Fatal(err)
	}
	wait(t, "end", func() bool { return !m.Installing() })
	if j := row(t, m, "uptime-kuma").Job; !strings.Contains(j.Error, "OrbStack") || !j.Leftover || notes(dir) != 1 {
		t.Fatalf("%+v", j)
	}
	if err := try(); err == nil || !strings.Contains(err.Error(), "not removed yet") {
		t.Fatal(err)
	}
	// "Try again" works at once when OrbStack is back.
	f.with(func() { f.reason, f.discard, f.pull, f.answered = "", nil, nil, true })
	if err := try(); err != nil {
		t.Fatal(err)
	}
	wait(t, "end", func() bool { return !m.Installing() })
	if notes(dir) != 0 || row(t, m, "uptime-kuma").Job != nil {
		t.Fatal(f.log)
	}
}

func TestTheNameOrPortIsTakenDuringTheDownload(t *testing.T) {
	for what, change := range map[string]func(*mac){
		"called kuma": func(f *mac) { f.list = []engine.Workload{{Name: "kuma-db-1", ComposeProject: "kuma"}} },
		"Port 3001":   func(f *mac) { f.ports = []int{3001} },
	} {
		f := &mac{answered: true}
		f.pull = func(context.Context, func(int64, int64)) error { f.with(func() { change(f) }); return nil }
		m, _, _ := newManager(t, f)
		if err := m.Install(context.Background(), "uptime-kuma", Request{Name: "kuma", Port: 3001}); err != nil {
			t.Fatal(err)
		}
		wait(t, "end", func() bool { return !m.Installing() })
		if j := row(t, m, "uptime-kuma").Job; j == nil || !strings.Contains(j.Error, what) || f.did("up kuma") {
			t.Errorf("%s: %+v %q", what, j, f.log)
		}
	}
}

// A second MacHarbor with the same data must not take the installs of the first
// one for leftovers.
func TestASecondManagerKeepsItsHandsOff(t *testing.T) {
	f := &mac{pull: func(ctx context.Context, _ func(int64, int64)) error { <-ctx.Done(); return ctx.Err() }}
	m, dir, _ := newManager(t, f)
	if err := m.Install(context.Background(), "uptime-kuma", Request{Name: "kuma", Port: 3001}); err != nil {
		t.Fatal(err)
	}
	wait(t, "pull", func() bool { return f.did("pull " + kuma) })
	second := New(Options{Dir: dir, Engine: f, Images: f, Tasks: tasklog.Open("")})
	defer second.Close()
	second.Recover(context.Background())
	if f.did("discard kuma") || row(t, second, "uptime-kuma").Job != nil {
		t.Fatal(f.log)
	}
	if err := second.Install(context.Background(), "freshrss", Request{Name: "news", Port: 8080}); err == nil {
		t.Fatal("both install")
	}
	m.Close()
	second.Recover(context.Background())
	if err := second.Install(context.Background(), "freshrss", Request{Name: "news", Port: 8080}); err != nil {
		t.Fatal("the lock stays: ", err)
	}
}

func TestRecoverLeavesARunningInstallAlone(t *testing.T) {
	f := &mac{pull: func(ctx context.Context, _ func(int64, int64)) error { <-ctx.Done(); return ctx.Err() }}
	m, _, _ := newManager(t, f)
	if err := m.Install(context.Background(), "uptime-kuma", Request{Name: "kuma", Port: 3001}); err != nil {
		t.Fatal(err)
	}
	wait(t, "pull", func() bool { return f.did("pull " + kuma) })
	m.Recover(context.Background())
	if f.did("discard kuma") {
		t.Fatal(f.log)
	}
}

func TestCloseCleansUp(t *testing.T) {
	f := &mac{}
	m, dir, _ := newManager(t, f)
	if err := m.Install(context.Background(), "uptime-kuma", Request{Name: "kuma", Port: 3001}); err != nil {
		t.Fatal(err)
	}
	m.Close()
	if !f.did("discard kuma") || notes(dir) != 0 {
		t.Fatal(f.log)
	}
	if err := m.Install(context.Background(), "freshrss", Request{Name: "news", Port: 8080}); err == nil {
		t.Fatal("installs after Close")
	}
}
