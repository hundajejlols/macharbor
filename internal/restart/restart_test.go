package restart

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type mac struct {
	mu     sync.Mutex
	boot   string
	now    time.Time
	sent   atomic.Int32
	err    error
	items  []Item
	opened atomic.Int32
	busy   string

	stall   time.Duration // 0 = longer than the test
	stalled atomic.Int32
}

func (m *mac) start(t *testing.T, path string, managed bool) *Tester {
	t.Helper()
	r := New(Options{
		Path: path, Boot: m.boot, Managed: managed, Poll: time.Millisecond, Limit: 30 * time.Millisecond, Delay: time.Millisecond,
		Now:         func() time.Time { m.mu.Lock(); defer m.mu.Unlock(); return m.now },
		Busy:        func() string { m.mu.Lock(); defer m.mu.Unlock(); return m.busy },
		Stall:       cmp.Or(m.stall, time.Hour),
		Stalled:     func(context.Context) { m.stalled.Add(1) },
		Unlock:      func() string { return "ssh ann@Mac.local" },
		Restart:     func(context.Context) error { m.sent.Add(1); return m.err },
		Check:       func(context.Context) []Item { m.mu.Lock(); defer m.mu.Unlock(); return append([]Item{}, m.items...) },
		OpenBrowser: func(context.Context, string) { m.opened.Add(1) },
	})
	r.Start()
	t.Cleanup(r.Close)
	return r
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 3000 {
		if ok() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal(what)
}

func newMac() (*mac, string) {
	return &mac{boot: "one", now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), items: []Item{{Name: "MacHarbor", State: Running}}}, ""
}

func TestRestartFromThePanel(t *testing.T) {
	m, _ := newMac()
	path := filepath.Join(t.TempDir(), "test.json")
	r := m.start(t, path, true)
	token, err := r.Ask(true)
	if err != nil || len(token) < 20 {
		t.Fatal(token, err)
	}
	until(t, "not restarted", func() bool { return m.sent.Load() == 1 })
	if v, ok := r.View(token); !ok || v.State != Asked || v.Items != nil || v.Unlock == "" {
		t.Fatalf("%+v", v)
	}
	if _, ok := r.View(token + "x"); ok {
		t.Fatal("a wrong token shows the result")
	}
	if _, ok := r.View(""); ok {
		t.Fatal("no token shows the result")
	}
	r.Close()

	// The same boot again, as after an update: no second restart.
	r = m.start(t, path, true)
	time.Sleep(10 * time.Millisecond)
	if m.sent.Load() != 1 || m.opened.Load() != 0 {
		t.Fatal("restarted twice")
	}
	r.Close()

	// The Mac is back, and OrbStack needs a moment.
	m.boot, m.now = "two", m.now.Add(95*time.Second)
	m.items = []Item{{Name: "MacHarbor", State: Running}, {Name: "OrbStack", State: Starting}, {Name: "SSH", State: Off}}
	r = m.start(t, path, true)
	until(t, "not back", func() bool { v, _ := r.View(token); return v.State == Back && len(v.Items) == 3 })
	if v, _ := r.View(token); v.Seconds != 95 || v.Done {
		t.Fatalf("%+v", v)
	}
	m.mu.Lock()
	m.items = []Item{{Name: "MacHarbor", State: Running}, {Name: "OrbStack", State: Running}, {Name: "SSH", State: Off}}
	m.mu.Unlock()
	until(t, "not done", func() bool { v, _ := r.View(token); return v.Done && v.Items[1].State == Running })
	if m.sent.Load() != 1 || m.opened.Load() != 1 {
		t.Fatal(m.sent.Load(), m.opened.Load())
	}
	r.Close()

	// The result stays for a while, also after a restart of MacHarbor alone.
	r = m.start(t, path, true)
	if v, ok := r.View(token); !ok || !v.Done || v.Seconds != 95 || m.opened.Load() != 1 {
		t.Fatalf("%+v", v)
	}
	m.mu.Lock()
	m.now = m.now.Add(2 * time.Hour)
	m.mu.Unlock()
	if _, ok := r.View(token); ok {
		t.Fatal("an old test is still shown")
	}
}

func TestWhatDoesNotStartInTimeFails(t *testing.T) {
	m, _ := newMac()
	path := filepath.Join(t.TempDir(), "test.json")
	r := m.start(t, path, true)
	token, _ := r.Ask(false)
	r.Close()
	m.boot = "two"
	m.items = []Item{{Name: "OrbStack", State: Starting}}
	r = m.start(t, path, true)
	until(t, "not done", func() bool { v, _ := r.View(token); return v.Done })
	if v, _ := r.View(token); v.Items[0].State != Failed || m.opened.Load() != 0 {
		t.Fatalf("%+v", v)
	}
}

// The setup hands over to launchd first; the server that launchd starts then
// restarts the Mac.
func TestTheServerOfLaunchdRestarts(t *testing.T) {
	m, _ := newMac()
	path := filepath.Join(t.TempDir(), "test.json")
	r := m.start(t, path, false)
	if _, err := r.Ask(false); err == nil {
		t.Fatal("MacHarbor would not come back")
	}
	token, err := r.Prepare(false)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	if m.sent.Load() != 0 {
		t.Fatal("restarted too early")
	}
	r = m.start(t, path, true)
	until(t, "not restarted", func() bool { return m.sent.Load() == 1 })
	if v, ok := r.View(token); !ok || v.State != Asked {
		t.Fatalf("%+v", v)
	}
}

func TestAnOldRequestDoesNotRestart(t *testing.T) {
	m, _ := newMac()
	path := filepath.Join(t.TempDir(), "test.json")
	r := m.start(t, path, false)
	if _, err := r.Prepare(false); err != nil {
		t.Fatal(err)
	}
	r.Close()
	m.now = m.now.Add(10 * time.Minute)
	r = m.start(t, path, true)
	time.Sleep(10 * time.Millisecond)
	if m.sent.Load() != 0 {
		t.Fatal("a surprise restart")
	}
}

func TestWithoutLaunchdItIsAnError(t *testing.T) {
	m, _ := newMac()
	path := filepath.Join(t.TempDir(), "test.json")
	r := m.start(t, path, false)
	token, _ := r.Prepare(false)
	r.Close()
	r = m.start(t, path, false) // launchd did not take over
	until(t, "no error", func() bool { v, _ := r.View(token); return v.Error != "" })
	if m.sent.Load() != 0 {
		t.Fatal("restarted")
	}
}

func TestRefusals(t *testing.T) {
	m, _ := newMac()
	path := filepath.Join(t.TempDir(), "test.json")
	m.busy = "A backup is running."
	r := m.start(t, path, true)
	if _, err := r.Ask(false); err == nil || err.Error() != m.busy {
		t.Fatal(err)
	}
	if _, err := r.Prepare(false); err == nil {
		t.Fatal("prepared while busy")
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("something was stored")
	}
	m.busy, m.err = "", errors.New("no")
	token, err := r.Ask(false)
	if err != nil {
		t.Fatal(err)
	}
	until(t, "no error", func() bool { v, _ := r.View(token); return v.Error != "" })
}

// The setup could not be saved, or the user skips the test after all.
func TestAPreparedRestartCanBeDropped(t *testing.T) {
	m, _ := newMac()
	path := filepath.Join(t.TempDir(), "test.json")
	r := m.start(t, path, true)
	r.Send() // nothing is prepared
	first, err := r.Prepare(false)
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.Prepare(false) // the first one was never sent
	if err != nil || first == second {
		t.Fatal(err)
	}
	r.Cancel()
	r.Send()
	time.Sleep(10 * time.Millisecond)
	if _, ok := r.View(second); ok || m.sent.Load() != 0 {
		t.Fatal("still there")
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("the next server would restart the Mac")
	}

	token, _ := r.Prepare(false)
	r.Send()
	r.Cancel() // too late
	until(t, "not restarted", func() bool { return m.sent.Load() == 1 })
	if _, ok := r.View(token); !ok {
		t.Fatal("the result is gone")
	}
	if _, err := r.Prepare(false); err == nil {
		t.Fatal("two restarts at once")
	}
}

func TestAnOpenAppStopsTheRestart(t *testing.T) {
	m, _ := newMac()
	m.stall = 20 * time.Millisecond
	path := filepath.Join(t.TempDir(), "test.json")
	r := m.start(t, path, true)
	token, _ := r.Ask(false)
	until(t, "no error", func() bool { v, _ := r.View(token); return v.Error != "" })
	until(t, "the apps stay closed", func() bool { return m.stalled.Load() == 1 })
	if _, err := r.Ask(false); err != nil {
		t.Fatal("no second try:", err)
	}
	until(t, "no second error", func() bool { return m.stalled.Load() == 2 })
	r.Close()

	// The user closes the app later, and the Mac restarts after all.
	token = readToken(t, path)
	m.boot, m.now = "two", m.now.Add(5*time.Minute)
	r = m.start(t, path, true)
	until(t, "not back", func() bool { v, _ := r.View(token); return v.State == Back && v.Done })
	if v, _ := r.View(token); v.Error != "" {
		t.Fatalf("%+v", v)
	}
}

func readToken(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	var f struct {
		Token string `json:"token"`
	}
	if err != nil || json.Unmarshal(raw, &f) != nil {
		t.Fatal(err)
	}
	return f.Token
}

// MacHarbor started again, but the Mac did not.
func TestAStoppedRestartIsNoticedByTheNextServer(t *testing.T) {
	m, _ := newMac()
	path := filepath.Join(t.TempDir(), "test.json")
	r := m.start(t, path, true)
	token, _ := r.Ask(false)
	until(t, "not restarted", func() bool { return m.sent.Load() == 1 })
	r.Close()
	m.now, m.stall = m.now.Add(time.Minute), 20*time.Millisecond
	r = m.start(t, path, true)
	until(t, "no error", func() bool { v, _ := r.View(token); return v.Error != "" })
	if m.sent.Load() != 1 {
		t.Fatal("restarted twice")
	}
}

// With an encrypted disk the Mac can wait for its owner until the evening.
func TestTheResultIsKeptFromTheReturn(t *testing.T) {
	m, _ := newMac()
	path := filepath.Join(t.TempDir(), "test.json")
	r := m.start(t, path, true)
	token, _ := r.Ask(false)
	until(t, "not restarted", func() bool { return m.sent.Load() == 1 })
	r.Close()
	m.boot, m.now = "two", m.now.Add(9*time.Hour)
	r = m.start(t, path, true)
	until(t, "not done", func() bool { v, _ := r.View(token); return v.Done })
	m.mu.Lock()
	m.now = m.now.Add(59 * time.Minute)
	m.mu.Unlock()
	if _, ok := r.View(token); !ok {
		t.Fatal("too short")
	}
}

func TestAClockThatWentBack(t *testing.T) {
	m, _ := newMac()
	path := filepath.Join(t.TempDir(), "test.json")
	r := m.start(t, path, false)
	token, _ := r.Prepare(false)
	r.Close()
	m.now = m.now.Add(-time.Hour)
	r = m.start(t, path, true)
	if v, _ := r.View(token); v.Error == "" {
		t.Fatal("a request from the future restarts the Mac")
	}
	r.Close()

	m.now = m.now.Add(2 * time.Hour)
	r = m.start(t, path, true)
	token, err := r.Ask(false)
	if err != nil {
		t.Fatal(err)
	}
	until(t, "not restarted", func() bool { return m.sent.Load() == 1 })
	r.Close()
	m.boot, m.now = "two", m.now.Add(-time.Minute)
	r = m.start(t, path, true)
	if v, _ := r.View(token); v.State != Back || v.Seconds != 0 {
		t.Fatalf("%+v", v)
	}
}

func TestBusyIsAskedAgainRightBefore(t *testing.T) {
	m, _ := newMac()
	path := filepath.Join(t.TempDir(), "test.json")
	r := m.start(t, path, true)
	r.opts.Delay = 20 * time.Millisecond
	token, err := r.Ask(true)
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.busy = "A backup is running."
	m.mu.Unlock()
	until(t, "no error", func() bool { v, _ := r.View(token); return v.Error == "A backup is running." && v.Local })
	if m.sent.Load() != 0 {
		t.Fatal("restarted")
	}
}
