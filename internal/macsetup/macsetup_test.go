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

// unset gives items the value that they had before.
func (m *mac) unset(ids ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		if id != m.refuse {
			m.facts.Set[id], m.facts.Before[id] = false, old(id)
		}
	}
}

func (m *mac) change(c Change) {
	if c == On(c.ID) {
		m.set(c.ID)
	} else {
		m.unset(c.ID)
	}
}

// old is a value that is not the one of a server.
func old(id string) string {
	switch id {
	case "sleep":
		return "10"
	case "saver":
		return "1200"
	case "power", "plug":
		return "0"
	case "updates":
		return "AutomaticallyInstallMacOSUpdates= AutomaticCheckEnabled= AutomaticDownload=1 CriticalUpdateInstall= ConfigDataInstall="
	}
	return "off"
}

// text names a change; one that goes back has its value.
func text(c Change) string {
	if c == On(c.ID) {
		return c.ID
	}
	return c.ID + "=" + c.Value
}

func (m *mac) steps() string { m.mu.Lock(); defer m.mu.Unlock(); return strings.Join(m.log, ", ") }

func newMac(set ...string) *mac {
	m := &mac{facts: Facts{Set: map[string]bool{}, Unavailable: map[string]string{}, Before: map[string]string{}}}
	for _, s := range specs {
		m.facts.Before[s.id] = old(s.id)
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
			Change: func(_ context.Context, ch Change) error { c.say("change " + text(ch)); c.change(ch); return nil },
			Admin: func(ctx context.Context, list []Change) error {
				var names []string
				for _, ch := range list {
					names = append(names, text(ch))
				}
				c.say("password " + strings.Join(names, " "))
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
				for _, ch := range list {
					c.change(ch)
				}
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
	for strings.Count(c.steps(), "open share") != 2 || state(m, "share").State != StateNeeds || state(m, "share").Why != "" {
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
	if got := state(m, "sleep"); got.State != StateOff || !got.Reset {
		t.Fatalf("%+v", got)
	}
	apply(t, m, "sleep", "saver")
	wait(t, m, "saver", StateDone)
	raw, err := os.ReadFile(m.opts.Before)
	var before map[string]Old
	if err != nil || json.Unmarshal(raw, &before) != nil || !maps.Equal(before, map[string]Old{"sleep": {"10", true}, "saver": {"1200", true}}) {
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
	if got := Command("/Users/x/My Apps/it's/macharbor", "apply", []string{"ssh"}); got != `'/Users/x/My Apps/it'\''s/macharbor' server apply ssh` {
		t.Fatal(got)
	}
}

func undo(t *testing.T, m *Manager, ids ...string) {
	t.Helper()
	if err := m.Undo(context.Background(), ids); err != nil {
		t.Fatal(err)
	}
}

func TestUndoPutsTheOldValuesBack(t *testing.T) {
	c := newMac("power")
	m, tasks := manager(t, c)
	apply(t, m, "sleep", "power", "saver", "updates", "ssh", "share", "apps")
	wait(t, m, "share", StateNeeds)
	c.set("share")
	wait(t, m, "share", StateDone)
	if it := state(m, "sleep"); it.Before == nil || *it.Before != "10" || it.Undo || it.Reset {
		t.Fatalf("%+v", it)
	}
	if err := m.Undo(context.Background(), []string{"power"}); err == nil {
		t.Fatal("MacHarbor has not set this one")
	}
	c.mu.Lock()
	c.log = nil
	c.hold = make(chan struct{})
	c.mu.Unlock()
	undo(t, m, "sleep", "saver", "updates", "ssh", "share", "apps")
	for !m.View().Password {
		time.Sleep(time.Millisecond)
	}
	if v := m.View(); v.Command != "/opt/macharbor server undo sleep updates ssh" || !state(m, "ssh").Undo {
		t.Fatalf("%+v", v)
	}
	if err := m.Apply(context.Background(), []string{"ssh"}); err == nil {
		t.Fatal("applied while it is being put back")
	}
	close(c.hold)
	if it := wait(t, m, "share", StateNeeds); !it.Undo {
		t.Fatalf("%+v", it)
	}
	c.unset("share")
	for _, id := range []string{"sleep", "saver", "updates", "ssh", "share", "apps"} {
		if it := wait(t, m, id, StateUndone); it.Before != nil || it.Reset {
			t.Errorf("%+v", it)
		}
	}
	if got, want := c.steps(), "change saver=1200, change apps=off, password sleep=10 updates="+old("updates")+" ssh=off, open share"; got != want {
		t.Fatal(got)
	}
	for { // the loop sees the last switch a moment later than the page
		if b, err := LoadBefore(m.opts.Before); err != nil {
			t.Fatal(err)
		} else if len(b) == 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if e := tasks.Since(0).Tasks[len(tasks.Since(0).Tasks)-1]; e.Action != "undo" || e.State != tasklog.StateDone {
		t.Fatalf("%+v", e)
	}
	apply(t, m, "saver") // and once more
	if it := wait(t, m, "saver", StateDone); it.Before == nil || *it.Before != "1200" {
		t.Fatalf("%+v", it)
	}
}

func TestUndoThatFailsCanBeRepeated(t *testing.T) {
	c := newMac()
	m, _ := manager(t, c)
	apply(t, m, "ssh")
	wait(t, m, "ssh", StateDone)
	c.mu.Lock()
	c.err = macadmin.ErrClosed
	c.mu.Unlock()
	undo(t, m, "ssh")
	if it := wait(t, m, "ssh", StateFailed); !it.Undo || it.Before == nil || m.View().Command != "/opt/macharbor server undo ssh" {
		t.Fatalf("%+v", it)
	}
	c.mu.Lock()
	c.err = nil
	c.mu.Unlock()
	undo(t, m, "ssh")
	wait(t, m, "ssh", StateUndone)
}

func TestUndoOfWhatIsOffOnlyForgets(t *testing.T) {
	c := newMac()
	m, _ := manager(t, c)
	apply(t, m, "saver")
	wait(t, m, "saver", StateDone)
	c.unset("saver")
	for !state(m, "saver").Reset {
		time.Sleep(time.Millisecond)
	}
	undo(t, m, "saver")
	if it := state(m, "saver"); it.State != StateOff || it.Reset || it.Before != nil || c.steps() != "change saver" {
		t.Fatalf("%+v %s", it, c.steps())
	}
}

func TestAChangeThatDidNotHappenLeavesNothingToUndo(t *testing.T) {
	c := newMac()
	c.err = macadmin.ErrClosed
	m, _ := manager(t, c)
	apply(t, m, "ssh", "share")
	wait(t, m, "share", StateNeeds)
	m.Skip("share")
	for _, id := range []string{"ssh", "share"} {
		if it := state(m, id); it.Before != nil || it.Reset {
			t.Errorf("%+v", it)
		}
	}
}

func TestUndoRefusesAValueThatNoMacHas(t *testing.T) {
	c := newMac("sleep", "updates", "ssh", "saver")
	m, _ := manager(t, c)
	if err := saveBefore(m.opts.Before, map[string]Old{"sleep": {"1; id", true}, "updates": {"x=1", true}, "ssh": {"", true}, "saver": {"60", true}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Undo(context.Background(), []string{"rm"}); err == nil {
		t.Error("rm accepted")
	}
	undo(t, m, "sleep", "updates", "ssh", "saver")
	for _, id := range []string{"sleep", "updates", "ssh"} {
		if it := state(m, id); it.State != StateFailed || !it.Undo || it.Why == "" || it.Before == nil {
			t.Errorf("%+v", it)
		}
	}
	wait(t, m, "saver", StateUndone) // the others go back all the same
	if c.steps() != "change saver=60" {
		t.Fatal(c.steps())
	}
}

// The user runs the command in a terminal and then closes the window.
func TestSkipKeepsTheOldValueOfWhatHasChanged(t *testing.T) {
	c := newMac()
	c.hold = make(chan struct{})
	m, _ := manager(t, c)
	apply(t, m, "sleep", "ssh")
	for !m.View().Password {
		time.Sleep(time.Millisecond)
	}
	c.set("sleep")
	m.Skip("password")
	for m.View().Password {
		time.Sleep(time.Millisecond)
	}
	if it := state(m, "sleep"); it.Before == nil || *it.Before != "10" {
		t.Fatalf("%+v", it)
	}
	if it := state(m, "ssh"); it.Before != nil || it.Reset {
		t.Fatalf("%+v", it)
	}
}

func TestAMacThatDoesNotAnswerIsNotOff(t *testing.T) {
	c := newMac()
	m, _ := manager(t, c)
	apply(t, m, "ssh")
	wait(t, m, "ssh", StateDone)
	m.View() // sees the change
	c.mu.Lock()
	c.facts.Set["ssh"] = false
	delete(c.facts.Before, "ssh")
	c.mu.Unlock()
	time.Sleep(5 * time.Millisecond)
	if it := state(m, "ssh"); it.Reset {
		t.Fatalf("%+v", it)
	}
	if err := m.Undo(context.Background(), []string{"ssh"}); err == nil {
		t.Fatal("undone without a look")
	}
	if b, _ := LoadBefore(m.opts.Before); b["ssh"] != (Old{"off", true}) {
		t.Fatal(b)
	}
}
