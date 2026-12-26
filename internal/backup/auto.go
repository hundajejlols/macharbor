package backup

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

// Auto is the user's choice of the daily run.
type Auto struct {
	Enabled bool   `json:"enabled"`
	Time    string `json:"time"` // "03:00", in the Mac's time zone
	Keep    int    `json:"keep"` // automatic backups of each object that stay
}

const (
	clock   = "15:04"
	maxKeep = 365
)

var defaultAuto = Auto{Time: "03:00", Keep: 7}

// autoReserve is the space that automatic backups leave free: they must not
// fill the Mac's disk while nobody looks.
var autoReserve int64 = 5 << 30

// engineWait is how long a run waits for OrbStack when there are VMs to back up.
const engineWait = 30 * time.Minute

// AutoRun is how a daily run went.
type AutoRun struct {
	Started  time.Time     `json:"started"`
	Finished *time.Time    `json:"finished"` // nil: running, or interrupted
	Canceled bool          `json:"canceled"`
	Done     int           `json:"done"`
	Problems []AutoProblem `json:"problems"`
}

// AutoProblem is an object that was not backed up, or something to know about
// one that was.
type AutoProblem struct {
	Kind    string `json:"kind"` // as in Plan; "" when not known
	Name    string `json:"name"`
	Error   string `json:"error"`
	Outcome string `json:"outcome"` // "" in runs saved by 0.3.0
}

// Outcomes of an object with a problem.
const (
	OutcomeMissed   = "missed"   // not backed up
	OutcomeBackedUp = "backedUp" // backed up, with a remark
)

// AutoStatus is what the Backups page shows about the daily run.
type AutoStatus struct {
	Auto
	Next    *time.Time `json:"next"` // nil: off
	Running bool       `json:"running"`
	Problem string     `json:"problem"` // why a due run waits
	Last    *AutoRun   `json:"last"`
}

func (m *Manager) autoLocked() Auto {
	if m.settings.Auto == nil {
		return defaultAuto
	}
	return *m.settings.Auto
}

func (m *Manager) autoStatusLocked() AutoStatus {
	s := AutoStatus{Auto: m.autoLocked(), Running: m.autoRunning, Problem: m.autoProblem}
	if s.Enabled {
		next := slot(s.Time, m.o.Now(), 1)
		s.Next = &next
	}
	if r := m.settings.AutoRun; r != nil {
		last := *r
		last.Problems = append([]AutoProblem{}, r.Problems...)
		s.Last = &last
	}
	return s
}

// slot returns the last time of day at not after now, or that of a later day.
func slot(at string, now time.Time, days int) time.Time {
	c, _ := time.Parse(clock, at) // checked by SetAuto
	day := func(n int) time.Time {
		return time.Date(now.Year(), now.Month(), now.Day()+n, c.Hour(), c.Minute(), 0, 0, now.Location())
	}
	if day(0).After(now) {
		days--
	}
	return day(days)
}

// SetAuto turns the daily run on or off. It does not start one that would have
// been due before.
func (m *Manager) SetAuto(a Auto) error {
	if _, err := time.Parse(clock, a.Time); err != nil || len(a.Time) != len(clock) {
		return engine.Invalid("enter the time as hours and minutes, for example 03:00")
	}
	if a.Keep < 1 || a.Keep > maxKeep {
		return engine.Invalid("the number of backups to keep must be between 1 and 365")
	}
	now := m.o.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	next, old := m.settings, m.autoLocked()
	next.Auto = &a
	if !old.Enabled || old.Time != a.Time {
		next.AutoSince = now
	}
	if err := writeJSON(m.settingsPath(), next); err != nil {
		return err
	}
	m.settings, m.autoProblem = next, ""
	return nil
}

// RunAuto starts the daily run when it is due, until ctx ends. A run missed
// while the Mac slept or was off starts at the next look.
func (m *Manager) RunAuto(ctx context.Context, every time.Duration) {
	for ctx.Err() == nil {
		m.tick(ctx)
		select {
		case <-ctx.Done():
		case <-time.After(every):
		}
	}
}

// tick does the daily run if it is due.
func (m *Manager) tick(ctx context.Context) {
	now := m.o.Now()
	m.mu.Lock()
	a := m.autoLocked()
	due := a.Enabled && slot(a.Time, now, 0).After(m.settings.AutoSince) && !m.closing
	m.mu.Unlock()
	if !due {
		return
	}
	ids, err := m.runningObjects(ctx)
	vms := m.runningVMs(ctx)
	missing := err
	if err != nil && len(vms) > 0 && m.waitedForEngine(now) {
		err = nil
	}
	if err == nil {
		_, err = m.folder()
	}
	if ctx.Err() != nil {
		return
	}
	m.mu.Lock()
	if err != nil { // try again at the next look
		msg := userMessage(err)
		if msg != m.autoProblem {
			slog.Warn("the daily backup waits", "err", err)
		}
		m.autoProblem = msg
		m.mu.Unlock()
		return
	}
	m.autoProblem, m.autoRunning, m.waitSince = "", true, time.Time{}
	m.settings.AutoSince = now
	m.mu.Unlock()
	run := AutoRun{Started: now, Problems: []AutoProblem{}}
	if missing != nil {
		run.Problems = append(run.Problems, AutoProblem{Name: "OrbStack", Error: userMessage(missing), Outcome: OutcomeMissed})
	}
	m.saveRun(run)
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.autoRunning = false
	}()
	ids = append(ids, vms...)
	slog.Info("daily backup started", "objects", len(ids))
	for _, id := range ids {
		kind, job, ok := m.autoBackup(ctx, id, a.Keep)
		if ctx.Err() != nil || m.isClosing() {
			return // interrupted: the run stays without an end
		}
		switch {
		case !ok:
		case job.State == JobDone:
			run.Done++
			for _, n := range job.Notes {
				run.Problems = append(run.Problems, AutoProblem{Kind: kind, Name: job.Name, Error: n, Outcome: OutcomeBackedUp})
			}
		case job.State == JobFailed:
			run.Problems = append(run.Problems, AutoProblem{Kind: kind, Name: job.Name, Error: job.Error, Outcome: OutcomeMissed})
		default:
			run.Canceled = true
		}
		if run.Canceled {
			break
		}
	}
	end := m.o.Now()
	run.Finished = &end
	m.saveRun(run)
	slog.Info("daily backup finished", "done", run.Done, "problems", len(run.Problems), "canceled", run.Canceled)
}

func (m *Manager) isClosing() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closing
}

func (m *Manager) saveRun(r AutoRun) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settings.AutoRun = &r
	if err := writeJSON(m.settingsPath(), m.settings); err != nil {
		slog.Error("backup: save the daily run", "err", err)
	}
}

// runningObjects lists one workload ID for each running container, Compose
// project and machine. What does not run does not change.
func (m *Manager) runningObjects(ctx context.Context) ([]string, error) {
	if m.o.HasOrbStack != nil && !m.o.HasOrbStack() {
		return nil, nil
	}
	rows, err := m.o.Docker.Containers(ctx)
	if err != nil {
		return nil, err
	}
	machines, err := m.o.Machines.List(ctx)
	if err != nil {
		return nil, err
	}
	var ids []string
	projects := map[string]bool{}
	for _, c := range rows {
		project := c.Labels[composeProject]
		if c.State != "running" || c.Labels[InternalLabel] == "true" || isOneoff(c) || projects[project] {
			continue
		}
		if project != "" {
			projects[project] = true
		}
		ids = append(ids, containerPrefix+c.ID)
	}
	for _, w := range machines {
		if w.State == engine.StateRunning {
			ids = append(ids, w.ID)
		}
	}
	return ids, nil
}

// runningVMs lists the workload IDs of running VMs. An engine that does not
// answer is not installed, or has none.
func (m *Manager) runningVMs(ctx context.Context) []string {
	var ids []string
	for _, a := range m.o.VMs {
		list, err := a.List(ctx)
		if err != nil {
			slog.Debug("daily backup: list VMs", "engine", a.Name(), "err", err)
			continue
		}
		for _, w := range list {
			if w.State == engine.StateRunning {
				ids = append(ids, w.ID)
			}
		}
	}
	return ids
}

// waitedForEngine reports whether a due run waited long enough for OrbStack,
// which may still be starting, to go on with the VMs alone.
func (m *Manager) waitedForEngine(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.waitSince.IsZero() {
		m.waitSince = now
	}
	return now.Sub(m.waitSince) >= engineWait
}

// autoBackup backs up one object and waits for the end. ok is false when there
// is nothing to report: the object is gone, or stopping would delete it.
func (m *Manager) autoBackup(ctx context.Context, id string, keep int) (kind string, job Job, ok bool) {
	plan, err := m.Plan(ctx, id)
	if errors.Is(err, engine.ErrNotFound) || errors.As(err, new(oneShot)) {
		return "", Job{}, false
	}
	failed := func(err error) (string, Job, bool) {
		name := plan.Name
		if name == "" {
			name = id
		}
		slog.Error("daily backup", "name", name, "err", err)
		if ctx.Err() != nil || m.isClosing() {
			return plan.Kind, Job{}, false
		}
		m.o.Tasks.Begin(ctx, "backup", logKind(plan.Kind), name).End(tasklog.StateFailed, userMessage(err))
		return plan.Kind, Job{Name: name, State: JobFailed, Error: userMessage(err)}, true
	}
	if err != nil {
		return failed(err)
	}
	var include []string
	for _, f := range plan.Folders {
		if f.Selected {
			include = append(include, f.Path)
		}
	}
	for {
		ended, err := m.startBackup(ctx, id, include, TriggerAuto, keep)
		if errors.Is(err, errBusy) { // the user's own job goes first
			select {
			case <-ctx.Done():
				return plan.Kind, Job{}, false
			case <-time.After(time.Second):
				continue
			}
		}
		if err != nil {
			return failed(err)
		}
		select {
		case job = <-ended:
		case <-ctx.Done():
			_ = m.Cancel()
			job = <-ended
		}
		return plan.Kind, job, true
	}
}

// prune deletes the oldest automatic backups of tg beyond keep. It runs inside
// the job, so no restore reads them.
func (t *task) prune(tg target, keep int) {
	mine := slices.DeleteFunc(listBackups(t.folder), func(b Manifest) bool {
		return b.Trigger != TriggerAuto || b.Kind != tg.kind || b.Name != tg.name
	})
	for i := keep; i < len(mine); i++ { // newest first
		if err := os.RemoveAll(filepath.Join(t.folder, mine[i].ID)); err != nil {
			t.note("The old backup " + mine[i].ID + " could not be deleted: " + pathReason(err))
		}
	}
}
