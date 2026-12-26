package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

const (
	// cloneFolder holds the copy that is being compressed, inside the VM's
	// folder: only on the same volume does copying take no time and no space.
	cloneFolder = ".macharbor-backup"
	// holeRatio: a compressed hole takes less than this part of its size.
	holeRatio = 200

	defaultShutdownLimit = 3 * time.Minute
	defaultOffPoll       = time.Second
)

func isVM(kind string) bool { return kind == KindTart || kind == KindQEMU }

// archiver returns the engine of the VM behind a workload ID, or nil.
func (m *Manager) archiver(id string) engine.VMArchiver {
	kind, rest, _ := strings.Cut(id, "/")
	if !isVM(kind) || !strings.HasPrefix(rest, string(engine.KindVM)+"/") {
		return nil
	}
	i := slices.IndexFunc(m.o.VMs, func(a engine.VMArchiver) bool { return a.Name() == kind })
	if i < 0 {
		return nil
	}
	return m.o.VMs[i]
}

func findVM(ctx context.Context, a engine.VMArchiver, id string) (engine.Workload, error) {
	list, err := a.List(ctx)
	if err != nil {
		return engine.Workload{}, err
	}
	i := slices.IndexFunc(list, func(w engine.Workload) bool { return w.ID == id })
	if i < 0 {
		return engine.Workload{}, engine.ErrNotFound
	}
	return list[i], nil
}

// resolveVM names the VM also when it cannot be backed up now.
func (m *Manager) resolveVM(ctx context.Context, id string) (target, error) {
	a := m.archiver(id)
	if a == nil {
		return target{}, engine.ErrNotFound
	}
	w, err := findVM(ctx, a, id)
	if err != nil {
		return target{}, err
	}
	t := target{kind: a.Name(), name: w.Name, vm: &w}
	if t.archive, err = a.Archive(ctx, id); err != nil {
		return t, err
	}
	if w.State != engine.StateRunning && w.State != engine.StateStopped {
		return t, engine.Conflict("This VM is starting or stopping. Try again in a moment.")
	}
	return t, nil
}

// vmBytes is the space of the VM's files on its disk, and what a backup of
// them may need at most.
func vmBytes(a engine.VMArchive) (used, need int64, err error) {
	for _, f := range a.Files {
		u, size, err := allocated(filepath.Join(a.Dir, f))
		if err != nil {
			return 0, 0, err
		}
		used += u
		need += u + size/holeRatio
	}
	return used, need, nil
}

// backupVM shuts a VM down, clones its files, starts it again and compresses
// the clone. The VM runs again afterwards, whatever happens, unless
// o.leaveStopped is set and all went well.
func (t *task) backupVM(ctx context.Context, tg target, o backupOptions, dir string, man *Manifest) (err error) {
	a, src := t.m.archiver(tg.vm.ID), tg.archive
	e := &vmEntry{Running: tg.running(), Settings: src.Settings}
	man.VM, man.Skipped = e, src.Skipped
	if e.DiskBytes, _, err = vmBytes(src); err != nil {
		return err
	}
	clone := filepath.Join(src.Dir, cloneFolder)
	if err := os.RemoveAll(clone); err != nil {
		return err
	}
	t.j.Clone = clone
	if e.Running {
		t.j.VM = tg.vm.ID
	}
	defer func() {
		if rerr := os.RemoveAll(clone); rerr != nil {
			t.note("Could not remove the temporary copy in " + clone)
			return
		}
		t.j.Clone = ""
	}()
	if err := t.save(); err != nil {
		t.j.VM = ""
		return err
	}
	if e.Running {
		defer func() {
			if err != nil || !o.leaveStopped {
				t.startVMAgain(ctx)
			} else {
				t.restart = func() { t.startVMAgain(ctx) }
			}
		}()
		t.step("Shutting down")
		if err := a.ShutDown(ctx, tg.vm.ID, t.m.shutdownLimit); errors.Is(err, engine.ErrStillOn) {
			return engine.Conflict(fmt.Sprintf("“%s” did not shut down within 3 minutes, so it was not backed up. Shut it down yourself and try again.", tg.name))
		} else if err != nil {
			if errors.As(err, new(*engine.ConflictError)) {
				t.j.VM = "" // it was not asked, so there is nothing to undo
			}
			return err
		}
	}
	t.step("Copying")
	if err := cloneFiles(ctx, src, clone); err != nil {
		return err
	}
	if err := t.checkOff(ctx, tg.vm.ID); err != nil {
		return err
	}
	if !o.leaveStopped {
		t.startVMAgain(ctx)
	}
	return t.compressVM(ctx, src.Files, clone, dir, e)
}

// checkOff refuses to go on when somebody started the VM in the meantime.
func (t *task) checkOff(ctx context.Context, id string) error {
	w, err := findVM(ctx, t.m.archiver(id), id)
	if err != nil {
		return err
	}
	if w.State == engine.StateStopped {
		return nil
	}
	t.j.VM = "" // it runs already
	return engine.Conflict("“" + t.j.Name + "” was started in the meantime, so it was left as it is. Try again.")
}

// cloneFiles copies the files of a VM: at once and without using space on
// APFS, and as an ordinary copy elsewhere.
func cloneFiles(ctx context.Context, src engine.VMArchive, to string) error {
	if err := os.Mkdir(to, 0o700); err != nil {
		return err
	}
	args := []string{"-c"}
	for _, f := range src.Files {
		args = append(args, filepath.Join(src.Dir, f))
	}
	out, err := exec.CommandContext(ctx, "/bin/cp", append(args, to+"/")...).CombinedOutput()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("copy the VM: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (t *task) compressVM(ctx context.Context, names []string, from, to string, e *vmEntry) error {
	total := int64(0)
	for _, n := range names {
		_, size, err := allocated(filepath.Join(from, n))
		if err != nil {
			return err
		}
		total += size
	}
	t.step("Compressing")
	t.total(total)
	for _, n := range names {
		f, err := os.Open(filepath.Join(from, n))
		if err != nil {
			return err
		}
		x := vmFile{Name: n}
		x.File, x.RawBytes, err = writeGzip(to, n+".gz", &countReader{ctx: ctx, r: f, add: t.add})
		f.Close()
		if err != nil {
			return err
		}
		e.Files = append(e.Files, x)
	}
	return nil
}

// startVMAgain starts the VM that this job shut down, once. It works after a
// cancel.
func (t *task) startVMAgain(ctx context.Context) {
	if t.j.VM == "" {
		return
	}
	t.step("Starting “" + t.j.Name + "”")
	err := t.m.startVM(context.WithoutCancel(ctx), t.j.VM)
	switch {
	case errors.Is(err, engine.ErrStillOn):
		t.note("“" + t.j.Name + "” is still on, but it was asked to shut down and may still shut down. Start it again if it does.")
	case err != nil:
		t.note("Could not start “" + t.j.Name + "” again: " + userMessage(err))
	}
	t.j.VM = ""
	if err := t.save(); err != nil {
		slog.Warn("backup: save the journal", "err", err)
	}
}

// startVM starts a VM that was asked to shut down. The request cannot be taken
// back, so it first waits until the VM is off. A failed start is tried again
// until the time is over. A VM that is gone needs nothing.
func (m *Manager) startVM(ctx context.Context, id string) error {
	a := m.archiver(id)
	if a == nil {
		return engine.Conflict("this kind of VM is not available")
	}
	deadline := time.Now().Add(m.offWait)
	for {
		w, err := findVM(ctx, a, id)
		if errors.Is(err, engine.ErrNotFound) {
			return nil
		}
		if err == nil && w.State == engine.StateStopped {
			if err = a.Start(ctx, id); err == nil {
				return nil
			}
			if w, lerr := findVM(ctx, a, id); lerr == nil && w.State == engine.StateRunning {
				return nil // somebody else was faster
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(deadline) {
			if err != nil {
				return err
			}
			return engine.ErrStillOn
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.offPoll):
		}
	}
}

var engineLabel = map[string]string{KindTart: "Tart", KindQEMU: "QEMU"}

// restoreVM makes a copy of a VM, or puts the saved one in place of the current
// one. The new VM is complete before the current one is shut down, and the
// current one is deleted only when the new one is in its place.
func (t *task) restoreVM(ctx context.Context, man Manifest, replace bool) (string, error) {
	vmID := func(name string) string { return man.Kind + "/" + string(engine.KindVM) + "/" + name }
	a := t.m.archiver(vmID(man.Name))
	if a == nil || !a.Status(ctx).Available {
		return "", engine.Conflict(engineLabel[man.Kind] + " is not available, so this VM cannot be restored.")
	}
	list, err := a.List(ctx)
	if err != nil {
		return "", err
	}
	listed := func(name string) bool {
		return slices.ContainsFunc(list, func(w engine.Workload) bool { return w.Name == name })
	}
	if _, _, err := a.VMFolders(man.Name); err != nil {
		return "", err
	}
	name := man.Name
	if !replace {
		base := name
		if len(base) > 50 { // the engines limit the length
			base = base[:50]
		}
		name = freeName(base+"-copy", func(n string) bool {
			live, _, err := a.VMFolders(n)
			return listed(n) || err == nil && exists(live)
		})
	}
	id := vmID(name)
	live, staging, err := a.VMFolders(name)
	if err != nil {
		return "", err
	}
	t.block(id)
	current := replace && listed(name)
	if !current && exists(live) {
		return "", engine.Conflict("Something else is in the folder " + live + ".")
	}
	if err := t.checkRestoreSpace(ctx, man, live, id, current); err != nil {
		return "", err
	}

	t.j.Staging = staging
	if err := t.save(); err != nil {
		return "", err
	}
	defer t.m.removeStaging(staging)
	if err := os.RemoveAll(staging); err != nil {
		return "", err
	}
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return "", err
	}
	total := int64(0)
	for _, f := range man.VM.Files {
		total += f.RawBytes
	}
	t.step("Unpacking")
	t.total(total)
	for _, f := range man.VM.Files {
		if err := unpackSparse(ctx, filepath.Join(t.folder, man.ID), f.File.Name, filepath.Join(staging, f.Name), f.RawBytes, t.add); err != nil {
			return "", err
		}
	}
	t.total(0)
	if !sameDisk(staging, filepath.Dir(live)) {
		return "", engine.Conflict("The folders " + filepath.Dir(live) + " and " + filepath.Dir(staging) + " must be on the same disk.")
	}
	commit, notes, err := a.PrepareVM(ctx, staging, name, man.VM.Settings, !replace)
	if err != nil {
		return "", err
	}
	if current {
		err = t.swapVM(ctx, man, id, live, staging, commit)
	} else if err = os.Rename(staging, live); err == nil {
		if err = commit(); err != nil {
			_ = os.RemoveAll(live) // this restore made it
		}
	}
	if err != nil {
		return "", err
	}
	for _, n := range notes {
		t.note(n)
	}
	if replace {
		if man.VM.Running && !current {
			t.j.VM = id
		}
		t.startVMAgain(ctx)
	}
	return name, nil
}

// checkRestoreSpace refuses what cannot work before anything is changed: too
// little space, or a current VM that cannot be backed up first.
func (t *task) checkRestoreSpace(ctx context.Context, man Manifest, live, id string, current bool) error {
	disk := filepath.Dir(live)
	if err := os.MkdirAll(disk, 0o700); err != nil {
		return err
	}
	need, before := man.VM.DiskBytes, int64(0)
	if current {
		tg, err := t.m.resolveVM(ctx, id)
		if err != nil {
			return err
		}
		if _, before, err = vmBytes(tg.archive); err != nil {
			return err
		}
		if err := checkSpace(t.folder, before, "in the backup folder"); err != nil {
			return err
		}
	}
	if sameDisk(disk, t.folder) {
		need += before
	}
	return checkSpace(disk, need, "on this Mac")
}

// swapVM backs up the current VM, which stays off, and puts the prepared one in
// its place. After an error the current one is back and runs as before.
func (t *task) swapVM(ctx context.Context, man Manifest, id, live, staging string, commit func() error) (err error) {
	tg, err := t.m.resolveVM(ctx, id)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			restoreAside(t.j.Aside)
			t.j.Aside, t.j.Done = nil, false
			t.startVMAgain(ctx) // also when the backup was made but could not be finished
		}
	}()
	before, err := t.backup(ctx, tg, backupOptions{trigger: TriggerBeforeRestore, leaveStopped: true})
	if err != nil {
		return err
	}
	t.j.Before = before.ID
	t.step("Replacing the VM")
	if err := t.checkOff(ctx, id); err != nil { // the backup took a while
		return err
	}
	if err := t.moveAside([]string{live}); err != nil {
		return err
	}
	if err := os.Rename(staging, live); err != nil {
		return err
	}
	if err := commit(); err != nil {
		return err
	}
	was := t.j.VM
	t.j.Done = true
	if man.VM.Running {
		t.j.VM = id
	}
	if err := t.save(); err != nil { // then the old VM must stay
		t.j.VM = was
		return err
	}
	dropAside(t.j.Aside)
	return nil
}

// removeStaging deletes a folder that a restore prepared, and nothing else.
func (m *Manager) removeStaging(dir string) {
	if dir == "" {
		return
	}
	for _, a := range m.o.VMs {
		if _, staging, err := a.VMFolders(filepath.Base(dir)); err == nil && staging == dir {
			if err := os.RemoveAll(dir); err != nil {
				slog.Warn("backup: remove the unfinished VM", "path", dir, "err", err)
			}
			_ = os.Remove(filepath.Dir(dir)) // when it is empty
			return
		}
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

type vmEntry struct {
	Running   bool            `json:"running"`
	DiskBytes int64           `json:"diskBytes"` // on the disk of the Mac
	Settings  json.RawMessage `json:"settings,omitempty"`
	Files     []vmFile        `json:"files"`
}

type vmFile struct {
	Name     string `json:"name"` // in the folder of the VM
	RawBytes int64  `json:"rawBytes"`
	File     File   `json:"file"` // compressed
}

func (e *vmEntry) check() error {
	if e == nil || len(e.Files) == 0 {
		return errors.New("no VM in the backup")
	}
	seen := map[string]bool{}
	for _, f := range e.Files {
		if !idRe.MatchString(f.Name) || seen[f.Name] || f.RawBytes < 0 {
			return fmt.Errorf("invalid file %q of the VM", f.Name)
		}
		seen[f.Name] = true
	}
	return nil
}
