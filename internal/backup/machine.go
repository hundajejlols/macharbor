package backup

import (
	"context"
	"path/filepath"

	"github.com/hundajejlols/macharbor/internal/engine"
)

const machineFile = "machine.tar.zst"

// backupMachine exports a Linux machine; OrbStack pauses it meanwhile.
func (t *task) backupMachine(ctx context.Context, tg target, dir string, man *Manifest) error {
	t.step("Exporting the machine")
	if err := t.m.o.Machines.Export(ctx, tg.name, filepath.Join(dir, machineFile)); err != nil {
		return err
	}
	t.step("Checking the export")
	f, err := hashFile(ctx, dir, machineFile, nil)
	man.Machine = &machineEntry{Running: tg.running(), File: f}
	return err
}

// restoreMachine imports a machine under a new name, or in place of the
// current one, which is deleted only after the import worked.
func (t *task) restoreMachine(ctx context.Context, man Manifest, replace bool) (string, error) {
	ms := t.m.o.Machines
	file := filepath.Join(t.folder, man.ID, man.Machine.File.Name)
	list, err := ms.List(ctx)
	if err != nil {
		return "", err
	}
	names := map[string]engine.Workload{}
	for _, w := range list {
		names[w.Name] = w
	}
	free := func(base string) string {
		return freeName(base, func(n string) bool { _, taken := names[n]; return taken })
	}
	if !replace {
		name := free(man.Name + "-copy")
		t.step("Importing the machine")
		return name, ms.Import(ctx, file, name)
	}
	running := man.Machine.Running
	cur, exists := names[man.Name]
	if !exists {
		t.step("Importing the machine")
		if err := ms.Import(ctx, file, man.Name); err != nil {
			return "", err
		}
	} else {
		running = running || cur.State == engine.StateRunning
		t.block(cur.ID)
		t.step("Backing up the current machine")
		before, err := t.backup(ctx, target{kind: KindMachine, name: man.Name, machine: &cur}, backupOptions{trigger: TriggerBeforeRestore})
		if err != nil {
			return "", err
		}
		t.j.Machine = free(man.Name + "-restore")
		if err := t.save(); err != nil {
			return "", err
		}
		t.step("Importing the machine")
		if err := ms.Import(ctx, file, t.j.Machine); err != nil {
			_ = ms.Remove(context.WithoutCancel(ctx), t.j.Machine) // half of a machine, if any
			return "", err
		}
		t.step("Replacing the machine")
		t.j.Before = before.ID
		tmp := t.j.Machine
		t.j.Machine = "" // from here on it is the only copy: never clean it up
		if err := t.save(); err != nil {
			return "", err
		}
		if err := ms.Remove(ctx, man.Name); err != nil {
			return "", failedAfter(err, before.ID)
		}
		if err := ms.Rename(ctx, tmp, man.Name); err != nil {
			return "", failedAfter(err, before.ID)
		}
	}
	if running {
		t.step("Starting the machine")
		if err := ms.Start(ctx, man.Name); err != nil {
			t.note("Could not start the machine: " + userMessage(err))
		}
	}
	return man.Name, nil
}
