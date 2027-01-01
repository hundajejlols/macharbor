// Package macsetup turns an ordinary Mac into one that runs all day as a server.
// The list of changes is fixed. What is set is read from the Mac each time.
package macsetup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

// States of an item.
const (
	StateOff         = "off" // can be changed
	StateSet         = "set"
	StateUnavailable = "unavailable" // on this Mac
	// The rest belongs to a change that was asked for.
	StateWaiting  = "waiting"
	StateApplying = "applying"
	StateNeeds    = "needs" // the user, in System Settings on the Mac
	StateDone     = "done"
	StateFailed   = "failed"
	StateSkipped  = "skipped"
	StateUndone   = "undone" // back to the value from before
)

// How an item is changed.
type way int

const (
	automatic way = iota
	password      // as root, all of them in one password window
	byHand        // a switch that macOS lets only the user touch
)

type spec struct {
	id, name string
	way      way
	value    string // what a server has, in the form of Facts.Before
}

var specs = []spec{
	{"sleep", "Never sleep", password, "0"},
	{"power", "Start again after a power failure", password, "1"},
	{"plug", "Start when power is connected", password, "1"},
	{"saver", "Screen saver off", automatic, "0"},
	{"updates", "macOS updates wait for you", password, "AutomaticallyInstallMacOSUpdates=0 AutomaticCheckEnabled=1 AutomaticDownload=1 CriticalUpdateInstall=1 ConfigDataInstall=1"},
	{"ssh", "SSH", password, "on"},
	{"share", "Screen Sharing", byHand, "on"},
	{"auto", "Log in automatically after a restart", byHand, "on"},
	{"apps", "OrbStack and Tailscale start at login", automatic, "on"},
}

func find(id string) (spec, bool) {
	i := slices.IndexFunc(specs, func(s spec) bool { return s.id == id })
	if i < 0 {
		return spec{}, false
	}
	return specs[i], true
}

// IDs of all items, in the order of the list.
func IDs() []string {
	var ids []string
	for _, s := range specs {
		ids = append(ids, s.id)
	}
	return ids
}

// Name of an item, "" when there is none with this id.
func Name(id string) string { s, _ := find(id); return s.name }

// ByHand tells whether macOS lets only the user change an item.
func ByHand(id string) bool { s, _ := find(id); return s.way == byHand }

// Facts is what the Mac says about itself.
type Facts struct {
	Set         map[string]bool   // by item
	Unavailable map[string]string // why this Mac does not have an item
	Before      map[string]string // the value now, to be able to go back
	FileVault   bool
	MacBook     bool
}

// Change gives an item a value.
type Change struct{ ID, Value string }

// On is the change that a server needs.
func On(id string) Change { s, _ := find(id); return Change{id, s.value} }

// PutBack are the changes that undo items. The two about the power are one
// choice in macOS: without "always", what MacHarbor did for a power failure
// stays, and without the start after a power failure there is no "always".
func PutBack(ids []string, before map[string]Old, facts Facts) []Change {
	ids = slices.Clone(ids)
	power, plug := slices.Contains(ids, "power"), slices.Contains(ids, "plug")
	if power && !plug && facts.Set["plug"] && before["plug"].Set {
		ids = append(ids, "plug")
	}
	var list []Change
	for _, id := range ids {
		value := before[id].Value
		if id == "plug" && !power && before["power"].Set {
			value = "failure"
		}
		list = append(list, Change{id, value})
	}
	return list
}

// Known tells whether the Mac said how an item is set. A command that fails
// must not look like "off".
func (f Facts) Known(id string) bool { _, ok := f.Before[id]; return ok }

// Off tells whether an item is surely not set.
func (f Facts) Off(id string) bool { return f.Known(id) && !f.Set[id] }

// System is the Mac; tests replace it.
type System struct {
	Read func(ctx context.Context) Facts
	// Change sets an automatic item.
	Change func(ctx context.Context, c Change) error
	// Admin sets items as root and asks for the Mac password on its screen.
	Admin func(ctx context.Context, list []Change) error
	// Open shows the place in System Settings for an item, or for "filevault".
	Open func(ctx context.Context, id string) error
}

// Options configure a Manager.
type Options struct {
	System System
	Tasks  *tasklog.Log
	Before string        // file with the values from before the first change
	Exe    string        // this program, for the command that a terminal can run
	Poll   time.Duration // default 1 s
}

// Item is a row of the list.
type Item struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Why   string `json:"why,omitempty"`
	// Before is the value that Undo goes back to; nil when MacHarbor has not
	// changed the item.
	Before *string `json:"before,omitempty"`
	Undo   bool    `json:"undo,omitempty"`  // the change that State is about goes back
	Reset  bool    `json:"reset,omitempty"` // MacHarbor set it, and something turned it off since
}

// View is what the page shows.
type View struct {
	Items     []Item `json:"items"`
	Password  bool   `json:"password"` // the password window is open on the Mac
	FileVault bool   `json:"fileVault"`
	MacBook   bool   `json:"macBook"`
	Command   string `json:"command"` // for a terminal, instead of the window
}

// job is a change that was asked for. Asking again after it ended makes a new one.
type job struct {
	id         string
	state, why string
	value      string          // to set
	undo       bool            // value is the one from before
	ctx        context.Context // tells the task log who asked
	task       *tasklog.Handle
}

func (j *job) moving() bool {
	return j.state == StateWaiting || j.state == StateApplying || j.state == StateNeeds
}

// reached tells whether the Mac has what the change is for.
func (j *job) reached(f Facts) bool {
	if j.undo {
		return f.Off(j.id)
	}
	return f.Set[j.id]
}

// Manager makes the changes, one after another.
type Manager struct {
	opts   Options
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu          sync.Mutex
	jobs        map[string]*job
	running     bool
	finished    int                // jobs that are over, see Apply
	closeWindow context.CancelFunc // not nil while the password window is open
	window      []*job             // what it is for

	readMu sync.Mutex // one reader at a time; the others take its answer
	facts  Facts
	readAt time.Time
}

// New returns the manager.
func New(opts Options) *Manager {
	if opts.Poll <= 0 {
		opts.Poll = time.Second
	}
	m := &Manager{opts: opts, jobs: map[string]*job{}}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	return m
}

func (m *Manager) read(fresh bool) Facts {
	m.readMu.Lock()
	defer m.readMu.Unlock()
	if fresh || time.Since(m.readAt) > m.opts.Poll {
		ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
		defer cancel()
		m.facts, m.readAt = m.opts.System.Read(ctx), time.Now()
	}
	return m.facts
}

// View returns the list.
func (m *Manager) View() View {
	facts := m.read(false)
	m.mu.Lock()
	defer m.mu.Unlock()
	v := View{Password: m.closeWindow != nil, FileVault: facts.FileVault, MacBook: facts.MacBook}
	before, err := LoadBefore(m.opts.Before)
	if err != nil {
		slog.Warn("server setup", "err", err)
	}
	if err := confirm(m.opts.Before, before, facts); err != nil {
		slog.Warn("server setup", "err", err)
	}
	var todo, back []string
	for _, s := range specs {
		it := Item{ID: s.id, State: StateOff}
		j := m.jobs[s.id]
		switch why := facts.Unavailable[s.id]; {
		case why != "":
			it.State, it.Why = StateUnavailable, why
		case j != nil && j.undo:
			it.State, it.Why = undoState(j, facts)
			it.Undo = it.State != StateSet && it.State != StateOff
		case facts.Set[s.id] && j != nil && j.state == StateNeeds:
			it.State = StateDone
		case j != nil && (j.moving() || !facts.Set[s.id] && j.state != StateDone):
			it.State, it.Why = j.state, j.why
		case facts.Set[s.id] && j != nil:
			it.State = StateDone
		case facts.Set[s.id]:
			it.State = StateSet
		}
		if old := before[s.id]; old.Set && it.State != StateUnavailable && it.State != StateUndone {
			it.Before = &old.Value
			it.Reset = it.State == StateOff && facts.Known(s.id)
		}
		if s.way == password && (it.State == StateFailed || j != nil && j.moving()) {
			if it.Undo {
				back = append(back, s.id)
			} else {
				todo = append(todo, s.id)
			}
		}
		v.Items = append(v.Items, it)
	}
	var commands []string
	if len(todo) > 0 {
		commands = append(commands, Command(m.opts.Exe, "apply", todo))
	}
	if len(back) > 0 {
		commands = append(commands, Command(m.opts.Exe, "undo", back))
	}
	v.Command = strings.Join(commands, " && ")
	return v
}

// undoState is the state of an item whose last change went back.
func undoState(j *job, facts Facts) (state, why string) {
	switch {
	case j.state == StateNeeds && facts.Off(j.id):
		return StateUndone, ""
	case j.moving(), j.state == StateFailed && !facts.Off(j.id), j.state == StateUndone && !facts.Set[j.id]:
		return j.state, j.why
	case facts.Set[j.id]:
		return StateSet, ""
	}
	return StateOff, ""
}

// Command is what the user can type in a terminal to apply or undo ids.
func Command(exe, verb string, ids []string) string {
	if strings.ContainsFunc(exe, func(r rune) bool { return !strings.ContainsRune("/._-+", r) && !isPlain(r) }) {
		exe = "'" + strings.ReplaceAll(exe, "'", `'\''`) + "'"
	}
	return exe + " server " + verb + " " + strings.Join(ids, " ")
}

func isPlain(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

// Apply starts to change items. What is set already or on its way is left alone.
func (m *Manager) Apply(ctx context.Context, ids []string) error {
	m.mu.Lock()
	before := m.finished
	m.mu.Unlock()
	facts := m.read(true)
	for _, id := range ids {
		if _, ok := find(id); !ok {
			return fmt.Errorf("%w: unknown item", engine.ErrInvalid)
		}
		if why := facts.Unavailable[id]; why != "" {
			return engine.Conflict(why)
		}
	}
	m.mu.Lock()
	for m.finished != before { // what was read may be older than the change
		before = m.finished
		m.mu.Unlock()
		facts = m.read(true)
		m.mu.Lock()
	}
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return errors.New("MacHarbor is stopping")
	}
	var todo []string
	for _, id := range ids {
		if j := m.jobs[id]; j != nil && j.moving() && j.reached(facts) {
			m.reachedLocked(j) // the loop has not looked yet
		}
		switch j := m.jobs[id]; {
		case j != nil && j.undo && j.moving() && facts.Set[id]:
			return engine.Conflict("“" + Name(id) + "” is being put back now.")
		case facts.Set[id]:
		case j != nil && j.state == StateNeeds:
			m.setLocked(j, StateWaiting, "") // opens its window again
		case j == nil || !j.moving():
			todo = append(todo, id)
		}
	}
	if len(todo) == 0 {
		return nil
	}
	if err := Remember(m.opts.Before, facts, todo); err != nil {
		return err
	}
	for _, id := range todo {
		m.jobs[id] = &job{id: id, value: On(id).Value, ctx: context.WithoutCancel(ctx), state: StateWaiting}
	}
	m.startLocked()
	return nil
}

func (m *Manager) startLocked() {
	if !m.running {
		m.running = true
		m.wg.Add(1)
		go m.run()
	}
}

// Undo starts to give items the values from before MacHarbor changed them. For
// an item that is off already, only the old value is forgotten.
func (m *Manager) Undo(ctx context.Context, ids []string) error {
	facts := m.read(true)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return errors.New("MacHarbor is stopping")
	}
	before, err := LoadBefore(m.opts.Before)
	if err != nil {
		return err
	}
	var todo []Change
	var off []string
	for _, c := range PutBack(ids, before, facts) {
		id := c.ID
		if _, ok := find(id); !ok {
			return fmt.Errorf("%w: unknown item", engine.ErrInvalid)
		}
		_, ok := before[id]
		if j := m.jobs[id]; j != nil && j.moving() && j.reached(facts) {
			m.reachedLocked(j) // the loop has not looked yet
		}
		switch j := m.jobs[id]; {
		case !ok:
			return engine.Conflict("MacHarbor has not changed “" + Name(id) + "”.")
		case j != nil && j.moving() && !j.undo:
			return engine.Conflict("“" + Name(id) + "” is being set up now.")
		case !facts.Known(id):
			return engine.Conflict("MacHarbor could not read “" + Name(id) + "” from the Mac. Try again.")
		case !facts.Set[id]:
			off = append(off, id)
		case j != nil && j.state == StateNeeds:
			m.setLocked(j, StateWaiting, "") // opens its window again
		case j == nil || !j.moving():
			todo = append(todo, c)
		}
	}
	if len(off) > 0 {
		if err := Forget(m.opts.Before, off); err != nil {
			return err
		}
	}
	start := false
	for _, c := range todo {
		j := &job{id: c.ID, value: c.Value, undo: true, ctx: context.WithoutCancel(ctx), state: StateWaiting}
		if err := c.Check(); err != nil { // the others go back all the same
			j.state, j.why = StateFailed, err.Error()
		} else {
			start = true
		}
		m.jobs[c.ID] = j
	}
	if start {
		m.startLocked()
	}
	return nil
}

// Old is the value of an item from before MacHarbor changed it.
type Old struct {
	Value string `json:"value"`
	// Set means that the change was seen on the Mac. Until then there is
	// nothing to undo, and nothing that could be lost.
	Set bool `json:"set"`
}

// LoadBefore reads the values from before MacHarbor changed them.
func LoadBefore(path string) (map[string]Old, error) {
	before := map[string]Old{}
	raw, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(raw, &before)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read the settings from before: %w", err)
	}
	return before, nil
}

func saveBefore(path string, before map[string]Old) error {
	raw, err := json.MarshalIndent(before, "", "  ")
	if err != nil {
		return err
	}
	return auth.WriteFileAtomic(path, append(raw, '\n'))
}

// Remember stores the values of items from before MacHarbor changes them. The
// value from before the first change that worked stays: it is the user's own.
func Remember(path string, facts Facts, ids []string) error {
	before, err := LoadBefore(path)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if value, known := facts.Before[id]; known && !before[id].Set {
			before[id] = Old{Value: value}
		}
	}
	return saveBefore(path, before)
}

// Confirm notes which changes are seen on the Mac.
func Confirm(path string, facts Facts) error {
	before, err := LoadBefore(path)
	if err != nil {
		return err
	}
	return confirm(path, before, facts)
}

func confirm(path string, before map[string]Old, facts Facts) error {
	changed := false
	for id, old := range before {
		if !old.Set && facts.Set[id] {
			before[id], changed = Old{old.Value, true}, true
		}
	}
	if !changed {
		return nil
	}
	return saveBefore(path, before)
}

// Forget drops the values of items that were put back.
func Forget(path string, ids []string) error {
	before, err := LoadBefore(path)
	if err != nil {
		return err
	}
	n := len(before)
	for _, id := range ids {
		delete(before, id)
	}
	if len(before) == n {
		return nil
	}
	return saveBefore(path, before)
}

// Skip leaves an item as it is. "password" closes the password window.
func (m *Manager) Skip(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id == "password" {
		if m.closeWindow != nil {
			for _, j := range m.window {
				m.setLocked(j, StateSkipped, "")
			}
			m.closeWindow()
		}
		return
	}
	if j := m.jobs[id]; j != nil && (j.state == StateNeeds || j.state == StateWaiting) {
		m.setLocked(j, StateSkipped, "")
	}
}

// reachedLocked ends a change that worked.
func (m *Manager) reachedLocked(j *job) {
	if j.undo {
		m.setLocked(j, StateUndone, "")
	} else {
		m.setLocked(j, StateDone, "")
	}
}

func (m *Manager) setLocked(j *job, state, why string) {
	j.state, j.why = state, why
	if !j.moving() {
		m.finished++
	}
	switch state {
	case StateApplying, StateNeeds:
		if j.task == nil && m.opts.Tasks != nil {
			s, _ := find(j.id)
			action := "set"
			if j.undo {
				action = "undo"
			}
			j.task = m.opts.Tasks.Begin(j.ctx, action, "server", s.name)
		}
	case StateDone, StateFailed, StateSkipped, StateUndone:
		if state == StateUndone {
			if err := Forget(m.opts.Before, []string{j.id}); err != nil {
				slog.Warn("server setup", "err", err)
			}
		}
		if j.task != nil {
			j.task.End(map[string]string{StateDone: tasklog.StateDone, StateUndone: tasklog.StateDone, StateFailed: tasklog.StateFailed, StateSkipped: tasklog.StateCanceled}[state], why)
			j.task = nil
		}
	}
}

// next returns the waiting changes of the first way that has any. When there
// are none, running ends in the same moment, so Apply starts a new loop.
func (m *Manager) next() (way, []*job) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range []way{automatic, password, byHand} {
		var jobs []*job
		for _, s := range specs {
			if j := m.jobs[s.id]; s.way == w && j != nil && (j.state == StateWaiting || j.state == StateNeeds) {
				jobs = append(jobs, j)
			}
		}
		if len(jobs) > 0 {
			if w == automatic {
				jobs = jobs[:1]
				m.setLocked(jobs[0], StateApplying, "")
			}
			return w, jobs
		}
	}
	m.running = false
	return 0, nil
}

func (m *Manager) run() {
	defer m.wg.Done()
	opened := "" // place in System Settings
	for m.ctx.Err() == nil {
		w, jobs := m.next()
		if len(jobs) == 0 {
			return
		}
		switch w {
		case automatic:
			m.finish(jobs, m.opts.System.Change(m.ctx, Change{jobs[0].id, jobs[0].value}))
		case password:
			m.askPassword(jobs)
		case byHand:
			opened = m.waitForUser(jobs[0], opened)
		}
	}
}

const refused = "macOS did not accept the change."

// finish looks at the Mac for the result, so "done" is never only assumed.
func (m *Manager) finish(jobs []*job, err error) {
	for try := 0; ; try++ {
		facts := m.read(true)
		last := err != nil || try == 3 || m.ctx.Err() != nil // macOS may need a moment
		left := false
		m.mu.Lock()
		for _, j := range jobs {
			switch {
			case !j.moving():
			case j.reached(facts):
				m.reachedLocked(j)
			case last:
				why := refused
				if err != nil {
					why = strings.ToUpper(err.Error()[:1]) + err.Error()[1:] + "."
				}
				slog.Warn("server setup", "item", j.id, "err", why)
				m.setLocked(j, StateFailed, why)
			default:
				left = true
			}
		}
		m.mu.Unlock()
		if !left {
			return
		}
		sleep(m.ctx, m.opts.Poll)
	}
}

func (m *Manager) askPassword(jobs []*job) {
	var list []Change
	for _, j := range jobs {
		list = append(list, Change{j.id, j.value})
	}
	ctx, cancel := context.WithCancel(m.ctx)
	defer cancel()
	m.mu.Lock()
	m.closeWindow, m.window = cancel, jobs
	m.mu.Unlock()
	// Someone may run the command in a terminal instead.
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		for sleep(ctx, m.opts.Poll); ctx.Err() == nil; sleep(ctx, m.opts.Poll) {
			if facts := m.read(false); !slices.ContainsFunc(jobs, func(j *job) bool { return !j.reached(facts) }) {
				sleep(ctx, 3*m.opts.Poll) // the script may still be at work
				cancel()
			}
		}
	}()
	err := m.opts.System.Admin(ctx, list)
	if ctx.Err() != nil {
		err = nil // the state of the Mac decides
	}
	cancel()
	<-watched
	m.mu.Lock()
	m.closeWindow, m.window = nil, nil
	for _, j := range jobs {
		if j.moving() {
			m.setLocked(j, StateApplying, "")
		}
	}
	m.mu.Unlock()
	m.finish(jobs, err)
}

// waitForUser waits a moment for the switch of an item that only the user can
// touch. The loop comes back to it, and does other work in between.
func (m *Manager) waitForUser(j *job, opened string) string {
	facts := m.read(false)
	place := j.id
	if j.id == "auto" && facts.FileVault {
		place = "filevault" // it does not work with the disk encrypted
	}
	m.mu.Lock()
	switch {
	case !j.moving(): // skipped just now
	case j.reached(facts):
		m.reachedLocked(j)
	case j.state != StateNeeds:
		m.setLocked(j, StateNeeds, "")
		opened = ""
	}
	needs := j.state == StateNeeds
	m.mu.Unlock()
	if !needs {
		return opened
	}
	if opened != place {
		if err := m.opts.System.Open(m.ctx, place); err != nil && m.ctx.Err() == nil {
			slog.Warn("open System Settings", "place", place, "err", err)
			m.mu.Lock()
			if j.state == StateNeeds {
				j.why = "MacHarbor could not open System Settings. Open it there yourself."
			}
			m.mu.Unlock()
		}
	}
	sleep(m.ctx, 3*m.opts.Poll) // it can take hours
	return place
}

// WaitPassword returns when no password window is open, and tells whether it
// had to wait.
func (m *Manager) WaitPassword(ctx context.Context) (waited bool) {
	for ; ctx.Err() == nil && m.NeedsPassword(); waited = true {
		sleep(ctx, m.opts.Poll)
	}
	return waited
}

// NeedsPassword tells whether a change waits for the Mac password.
func (m *Manager) NeedsPassword() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.ContainsFunc(specs, func(s spec) bool {
		j := m.jobs[s.id]
		return s.way == password && j != nil && j.moving()
	})
}

// Close stops all changes and waits for them.
func (m *Manager) Close() {
	m.mu.Lock()
	m.cancel()
	for _, s := range specs {
		if j := m.jobs[s.id]; j != nil && j.moving() {
			m.setLocked(j, StateSkipped, "")
		}
	}
	m.mu.Unlock()
	m.wg.Wait()
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}
