package backup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/hundajejlols/macharbor/internal/dockerapi"
	"github.com/hundajejlols/macharbor/internal/engine"
)

// Restore modes.
const (
	ModeCopy    = "copy"    // a new object next to the current one, stopped
	ModeReplace = "replace" // in place of the current one
)

var errBadSettings = engine.Conflict("The backup is damaged: the settings of a container cannot be read.")

// StartRestore brings a backup back.
func (m *Manager) StartRestore(ctx context.Context, id, mode string) error {
	if mode != ModeCopy && mode != ModeReplace {
		return engine.Invalid("mode must be copy or replace")
	}
	last := m.lastJob()
	t, ctx, err := m.begin(ctx, Job{Action: mode, CanCancel: mode == ModeCopy, Step: "Checking the backup"})
	if err != nil {
		return err
	}
	man, err := readManifest(t.folder, id)
	if err != nil {
		m.abandon(last)
		return engine.ErrNotFound
	}
	m.mu.Lock()
	m.job.Name = man.Name
	m.mu.Unlock()
	t.j.Kind, t.j.Name = man.Kind, man.Name
	m.run(t, ctx, func() (string, error) {
		t.total(man.Bytes)
		if err := verify(ctx, filepath.Join(t.folder, man.ID), man, t.add); err != nil {
			return "", err
		}
		t.total(0)
		if man.Kind == KindMachine {
			return t.restoreMachine(ctx, man, mode == ModeReplace)
		}
		if isVM(man.Kind) {
			return t.restoreVM(ctx, man, mode == ModeReplace)
		}
		r := &restore{t: t, man: man, dir: filepath.Join(t.folder, man.ID), replace: mode == ModeReplace, images: map[string]string{}}
		return r.run(ctx)
	})
	return nil
}

// failedAfter explains how to go back once the current object is gone.
func failedAfter(err error, before string) error {
	return engine.Conflict(strings.TrimSuffix(userMessage(err), ".") + "." + beforeHint(before))
}

// freeName returns base, or base with the first number that is not taken.
func freeName(base string, taken func(string) bool) string {
	name := base
	for i := 2; taken(name); i++ {
		name = fmt.Sprintf("%s%d", base, i)
	}
	return name
}

// restore brings back a container or a Compose project.
type restore struct {
	t       *task
	man     Manifest
	dir     string
	replace bool
	cs      []container       // as saved, in start order
	images  map[string]string // image ID -> name to create containers with
	names   renames
	cur     target // the current object, when it is replaced

	// What this restore made, to be removed when it fails.
	madeContainers, madeVolumes, madeNetworks, madePaths []string
	gone                                                 bool // the current containers were removed
}

func (r *restore) run(ctx context.Context) (result string, err error) {
	d := r.t.m.o.Docker
	for _, e := range r.man.Containers {
		raw, err := os.ReadFile(filepath.Join(r.dir, e.Inspect.Name))
		if err != nil {
			return "", err
		}
		c, err := parseContainer(raw)
		if err != nil || c.Name == "" {
			return "", errBadSettings
		}
		r.cs = append(r.cs, c)
	}
	if len(r.cs) == 0 {
		return "", errBadSettings
	}
	rows, err := d.Containers(ctx)
	if err != nil {
		return "", err
	}
	if r.replace {
		err = r.findCurrent(ctx, rows)
	} else {
		r.names, err = r.copyNames(ctx, rows)
	}
	if err != nil {
		return "", err
	}
	if err := checkSpace(r.t.m.o.Home, r.man.rawBytes(), "on this Mac"); err != nil {
		return "", err
	}
	for _, e := range r.man.Data {
		if e.Kind != dataVolume {
			if err := r.t.mayUse(ctx, e.Source); err != nil {
				return "", err
			}
		}
	}
	for _, i := range r.man.Images {
		if r.images[i.ID], err = r.ensureImage(ctx, i); err != nil {
			return "", err
		}
	}
	defer func() {
		if err != nil {
			err = r.undo(err)
		}
	}()
	if r.replace {
		if err := r.clear(ctx); err != nil {
			return "", err
		}
	}
	if err := r.fill(ctx); err != nil {
		return "", err
	}
	if err := r.createContainers(ctx); err != nil {
		return "", err
	}
	r.writeCompose()
	if !r.replace {
		if r.man.Kind == KindCompose {
			return r.names.project, nil
		}
		return r.names.to(r.names.containers, r.man.Name), nil
	}
	// The restored object is complete: the old folders can go.
	r.t.j.Done = true
	if err := r.t.save(); err != nil {
		slog.Warn("backup: save the journal", "err", err)
	}
	dropAside(r.t.j.Aside)
	return r.man.Name, nil
}

// findCurrent finds the object to replace and refuses when something else uses
// its name or its data.
func (r *restore) findCurrent(ctx context.Context, rows []dockerapi.Container) error {
	var mine []dockerapi.Container
	if r.man.Kind == KindCompose {
		mine = projectRows(rows, r.man.Name)
	} else {
		for _, c := range rows {
			if c.Name == r.man.Name && c.Labels[composeProject] == "" {
				mine = append(mine, c)
			}
		}
	}
	isMine := func(id string) bool {
		return slices.ContainsFunc(mine, func(c dockerapi.Container) bool { return c.ID == id })
	}
	for _, c := range rows {
		if isMine(c.ID) || c.Labels[InternalLabel] == "true" {
			continue
		}
		if slices.ContainsFunc(r.cs, func(x container) bool { return x.name() == c.Name }) {
			return engine.Conflict("The name “" + c.Name + "” now belongs to another object. Restore the backup as a copy instead.")
		}
		for _, d := range r.man.Data {
			if uses(c, d) {
				return engine.Conflict("“" + c.Name + "” also uses " + d.Source + ", so replacing it would change that object too. Restore the backup as a copy instead.")
			}
		}
	}
	cur, err := r.t.m.load(ctx, r.man.Kind, r.man.Name, mine)
	if err != nil {
		return err
	}
	r.cur = cur
	r.t.block(cur.ids()...)
	return nil
}

// uses reports whether c mounts d, a folder around it or a folder inside it.
func uses(c dockerapi.Container, d dataEntry) bool {
	return slices.ContainsFunc(c.Mounts, func(m dockerapi.Mount) bool {
		if d.Kind == dataVolume {
			return m.Type == "volume" && m.Name == d.Source
		}
		if m.Type != "bind" {
			return false
		}
		a, b := realPath(m.Source), realPath(d.Source)
		return within(a, b) || within(b, a)
	})
}

// clear backs up the current state and takes it out of the way.
func (r *restore) clear(ctx context.Context) error {
	t, d := r.t, r.t.m.o.Docker
	backups := realPath(t.folder)
	var extra []source // what the restore overwrites, even if nothing mounts it now
	var paths []string
	for _, e := range r.man.Data {
		if e.Kind == dataVolume {
			if _, err := d.Volume(ctx, e.Source); err == nil {
				extra = append(extra, source{kind: dataVolume, name: e.Source})
			} else if !dockerapi.IsNotFound(err) {
				return err
			}
			continue
		}
		if _, err := os.Lstat(e.Source); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		s, ok := folderSource(e.Source, backups)
		if !ok || s.reason != "" {
			return engine.Conflict(e.Source + " cannot be replaced. " + s.reason)
		}
		extra = append(extra, s)
		paths = append(paths, e.Source)
	}
	if len(r.cur.containers) > 0 || len(extra) > 0 {
		t.step("Backing up the current state")
		cur := r.cur
		cur.kind, cur.name = r.man.Kind, r.man.Name
		before, err := t.backup(ctx, cur, backupOptions{trigger: TriggerBeforeRestore, leaveStopped: true, extra: extra, old: &r.man})
		if err != nil {
			return err
		}
		t.j.Before = before.ID
	}
	t.total(0)
	t.step("Replacing the current state")
	if err := t.moveAside(paths); err != nil {
		return err
	}
	// From here on the containers cannot be started again.
	t.j.Stopped, r.gone = nil, true
	if err := t.save(); err != nil {
		r.gone = false
		return err
	}
	for _, c := range r.cur.containers {
		if err := d.Remove(ctx, c.ID); err != nil && !dockerapi.IsNotFound(err) {
			return err
		}
	}
	for _, e := range r.man.Data {
		if e.Kind != dataVolume {
			continue
		}
		if err := d.RemoveVolume(ctx, e.Source); err != nil && !dockerapi.IsNotFound(err) {
			return err
		}
	}
	return nil
}

// moveAside renames folders and files, so that a failed restore can put them
// back. Parents come first; what is inside them has then moved already.
func (t *task) moveAside(paths []string) error {
	slices.Sort(paths)
	for _, p := range paths {
		p = realPath(p)
		if _, err := os.Lstat(p); err != nil {
			continue
		}
		to := freeName(p+".macharbor-old", func(n string) bool { _, err := os.Lstat(n); return err == nil })
		t.j.Aside = append(t.j.Aside, aside{From: p, To: to})
		if err := t.save(); err != nil {
			return err
		}
		if err := os.Rename(p, to); err != nil {
			reason := err.Error()
			var le *os.LinkError
			if errors.As(err, &le) {
				reason = le.Err.Error()
			}
			return engine.Conflict(p + " cannot be replaced: " + reason)
		}
	}
	return nil
}

// restoreAside puts moved folders back in place of what is there now.
func restoreAside(list []aside) {
	for _, a := range slices.Backward(list) {
		if _, err := os.Lstat(a.To); err != nil {
			continue
		}
		if err := os.RemoveAll(a.From); err != nil {
			slog.Error("backup: put a folder back", "path", a.From, "kept", a.To, "err", err)
			continue
		}
		if err := os.Rename(a.To, a.From); err != nil {
			slog.Error("backup: put a folder back", "path", a.From, "kept", a.To, "err", err)
		}
	}
}

func dropAside(list []aside) {
	for _, a := range list {
		if err := os.RemoveAll(a.To); err != nil {
			slog.Warn("backup: remove the old folder", "path", a.To, "err", err)
		}
	}
}

// undo cleans up after a failed restore.
func (r *restore) undo(cause error) error {
	t, d := r.t, r.t.m.o.Docker
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTime)
	defer cancel()
	warn := func(what string, err error) {
		if err != nil && !dockerapi.IsNotFound(err) {
			slog.Warn("backup: clean up a failed restore", "object", what, "err", err)
		}
	}
	for _, id := range r.madeContainers {
		warn(id, d.Remove(ctx, id))
	}
	if t.j.Before == "" { // else the backup from before the restore brings them back
		for _, v := range r.madeVolumes {
			warn(v, d.RemoveVolume(ctx, v))
		}
		for _, n := range r.madeNetworks {
			warn(n, d.RemoveNetwork(ctx, n))
		}
		for _, p := range r.madePaths {
			warn(p, os.RemoveAll(p))
		}
	}
	restoreAside(t.j.Aside)
	if len(t.j.Aside) > 0 {
		var paths []string
		for _, a := range t.j.Aside {
			paths = append(paths, a.From)
		}
		warn("folders", t.lookAgain(ctx, r.images[r.man.Containers[0].Image], paths))
	}
	if !r.gone {
		if t.restart != nil {
			t.restart()
		}
		return cause
	}
	if t.j.Before == "" {
		return cause
	}
	return failedAfter(cause, t.j.Before)
}

var anonymousRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// copyNames finds names for a copy: the first suffix for which none of its
// containers, volumes, networks and folders exists.
func (r *restore) copyNames(ctx context.Context, rows []dockerapi.Container) (renames, error) {
	for i := 1; i < 1000; i++ {
		suffix := "-copy"
		if i > 1 {
			suffix = fmt.Sprintf("-copy%d", i)
		}
		n := r.namesWith(suffix)
		free, err := r.free(ctx, n, rows)
		if err != nil || free {
			return n, err
		}
	}
	return renames{}, engine.Conflict("There are too many copies of “" + r.man.Name + "”.")
}

func (r *restore) namesWith(suffix string) renames {
	n := renames{copied: true, containers: map[string]string{}, data: map[string]string{}, networks: map[string]string{}, ids: map[string]string{}}
	old := r.man.Name
	// rename gives "shop-web-1" the name "shop-copy-web-1".
	rename := func(name string) string {
		if r.man.Kind == KindCompose {
			for _, sep := range []string{"-", "_"} {
				if rest, ok := strings.CutPrefix(name, old+sep); ok {
					return old + suffix + sep + rest
				}
			}
		}
		return name + suffix
	}
	if r.man.Kind == KindCompose {
		n.project = old + suffix
		if r.ownCompose() != nil {
			n.composeDir = filepath.Join(r.t.m.o.ComposeDir, n.project)
		}
	}
	for _, c := range r.cs {
		n.containers[c.name()] = rename(c.name())
	}
	var paths []string
	for i, d := range r.man.Data {
		switch {
		case d.Kind != dataVolume:
			paths = append(paths, d.Source)
		case anonymousRe.MatchString(d.Source):
			n.data[d.Source] = fmt.Sprintf("%s%s-data%d", old, suffix, i)
		default:
			n.data[d.Source] = rename(d.Source)
		}
	}
	slices.Sort(paths) // a folder inside another one stays inside its copy
	var parents []string
	for _, p := range paths {
		n.data[p] = filepath.Clean(p) + suffix
		for _, parent := range parents {
			if rel, err := filepath.Rel(parent, p); err == nil && within(p, parent) {
				n.data[p] = filepath.Join(n.data[parent], rel)
				break
			}
		}
		parents = append(parents, p)
	}
	for _, net := range r.man.Networks {
		if r.man.Kind == KindCompose && net.Labels[composeProject] == old {
			n.networks[net.Name] = rename(net.Name)
		}
	}
	return n
}

func (r *restore) free(ctx context.Context, n renames, rows []dockerapi.Container) (bool, error) {
	d := r.t.m.o.Docker
	for _, c := range rows {
		if n.project != "" && c.Labels[composeProject] == n.project {
			return false, nil
		}
		for _, name := range n.containers {
			if c.Name == name {
				return false, nil
			}
		}
	}
	missing := func(err error) (bool, error) {
		if err == nil {
			return false, nil
		}
		if dockerapi.IsNotFound(err) || errors.Is(err, fs.ErrNotExist) {
			return true, nil
		}
		return false, err
	}
	paths := []string{}
	if n.composeDir != "" {
		paths = append(paths, n.composeDir)
	}
	for _, e := range r.man.Data {
		name := n.data[e.Source]
		if e.Kind != dataVolume {
			paths = append(paths, name)
			continue
		}
		_, err := d.Volume(ctx, name)
		if ok, err := missing(err); !ok || err != nil {
			return false, err
		}
	}
	for _, name := range n.networks {
		_, err := d.Network(ctx, name)
		if ok, err := missing(err); !ok || err != nil {
			return false, err
		}
	}
	for _, p := range paths {
		_, err := os.Lstat(p)
		if ok, err := missing(err); !ok || err != nil {
			return false, err
		}
	}
	return true, nil
}

// ensureImage makes the image of the backup available and returns the name to
// create containers with. An older image than the current one of that name is
// used by its digest, and the name is left alone.
func (r *restore) ensureImage(ctx context.Context, i imageEntry) (string, error) {
	t, d := r.t, r.t.m.o.Docker
	if _, err := d.Image(ctx, i.ID); dockerapi.IsNotFound(err) {
		switch {
		case i.File != nil:
			t.step("Loading the image " + i.Ref)
			rd, done, err := openGzip(r.dir, i.File.Name)
			if err != nil {
				return "", err
			}
			err = d.LoadImage(ctx, &countReader{ctx: ctx, r: rd})
			done()
			if err != nil {
				return "", err
			}
		default:
			t.step("Downloading the image " + i.Ref)
			if err := d.PullImage(ctx, i.Digest); err != nil {
				if ctx.Err() != nil {
					return "", err
				}
				if perr := d.PullImage(ctx, i.Ref); perr != nil {
					return "", engine.Conflict("The image " + i.Ref + " cannot be downloaded: " + userMessage(err))
				}
				t.note("The exact version of " + i.Ref + " is no longer offered, so the current one is used.")
				return i.Ref, nil
			}
		}
	} else if err != nil {
		return "", err
	}
	byName, err := d.Image(ctx, i.Ref)
	if err == nil && byName.ID == i.ID {
		return i.Ref, nil
	}
	if dockerapi.IsNotFound(err) && !strings.Contains(i.Ref, "@") && !strings.HasPrefix(i.Ref, "sha256:") {
		if err := d.TagImage(ctx, i.ID, i.Ref); err != nil {
			return "", err
		}
		return i.Ref, nil
	}
	return i.ID, nil
}

// fill creates networks, volumes and folders and loads the data into them.
func (r *restore) fill(ctx context.Context) error {
	t, d := r.t, r.t.m.o.Docker
	for _, n := range r.man.Networks {
		name := r.names.to(r.names.networks, n.Name)
		if _, err := d.Network(ctx, name); err == nil {
			continue
		} else if !dockerapi.IsNotFound(err) {
			return err
		}
		if name != n.Name {
			n.IPAM = nil // the original has these addresses
			n.Labels = r.projectLabels(n.Labels)
		}
		n.Name = name
		if err := d.CreateNetwork(ctx, n); err != nil {
			return err
		}
		r.madeNetworks = append(r.madeNetworks, name)
	}
	for _, v := range r.man.Volumes {
		if name := r.names.to(r.names.data, v.Name); name != v.Name {
			v.Name = name
			v.Labels = r.projectLabels(v.Labels)
		}
		if err := d.CreateVolume(ctx, v); err != nil {
			return err
		}
		r.madeVolumes = append(r.madeVolumes, v.Name)
	}
	if len(r.man.Data) == 0 {
		return nil
	}
	var data []source
	for _, e := range r.man.Data {
		s := source{kind: e.Kind, name: r.names.to(r.names.data, e.Source)}
		data = append(data, s)
		if s.kind != dataVolume {
			if _, err := os.Lstat(s.name); errors.Is(err, fs.ErrNotExist) {
				r.madePaths = append(r.madePaths, s.name)
			}
		}
	}
	image := r.images[r.man.Containers[0].Image]
	loader, err := t.newRestoreLoader(ctx, image, data)
	if err != nil {
		return err
	}
	defer loader.close()
	t.total(r.man.rawBytes())
	// A folder or file inside another folder comes after it.
	order := make([]int, len(data))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int { return strings.Compare(data[a].name, data[b].name) })
	var single []string
	for _, i := range order {
		s := data[i]
		t.step("Restoring " + s.name)
		rd, done, err := openGzip(r.dir, r.man.Data[i].File.Name)
		if err != nil {
			return err
		}
		in := &countReader{ctx: ctx, r: rd, add: t.add}
		if s.kind == dataFile {
			path := realPath(s.name)
			_ = os.Remove(path) // written already as a part of its folder
			err = untarFile(in, path)
			single = append(single, path)
		} else {
			err = d.PutArchive(ctx, loader.id, loader.path(i), in)
		}
		done()
		if err != nil {
			return err
		}
	}
	return t.waitForFiles(ctx, image, single)
}

// projectLabels gives a network or volume of a copied project its new project.
func (r *restore) projectLabels(l map[string]string) map[string]string {
	if l[composeProject] == "" {
		return l
	}
	out := map[string]string{}
	for k, v := range l {
		out[k] = v
	}
	out[composeProject] = r.names.project
	return out
}

func (r *restore) createContainers(ctx context.Context) error {
	t, d := r.t, r.t.m.o.Docker
	if r.names.ids == nil {
		r.names.ids = map[string]string{}
	}
	var start []container
	for i, c := range r.cs {
		e := r.man.Containers[i]
		t.step("Creating " + c.name())
		image, ok := r.images[e.Image]
		if !ok {
			return errBadSettings
		}
		body, err := createBody(c, r.names, image)
		if err != nil {
			return err
		}
		id, err := d.Create(ctx, r.names.to(r.names.containers, c.name()), body)
		if err != nil {
			return err
		}
		r.madeContainers = append(r.madeContainers, id)
		r.names.ids[c.ID] = id
		t.block(containerPrefix + id)
		if e.Changed != nil && !c.HostConfig.ReadonlyRootfs {
			rd, done, err := openGzip(r.dir, e.Changed.Name)
			if err != nil {
				return err
			}
			err = d.PutArchive(ctx, id, "/", &countReader{ctx: ctx, r: rd})
			done()
			if err != nil {
				return err
			}
		}
		wasRunning := slices.ContainsFunc(r.cur.containers, func(x container) bool { return x.name() == c.name() && x.State.Running })
		if r.replace && (e.Running || wasRunning) {
			start = append(start, c)
		}
	}
	for _, c := range start {
		t.step("Starting " + c.name())
		if err := d.Start(ctx, r.names.ids[c.ID]); err != nil {
			t.note("“" + c.name() + "” was restored but could not start: " + userMessage(err))
		}
	}
	return nil
}

// ownCompose is the Compose file of a project that was created in MacHarbor.
// Those of other projects stay where the user keeps them.
func (r *restore) ownCompose() *composeEntry {
	if len(r.man.Compose) != 1 || !within(r.man.Compose[0].Path, r.t.m.o.ComposeDir) {
		return nil
	}
	return &r.man.Compose[0]
}

func (r *restore) writeCompose() {
	e := r.ownCompose()
	if e == nil {
		return
	}
	dir := filepath.Join(r.t.m.o.ComposeDir, r.man.Name)
	if r.names.composeDir != "" {
		dir = r.names.composeDir
	}
	raw, err := os.ReadFile(filepath.Join(r.dir, e.File.Name))
	if err == nil {
		if err = os.MkdirAll(dir, 0o700); err == nil {
			err = os.WriteFile(filepath.Join(dir, "compose.yaml"), raw, 0o600)
		}
	}
	if err != nil {
		r.t.note("The Compose file could not be written: " + pathReason(err))
	}
}
