// Package tasklog remembers what MacHarbor did and does: the task log at the
// bottom of the panel.
package tasklog

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/hundajejlols/macharbor/internal/auth"
)

// Task states.
const (
	StateRunning  = "running"
	StateDone     = "done"
	StateFailed   = "failed"
	StateCanceled = "canceled"
)

const (
	keep    = 500
	maxText = 2000 // characters of an error or a note

	interrupted = "MacHarbor was stopped before this ended."
)

// Entry is one task.
type Entry struct {
	ID      int64      `json:"id"`
	Action  string     `json:"action"`
	Kind    string     `json:"kind"`
	Name    string     `json:"name"`
	User    string     `json:"user"` // "": MacHarbor itself
	State   string     `json:"state"`
	Step    string     `json:"step,omitempty"`
	Percent *int       `json:"percent,omitempty"` // nil: not known
	Error   string     `json:"error,omitempty"`
	Notes   []string   `json:"notes,omitempty"`
	Start   time.Time  `json:"start"`
	End     *time.Time `json:"end,omitempty"` // nil: running, or interrupted

	rev int64 // of its last change
}

// Changes is what happened to the log since a revision.
type Changes struct {
	Reset bool    `json:"reset"` // Tasks is the whole log
	Tasks []Entry `json:"tasks"` // oldest first
	Rev   int64   `json:"-"`
}

// Log holds the last tasks. A nil Log records nothing.
type Log struct {
	path string // "": only in memory
	max  int

	mu       sync.Mutex
	tasks    []*Entry // oldest first
	nextID   int64
	rev      int64
	dropped  int64 // revision of the last Drop
	watchers map[chan struct{}]bool
}

// Open reads the log at path. The log is not worth a panel that does not
// start: if the file cannot be read, the log begins empty.
func Open(path string) *Log {
	l := &Log{path: path, max: keep, nextID: 1, watchers: map[chan struct{}]bool{}}
	if path == "" {
		return l
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return l
	}
	var tasks []*Entry
	if err == nil {
		err = json.Unmarshal(raw, &tasks)
	}
	if err != nil {
		slog.Warn("task log: starting empty", "err", err)
		return l
	}
	for _, e := range tasks {
		if e == nil {
			continue
		}
		if e.State == StateRunning {
			e.State, e.Error = StateFailed, interrupted
		}
		l.rev++
		e.rev = l.rev
		l.tasks = append(l.tasks, e)
		l.nextID = max(l.nextID, e.ID+1)
	}
	return l
}

type userKey struct{}

// WithUser names the panel user on whose behalf the work of ctx is done.
func WithUser(ctx context.Context, user string) context.Context {
	return context.WithValue(ctx, userKey{}, user)
}

// Handle is a running task. A nil Handle does nothing.
type Handle struct {
	l *Log
	e *Entry
}

// Begin records that work began, for the user of ctx or for MacHarbor itself.
func (l *Log) Begin(ctx context.Context, action, kind, name string) *Handle {
	if l == nil {
		return nil
	}
	user, _ := ctx.Value(userKey{}).(string)
	l.mu.Lock()
	defer l.mu.Unlock()
	e := &Entry{ID: l.nextID, Action: action, Kind: kind, Name: name, User: user, State: StateRunning, Start: time.Now().UTC()}
	l.nextID++
	l.tasks = append(l.tasks, e)
	for i := 0; len(l.tasks) > l.max && i < len(l.tasks); { // the oldest that ended
		if l.tasks[i].State == StateRunning {
			i++
			continue
		}
		l.tasks = slices.Delete(l.tasks, i, i+1)
	}
	l.changedLocked(e)
	l.saveLocked()
	return &Handle{l: l, e: e}
}

// Progress tells how far the task is; percent < 0 means not known.
func (h *Handle) Progress(step string, percent int) {
	if h == nil {
		return
	}
	h.l.mu.Lock()
	defer h.l.mu.Unlock()
	was := -1
	if h.e.Percent != nil {
		was = *h.e.Percent
	}
	percent = min(max(percent, -1), 100)
	if h.e.State != StateRunning || h.e.Step == step && was == percent {
		return
	}
	h.e.Step, h.e.Percent = step, nil
	if percent >= 0 {
		h.e.Percent = &percent
	}
	h.l.changedLocked(h.e)
}

// End records how the task ended. Only the first call counts.
func (h *Handle) End(state, errText string, notes ...string) {
	if h == nil {
		return
	}
	h.l.mu.Lock()
	defer h.l.mu.Unlock()
	e := h.e
	if e.State != StateRunning {
		return
	}
	now := time.Now().UTC()
	e.State, e.Error, e.End, e.Step, e.Percent = state, cut(errText), &now, "", nil
	for _, n := range notes {
		e.Notes = append(e.Notes, cut(n))
	}
	h.l.changedLocked(e)
	h.l.saveLocked()
}

// Drop forgets the task: it was refused before anything was done.
func (h *Handle) Drop() {
	if h == nil {
		return
	}
	h.l.mu.Lock()
	defer h.l.mu.Unlock()
	h.e.State = StateCanceled // ended for good
	h.l.tasks = slices.DeleteFunc(h.l.tasks, func(e *Entry) bool { return e == h.e })
	h.l.changedLocked(h.e)
	h.l.dropped = h.l.rev
	h.l.saveLocked()
}

func cut(s string) string {
	if r := []rune(s); len(r) > maxText {
		return string(r[:maxText]) + "…"
	}
	return s
}

// Since returns the tasks that changed after revision rev; 0 is the whole log.
func (l *Log) Since(rev int64) Changes {
	l.mu.Lock()
	defer l.mu.Unlock()
	c := Changes{Reset: rev == 0 || rev < l.dropped, Tasks: []Entry{}, Rev: l.rev}
	for _, e := range l.tasks {
		if c.Reset || e.rev > rev {
			c.Tasks = append(c.Tasks, *e)
		}
	}
	return c
}

// Watch returns a channel that gets a value after changes, and a function that
// ends it. Changes while nobody reads count as one.
func (l *Log) Watch() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.watchers[ch] = true
	return ch, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.watchers, ch)
	}
}

func (l *Log) changedLocked(e *Entry) {
	l.rev++
	e.rev = l.rev
	for ch := range l.watchers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (l *Log) saveLocked() {
	if l.path == "" {
		return
	}
	raw, err := json.Marshal(l.tasks)
	if err == nil {
		err = auth.WriteFileAtomic(l.path, append(raw, '\n'))
	}
	if err != nil {
		slog.Warn("task log: not saved", "err", err)
	}
}
