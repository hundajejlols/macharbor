package library

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/dockerapi"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

// States of a job.
const (
	StateWaiting     = "waiting" // for its turn
	StateDownloading = "downloading"
	StateStarting    = "starting" // until it answers
	StateRemoving    = "removing" // what the install has made so far
	StateFailed      = "failed"
)

// Engine runs the apps; *orbstack.Provider is one.
type Engine interface {
	Status(context.Context) engine.EngineStatus
	ContainerList(context.Context) ([]engine.Workload, error)
	VolumeNames(context.Context) ([]string, error)
	PortTaken(port int) bool
	HasProjectFile(project string) bool
	ReserveProject(ctx context.Context, project string, yaml []byte) error
	UpProject(ctx context.Context, project string) error
	DiscardProject(ctx context.Context, project, install string) error
}

// Images downloads images; *dockerapi.Client is one.
type Images interface {
	Image(ctx context.Context, ref string) (dockerapi.Image, error)
	PullImageProgress(ctx context.Context, ref string, progress func(done, total int64)) error
	RemoveImage(ctx context.Context, ref string) error
	Inspect(ctx context.Context, container string) ([]byte, error)
}

// Options configures New.
type Options struct {
	Dir    string // for notes about unfinished installs, nothing else
	Engine Engine
	Images Images
	Tasks  *tasklog.Log
	// Answers reports whether an app answers on a port of this Mac; nil asks it.
	Answers      func(ctx context.Context, port int, game bool) bool
	Poll         time.Duration // default 1 s
	StartTimeout time.Duration // default 5 min
}

// Copy is an app on this Mac.
type Copy struct {
	Name    string `json:"name"`
	Project string `json:"project,omitempty"`
	Port    int    `json:"port,omitempty"`
	Running bool   `json:"running"`

	container string // its ID
}

// Job is an install that runs or failed.
type Job struct {
	Request
	State  string `json:"state"`
	Done   int64  `json:"done"` // bytes
	Total  int64  `json:"total"`
	Part   int    `json:"part"`             // of the app, that is being downloaded
	Error  string `json:"error,omitempty"`  // in plain words
	Detail string `json:"detail,omitempty"` // as Docker said it
	// Leftover means that some of what a failed install made is still there. It
	// is removed as soon as OrbStack lets us.
	Leftover bool `json:"leftover,omitempty"`

	install string // see unfinished
	cancel  context.CancelFunc
}

func (j *Job) ended() bool { return j.State == StateFailed }

// Row is an app of the list with what is known about it on this Mac.
type Row struct {
	App
	Installed *Copy `json:"installed,omitempty"` // from this library
	Own       *Copy `json:"own,omitempty"`       // set up by the user
	Job       *Job  `json:"job,omitempty"`
}

// List is the whole library.
type List struct {
	Reason string `json:"reason,omitempty"` // why nothing can be installed now
	Apps   []Row  `json:"apps"`
}

// Request is what the user chose.
type Request struct {
	Name   string `json:"name"`
	Port   int    `json:"port"`
	Folder string `json:"folder,omitempty"`
	// License tells that the user has accepted the license of the app.
	License bool `json:"license,omitempty"`
}

// Suggestion holds values that are free.
type Suggestion struct {
	Name       string `json:"name"`
	Port       int    `json:"port"`
	PortUsedBy string `json:"portUsedBy,omitempty"` // who has the usual port
	NameUsedBy string `json:"nameUsedBy,omitempty"` // app, or data that an earlier app left
}

// Manager installs one app at a time.
type Manager struct {
	opts Options
	slot chan struct{} // held by the install that is at work

	cleaning sync.Mutex // one clean-up at a time

	mu     sync.Mutex
	jobs   map[string]*Job
	closed bool
	lock   *os.File // held while this process works with Dir
	wg     sync.WaitGroup
}

// New returns the manager.
func New(opts Options) *Manager {
	if opts.Poll <= 0 {
		opts.Poll = time.Second
	}
	if opts.StartTimeout <= 0 {
		opts.StartTimeout = 5 * time.Minute
	}
	if opts.Answers == nil {
		opts.Answers = answers
	}
	return &Manager{opts: opts, slot: make(chan struct{}, 1), jobs: map[string]*Job{}}
}

var noRedirect = &http.Client{
	Timeout:       5 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func answers(ctx context.Context, port int, game bool) bool {
	if game {
		return gameAnswers(ctx, port)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", port), nil)
	if err != nil {
		return false
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode < 400
}

// gameAnswers asks a Minecraft server for its status, in the short form that
// all versions understand. A connection alone means nothing: OrbStack accepts
// it before the server listens.
func gameAnswers(ctx context.Context, port int) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, err := new(net.Dialer).DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	defer c.Close()
	deadline, _ := ctx.Deadline()
	_ = c.SetDeadline(deadline)
	reply := make([]byte, 1)
	if _, err := c.Write([]byte{0xfe, 1}); err != nil {
		return false
	}
	_, err = io.ReadFull(c, reply)
	return err == nil && reply[0] == 0xff
}

// hostPort reads "[ip:]host->container/tcp"; ok is false for other forms.
func hostPort(s string) (host int, container string, ok bool) {
	left, right, found := strings.Cut(s, "->")
	container, tcp := strings.CutSuffix(right, "/tcp")
	if !found || !tcp {
		return 0, "", false
	}
	host, err := strconv.Atoi(left[strings.LastIndex(left, ":")+1:])
	return host, container, err == nil
}

func owner(w engine.Workload) string {
	if w.ComposeProject != "" {
		return w.ComposeProject
	}
	return w.Name
}

// List returns the apps. Without OrbStack it says why, and nothing is known
// about what is installed.
func (m *Manager) List(ctx context.Context) (List, error) {
	var l List
	var have []engine.Workload
	if st := m.opts.Engine.Status(ctx); !st.Available {
		l.Reason = st.Reason
	} else {
		var err error
		if have, err = m.opts.Engine.ContainerList(ctx); err != nil {
			return l, err
		}
	}
	left := m.leftovers()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range apps {
		r := Row{App: a}
		i := slices.IndexFunc(left, func(u unfinished) bool { return u.App == a.ID })
		if j := m.jobs[a.ID]; j != nil {
			c := *j
			c.Leftover = c.ended() && i >= 0
			r.Job = &c
		} else if i >= 0 { // from before a crash; it looks installed, but it will be removed
			r.Job = &Job{Request: Request{Name: left[i].Project}, State: StateRemoving}
		}
		for _, w := range have {
			c := &Copy{Name: owner(w), Project: w.ComposeProject, Running: w.State == engine.StateRunning, container: w.ID[strings.LastIndex(w.ID, "/")+1:]}
			for _, p := range w.Ports {
				if host, container, ok := hostPort(p); ok && container == a.internal {
					c.Port = host
					break
				}
			}
			switch {
			case w.App == a.ID && (r.Job == nil || r.Job.Name != c.Name):
				// A backup restored as a copy has the label too.
				if r.Installed == nil || c.Running && !r.Installed.Running {
					r.Installed = c
				}
			case w.App == "" && repository(w.Image) == repository(a.image()):
				r.Own = c
			}
		}
		l.Apps = append(l.Apps, r)
	}
	return l, nil
}

// usage is what is taken on this Mac.
type usage struct {
	names, volumes []string
	ports          map[int]string // port -> who has it
}

func (m *Manager) usage(ctx context.Context) (usage, error) {
	u := usage{ports: map[int]string{}}
	if st := m.opts.Engine.Status(ctx); !st.Available {
		return u, engine.Conflict(st.Reason)
	}
	ws, err := m.opts.Engine.ContainerList(ctx)
	if err != nil {
		return u, err
	}
	if u.volumes, err = m.opts.Engine.VolumeNames(ctx); err != nil {
		return u, err
	}
	for _, w := range ws {
		u.names = append(u.names, w.Name, w.ComposeProject)
		for _, p := range w.Ports {
			if host, _, ok := hostPort(p); ok {
				u.ports[host] = owner(w)
			}
		}
	}
	return u, nil
}

// taken tells what somebody else has on this Mac by now, "" when nothing.
func (u usage) taken(name string) string {
	switch {
	case slices.Contains(u.names, name):
		return "app"
	case slices.ContainsFunc(u.volumes, func(v string) bool { return strings.HasPrefix(v, name+"_") }):
		return "data"
	}
	return ""
}

// nameUsedByLocked returns "" for a free name. The caller holds m.mu.
func (m *Manager) nameUsedByLocked(u usage, name string) string {
	for _, j := range m.jobs {
		if !j.ended() && j.Name == name {
			return "app"
		}
	}
	if m.opts.Engine.HasProjectFile(name) {
		return "app"
	}
	return u.taken(name)
}

func (m *Manager) portUsedByLocked(u usage, port int) string {
	for _, j := range m.jobs {
		if !j.ended() && j.Port == port {
			return j.Name
		}
	}
	return m.portUser(u, port)
}

func (m *Manager) portUser(u usage, port int) string {
	if by := u.ports[port]; by != "" {
		return by
	}
	if m.opts.Engine.PortTaken(port) {
		return "another program"
	}
	return ""
}

// Suggest returns a free name and port for an app.
func (m *Manager) Suggest(ctx context.Context, id string) (Suggestion, error) {
	a, ok := find(id)
	if !ok {
		return Suggestion{}, engine.ErrNotFound
	}
	u, err := m.usage(ctx)
	if err != nil {
		return Suggestion{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Suggestion{Name: a.ID, Port: a.port}
	s.NameUsedBy = m.nameUsedByLocked(u, s.Name)
	for n := 2; m.nameUsedByLocked(u, s.Name) != ""; n++ {
		s.Name = a.ID + "-" + strconv.Itoa(n)
	}
	s.PortUsedBy = m.portUsedByLocked(u, s.Port)
	for s.Port < 65535 && m.portUsedByLocked(u, s.Port) != "" {
		s.Port++
	}
	return s, nil
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

func wrong(field, text string, a ...any) error {
	return &engine.ConflictError{Field: field, Detail: fmt.Sprintf(text, a...)}
}

// Install starts the install of an app. Asking again while it runs does nothing.
func (m *Manager) Install(ctx context.Context, id string, r Request) error {
	a, ok := find(id)
	if !ok {
		return engine.ErrNotFound
	}
	if !nameRe.MatchString(r.Name) {
		return wrong("name", "Use only small letters, digits, - and _. Start with a letter or a digit.")
	}
	if r.Port < 1024 || r.Port > 65535 {
		return wrong("port", "Use a number from 1024 to 65535.")
	}
	if a.License == nil {
		r.License = false
	} else if !r.License {
		return wrong("license", "Tick the box to accept the license. The server cannot start without it.")
	}
	if a.Folder == "" {
		r.Folder = ""
	} else {
		var err error
		if r.Folder, err = checkFolder(ctx, r.Folder); err != nil {
			return err
		}
	}
	if !m.owns() {
		return engine.Conflict("Another MacHarbor works with the same data. Stop it first.")
	}
	m.recover(ctx, id) // the last try may have left something
	if slices.ContainsFunc(m.leftovers(), func(u unfinished) bool { return u.App == id }) {
		return engine.Conflict("The last try is not removed yet. Make sure that OrbStack runs, then try again.")
	}
	u, err := m.usage(ctx)
	if err != nil {
		return err
	}
	l, err := m.List(ctx)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(l.Apps, func(x Row) bool { return x.ID == id && x.Installed != nil }) {
		return engine.Conflict(a.Name + " is installed already.")
	}
	n := unfinished{Install: newInstall(), App: id, Project: r.Name}
	file, err := a.compose(r.Port, r.Folder, timeZone(), n.Install)
	if err != nil {
		return err
	}

	jobCtx, cancel := context.WithCancel(context.WithoutCancel(ctx)) // it goes on without the browser
	j := &Job{Request: r, State: StateWaiting, Total: a.size(), install: n.Install, cancel: cancel}
	if err := m.enter(u, id, j); err != nil || j.cancel == nil {
		cancel()
		return err
	}
	started := false
	defer func() {
		if !started {
			cancel()
			m.forget(id, j)
			m.wg.Done()
		}
	}()
	if err := m.note(n); err != nil {
		return err
	}
	if err := m.opts.Engine.ReserveProject(ctx, r.Name, file); err != nil {
		m.cleanUp(n)
		return err
	}
	task := m.opts.Tasks.Begin(ctx, "install", "app", a.Name)
	started = true
	go func() {
		defer m.wg.Done()
		defer cancel()
		m.run(jobCtx, a, j, n, task)
	}()
	return nil
}

// enter takes the name and the port for a job. When the app is being installed
// already, it leaves the job without a cancel function.
func (m *Manager) enter(u usage, id string, j *Job) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return engine.Conflict("MacHarbor is stopping.")
	}
	if old := m.jobs[id]; old != nil && !old.ended() {
		j.cancel = nil
		return nil
	}
	switch m.nameUsedByLocked(u, j.Name) {
	case "app":
		return wrong("name", "Something on this Mac is already called %s. Choose another name.", j.Name)
	case "data":
		return wrong("name", "Data of an earlier app called %s is still on this Mac. Choose another name.", j.Name)
	}
	if by := m.portUsedByLocked(u, j.Port); by != "" {
		return wrong("port", "Port %d is already used by %s. Choose another one.", j.Port, by)
	}
	m.jobs[id] = j
	m.wg.Add(1)
	return nil
}

func (m *Manager) forget(id string, j *Job) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.jobs[id] == j {
		delete(m.jobs, id)
	}
}

func (m *Manager) set(j *Job, change func(*Job)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change(j)
}

func (m *Manager) run(ctx context.Context, a App, j *Job, n unfinished, task *tasklog.Handle) {
	// Held until the clean-up is done: the next app may need the same image.
	select {
	case m.slot <- struct{}{}:
		defer func() { <-m.slot }()
	case <-ctx.Done():
	}
	err := m.install(ctx, a, j, &n, task)
	if err == nil {
		m.forget(a.ID, j)
		task.End(tasklog.StateDone, "")
		return
	}
	canceled := ctx.Err() != nil
	m.set(j, func(j *Job) { j.State = StateRemoving })
	task.Progress("removing", -1)
	stopped := !m.opts.Engine.Status(context.WithoutCancel(ctx)).Available
	m.cleanUp(n)
	if canceled {
		m.forget(a.ID, j)
		task.End(tasklog.StateCanceled, "")
		return
	}
	text := inPlainWords(a, err, stopped)
	slog.Warn("app install", "app", a.ID, "err", err)
	m.set(j, func(j *Job) { j.State, j.Error, j.Detail = StateFailed, text, err.Error() })
	task.End(tasklog.StateFailed, text)
}

var errNoAnswer = errors.New("no answer in time")

// takenError tells that somebody took the name or the port during the download.
type takenError struct{ error }

type startError struct{ error }

func (e startError) Unwrap() error { return e.error }

func inPlainWords(a App, err error, stopped bool) string {
	text := err.Error()
	has := func(parts ...string) bool {
		return slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(text, p) })
	}
	var se startError
	var te takenError
	switch {
	case has("no space left on device"):
		return "This Mac ran out of disk space. Free some, then try again."
	case errors.As(err, &te):
		return text
	case stopped:
		return "OrbStack stopped working in the meantime. Start it, then try again."
	case errors.Is(err, errNoAnswer):
		return a.Name + " was started, but it did not answer in time."
	case errors.As(err, &se):
		return a.Name + " did not start."
	case has("no such host", "i/o timeout", "TLS handshake", "connection reset", "network is unreachable", "deadline exceeded", "EOF"):
		return "The download did not work. Check the internet connection of this Mac, then try again."
	}
	return "The download did not work."
}

func (m *Manager) install(ctx context.Context, a App, j *Job, n *unfinished, task *tasklog.Handle) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := m.download(ctx, a, j, n, task); err != nil {
		return err
	}
	if err := m.stillFree(ctx, j); err != nil {
		return err
	}
	m.set(j, func(j *Job) { j.State, j.Done = StateStarting, j.Total })
	task.Progress("starting", -1)
	upCtx, cancel := context.WithTimeout(ctx, m.opts.StartTimeout) // macOS may ask about the folder
	err := m.opts.Engine.UpProject(upCtx, j.Name)
	cancel()
	if err != nil {
		return startError{err}
	}
	for end := time.Now().Add(m.opts.StartTimeout); !m.opts.Answers(ctx, j.Port, a.Game); sleep(ctx, m.opts.Poll) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(end) {
			return errNoAnswer
		}
	}
	// From here on it is installed. While the note exists, everything of the
	// project may be deleted, so without its removal this is not a success.
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return os.Remove(m.notePath(n.Install))
}

// stillFree looks again after the download, which can take long. Compose would
// change a project that somebody has started under the same name, and OrbStack
// starts an app without an error when a program has its port.
func (m *Manager) stillFree(ctx context.Context, j *Job) error {
	u, err := m.usage(ctx)
	if err != nil {
		return err
	}
	if u.taken(j.Name) != "" {
		return takenError{fmt.Errorf("Something else on this Mac is called %s by now. Choose another name.", j.Name)}
	}
	if by := m.portUser(u, j.Port); by != "" {
		return takenError{fmt.Errorf("Port %d is used by %s by now. Choose another one.", j.Port, by)}
	}
	return nil
}

func (m *Manager) download(ctx context.Context, a App, j *Job, n *unfinished, task *tasklog.Handle) error {
	var missing []int
	var left int64 // of the parts that are still to come
	for i, p := range a.Parts {
		if _, err := m.opts.Images.Image(ctx, p.image); err == nil {
			continue
		} else if !dockerapi.IsNotFound(err) {
			return err
		}
		missing = append(missing, i)
		n.Images = append(n.Images, p.image)
		left += p.Size
	}
	if len(missing) == 0 {
		return nil
	}
	if err := m.note(*n); err != nil {
		return err
	}
	var before int64 // what the parts before had
	for _, i := range missing {
		p := a.Parts[i]
		left -= p.Size
		size := p.Size
		m.set(j, func(j *Job) { j.State, j.Part, j.Done, j.Total = StateDownloading, i, before, before+size+left })
		err := m.opts.Images.PullImageProgress(ctx, p.image, func(done, total int64) {
			size = max(size, total) // the engine learns the sizes one after another
			done, total = before+done, before+size+left
			m.set(j, func(j *Job) { j.Done, j.Total = done, total })
			task.Progress("downloading", int(done*100/total))
		})
		if err != nil {
			return err
		}
		before += size
	}
	return nil
}

// Login is the first account of an app.
type Login struct {
	User     string `json:"user"`
	Password string `json:"password"`
}

// Login returns the account that MacHarbor made for an installed app. The user
// may have changed the password in the app since then.
func (m *Manager) Login(ctx context.Context, id string) (Login, error) {
	a, ok := find(id)
	if !ok || !a.Login {
		return Login{}, engine.ErrNotFound
	}
	l, err := m.List(ctx)
	if err != nil {
		return Login{}, err
	}
	i := slices.IndexFunc(l.Apps, func(r Row) bool { return r.ID == id && r.Installed != nil })
	if i < 0 {
		return Login{}, engine.ErrNotFound
	}
	raw, err := m.opts.Images.Inspect(ctx, l.Apps[i].Installed.container)
	if err != nil {
		return Login{}, err
	}
	var c struct{ Config struct{ Env []string } }
	if err := json.Unmarshal(raw, &c); err != nil {
		return Login{}, fmt.Errorf("read the settings of %s: %w", a.Name, err)
	}
	for _, e := range c.Config.Env {
		if password, ok := strings.CutPrefix(e, a.password+"="); ok {
			return Login{User: "admin", Password: password}, nil
		}
	}
	return Login{}, engine.ErrNotFound
}

// unfinished is the note about an install that has not ended well yet. As long
// as it exists, everything with its label may be deleted.
type unfinished struct {
	Install string   `json:"install"` // random; the label of what it makes
	App     string   `json:"app"`
	Project string   `json:"project"`
	Images  []string `json:"images"` // that were not on this Mac before
}

func newInstall() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b) // never fails
	return hex.EncodeToString(b)
}

const lockName = ".lock"

func (m *Manager) notePath(install string) string { return filepath.Join(m.opts.Dir, install) }

func (m *Manager) note(u unfinished) error {
	raw, err := json.Marshal(u)
	if err != nil {
		return err
	}
	return auth.WriteFileAtomic(m.notePath(u.Install), raw)
}

// owns makes sure that no other MacHarbor works with the same folder: it would
// take our running installs for leftovers of a crash.
func (m *Manager) owns() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lock != nil {
		return true
	}
	if m.closed || os.MkdirAll(m.opts.Dir, 0o700) != nil {
		return false
	}
	f, err := os.OpenFile(filepath.Join(m.opts.Dir, lockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		slog.Warn("app library: lock", "err", err)
		return false
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return false
	}
	m.lock = f
	return true
}

// leftovers are the notes that no running install works on.
func (m *Manager) leftovers() []unfinished {
	if !m.owns() {
		return nil
	}
	es, _ := os.ReadDir(m.opts.Dir)
	var out []unfinished
	for _, e := range es {
		if e.Name() == lockName {
			continue
		}
		raw, err := os.ReadFile(m.notePath(e.Name()))
		var u unfinished
		if err == nil && json.Unmarshal(raw, &u) == nil && u.Install == e.Name() && !m.working(u.Install) {
			out = append(out, u)
		}
	}
	return out
}

func (m *Manager) working(install string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if !j.ended() && j.install == install {
			return true
		}
	}
	return false
}

// needed tells whether another install that is at work uses the image. One that
// waits for its turn looks later what is there.
func (m *Manager) needed(image, install string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, j := range m.jobs {
		if a, _ := find(id); j.install != install && !j.ended() && j.State != StateWaiting &&
			slices.ContainsFunc(a.Parts, func(p Part) bool { return p.image == image }) {
			return true
		}
	}
	return false
}

// cleanUp deletes what an install made. If it does not work, the note stays and
// Recover tries again.
func (m *Manager) cleanUp(u unfinished) {
	m.cleaning.Lock()
	defer m.cleaning.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := m.opts.Engine.DiscardProject(ctx, u.Project, u.Install); err != nil {
		slog.Warn("remove an unfinished app; trying again later", "project", u.Project, "err", err)
		return
	}
	for _, image := range u.Images {
		if m.needed(image, u.Install) {
			continue
		}
		if err := m.opts.Images.RemoveImage(ctx, image); err != nil && !dockerapi.IsNotFound(err) {
			slog.Info("image of an unfinished app stays", "image", image, "err", err)
		}
	}
	if err := os.Remove(m.notePath(u.Install)); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Error("remove the note of an unfinished app", "project", u.Project, "err", err)
	}
}

// Recover cleans up after installs that a crash has interrupted, and after
// those that could not be removed at once.
func (m *Manager) Recover(ctx context.Context) { m.recover(ctx, "") }

// recover does it for one app, or for all when app is empty.
func (m *Manager) recover(ctx context.Context, app string) {
	for _, u := range m.leftovers() {
		if (app == "" || u.App == app) && m.opts.Engine.Status(ctx).Available {
			m.cleanUp(u)
		}
	}
}

// Watch calls Recover now and then until ctx ends.
func (m *Manager) Watch(ctx context.Context) {
	for ctx.Err() == nil {
		m.Recover(ctx)
		sleep(ctx, 30*time.Second)
	}
}

// Cancel stops an install.
func (m *Manager) Cancel(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j := m.jobs[id]; j != nil {
		j.cancel()
	}
}

// Dismiss forgets an install that failed.
func (m *Manager) Dismiss(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j := m.jobs[id]; j != nil && j.ended() {
		delete(m.jobs, id)
	}
}

// Installing tells whether an app is being installed.
func (m *Manager) Installing() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if !j.ended() {
			return true
		}
	}
	return false
}

// Close stops all installs and waits until they have cleaned up.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	for _, j := range m.jobs {
		if !j.ended() {
			j.cancel()
		}
	}
	m.mu.Unlock()
	m.wg.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lock != nil {
		_ = m.lock.Close() // this also unlocks
		m.lock = nil
	}
}

// WaitInstalls returns when nothing is being installed.
func (m *Manager) WaitInstalls(ctx context.Context) {
	for ctx.Err() == nil && m.Installing() {
		sleep(ctx, m.opts.Poll)
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}

// timeZone is the one of this Mac.
func timeZone() string {
	target, _ := os.Readlink("/etc/localtime")
	if _, zone, ok := strings.Cut(target, "zoneinfo/"); ok {
		return zone
	}
	return "Etc/UTC"
}
