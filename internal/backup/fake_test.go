package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/dockerapi"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

// files is the content of a volume or of the files changed in a container.
type files map[string]string

type fakeContainer struct {
	id, name string
	insp     map[string]any
	running  bool
	changed  files
}

// fakeDocker is an engine in memory. Volumes live in maps; Mac folders are
// real folders in the test's temporary directory.
type fakeDocker struct {
	mu         sync.Mutex
	seq        int
	containers map[string]*fakeContainer
	volumes    map[string]files
	volumeMeta map[string]dockerapi.Volume
	networks   map[string]dockerapi.Network
	images     map[string]dockerapi.Image // by ID
	registry   map[string]string          // digest ref -> image ID
	log        []string
	fail       map[string]error // "op name" -> error
	onArchive  func(ctx context.Context) error
	// lag: OrbStack still sees the folder that was at a path before a rename.
	// Listing the folder around it makes it look again.
	lag int
}

func newFakeDocker() *fakeDocker {
	return &fakeDocker{
		containers: map[string]*fakeContainer{}, volumes: map[string]files{},
		volumeMeta: map[string]dockerapi.Volume{}, networks: map[string]dockerapi.Network{},
		images: map[string]dockerapi.Image{}, registry: map[string]string{}, fail: map[string]error{},
	}
}

var errNoSuch = &dockerapi.Error{Status: 404, Message: "no such object"}

// step records an operation and returns the failure planned for it.
func (f *fakeDocker) step(op, name string) error {
	f.log = append(f.log, op+" "+name)
	return f.fail[op+" "+name]
}

type spec struct {
	name, image string
	running     bool
	labels      map[string]string
	binds       []string // "source:/target"
	changed     files
	host        map[string]any
	networks    map[string]any
}

// add puts a container into the engine as if a user had created it.
func (f *fakeDocker) add(s spec) string {
	host := map[string]any{"NetworkMode": "bridge", "RestartPolicy": map[string]any{"Name": "unless-stopped"}}
	if len(s.binds) > 0 {
		b := []any{}
		for _, x := range s.binds {
			b = append(b, x)
		}
		host["Binds"] = b
	}
	for k, v := range s.host {
		host[k] = v
	}
	if s.networks == nil {
		s.networks = map[string]any{"bridge": map[string]any{}}
	}
	labels := map[string]any{}
	for k, v := range s.labels {
		labels[k] = v
	}
	id, err := f.create(s.name, map[string]any{
		"Image": s.image, "Env": []any{"SECRET=x"}, "Labels": labels, "HostConfig": host,
		"NetworkingConfig": map[string]any{"EndpointsConfig": s.networks},
	})
	if err != nil {
		panic(err)
	}
	c := f.containers[id]
	c.running = s.running
	c.changed = s.changed
	f.log = nil
	return id
}

func (f *fakeDocker) create(name string, body any) (string, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return "", err
	}
	for _, c := range f.containers {
		if c.name == name {
			return "", &dockerapi.Error{Status: 409, Message: "name is already in use: " + name}
		}
	}
	img := f.imageID(fmt.Sprint(cfg["Image"]))
	if img == "" {
		return "", &dockerapi.Error{Status: 404, Message: "No such image: " + fmt.Sprint(cfg["Image"])}
	}
	f.seq++
	id := fmt.Sprintf("%064d", f.seq)
	host, _ := cfg["HostConfig"].(map[string]any)
	delete(cfg, "HostConfig")
	nets := map[string]any{}
	if nc, ok := cfg["NetworkingConfig"].(map[string]any); ok {
		nets, _ = nc["EndpointsConfig"].(map[string]any)
	}
	delete(cfg, "NetworkingConfig")
	if cfg["Hostname"] == nil {
		cfg["Hostname"] = id[:12]
	}
	mounts := []any{}
	add := func(src, dst string, ro bool) error {
		m := map[string]any{"Destination": dst, "RW": !ro}
		if strings.HasPrefix(src, "/") {
			m["Type"], m["Source"] = "bind", src
		} else {
			if f.volumes[src] == nil {
				f.volumes[src] = files{}
				f.volumeMeta[src] = dockerapi.Volume{Name: src, Driver: "local"}
			}
			m["Type"], m["Name"], m["Source"] = "volume", src, "/var/lib/docker/volumes/"+src
		}
		mounts = append(mounts, m)
		return nil
	}
	if bs, ok := host["Binds"].([]any); ok {
		for _, b := range bs {
			p := strings.Split(b.(string), ":")
			add(p[0], p[1], len(p) > 2 && strings.Contains(p[2], "ro"))
		}
	}
	if ms, ok := host["Mounts"].([]any); ok {
		for _, x := range ms {
			mm := x.(map[string]any)
			src := mm["Source"].(string)
			if mm["Type"] == "bind" {
				if _, err := os.Stat(src); err != nil {
					bo, _ := mm["BindOptions"].(map[string]any)
					if bo["CreateMountpoint"] != true {
						return "", &dockerapi.Error{Status: 400, Message: "bind source path does not exist: " + src}
					}
					if err := os.MkdirAll(src, 0o755); err != nil {
						return "", err
					}
				}
			}
			add(src, mm["Target"].(string), mm["ReadOnly"] == true)
		}
	}
	f.containers[id] = &fakeContainer{id: id, name: name, insp: map[string]any{
		"Id": id, "Name": "/" + name, "Image": img, "Config": cfg, "HostConfig": host, "Mounts": mounts,
		"NetworkSettings": map[string]any{"Networks": nets},
	}}
	return id, nil
}

func (f *fakeDocker) imageID(ref string) string {
	if _, ok := f.images[ref]; ok {
		return ref
	}
	for id, i := range f.images {
		if slices.Contains(i.RepoTags, ref) || slices.Contains(i.RepoDigests, ref) {
			return id
		}
	}
	return ""
}

func (f *fakeDocker) find(id string) *fakeContainer {
	if c := f.containers[id]; c != nil {
		return c
	}
	for _, c := range f.containers {
		if c.name == id {
			return c
		}
	}
	return nil
}

func (f *fakeDocker) Containers(context.Context) ([]dockerapi.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail["containers"]; err != nil {
		return nil, err
	}
	var out []dockerapi.Container
	for _, c := range f.containers {
		row := dockerapi.Container{ID: c.id, Name: c.name, State: "exited", Labels: map[string]string{}}
		if c.running {
			row.State = "running"
		}
		if l, ok := c.insp["Config"].(map[string]any)["Labels"].(map[string]any); ok {
			for k, v := range l {
				row.Labels[k] = fmt.Sprint(v)
			}
		}
		raw, _ := json.Marshal(c.insp["Mounts"])
		json.Unmarshal(raw, &row.Mounts)
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (f *fakeDocker) Inspect(_ context.Context, id string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.find(id)
	if c == nil {
		return nil, errNoSuch
	}
	c.insp["State"] = map[string]any{"Running": c.running}
	return json.Marshal(c.insp)
}

func (f *fakeDocker) Create(_ context.Context, name string, body any) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.step("create", name); err != nil {
		return "", err
	}
	return f.create(name, body)
}

func (f *fakeDocker) Start(ctx context.Context, id string) error {
	return f.set(ctx, "start", id, true)
}
func (f *fakeDocker) Stop(ctx context.Context, id string) error { return f.set(ctx, "stop", id, false) }

func (f *fakeDocker) set(ctx context.Context, op, id string, running bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.find(id)
	if c == nil {
		return errNoSuch
	}
	if err := f.step(op, c.name); err != nil {
		return err
	}
	c.running = running
	return nil
}

func (f *fakeDocker) Remove(ctx context.Context, id string) error { return f.remove(id, false) }

func (f *fakeDocker) RemoveWithVolumes(ctx context.Context, id string) error {
	return f.remove(id, true)
}

func (f *fakeDocker) remove(id string, volumes bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.find(id)
	if c == nil {
		return errNoSuch
	}
	// An image can declare volumes: a helper made from it gets nameless ones,
	// and a container of the user may have data in his.
	if helper := strings.HasPrefix(c.name, "macharbor-loader"); helper != volumes {
		panic("the nameless volumes of " + c.name + " are handled wrongly")
	}
	if err := f.step("remove", c.name); err != nil {
		return err
	}
	delete(f.containers, c.id)
	return nil
}

func (f *fakeDocker) Changes(_ context.Context, id string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for p := range f.find(id).changed {
		out = append(out, p)
	}
	return out, nil
}

func (f *fakeDocker) Export(_ context.Context, id string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	all := files{"bin/sh": "from the image"}
	for p, v := range f.find(id).changed {
		all[strings.TrimPrefix(p, "/")] = v
	}
	return io.NopCloser(bytes.NewReader(tarOf(all))), nil
}

// mounted returns what is mounted at target.
func (c *fakeContainer) mounted(target string) (kind, source string) {
	for _, x := range c.insp["Mounts"].([]any) {
		m := x.(map[string]any)
		if m["Destination"] == target {
			if m["Type"] == "volume" {
				return "volume", m["Name"].(string)
			}
			return "bind", m["Source"].(string)
		}
	}
	return "", ""
}

func (f *fakeDocker) Archive(ctx context.Context, id, p string) (io.ReadCloser, error) {
	f.mu.Lock()
	hook := f.onArchive
	f.mu.Unlock()
	if hook != nil {
		if err := hook(ctx); err != nil {
			return nil, err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.find(id)
	if c == nil {
		return nil, errNoSuch
	}
	kind, src := c.mounted(path.Clean(p))
	if kind == "" { // a file inside a mounted folder
		if f.lag > 0 {
			return nil, errNoSuch
		}
		_, dir := c.mounted(path.Dir(p))
		b, err := os.ReadFile(filepath.Join(dir, path.Base(p)))
		if err != nil {
			return nil, errNoSuch
		}
		return io.NopCloser(bytes.NewReader(tarOf(files{path.Base(p): string(b)}))), nil
	}
	if b, err := os.ReadFile(src); kind == "bind" && err == nil { // a mounted file
		if f.lag > 0 {
			b = []byte("old")
		}
		return io.NopCloser(bytes.NewReader(tarOf(files{path.Base(p): string(b)}))), nil
	}
	if err := f.step("archive", src); err != nil {
		return nil, err
	}
	if f.lag > 0 && strings.Contains(c.name, "parents") {
		f.lag--
	}
	switch kind {
	case "volume":
		return io.NopCloser(bytes.NewReader(tarOf(f.volumes[src]))), nil
	case "bind":
		return io.NopCloser(bytes.NewReader(tarOf(readFolder(src)))), nil
	}
	return nil, errNoSuch
}

func (f *fakeDocker) PutArchive(_ context.Context, id, p string, r io.Reader) error {
	in, err := untar(r)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.find(id)
	if c == nil {
		return errNoSuch
	}
	kind, src := c.mounted(path.Clean(p))
	if err := f.step("put", src); err != nil {
		return err
	}
	switch kind {
	case "volume":
		for k, v := range in {
			f.volumes[src][k] = v
		}
	case "bind":
		if f.lag == 0 { // else it goes to the old folder and is lost
			writeFolder(src, in)
		}
	default:
		if c.changed == nil {
			c.changed = files{}
		}
		for k, v := range in {
			c.changed["/"+k] = v
		}
	}
	return nil
}

func (f *fakeDocker) VolumeSizes(context.Context) (map[string]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]int64{}
	for n, v := range f.volumes {
		for _, s := range v {
			out[n] += int64(len(s))
		}
	}
	return out, nil
}

func (f *fakeDocker) Volume(_ context.Context, name string) (dockerapi.Volume, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.volumes[name] == nil {
		return dockerapi.Volume{}, errNoSuch
	}
	return f.volumeMeta[name], nil
}

func (f *fakeDocker) CreateVolume(_ context.Context, v dockerapi.Volume) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.step("create-volume", v.Name); err != nil {
		return err
	}
	f.volumes[v.Name], f.volumeMeta[v.Name] = files{}, v
	return nil
}

func (f *fakeDocker) RemoveVolume(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.volumes[name] == nil {
		return errNoSuch
	}
	delete(f.volumes, name)
	return f.step("remove-volume", name)
}

func (f *fakeDocker) Network(_ context.Context, name string) (dockerapi.Network, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, ok := f.networks[name]
	if !ok {
		return n, errNoSuch
	}
	return n, nil
}

func (f *fakeDocker) CreateNetwork(_ context.Context, n dockerapi.Network) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.networks[n.Name] = n
	return f.step("create-network", n.Name)
}

func (f *fakeDocker) RemoveNetwork(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.networks, name)
	return f.step("remove-network", name)
}

func (f *fakeDocker) Image(_ context.Context, ref string) (dockerapi.Image, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.imageID(ref)
	if id == "" {
		return dockerapi.Image{}, errNoSuch
	}
	return f.images[id], nil
}

func (f *fakeDocker) SaveImage(_ context.Context, ref string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, _ := json.Marshal(f.images[f.imageID(ref)])
	return io.NopCloser(bytes.NewReader(raw)), f.step("save-image", ref)
}

func (f *fakeDocker) LoadImage(_ context.Context, r io.Reader) error {
	var i dockerapi.Image
	if err := json.NewDecoder(r).Decode(&i); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.images[i.ID] = i
	return f.step("load-image", i.ID)
}

func (f *fakeDocker) PullImage(_ context.Context, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.step("pull", ref); err != nil {
		return err
	}
	id, ok := f.registry[ref]
	if !ok {
		return errors.New("manifest unknown")
	}
	f.images[id] = dockerapi.Image{ID: id, RepoDigests: []string{ref}}
	return nil
}

func (f *fakeDocker) TagImage(_ context.Context, src, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.images[f.imageID(src)]
	i.RepoTags = append(i.RepoTags, ref)
	f.images[i.ID] = i
	return f.step("tag", ref)
}

func (f *fakeDocker) Pullable(_ context.Context, ref string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.registry[ref]
	return ok
}

func tarOf(in files) []byte {
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	names := make([]string, 0, len(in))
	for n := range in {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		w.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(in[n])), Typeflag: tar.TypeReg})
		io.WriteString(w, in[n])
	}
	w.Close()
	return buf.Bytes()
}

func untar(r io.Reader) (files, error) {
	out := files{}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg {
			b, err := io.ReadAll(tr)
			if err != nil {
				return nil, err
			}
			out[path.Clean(h.Name)] = string(b)
		}
	}
}

func readFolder(dir string) files {
	out := files{}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			b, _ := os.ReadFile(p)
			rel, _ := filepath.Rel(dir, p)
			out[rel] = string(b)
		}
		return nil
	})
	return out
}

func writeFolder(dir string, in files) {
	for n, s := range in {
		p := filepath.Join(dir, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o644)
	}
}

// fakeMachines keeps machines as name -> content.
type fakeMachines struct {
	mu      sync.Mutex
	content map[string]string
	running map[string]bool
	log     []string
	fail    map[string]error
	listErr error
}

func newFakeMachines() *fakeMachines {
	return &fakeMachines{content: map[string]string{}, running: map[string]bool{}, fail: map[string]error{}}
}

func (m *fakeMachines) step(op, name string) error {
	m.log = append(m.log, op+" "+name)
	return m.fail[op+" "+name]
}

func (m *fakeMachines) List(context.Context) ([]engine.Workload, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.listErr != nil {
		return nil, m.listErr
	}
	var out []engine.Workload
	for n := range m.content {
		w := engine.Workload{ID: "orbstack/machine/" + n, Name: n, Kind: engine.KindMachine, State: engine.StateStopped}
		if m.running[n] {
			w.State = engine.StateRunning
		}
		out = append(out, w)
	}
	return out, nil
}

func (m *fakeMachines) Export(_ context.Context, name, file string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.step("export", name); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(m.content[name]), 0o644)
}

func (m *fakeMachines) Import(_ context.Context, file, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.step("import", name); err != nil {
		return err
	}
	b, err := os.ReadFile(file)
	m.content[name] = string(b)
	return err
}

func (m *fakeMachines) Rename(_ context.Context, from, to string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.content[to], m.running[to] = m.content[from], m.running[from]
	delete(m.content, from)
	delete(m.running, from)
	return m.step("rename", from+" "+to)
}

func (m *fakeMachines) Remove(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.content, name)
	delete(m.running, name)
	return m.step("remove", name)
}

func (m *fakeMachines) Start(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.running[name] = true
	return m.step("start", name)
}

func (m *fakeMachines) Size(context.Context, string) int64 { return 10 }

// fakeVMs is an engine of VMs whose folders are real ones. The modes say how a
// VM takes the request to shut down: "" at once, "stubborn" not at all, "late"
// a moment after the caller gave up.
type fakeVMs struct {
	engine.Provider // the rest is not used
	name, root      string

	mu         sync.Mutex
	running    map[string]bool
	mode       map[string]string
	fail       map[string]error
	log        []string
	skipped    []string
	settings   []byte
	onStart    func()
	onAsk      func()
	onList     func(call int) // while it is called, the VMs can be changed
	lists      int
	failStarts int
	copied     bool // of the last PrepareVM
	got        []byte
}

func newFakeVMs(name, root string) *fakeVMs {
	return &fakeVMs{name: name, root: root, running: map[string]bool{}, mode: map[string]string{}, fail: map[string]error{}}
}

func (v *fakeVMs) id(name string) string  { return v.name + "/vm/" + name }
func (v *fakeVMs) dir(name string) string { return filepath.Join(v.root, "vms", name) }

func (v *fakeVMs) add(name, disk string, running bool) string {
	os.MkdirAll(v.dir(name), 0o700)
	writeFolder(v.dir(name), files{"config.json": name, "disk.img": disk})
	v.running[name] = running
	return v.id(name)
}

func (v *fakeVMs) disk(name string) string {
	b, _ := os.ReadFile(filepath.Join(v.dir(name), "disk.img"))
	return string(b)
}

func (v *fakeVMs) on(name string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.running[name]
}

func (v *fakeVMs) calls() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return strings.Join(v.log, ", ")
}

func (v *fakeVMs) step(op, name string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.log = append(v.log, op+" "+name)
	return v.fail[op]
}

func (v *fakeVMs) Name() string { return v.name }

func (v *fakeVMs) Status(context.Context) engine.EngineStatus {
	return engine.EngineStatus{Engine: v.name, Available: v.fail["status"] == nil}
}

func (v *fakeVMs) List(context.Context) ([]engine.Workload, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.lists++
	if v.onList != nil {
		v.onList(v.lists)
	}
	if err := v.fail["list"]; err != nil {
		return nil, err
	}
	var out []engine.Workload
	entries, _ := os.ReadDir(filepath.Join(v.root, "vms"))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".macharbor-old") {
			continue
		}
		w := engine.Workload{ID: v.id(e.Name()), Name: e.Name(), Kind: engine.KindVM, Engine: v.name, State: engine.StateStopped}
		if v.running[e.Name()] {
			w.State = engine.StateRunning
		}
		out = append(out, w)
	}
	return out, nil
}

func (v *fakeVMs) Start(_ context.Context, id string) error {
	name := path.Base(id)
	v.mu.Lock()
	failing := v.failStarts > 0
	v.failStarts--
	v.mu.Unlock()
	if failing {
		return errors.New("not yet")
	}
	if err := v.step("start", name); err != nil {
		return err
	}
	v.mu.Lock()
	on := v.running[name]
	v.running[name] = true
	v.mu.Unlock()
	if on {
		return engine.Conflict("VM is already running")
	}
	if v.onStart != nil {
		v.onStart()
	}
	return nil
}

func (v *fakeVMs) off(name string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.running[name] = false
}

func (v *fakeVMs) Archive(_ context.Context, id string) (engine.VMArchive, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.fail["archive"]; err != nil {
		return engine.VMArchive{}, err
	}
	return engine.VMArchive{Dir: v.dir(path.Base(id)), Files: []string{"config.json", "disk.img"}, Skipped: v.skipped, Settings: v.settings}, nil
}

func (v *fakeVMs) ShutDown(ctx context.Context, id string, limit time.Duration) error {
	name := path.Base(id)
	if err := v.step("shutdown", name); err != nil {
		return err
	}
	if v.onAsk != nil {
		v.onAsk()
	}
	if v.mode[name] == "" {
		v.off(name)
		return nil
	}
	if v.mode[name] == "late" {
		time.AfterFunc(limit+30*time.Millisecond, func() { v.off(name) })
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(limit):
		return engine.ErrStillOn
	}
}

func (v *fakeVMs) VMFolders(name string) (string, string, error) {
	if !idRe.MatchString(name) {
		return "", "", engine.Invalid("invalid VM name")
	}
	return v.dir(name), filepath.Join(v.root, "staging", name), nil
}

func (v *fakeVMs) PrepareVM(_ context.Context, dir, name string, settings []byte, copied bool) (func() error, []string, error) {
	if err := v.step("prepare", name); err != nil {
		return nil, nil, err
	}
	v.copied, v.got = copied, settings
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(name), 0o600)
	return func() error { return v.step("commit", name) }, nil, nil
}

// env is a manager over the fakes.
type env struct {
	tasks      *tasklog.Log
	tart, qemu *fakeVMs
	t          *testing.T
	m          *Manager
	d          *fakeDocker
	machines   *fakeMachines
	home       string
	folder     string
	dataDir    string
	now        time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	e := &env{t: t, d: newFakeDocker(), machines: newFakeMachines(), home: root,
		folder: filepath.Join(root, "MacHarbor Backups"), dataDir: filepath.Join(root, "data"),
		now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	e.tart, e.qemu = newFakeVMs(KindTart, filepath.Join(root, "tart")), newFakeVMs(KindQEMU, filepath.Join(root, "qemu"))
	if err := os.MkdirAll(e.dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	e.d.images["sha256:web"] = dockerapi.Image{ID: "sha256:web", RepoTags: []string{"web:1"}, RepoDigests: []string{"web@sha256:web"}}
	e.d.registry["web@sha256:web"] = "sha256:web"
	e.open()
	return e
}

// open starts a manager on the same data, as after a restart.
func (e *env) open() {
	m, err := New(Options{
		Docker: e.d, Machines: e.machines, VMs: []engine.VMArchiver{e.tart, e.qemu}, DataDir: e.dataDir, DefaultFolder: e.folder,
		ComposeDir: filepath.Join(e.dataDir, "compose"), Home: e.home, Version: "test", Tasks: e.tasks,
		Now: func() time.Time { e.now = e.now.Add(time.Second); return e.now },
	})
	if err != nil {
		e.t.Fatal(err)
	}
	m.shutdownLimit, m.offWait, m.offPoll = 50*time.Millisecond, 500*time.Millisecond, 5*time.Millisecond
	e.m = m
}

func cid(id string) string { return "orbstack/container/" + id }

// backup runs a backup to its end and returns the job.
func (e *env) backup(id string, include ...string) Job {
	e.t.Helper()
	if err := e.m.StartBackup(context.Background(), id, include); err != nil {
		e.t.Fatal(err)
	}
	e.m.Wait()
	return *e.m.Status(context.Background()).Job
}

func (e *env) mustBackup(id string, include ...string) Manifest {
	e.t.Helper()
	if j := e.backup(id, include...); j.State != "done" {
		e.t.Fatalf("job: %+v", j)
	}
	return e.newest()
}

func (e *env) newest() Manifest {
	e.t.Helper()
	l := e.m.Status(context.Background()).Backups
	if len(l) == 0 {
		e.t.Fatal("no backups")
	}
	return l[0]
}

func (e *env) restore(id, mode string) Job {
	e.t.Helper()
	if err := e.m.StartRestore(context.Background(), id, mode); err != nil {
		e.t.Fatal(err)
	}
	e.m.Wait()
	return *e.m.Status(context.Background()).Job
}

// folderWith creates a Mac folder with files.
func (e *env) folderWith(name string, in files) string {
	dir := filepath.Join(e.home, name)
	os.MkdirAll(dir, 0o755)
	writeFolder(dir, in)
	return dir
}
