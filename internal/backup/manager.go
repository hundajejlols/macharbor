package backup

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/dockerapi"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

// InternalLabel marks containers that MacHarbor creates for itself; the panel
// does not show them.
const InternalLabel = "macharbor.internal"

// Docker is the part of the engine that backups need (dockerapi.Client).
type Docker interface {
	Containers(ctx context.Context) ([]dockerapi.Container, error)
	Inspect(ctx context.Context, id string) ([]byte, error)
	Create(ctx context.Context, name string, body any) (string, error)
	Start(ctx context.Context, id string) error
	Stop(ctx context.Context, id string) error
	Remove(ctx context.Context, id string) error
	RemoveWithVolumes(ctx context.Context, id string) error
	Changes(ctx context.Context, id string) ([]string, error)
	Export(ctx context.Context, id string) (io.ReadCloser, error)
	Archive(ctx context.Context, id, path string) (io.ReadCloser, error)
	PutArchive(ctx context.Context, id, path string, tar io.Reader) error
	VolumeSizes(ctx context.Context) (map[string]int64, error)
	Volume(ctx context.Context, name string) (dockerapi.Volume, error)
	CreateVolume(ctx context.Context, v dockerapi.Volume) error
	RemoveVolume(ctx context.Context, name string) error
	Network(ctx context.Context, name string) (dockerapi.Network, error)
	CreateNetwork(ctx context.Context, n dockerapi.Network) error
	RemoveNetwork(ctx context.Context, name string) error
	Image(ctx context.Context, ref string) (dockerapi.Image, error)
	SaveImage(ctx context.Context, ref string) (io.ReadCloser, error)
	LoadImage(ctx context.Context, tar io.Reader) error
	PullImage(ctx context.Context, ref string) error
	TagImage(ctx context.Context, src, ref string) error
	Pullable(ctx context.Context, ref string) bool
}

// Machines is what backups need from the Linux machines (orbstack.Machines).
type Machines interface {
	List(ctx context.Context) ([]engine.Workload, error)
	Export(ctx context.Context, name, file string) error
	Import(ctx context.Context, file, name string) error
	Rename(ctx context.Context, from, to string) error
	Remove(ctx context.Context, name string) error
	Start(ctx context.Context, name string) error
	Size(ctx context.Context, name string) int64 // 0: not known
}

// Options configures a Manager.
type Options struct {
	Docker        Docker
	Machines      Machines
	VMs           []engine.VMArchiver
	HasOrbStack   func() bool // whether it is installed; nil: yes
	DataDir       string      // for the settings and the journal
	DefaultFolder string
	ComposeDir    string // where MacHarbor keeps its Compose files
	Home          string
	Version       string
	Now           func() time.Time
	Tasks         *tasklog.Log // records the jobs; nil: not recorded
}

// Job states.
const (
	JobRunning  = "running"
	JobDone     = "done"
	JobFailed   = "failed"
	JobCanceled = "canceled"
)

// Job is the running or the last job.
type Job struct {
	Action    string   `json:"action"` // backup, copy or replace
	Name      string   `json:"name"`
	State     string   `json:"state"`
	Step      string   `json:"step"`
	Done      int64    `json:"done"`  // bytes
	Total     int64    `json:"total"` // 0: not known
	CanCancel bool     `json:"canCancel"`
	Error     string   `json:"error"`
	Notes     []string `json:"notes"`
	Result    string   `json:"result"` // the backup, or the name of the restored object
	Seq       int      `json:"seq"`    // tells one job from the next
}

// Status is what the Backups page shows.
type Status struct {
	Folder    string
	Available bool
	Error     string // why the folder cannot be used
	FreeBytes int64
	SameDisk  bool // as the Mac's own data
	Auto      AutoStatus
	Backups   []Manifest
	Job       *Job
}

// Manager runs one job at a time.
type Manager struct {
	o        Options
	mu       sync.Mutex
	settings settings
	job      *Job
	task     *tasklog.Handle    // of the running job
	cancel   context.CancelFunc // of the running job
	blocked  map[string]bool    // workload IDs of the running job
	closing  bool
	journal  *journal // an interrupted job that Recover has to finish
	jobs     sync.WaitGroup

	autoRunning bool
	autoProblem string    // why a due run cannot start
	waitSince   time.Time // when a due run began to wait for OrbStack

	shutdownLimit time.Duration // for a VM to shut down before its backup
	offWait       time.Duration // for a VM that did not, before it is started again
	offPoll       time.Duration
	failSave      func(journal) error // for tests

	access     access
	folderWait time.Duration // for the backup folder, while the browser waits
	stepWait   time.Duration // before a job says that it waits for the user
	askWait    time.Duration // for the user's answer to macOS
}

// journal is kept on disk while a job has something to undo.
type journal struct {
	Action  string   `json:"action"`
	Kind    string   `json:"kind,omitempty"` // "" in journals up to 0.5.0
	Name    string   `json:"name"`
	VM      string   `json:"vm,omitempty"`      // workload ID of a VM to start again
	Staging string   `json:"staging,omitempty"` // VM that is being restored
	Clone   string   `json:"clone,omitempty"`   // temporary copy of its files
	Stopped []string `json:"stopped,omitempty"` // container IDs to start again
	Partial string   `json:"partial,omitempty"` // unfinished backup
	Folder  string   `json:"folder,omitempty"`  // that holds it
	Aside   []aside  `json:"aside,omitempty"`   // folders moved out of the way
	Done    bool     `json:"done,omitempty"`    // the folders aside are not needed any more
	Before  string   `json:"before,omitempty"`  // backup of the state before a restore
	Machine string   `json:"machine,omitempty"` // temporary import
}

type aside struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// New reads the settings and an unfinished job, if any.
func New(o Options) (*Manager, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	m := &Manager{o: o, shutdownLimit: defaultShutdownLimit, offWait: cleanupTime, offPoll: defaultOffPoll,
		access: access{look: look}, folderWait: defaultFolderWait, stepWait: defaultStepWait, askWait: defaultAskWait}
	if err := readJSON(m.settingsPath(), &m.settings); err != nil {
		return nil, err
	}
	var j journal
	if err := readJSON(m.journalPath(), &j); err != nil {
		return nil, err
	}
	if j.Action != "" {
		m.journal = &j
		if isVM(j.Kind) { // now, before VMs start with the Mac
			finishAside(j)
		}
	}
	return m, nil
}

func readJSON(path string, v any) error {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

func writeJSON(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return auth.WriteFileAtomic(path, append(raw, '\n'))
}

func (m *Manager) settingsPath() string { return filepath.Join(m.o.DataDir, "backups.json") }
func (m *Manager) journalPath() string  { return filepath.Join(m.o.DataDir, "backup-job.json") }

func (m *Manager) saveJournal(j journal) error {
	if m.failSave != nil {
		if err := m.failSave(j); err != nil {
			return err
		}
	}
	return writeJSON(m.journalPath(), j)
}

func (m *Manager) clearJournal() {
	if err := os.Remove(m.journalPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Error("backup: remove the journal", "err", err)
	}
}

// Status describes the folder, its backups and the running or last job.
func (m *Manager) Status(ctx context.Context) Status {
	folder, err := m.folder()
	if err == nil {
		err = m.access.check(ctx, folder, m.folderWait)
	}
	s := Status{Folder: folder, Available: err == nil, Backups: []Manifest{}}
	if err != nil {
		s.Error = userMessage(err)
	} else {
		disk := folder
		if _, err := os.Stat(folder); errors.Is(err, os.ErrNotExist) {
			disk = filepath.Dir(folder)
		}
		s.FreeBytes = freeBytes(disk)
		s.SameDisk = sameDisk(disk, m.o.Home)
		s.Backups = listBackups(folder)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job != nil {
		j := *m.job
		j.Notes = append([]string{}, j.Notes...)
		s.Job = &j
	}
	s.Auto = m.autoStatusLocked()
	return s
}

// Running reports whether a job or the daily run is under way.
func (m *Manager) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runningLocked() || m.autoRunning
}

func (m *Manager) runningLocked() bool { return m.job != nil && m.job.State == JobRunning }

// Blocks reports whether the running job works on the object id, so that it
// must not be started, stopped or deleted now.
func (m *Manager) Blocks(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runningLocked() && m.blocked[id] || m.journal != nil && id != "" && m.journal.VM == id
}

// Wait returns when no job is running.
func (m *Manager) Wait() { m.jobs.Wait() }

// Cancel stops the running job, if it can be stopped.
func (m *Manager) Cancel() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.runningLocked() || !m.job.CanCancel {
		return engine.Conflict("Nothing that can be canceled is running")
	}
	m.cancel()
	return nil
}

// Close ends the running job, which starts stopped apps again, and waits for
// it up to limit.
func (m *Manager) Close(limit time.Duration) {
	m.mu.Lock()
	m.closing = true
	if m.runningLocked() {
		m.cancel()
	}
	m.mu.Unlock()
	done := make(chan struct{})
	go func() { m.jobs.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(limit):
		slog.Warn("backup: still busy at shutdown; the next start finishes the job")
	}
}

// Delete removes a backup.
func (m *Manager) Delete(id string) error {
	folder, err := m.folder()
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runningLocked() {
		return errBusy
	}
	if _, err := readManifest(folder, id); err != nil {
		return engine.ErrNotFound
	}
	return os.RemoveAll(filepath.Join(folder, id))
}

var errBusy = engine.Conflict("Another backup or restore is running. Wait until it ends.")

// task is the running job as seen by the code that does the work.
type task struct {
	m      *Manager
	folder string
	j      journal
	// restart starts what a backup left stopped for the restore after it.
	restart func()
}

// begin reserves the one job slot. The job outlives ctx, which only names the
// user.
func (m *Manager) begin(ctx context.Context, j Job) (*task, context.Context, error) {
	folder, err := m.folder()
	if err != nil {
		return nil, nil, err
	}
	if err := m.access.check(ctx, folder, m.folderWait); err != nil {
		return nil, nil, err
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, nil, engine.Conflict("The backup folder cannot be created: " + pathReason(err))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.closing:
		return nil, nil, engine.Conflict("The server is shutting down")
	case m.journal != nil:
		return nil, nil, engine.Conflict("MacHarbor is still finishing an interrupted backup or restore. Try again in a moment.")
	case m.runningLocked():
		return nil, nil, errBusy
	}
	j.State, j.Seq, j.Notes = JobRunning, 1, []string{}
	if m.job != nil {
		j.Seq = m.job.Seq + 1
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	m.job, m.cancel, m.blocked = &j, cancel, map[string]bool{}
	return &task{m: m, folder: folder, j: journal{Action: j.Action, Name: j.Name, Folder: folder}}, ctx, nil
}

// abandon gives the slot back when the job never started; last is the job
// shown before.
func (m *Manager) abandon(last *Job) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancel()
	m.job, m.blocked = last, nil
}

func (m *Manager) lastJob() *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.job
}

// run does the work in the background and records how it ended, also in the
// returned channel.
func (m *Manager) run(t *task, ctx context.Context, work func() (result string, err error)) <-chan Job {
	ended := make(chan Job, 1)
	m.mu.Lock()
	m.task = m.o.Tasks.Begin(ctx, m.job.Action, logKind(t.j.Kind), m.job.Name)
	m.progressLocked()
	m.mu.Unlock()
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		result, err := work()
		m.mu.Lock()
		defer m.mu.Unlock()
		canceled := ctx.Err() != nil
		m.cancel()
		j := m.job
		j.Step, j.CanCancel, m.blocked = "", false, nil
		switch {
		case err == nil:
			j.State, j.Result = JobDone, result
			slog.Info("backup job finished", "action", j.Action, "name", j.Name, "result", result)
		case canceled:
			j.State = JobCanceled
			slog.Info("backup job canceled", "action", j.Action, "name", j.Name)
		default:
			j.State, j.Error = JobFailed, userMessage(err)
			slog.Error("backup job failed", "action", j.Action, "name", j.Name, "err", err)
		}
		cutOff := m.closing && err != nil && t.j.Before != "" // a restore, not canceled by the user
		if cutOff {
			m.task.End(tasklog.StateFailed, userMessage(err), j.Notes...)
		} else {
			m.task.End(j.State, j.Error, j.Notes...)
		}
		ended <- *j
		if cutOff {
			// Nobody can read the message any more; repeat it after the start.
			_ = m.saveJournal(journal{Action: t.j.Action, Name: t.j.Name, Before: t.j.Before})
			return
		}
		m.clearJournal()
	}()
	return ended
}

// logKind is the kind of an object in the task log.
func logKind(kind string) string {
	if isVM(kind) {
		return string(engine.KindVM)
	}
	return kind
}

func (m *Manager) progressLocked() {
	percent := -1
	if j := m.job; j.Total > 0 {
		percent = int(min(j.Done, j.Total) * 100 / j.Total)
	}
	m.task.Progress(m.job.Step, percent)
}

func (t *task) step(s string) {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	t.m.job.Step = s
	t.m.progressLocked()
}

func (t *task) add(n int64) {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	t.m.job.Done += n
	t.m.progressLocked()
}

func (t *task) total(n int64) {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	t.m.job.Done, t.m.job.Total = 0, n
	t.m.progressLocked()
}

func (t *task) note(s string) {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	t.m.job.Notes = append(t.m.job.Notes, s)
}

func (t *task) block(ids ...string) {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	for _, id := range ids {
		t.m.blocked[id] = true
	}
}

// save writes the journal; without it a crash could leave an app stopped, so
// a failure ends the job before anything is touched.
func (t *task) save() error { return t.m.saveJournal(t.j) }

// Recover finishes a job that a crash or a power loss interrupted. It returns
// an error while the engine cannot be reached; call it again then.
func (m *Manager) Recover(ctx context.Context) error {
	m.mu.Lock()
	j := m.journal
	m.mu.Unlock()
	if j == nil {
		return nil
	}
	if !isVM(j.Kind) && (j.Machine == "" || len(j.Stopped) > 0) {
		cs, err := m.o.Docker.Containers(ctx)
		if err != nil {
			return err
		}
		for _, c := range cs {
			if c.Labels[InternalLabel] == "true" {
				if err := m.o.Docker.RemoveWithVolumes(ctx, c.ID); err != nil {
					slog.Warn("backup recovery: remove the loader", "err", err)
				}
			}
		}
	}
	if !isVM(j.Kind) {
		finishAside(*j)
	}
	for _, id := range j.Stopped {
		if err := m.o.Docker.Start(ctx, id); err != nil {
			slog.Warn("backup recovery: start", "container", id, "err", err)
		}
	}
	m.removeStaging(j.Staging)
	off := ""
	if j.VM != "" {
		err := m.startVM(ctx, j.VM)
		if ctx.Err() != nil {
			return ctx.Err() // the next start goes on
		}
		if err != nil {
			slog.Warn("backup recovery: start", "vm", j.VM, "err", err)
			if !errors.Is(err, engine.ErrStillOn) {
				off = " “" + j.Name + "” is off and could not be started: " + userMessage(err)
			}
		}
	}
	if filepath.Base(j.Clone) == cloneFolder {
		if err := os.RemoveAll(j.Clone); err != nil {
			slog.Warn("backup recovery: remove the temporary copy", "err", err)
		}
	}
	if strings.HasPrefix(j.Partial, partialPrefix) && filepath.Base(j.Partial) == j.Partial {
		folder := j.Folder
		if folder == "" {
			folder = m.o.DefaultFolder
		}
		if err := os.RemoveAll(filepath.Join(folder, j.Partial)); err != nil {
			slog.Warn("backup recovery: remove the partial backup", "err", err)
		}
	}
	if j.Machine != "" {
		if err := m.o.Machines.Remove(ctx, j.Machine); err != nil {
			slog.Warn("backup recovery: remove the temporary machine", "err", err)
		}
	}
	slog.Info("finished an interrupted backup job", "action", j.Action, "name", j.Name)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clearJournal()
	m.journal = nil
	if !j.Done || off != "" {
		msg := "MacHarbor was stopped in the middle, so this did not finish."
		if j.Done {
			msg = "MacHarbor was stopped at the end of this."
		}
		msg += off
		if !j.Done && j.Before != "" {
			msg += beforeHint(j.Before)
		}
		m.job = &Job{Action: j.Action, Name: j.Name, State: JobFailed, Error: msg, Notes: []string{}, Seq: 1}
	}
	return nil
}

// finishAside deletes the folders moved aside, or puts them back.
func finishAside(j journal) {
	if j.Done {
		dropAside(j.Aside)
	} else {
		restoreAside(j.Aside)
	}
}

// RunRecovery calls Recover until it succeeds: OrbStack may start later than
// MacHarbor.
func (m *Manager) RunRecovery(ctx context.Context, every time.Duration) {
	for {
		if err := m.Recover(ctx); err == nil {
			return
		} else if ctx.Err() == nil {
			slog.Warn("backup recovery waits for the engine", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func beforeHint(id string) string {
	return " The state from before the restore is in the backup " + id + "; restore it with Replace to go back."
}

// userMessage turns an error into the text shown in the panel.
func userMessage(err error) string {
	var ie *engine.InvalidError
	var ce *engine.ConflictError
	switch {
	case errors.As(err, &ie):
		return ie.Detail
	case errors.As(err, &ce):
		return ce.Detail
	case errors.Is(err, syscall.ENOSPC):
		return "The disk is full."
	}
	return err.Error()
}
