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
}

var specs = []spec{
	{"sleep", "Never sleep", password},
	{"power", "Start again after a power failure", password},
	{"plug", "Start when power is connected", password},
	{"saver", "Screen saver off", automatic},
	{"updates", "macOS updates wait for you", password},
	{"ssh", "SSH", password},
	{"share", "Screen Sharing", byHand},
	{"auto", "Log in automatically after a restart", byHand},
	{"apps", "OrbStack and Tailscale start at login", automatic},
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

// System is the Mac; tests replace it.
type System struct {
	Read func(ctx context.Context) Facts
	// Change sets an automatic item.
	Change func(ctx context.Context, id string) error
	// Admin sets items as root and asks for the Mac password on its screen.
	Admin func(ctx context.Context, ids []string) error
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
	ctx        context.Context // tells the task log who asked
	task       *tasklog.Handle
}

func (j *job) moving() bool {
	return j.state == StateWaiting || j.state == StateApplying || j.state == StateNeeds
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
	var todo []string
	for _, s := range specs {
		it := Item{ID: s.id, State: StateOff}
		j := m.jobs[s.id]
		switch why := facts.Unavailable[s.id]; {
		case why != "":
			it.State, it.Why = StateUnavailable, why
		case facts.Set[s.id] && j != nil && j.state == StateNeeds:
			it.State = StateDone
		case j != nil && (j.moving() || !facts.Set[s.id] && j.state != StateDone):
			it.State, it.Why = j.state, j.why
		case facts.Set[s.id] && j != nil:
			it.State = StateDone
		case facts.Set[s.id]:
			it.State = StateSet
		}
		if s.way == password && (it.State == StateFailed || j != nil && j.moving()) {
			todo = append(todo, s.id)
		}
		v.Items = append(v.Items, it)
	}
	if len(todo) > 0 {
		v.Command = Command(m.opts.Exe, todo)
	}
	return v
}

// Command is what the user can type in a terminal to change ids.
func Command(exe string, ids []string) string {
	if strings.ContainsFunc(exe, func(r rune) bool { return !strings.ContainsRune("/._-+", r) && !isPlain(r) }) {
		exe = "'" + strings.ReplaceAll(exe, "'", `'\''`) + "'"
	}
	return exe + " server apply " + strings.Join(ids, " ")
}

func isPlain(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

// Apply starts to change items. What is set already or on its way is left alone.
func (m *Manager) Apply(ctx context.Context, ids []string) error {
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
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return errors.New("MacHarbor is stopping")
	}
	var todo []string
	for _, id := range ids {
		switch j := m.jobs[id]; {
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
		m.jobs[id] = &job{id: id, ctx: context.WithoutCancel(ctx), state: StateWaiting}
	}
	if !m.running {
		m.running = true
		m.wg.Add(1)
		go m.run()
	}
	return nil
}

// Remember stores the values of items from before MacHarbor changed them. An
// older value stays: it is the one of the user.
func Remember(path string, facts Facts, ids []string) error {
	before := map[string]string{}
	raw, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(raw, &before)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read the settings from before: %w", err)
	}
	for _, id := range ids {
		if value, known := facts.Before[id]; known {
			if _, ok := before[id]; !ok {
				before[id] = value
			}
		}
	}
	if raw, err = json.MarshalIndent(before, "", "  "); err != nil {
		return err
	}
	return auth.WriteFileAtomic(path, append(raw, '\n'))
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

func (m *Manager) setLocked(j *job, state, why string) {
	j.state, j.why = state, why
	switch state {
	case StateApplying, StateNeeds:
		if j.task == nil && m.opts.Tasks != nil {
			s, _ := find(j.id)
			j.task = m.opts.Tasks.Begin(j.ctx, "set", "server", s.name)
		}
	case StateDone, StateFailed, StateSkipped:
		if j.task != nil {
			j.task.End(map[string]string{StateDone: tasklog.StateDone, StateFailed: tasklog.StateFailed, StateSkipped: tasklog.StateCanceled}[state], why)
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
			m.finish(jobs, m.opts.System.Change(m.ctx, jobs[0].id))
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
			case facts.Set[j.id]:
				m.setLocked(j, StateDone, "")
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
	var ids []string
	for _, j := range jobs {
		ids = append(ids, j.id)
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
			if facts := m.read(false); !slices.ContainsFunc(ids, func(id string) bool { return !facts.Set[id] }) {
				sleep(ctx, 3*m.opts.Poll) // the script may still be at work
				cancel()
			}
		}
	}()
	err := m.opts.System.Admin(ctx, ids)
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
	case facts.Set[j.id]:
		m.setLocked(j, StateDone, "")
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
	for ; ctx.Err() == nil; waited = true {
		m.mu.Lock()
		busy := slices.ContainsFunc(specs, func(s spec) bool {
			j := m.jobs[s.id]
			return s.way == password && j != nil && j.moving()
		})
		m.mu.Unlock()
		if !busy {
			break
		}
		sleep(ctx, m.opts.Poll)
	}
	return waited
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
