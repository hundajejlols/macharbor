package macsetup

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/macadmin"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

// mac is a Mac where nothing is set.
type mac struct {
	mu      sync.Mutex
	facts   Facts
	log     []string
	hold    chan struct{} // the password window waits until it is closed
	err     error         // of the password window
	refuse  string        // item that macOS does not accept
	openErr error
}

func (m *mac) say(s string) { m.mu.Lock(); defer m.mu.Unlock(); m.log = append(m.log, s) }

func (m *mac) set(ids ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		if id != m.refuse {
			m.facts.Set[id], m.facts.Before[id] = true, "new"
		}
	}
}

func (m *mac) steps() string { m.mu.Lock(); defer m.mu.Unlock(); return strings.Join(m.log, ", ") }

func newMac(set ...string) *mac {
	m := &mac{facts: Facts{Set: map[string]bool{}, Unavailable: map[string]string{}, Before: map[string]string{}}}
	for _, s := range specs {
		m.facts.Before[s.id] = "old"
	}
	for _, id := range set {
		m.facts.Set[id] = true
	}
	return m
}

func manager(t *testing.T, c *mac) (*Manager, *tasklog.Log) {
	t.Helper()
	tasks := tasklog.Open("")
	m := New(Options{
		Tasks: tasks, Before: filepath.Join(t.TempDir(), "before.json"), Exe: "/opt/macharbor", Poll: time.Millisecond,
		System: System{
			Read: func(context.Context) Facts {
				c.mu.Lock()
				defer c.mu.Unlock()
				f := c.facts
				f.Set, f.Before = maps.Clone(f.Set), maps.Clone(f.Before)
				return f
			},
			Change: func(_ context.Context, id string) error { c.say("change " + id); c.set(id); return nil },
			Admin: func(ctx context.Context, ids []string) error {
				c.say("password " + strings.Join(ids, " "))
				if c.hold != nil {
					select {
					case <-c.hold:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				if c.err != nil {
					return c.err
				}
				c.set(ids...)
				return nil
			},
			Open: func(_ context.Context, id string) error {
				c.say("open " + id)
				c.mu.Lock()
				defer c.mu.Unlock()
				return c.openErr
			},
		},
	})
	t.Cleanup(m.Close)
	return m, tasks
}

func state(m *Manager, id string) Item {
	v := m.View()
	return v.Items[slices.IndexFunc(v.Items, func(i Item) bool { return i.ID == id })]
}

func wait(t *testing.T, m *Manager, id, want string) Item {
	t.Helper()
	for range 3000 {
		if it := state(m, id); it.State == want {
			return it
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("%s is %+v, not %s", id, state(m, id), want)
	return Item{}
}

func apply(t *testing.T, m *Manager, ids ...string) {
	t.Helper()
	if err := m.Apply(context.Background(), ids); err != nil {
		t.Fatal(err)
	}
}

func TestExpress(t *testing.T) {
	c := newMac("power")
	c.hold = make(chan struct{})
	c.facts.Unavailable["plug"] = "Needs macOS 26.5."
	m, tasks := manager(t, c)
	if err := m.Apply(tasklog.WithUser(context.Background(), "ann"), []string{"saver"}); err != nil {
		t.Fatal(err)
	}
	apply(t, m, "sleep", "power", "saver", "updates", "ssh", "share", "auto", "apps")
	wait(t, m, "saver", StateDone) // needs nobody
	wait(t, m, "apps", StateDone)
	for !m.View().Password {
		time.Sleep(time.Millisecond)
	}
	if v := m.View(); v.Command != "/opt/macharbor server apply sleep updates ssh" || state(m, "power").State != StateSet || state(m, "plug").State != StateUnavailable || state(m, "share").State != StateWaiting {
		t.Fatalf("%+v", v)
	}
	close(c.hold)
	wait(t, m, "ssh", StateDone)
	wait(t, m, "share", StateNeeds)
	if state(m, "auto").State != StateWaiting {
		t.Fatal("two switches at once")
	}
	c.set("share")
	wait(t, m, "share", StateDone)
	wait(t, m, "auto", StateNeeds)
	m.Skip("auto")
	wait(t, m, "auto", StateSkipped)
	if got := c.steps(); got != "change saver, change apps, password sleep updates ssh, open share, open auto" {
		t.Fatal(got)
	}
	if v := m.View(); v.Password || v.Command != "" {
		t.Fatalf("%+v", v)
	}
	m.Close()
	if ts := tasks.Since(0).Tasks; len(ts) != 7 || slices.ContainsFunc(ts, func(e tasklog.Entry) bool {
		return e.State == "running" || e.Kind != "server" || (e.User == "ann") != (e.Name == "Screen saver off")
	}) {
		t.Fatalf("%+v", ts)
	}
}

func TestPasswordWindow(t *testing.T) {
	c := newMac()
	c.err = macadmin.ErrClosed
	m, _ := manager(t, c)
	apply(t, m, "sleep", "ssh")
	if it := wait(t, m, "ssh", StateFailed); it.Why != "The password window on the Mac was closed." {
		t.Fatal(it)
	}
	if v := m.View(); v.Command == "" {
		t.Fatal("no command for a terminal")
	}

	// Again, and this time one change is refused.
	c.err, c.refuse = nil, "ssh"
	apply(t, m, "sleep", "ssh")
	wait(t, m, "sleep", StateDone)
	if it := wait(t, m, "ssh", StateFailed); it.Why != refused {
		t.Fatal(it)
	}

	// Closed from the panel.
	c.hold = make(chan struct{})
	apply(t, m, "ssh")
	for !m.View().Password {
		time.Sleep(time.Millisecond)
	}
	m.Skip("password")
	wait(t, m, "ssh", StateSkipped)
	for m.View().Password {
		time.Sleep(time.Millisecond)
	}

	// Answered in a terminal instead.
	c.refuse = ""
	apply(t, m, "ssh")
	for !m.View().Password {
		time.Sleep(time.Millisecond)
	}
	c.set("ssh")
	wait(t, m, "ssh", StateDone)
	m.WaitPassword(context.Background())
}

func TestOpenAgain(t *testing.T) {
	c := newMac()
	c.openErr = errors.New("no")
	m, _ := manager(t, c)
	apply(t, m, "share")
	wait(t, m, "share", StateNeeds)
	for state(m, "share").Why == "" {
		time.Sleep(time.Millisecond)
	}
	c.mu.Lock()
	c.openErr = nil
	c.mu.Unlock()
	apply(t, m, "share")
	for strings.Count(c.steps(), "open share") != 2 || state(m, "share") != (Item{ID: "share", State: StateNeeds}) {
		time.Sleep(time.Millisecond)
	}
}

func TestWaitPasswordTellsWhetherItHadTo(t *testing.T) {
	c := newMac()
	c.hold = make(chan struct{})
	m, _ := manager(t, c)
	if m.WaitPassword(context.Background()) {
		t.Fatal("waited for nothing")
	}
	apply(t, m, "ssh")
	time.AfterFunc(20*time.Millisecond, func() { close(c.hold) })
	if !m.WaitPassword(context.Background()) {
		t.Fatal("did not wait")
	}
}

// A switch that nobody touches does not hold up a second try.
func TestOthersGoOnWhileTheUserIsAwaited(t *testing.T) {
	c := newMac()
	m, _ := manager(t, c)
	apply(t, m, "share")
	wait(t, m, "share", StateNeeds)
	apply(t, m, "sleep")
	wait(t, m, "sleep", StateDone)
	if state(m, "share").State != StateNeeds || strings.Count(c.steps(), "open") != 1 {
		t.Fatal(c.steps())
	}
}

func TestFileVault(t *testing.T) {
	c := newMac()
	c.facts.FileVault = true
	m, _ := manager(t, c)
	apply(t, m, "auto")
	for !strings.Contains(c.steps(), "open filevault") {
		time.Sleep(time.Millisecond)
	}
	c.mu.Lock()
	c.facts.FileVault = false
	c.mu.Unlock()
	for !strings.Contains(c.steps(), "open auto") {
		time.Sleep(time.Millisecond)
	}
}

func TestApplyRefuses(t *testing.T) {
	c := newMac("sleep")
	c.facts.Unavailable["plug"] = "Needs macOS 26.5."
	m, _ := manager(t, c)
	for _, ids := range [][]string{{"rm"}, {""}, {"password"}, {"ssh", "plug"}} {
		if err := m.Apply(context.Background(), ids); err == nil {
			t.Errorf("%q accepted", ids)
		}
	}
	apply(t, m, "sleep")
	apply(t, m)
	m.Skip("nothing")
	if c.steps() != "" {
		t.Fatal(c.steps())
	}
}

func TestTheOldestValueStays(t *testing.T) {
	c := newMac()
	m, _ := manager(t, c)
	apply(t, m, "sleep")
	wait(t, m, "sleep", StateDone)
	c.mu.Lock()
	c.facts.Set["sleep"] = false // someone changed it back
	c.mu.Unlock()
	time.Sleep(5 * time.Millisecond)
	if got := state(m, "sleep").State; got != StateOff {
		t.Fatal(got)
	}
	apply(t, m, "sleep", "saver")
	wait(t, m, "saver", StateDone)
	raw, err := os.ReadFile(m.opts.Before)
	var before map[string]string
	if err != nil || json.Unmarshal(raw, &before) != nil || !maps.Equal(before, map[string]string{"sleep": "old", "saver": "old"}) {
		t.Fatal(err, string(raw))
	}
	if err := os.WriteFile(m.opts.Before, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(context.Background(), []string{"ssh"}); err == nil {
		t.Fatal("the old values would be lost")
	}
}

func TestCloseWithAnOpenWindow(t *testing.T) {
	c := newMac()
	c.hold = make(chan struct{})
	m, tasks := manager(t, c)
	apply(t, m, "ssh", "share")
	for !m.View().Password {
		time.Sleep(time.Millisecond)
	}
	m.Close()
	if err := m.Apply(context.Background(), []string{"sleep"}); err == nil {
		t.Fatal("accepted while stopping")
	}
	for _, e := range tasks.Since(0).Tasks {
		if e.State == "running" {
			t.Fatalf("%+v", e)
		}
	}
}

func TestCommand(t *testing.T) {
	if got := Command("/Users/x/My Apps/it's/macharbor", []string{"ssh"}); got != `'/Users/x/My Apps/it'\''s/macharbor' server apply ssh` {
		t.Fatal(got)
	}
}
