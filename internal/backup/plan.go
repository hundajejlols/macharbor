package backup

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hundajejlols/macharbor/internal/dockerapi"
	"github.com/hundajejlols/macharbor/internal/engine"
)

const (
	// largeFolder is the size above which a folder starts unticked.
	largeFolder = 5 << 30
	// sizeLimit bounds how long the sizes of folders are counted.
	sizeLimit = 8 * time.Second

	composeProject = "com.docker.compose.project"
	composeService = "com.docker.compose.service"
	composeDepends = "com.docker.compose.depends_on"
	composeOneoff  = "com.docker.compose.oneoff"
	composeFiles   = "com.docker.compose.project.config_files"
	composeDir     = "com.docker.compose.project.working_dir"
)

// Plan is what a backup of an object would contain.
type Plan struct {
	Kind       string       `json:"kind"`
	Name       string       `json:"name"`
	Containers []string     `json:"containers"`
	Running    bool         `json:"running"` // so it stops for a moment
	AppBytes   int64        `json:"appBytes"`
	Folders    []PlanFolder `json:"folders"` // the user's choice
}

// PlanFolder is a folder of the Mac, or a volume that lives elsewhere.
type PlanFolder struct {
	Path     string `json:"path"`
	Volume   bool   `json:"volume"`
	Bytes    int64  `json:"bytes"`
	Known    bool   `json:"known"` // the size is complete
	Selected bool   `json:"selected"`
	Reason   string `json:"reason"` // why it cannot be copied
}

// inspect is the part of a container's description that backups read.
type inspect struct {
	ID     string `json:"Id"`
	Name   string
	Image  string
	SizeRw int64
	State  struct{ Running bool }
	Config struct {
		Image  string
		Labels map[string]string
	}
	HostConfig struct {
		AutoRemove     bool
		ReadonlyRootfs bool
	}
	Mounts          []mount
	NetworkSettings struct {
		Networks map[string]json.RawMessage
	}
}

type mount struct {
	Type, Name, Source, Destination string
	RW                              bool
}

func (i inspect) name() string { return strings.TrimPrefix(i.Name, "/") }

type container struct {
	inspect
	raw []byte
}

// source is one place where containers keep data.
type source struct {
	kind   string // dataVolume, dataFolder or dataFile
	name   string // volume name or path
	remote bool   // a volume whose data is on another computer or disk
	reason string // why it cannot be copied
}

// target is the object of a backup.
type target struct {
	kind, name string
	containers []container // in start order
	sources    []source
	machine    *engine.Workload
	vm         *engine.Workload
	archive    engine.VMArchive // of vm
}

func (t target) key() string { return t.kind + "/" + t.name }

func (t target) running() bool {
	if t.machine != nil {
		return t.machine.State == engine.StateRunning
	}
	if t.vm != nil {
		return t.vm.State == engine.StateRunning
	}
	return slices.ContainsFunc(t.containers, func(c container) bool { return c.State.Running })
}

func (t target) ids() []string {
	if t.machine != nil {
		return []string{t.machine.ID}
	}
	if t.vm != nil {
		return []string{t.vm.ID}
	}
	var out []string
	for _, c := range t.containers {
		out = append(out, containerPrefix+c.ID)
	}
	return out
}

const (
	containerPrefix = "orbstack/container/"
	machinePrefix   = "orbstack/machine/"
)

// resolve finds the object behind a workload ID. A container of a Compose
// project stands for the whole project.
func (m *Manager) resolve(ctx context.Context, id string) (target, error) {
	if name, ok := strings.CutPrefix(id, machinePrefix); ok {
		return m.resolveMachine(ctx, name)
	}
	if m.archiver(id) != nil {
		return m.resolveVM(ctx, id)
	}
	native, ok := strings.CutPrefix(id, containerPrefix)
	if !ok || native == "" || strings.ContainsAny(native, "/?#") {
		return target{}, engine.ErrNotFound
	}
	rows, err := m.o.Docker.Containers(ctx)
	if err != nil {
		return target{}, err
	}
	i := slices.IndexFunc(rows, func(c dockerapi.Container) bool { return c.ID == native })
	if i < 0 || rows[i].Labels[InternalLabel] == "true" {
		return target{}, engine.ErrNotFound
	}
	if p := rows[i].Labels[composeProject]; p != "" && !isOneoff(rows[i]) {
		return m.load(ctx, KindCompose, p, projectRows(rows, p))
	}
	return m.load(ctx, KindContainer, rows[i].Name, rows[i:i+1])
}

func isOneoff(c dockerapi.Container) bool { return strings.EqualFold(c.Labels[composeOneoff], "true") }

func projectRows(rows []dockerapi.Container, project string) []dockerapi.Container {
	var out []dockerapi.Container
	for _, c := range rows {
		if c.Labels[composeProject] == project && !isOneoff(c) {
			out = append(out, c)
		}
	}
	return out
}

func (m *Manager) resolveMachine(ctx context.Context, name string) (target, error) {
	ms, err := m.o.Machines.List(ctx)
	if err != nil {
		return target{}, err
	}
	for _, w := range ms {
		if w.Name == name {
			return target{kind: KindMachine, name: name, machine: &w}, nil
		}
	}
	return target{}, engine.ErrNotFound
}

// load reads the settings of the containers and lists their data.
func (m *Manager) load(ctx context.Context, kind, name string, rows []dockerapi.Container) (target, error) {
	t := target{kind: kind, name: name}
	for _, r := range rows {
		raw, err := m.o.Docker.Inspect(ctx, r.ID)
		if err != nil {
			return t, err
		}
		c, err := parseContainer(raw)
		if err != nil {
			return t, err
		}
		if c.HostConfig.AutoRemove {
			return t, oneShot{engine.Conflict("“" + c.name() + "” was started with --rm: it is deleted when it stops, so it cannot be backed up.")}
		}
		t.containers = append(t.containers, c)
	}
	sortByDependency(t.containers)
	folder, _ := m.folder()
	var err error
	t.sources, err = m.sources(ctx, t.containers, realPath(folder))
	return t, err
}

// oneShot is the refusal of a container that stopping deletes.
type oneShot struct{ error }

func (e oneShot) Unwrap() error { return e.error }

func parseContainer(raw []byte) (container, error) {
	c := container{raw: raw}
	err := json.Unmarshal(raw, &c.inspect)
	return c, err
}

// sortByDependency orders the containers of a project so that each comes after
// the services it depends on.
func sortByDependency(cs []container) {
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].Name < cs[j].Name })
	byService := map[string][]container{}
	for _, c := range cs {
		s := c.Config.Labels[composeService]
		byService[s] = append(byService[s], c)
	}
	var out []container
	seen := map[string]bool{}
	var visit func(c container)
	visit = func(c container) {
		if seen[c.ID] {
			return
		}
		seen[c.ID] = true
		for _, d := range strings.Split(c.Config.Labels[composeDepends], ",") {
			if svc, _, _ := strings.Cut(d, ":"); svc != "" {
				for _, dep := range byService[svc] {
					visit(dep)
				}
			}
		}
		out = append(out, c)
	}
	for _, c := range cs {
		visit(c)
	}
	copy(cs, out)
}

// sources lists the data of the containers, volumes first, each place once.
func (m *Manager) sources(ctx context.Context, cs []container, backups string) ([]source, error) {
	var volumes, folders []source
	seen := map[string]bool{}
	for _, c := range cs {
		for _, mt := range c.Mounts {
			switch mt.Type {
			case "volume":
				if seen[mt.Name] {
					continue
				}
				seen[mt.Name] = true
				v, err := m.o.Docker.Volume(ctx, mt.Name)
				if err != nil {
					return nil, err
				}
				volumes = append(volumes, source{kind: dataVolume, name: mt.Name, remote: len(v.Options) > 0})
			case "bind":
				if seen[mt.Source] || systemPath(mt.Source) {
					continue
				}
				seen[mt.Source] = true
				if s, ok := folderSource(mt.Source, backups); ok {
					folders = append(folders, s)
				}
			}
		}
	}
	return append(volumes, folders...), nil
}

// folderSource describes a path of the Mac; ok is false for what holds no data
// (sockets, devices).
func folderSource(path, backups string) (source, bool) {
	s := source{kind: dataFolder, name: path}
	fi, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		s.reason = "This folder does not exist."
	case err != nil:
		s.reason = "This folder cannot be read: " + pathReason(err)
	case fi.Mode().IsRegular():
		s.kind = dataFile
	case !fi.IsDir():
		return s, false
	case within(backups, realPath(path)):
		s.reason = "The backup folder is inside this folder."
	}
	return s, true
}

// systemPaths are parts of macOS or of OrbStack that containers mount to talk
// to the system. They are neither the app's data nor ours to replace.
var systemPaths = []string{
	"/etc", "/private/etc", "/var/run", "/private/var/run", "/run", "/var/lib", "/var/log", "/usr", "/bin", "/sbin",
	"/lib", "/dev", "/proc", "/sys", "/boot", "/System", "/Library", "/Applications",
}

func systemPath(p string) bool {
	return p == "/" || slices.ContainsFunc(systemPaths, func(s string) bool { return within(p, s) })
}

// Plan tells what a backup of the object would contain.
func (m *Manager) Plan(ctx context.Context, id string) (Plan, error) {
	t, err := m.resolve(ctx, id)
	if err != nil {
		return Plan{Kind: t.kind, Name: t.name}, err
	}
	p := Plan{Kind: t.kind, Name: t.name, Running: t.running(), Containers: []string{}, Folders: []PlanFolder{}}
	if t.machine != nil {
		p.AppBytes = m.o.Machines.Size(ctx, t.name)
		return p, nil
	}
	if t.vm != nil {
		p.AppBytes, _, err = vmBytes(t.archive)
		return p, err
	}
	for _, c := range t.containers {
		p.Containers = append(p.Containers, c.name())
	}
	sizes := m.sizes(ctx, t)
	p.AppBytes = sizes.app
	last := m.choice(t.key())
	for _, s := range t.sources {
		if s.kind == dataVolume && !s.remote {
			continue
		}
		f := PlanFolder{Path: s.name, Volume: s.kind == dataVolume, Reason: s.reason}
		f.Bytes, f.Known = sizes.of[s.name].bytes, sizes.of[s.name].known
		if s.reason == "" {
			ticked, chosen := last[s.name]
			f.Selected = ticked || (!chosen && !s.remote && f.Known && f.Bytes <= largeFolder)
		}
		p.Folders = append(p.Folders, f)
	}
	return p, nil
}

type size struct {
	bytes int64
	known bool
}

type sizes struct {
	app int64 // volumes and files changed in the containers
	of  map[string]size
}

// sizes measures the data of t. Sizes are an estimate for the user and for the
// check of the free space, so unknown ones are not an error.
func (m *Manager) sizes(ctx context.Context, t target) sizes {
	out := sizes{of: map[string]size{}}
	vols, _ := m.o.Docker.VolumeSizes(ctx)
	for _, c := range t.containers {
		out.app += c.SizeRw
	}
	ctx, cancel := context.WithTimeout(ctx, sizeLimit)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, s := range t.sources {
		if s.kind == dataVolume {
			n, ok := vols[s.name]
			out.of[s.name] = size{n, ok && !s.remote}
			if !s.remote {
				out.app += n
			}
			continue
		}
		if s.reason != "" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sz := folderSize(ctx, s.name)
			mu.Lock()
			defer mu.Unlock()
			out.of[s.name] = sz
		}()
	}
	wg.Wait()
	return out
}

// folderSize adds up the files under path. It gives up when ctx ends, also
// while macOS asks the user for permission to read the folder.
func folderSize(ctx context.Context, path string) size {
	done := make(chan size, 1)
	go func() {
		out := size{known: true}
		err := filepath.WalkDir(realPath(path), func(_ string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				out.known = false
				return nil
			}
			if d.Type().IsRegular() {
				if fi, err := d.Info(); err == nil {
					out.bytes += fi.Size()
				}
			}
			return nil
		})
		out.known = out.known && err == nil
		done <- out
	}()
	select {
	case s := <-done:
		return s
	case <-ctx.Done():
		return size{}
	}
}
