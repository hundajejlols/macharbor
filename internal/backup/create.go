package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hundajejlols/macharbor/internal/dockerapi"
	"github.com/hundajejlols/macharbor/internal/engine"
)

// cleanupTime bounds the work that must happen even when a job was canceled,
// such as starting the app again.
const cleanupTime = 2 * time.Minute

// StartBackup starts a backup of the object id with the folders in include
// (paths from Plan). Settings, volumes and files changed inside the containers
// are always part of it.
func (m *Manager) StartBackup(ctx context.Context, id string, include []string) error {
	_, err := m.startBackup(ctx, id, include, TriggerManual, 0)
	return err
}

// startBackup starts a backup and returns where its end is reported. For an
// automatic one, keep is how many of the object's automatic backups stay.
func (m *Manager) startBackup(ctx context.Context, id string, include []string, trigger string, keep int) (<-chan Job, error) {
	last := m.lastJob()
	t, jobCtx, err := m.begin(ctx, Job{Action: "backup", CanCancel: true, Step: "Preparing"})
	if err != nil {
		return nil, err
	}
	tg, err := m.checkBackup(ctx, t, id, include, trigger == TriggerAuto)
	if err != nil {
		m.abandon(last)
		return nil, err
	}
	m.mu.Lock()
	m.job.Name = tg.name
	m.mu.Unlock()
	t.j.Kind, t.j.Name = tg.kind, tg.name
	t.block(tg.ids()...)
	return m.run(t, jobCtx, func() (string, error) {
		man, err := t.backup(jobCtx, tg, backupOptions{include: include, trigger: trigger})
		if err == nil && trigger == TriggerAuto {
			t.prune(tg, keep)
		}
		return man.ID, err
	}), nil
}

// checkBackup refuses what cannot work before anything is stopped. An automatic
// backup leaves some space free and does not count as the user's choice of folders.
func (m *Manager) checkBackup(ctx context.Context, t *task, id string, include []string, auto bool) (target, error) {
	tg, err := m.resolve(ctx, id)
	if err != nil {
		return tg, err
	}
	choice := map[string]bool{}
	for _, s := range tg.sources {
		if s.kind == dataVolume && !s.remote {
			continue
		}
		choice[s.name] = slices.Contains(include, s.name)
		if choice[s.name] && s.reason != "" {
			return tg, engine.Invalid(s.name + ": " + s.reason)
		}
	}
	for _, p := range include {
		if _, ok := choice[p]; !ok {
			return tg, engine.Invalid("the object does not use the folder " + p)
		}
	}
	need := int64(0)
	if tg.machine != nil {
		need = m.o.Machines.Size(ctx, tg.name)
	} else if tg.vm != nil {
		if _, need, err = vmBytes(tg.archive); err != nil {
			return tg, err
		}
	} else {
		sz := m.sizes(ctx, tg)
		need = sz.app
		for _, p := range include {
			need += sz.of[p].bytes
		}
		if len(choice) > 0 && !auto {
			if err := m.saveChoice(tg.key(), choice); err != nil {
				return tg, err
			}
		}
	}
	if free := freeBytes(t.folder); auto && need > free-autoReserve {
		return tg, engine.Conflict(fmt.Sprintf("Not enough space in the backup folder: up to %s needed, %s free, of which %s must stay free.",
			formatBytes(need), formatBytes(free), formatBytes(autoReserve)))
	}
	return tg, checkSpace(t.folder, need, "in the backup folder")
}

func checkSpace(dir string, need int64, where string) error {
	if free := freeBytes(dir); need > free {
		return engine.Conflict(fmt.Sprintf("Not enough space %s: up to %s needed, %s free.", where, formatBytes(need), formatBytes(free)))
	}
	return nil
}

type backupOptions struct {
	include []string
	trigger string
	// Before a restore: leave the app stopped, copy these places too, and
	// describe an object that is gone with the containers of the old backup.
	leaveStopped bool
	extra        []source
	old          *Manifest
}

var unsafeRe = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

// newID names a backup after its object and the time.
func (t *task) newID(name string) (string, time.Time) {
	now := t.m.o.Now()
	base := strings.TrimLeft(unsafeRe.ReplaceAllString(name, "-"), "-_.")
	if len(base) > 150 {
		base = base[:150]
	}
	if base == "" {
		base = "backup"
	}
	base += "-" + now.Format("20060102-150405")
	id := base
	for i := 2; ; i++ {
		if _, err := os.Lstat(filepath.Join(t.folder, id)); err != nil {
			return id, now
		}
		id = fmt.Sprintf("%s-%d", base, i)
	}
}

// backup writes a complete backup of tg. The app runs again afterwards,
// whatever happens, unless o.leaveStopped is set and all went well.
func (t *task) backup(ctx context.Context, tg target, o backupOptions) (man Manifest, err error) {
	id, now := t.newID(tg.name)
	man = Manifest{Format: manifestV1, ID: id, Kind: tg.kind, Name: tg.name, Created: now, Trigger: o.trigger, Version: t.m.o.Version}
	t.j.Partial = partialPrefix + id
	dir := filepath.Join(t.folder, t.j.Partial)
	if err := t.save(); err != nil {
		return man, err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return man, err
	}
	defer func() {
		if err != nil {
			if rerr := os.RemoveAll(dir); rerr != nil {
				t.note("Could not remove the unfinished backup in " + dir)
			}
		}
	}()
	switch {
	case tg.machine != nil:
		err = t.backupMachine(ctx, tg, dir, &man)
	case tg.vm != nil:
		err = t.backupVM(ctx, tg, o, dir, &man)
	default:
		err = t.backupContainers(ctx, tg, o, dir, &man)
	}
	if err != nil {
		return man, err
	}
	for _, f := range man.files() {
		man.Bytes += f.Bytes
	}
	raw, err := json.MarshalIndent(man, "", "  ")
	if err != nil {
		return man, err
	}
	if _, err = writeFile(dir, manifestName, raw); err != nil {
		return man, err
	}
	if err = os.Rename(dir, filepath.Join(t.folder, id)); err != nil {
		return man, err
	}
	t.j.Partial = ""
	return man, nil
}

func (t *task) backupContainers(ctx context.Context, tg target, o backupOptions, dir string, man *Manifest) (err error) {
	d := t.m.o.Docker
	// Everything that can happen while the app still runs comes first.
	t.step("Checking the images")
	for i, c := range tg.containers {
		if slices.ContainsFunc(man.Images, func(x imageEntry) bool { return x.ID == c.Image }) {
			continue
		}
		img, err := t.backupImage(ctx, c, dir, fmt.Sprintf("image-%d.tar.gz", i))
		if err != nil {
			return err
		}
		man.Images = append(man.Images, img)
	}
	if err := t.backupNetworks(ctx, tg, man); err != nil {
		return err
	}
	t.backupComposeFiles(ctx, tg, dir, man)

	var data []source
	data = append(data, o.extra...)
	for _, s := range tg.sources {
		switch {
		case slices.ContainsFunc(data, func(x source) bool { return x.name == s.name }):
		case s.reason == "" && (s.kind == dataVolume && !s.remote || slices.Contains(o.include, s.name)):
			data = append(data, s)
		default:
			man.Skipped = append(man.Skipped, s.name)
		}
	}
	for _, s := range data {
		if s.kind == dataFile { // the only data that MacHarbor reads itself
			if err := t.mayUse(ctx, s.name); err != nil {
				return err
			}
		}
		if s.kind == dataVolume {
			v, err := d.Volume(ctx, s.name)
			if err != nil {
				return err
			}
			man.Volumes = append(man.Volumes, v)
		}
	}
	sz := t.m.sizes(ctx, target{containers: tg.containers, sources: data})
	total := int64(0)
	for _, s := range data {
		total += sz.of[s.name].bytes
	}

	start, err := t.stop(ctx, tg)
	defer func() {
		if err != nil || !o.leaveStopped {
			start()
		} else {
			t.restart = start
		}
	}()
	if err != nil {
		return err
	}
	t.total(total)
	for i, c := range tg.containers {
		t.step("Copying the settings of " + c.name())
		e := containerEntry{Name: c.name(), Running: c.State.Running, Image: c.Image}
		if e.Inspect, err = writeFile(dir, fmt.Sprintf("container-%d.json", i), c.raw); err != nil {
			return err
		}
		if e.Changed, err = t.backupChanged(ctx, c, dir, fmt.Sprintf("files-%d.tar.gz", i)); err != nil {
			return err
		}
		man.Containers = append(man.Containers, e)
	}
	if len(tg.containers) == 0 && o.old != nil {
		if err := t.keepContainers(*o.old, dir, man); err != nil {
			return err
		}
	}
	image := ""
	if len(man.Containers) > 0 {
		image = man.Containers[0].Image
	}
	return t.backupData(ctx, image, data, dir, man)
}

// stop stops the running containers, dependents first. start starts them
// again; it works after a cancel and only once.
func (t *task) stop(ctx context.Context, tg target) (start func(), err error) {
	d := t.m.o.Docker
	var stopped []container
	start = func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTime)
		defer cancel()
		for _, c := range slices.Backward(stopped) {
			t.step("Starting " + c.name())
			if err := d.Start(cctx, c.ID); err != nil {
				t.note("Could not start “" + c.name() + "” again: " + userMessage(err))
			}
		}
		stopped, t.j.Stopped = nil, nil
	}
	for _, c := range tg.containers {
		if c.State.Running {
			t.j.Stopped = append(t.j.Stopped, c.ID)
		}
	}
	if err := t.save(); err != nil {
		t.j.Stopped = nil
		return start, err
	}
	for _, c := range slices.Backward(tg.containers) {
		if !c.State.Running {
			continue
		}
		t.step("Stopping " + c.name())
		stopped = append(stopped, c) // a canceled stop may still have worked
		if err := d.Stop(ctx, c.ID); err != nil {
			return start, err
		}
	}
	return start, nil
}

// backupImage notes how to get the image of c again. It saves the image itself
// when no registry offers it: built on this Mac, deleted there, or offline.
func (t *task) backupImage(ctx context.Context, c container, dir, name string) (imageEntry, error) {
	d := t.m.o.Docker
	e := imageEntry{ID: c.Image, Ref: c.Config.Image}
	img, err := d.Image(ctx, c.Image)
	if err != nil {
		if dockerapi.IsNotFound(err) {
			return e, engine.Conflict("The image of “" + c.name() + "” is no longer on this Mac, so the container cannot be backed up.")
		}
		return e, err
	}
	for _, digest := range img.RepoDigests {
		if d.Pullable(ctx, digest) {
			e.Digest = digest
			return e, nil
		}
	}
	ref := c.Image
	if cur, err := d.Image(ctx, c.Config.Image); err == nil && cur.ID == c.Image {
		ref = c.Config.Image // keeps the name inside the file
	}
	t.step("Saving the image of " + c.name())
	t.total(img.Size)
	rc, err := d.SaveImage(ctx, ref)
	if err != nil {
		return e, err
	}
	defer rc.Close()
	f, _, err := writeGzip(dir, name, &countReader{ctx: ctx, r: rc, add: t.add})
	e.File = &f
	return e, err
}

func (t *task) backupNetworks(ctx context.Context, tg target, man *Manifest) error {
	for _, c := range tg.containers {
		for name := range c.NetworkSettings.Networks {
			if builtinNetwork(name) || slices.ContainsFunc(man.Networks, func(n dockerapi.Network) bool { return n.Name == name }) {
				continue
			}
			n, err := t.m.o.Docker.Network(ctx, name)
			if dockerapi.IsNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			man.Networks = append(man.Networks, n)
		}
	}
	return nil
}

func builtinNetwork(name string) bool {
	return name == "bridge" || name == "host" || name == "none" || name == "default"
}

// backupComposeFiles keeps the project's Compose files. The containers are
// restored from their own settings, so a file that cannot be read is only
// noted.
func (t *task) backupComposeFiles(ctx context.Context, tg target, dir string, man *Manifest) {
	if tg.kind != KindCompose || len(tg.containers) == 0 {
		return
	}
	for i, p := range strings.Split(tg.containers[0].Config.Labels[composeFiles], ",") {
		if p == "" {
			continue
		}
		var raw []byte
		err := t.mayUse(ctx, p)
		if err == nil {
			raw, err = os.ReadFile(p)
		}
		if err == nil {
			var f File
			if f, err = writeFile(dir, fmt.Sprintf("compose-%d.yaml", i), raw); err == nil {
				man.Compose = append(man.Compose, composeEntry{Path: p, File: f})
				continue
			}
		}
		t.note("The Compose file is not in the backup: " + p + " (" + pathReason(err) + ")")
	}
}

// backupChanged saves the files that were added or changed inside c.
func (t *task) backupChanged(ctx context.Context, c container, dir, name string) (*File, error) {
	d := t.m.o.Docker
	paths, err := d.Changes(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{}
	for _, p := range paths {
		p = strings.Trim(p, "/")
		if !underAny(p, notCopied) && !slices.ContainsFunc(c.Mounts, func(m mount) bool { return within("/"+p, m.Destination) }) {
			keep[p] = true
		}
	}
	if len(keep) == 0 {
		return nil, nil
	}
	rc, err := d.Export(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(filterTar(&countReader{ctx: ctx, r: rc}, pw, keep)) }()
	f, _, err := writeGzip(dir, name, &countReader{ctx: ctx, r: pr})
	pr.CloseWithError(err)
	return &f, err
}

// keepContainers describes an object that no longer exists with the containers
// of the backup that is about to be restored, so that its leftover data can be
// brought back together with it.
func (t *task) keepContainers(old Manifest, dir string, man *Manifest) error {
	from := filepath.Join(t.folder, old.ID)
	for _, c := range old.Containers {
		c.Running = false
		for _, f := range []*File{&c.Inspect, c.Changed} {
			if f == nil {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(from, f.Name))
			if err != nil {
				return err
			}
			if _, err := writeFile(dir, f.Name, raw); err != nil {
				return err
			}
		}
		man.Containers = append(man.Containers, c)
	}
	for _, i := range old.Images {
		if i.File != nil {
			// The image was just loaded from the old backup.
			rc, err := os.Open(filepath.Join(from, i.File.Name))
			if err != nil {
				return err
			}
			w, err := createFile(dir, i.File.Name)
			if err == nil {
				if _, err = io.Copy(w, rc); err == nil {
					_, err = w.close(i.File.Name)
				} else {
					w.f.Close()
				}
			}
			rc.Close()
			if err != nil {
				return err
			}
		}
		man.Images = append(man.Images, i)
	}
	man.Networks = old.Networks
	return nil
}

// backupData copies volumes, folders and files.
func (t *task) backupData(ctx context.Context, image string, data []source, dir string, man *Manifest) error {
	if len(data) == 0 {
		return nil
	}
	loader, err := t.newLoader(ctx, image, data)
	if err != nil {
		return err
	}
	defer loader.close()
	for i, s := range data {
		t.step("Copying " + s.name)
		e := dataEntry{Kind: s.kind, Source: s.name}
		var rc io.ReadCloser
		if s.kind == dataFile {
			rc, err = tarFile(s.name)
		} else {
			rc, err = t.m.o.Docker.Archive(ctx, loader.id, loader.path(i)+"/.")
		}
		if err != nil {
			return err
		}
		e.File, e.RawBytes, err = writeGzip(dir, fmt.Sprintf("data-%d.tar.gz", i), &countReader{ctx: ctx, r: rc, add: t.add})
		rc.Close()
		if err != nil {
			return err
		}
		man.Data = append(man.Data, e)
	}
	return nil
}
