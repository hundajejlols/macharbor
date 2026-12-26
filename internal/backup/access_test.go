package backup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// asks makes macOS ask for permission: a look at anything in dir hangs until
// answer is called with the user's choice.
func (e *env) asks(dir string) (looks *atomic.Int32, answer func(error)) {
	looks = &atomic.Int32{}
	done := make(chan struct{})
	var once sync.Once
	var choice error
	answer = func(err error) { once.Do(func() { choice = err; close(done) }) }
	real := e.m.access.look
	e.m.access.look = func(path string) error {
		if !within(path, dir) {
			return real(path)
		}
		looks.Add(1)
		<-done
		if choice != nil {
			return choice
		}
		return real(path)
	}
	e.m.folderWait, e.m.stepWait, e.m.askWait = 20*time.Millisecond, 5*time.Millisecond, 20*time.Millisecond
	e.t.Cleanup(func() { answer(nil) })
	return looks, answer
}

var refused = &os.PathError{Op: "open", Path: "x", Err: syscall.EPERM}

func TestBackupFolderThatWaitsForPermissionIsAnError(t *testing.T) {
	e := newEnv(t)
	e.d.volumes["db"] = files{"rows": "abc"}
	id := e.d.add(spec{name: "app", image: "web:1", running: true, binds: []string{"db:/db"}})
	e.mustBackup(cid(id))
	e.d.log = nil
	looks, answer := e.asks(e.folder)

	for range 20 { // the page asks again and again
		if s := e.m.Status(context.Background()); s.Available || !strings.Contains(s.Error, "macOS") || !strings.Contains(s.Error, e.folder) {
			t.Fatalf("%+v", s)
		}
	}
	if n := looks.Load(); n != 1 {
		t.Errorf("%d looks hang, want 1", n)
	}
	err := e.m.StartBackup(context.Background(), cid(id), nil)
	if err == nil || !strings.Contains(err.Error(), "macOS") {
		t.Fatalf("err = %v", err)
	}
	if e.m.Running() || len(e.d.log) != 0 {
		t.Errorf("running %v, log %q", e.m.Running(), e.d.log)
	}
	answer(nil)
	e.m.folderWait = 5 * time.Second
	e.mustBackup(cid(id))
}

func TestChoosingAFolderThatWaitsForPermissionIsAnError(t *testing.T) {
	e := newEnv(t)
	dir := e.folderWith("Documents", files{})
	e.asks(dir)
	if err := e.m.SetFolder(filepath.Join(dir, "Backups")); err == nil || !strings.Contains(err.Error(), "macOS") {
		t.Fatalf("err = %v", err)
	}
	if s := e.m.Status(context.Background()); s.Folder != e.folder {
		t.Errorf("folder = %s", s.Folder)
	}
}

func (e *env) appWithFile() (id, file string) {
	file = filepath.Join(e.folderWith("Documents", files{"one.conf": "v1"}), "one.conf")
	return e.d.add(spec{name: "app", image: "web:1", running: true, binds: []string{file + ":/one.conf"}}), file
}

func TestFileThatWaitsForPermissionFailsBeforeTheAppStops(t *testing.T) {
	e := newEnv(t)
	id, file := e.appWithFile()
	e.asks(filepath.Dir(file))
	j := e.backup(cid(id), file)
	if j.State != JobFailed || !strings.Contains(j.Error, "macOS") || !strings.Contains(j.Error, file) {
		t.Errorf("%+v", j)
	}
	if len(e.d.log) != 0 || !e.d.find(id).running {
		t.Errorf("the app was touched: %q", e.d.log)
	}
}

func TestBackupGoesOnWhenTheUserAllows(t *testing.T) {
	e := newEnv(t)
	id, file := e.appWithFile()
	looks, answer := e.asks(filepath.Dir(file))
	e.m.askWait = 10 * time.Second
	if err := e.m.StartBackup(context.Background(), cid(id), []string{file}); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); !strings.Contains(e.m.Status(context.Background()).Job.Step, "macOS"); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("nothing tells the user to answer: %+v", e.m.Status(context.Background()).Job)
		}
	}
	answer(nil)
	e.m.Wait()
	if j := e.m.Status(context.Background()).Job; j.State != JobDone || looks.Load() != 1 {
		t.Errorf("%+v, %d looks", j, looks.Load())
	}
}

func TestBackupTellsWhereToAllowWhatWasRefused(t *testing.T) {
	e := newEnv(t)
	id, file := e.appWithFile()
	_, answer := e.asks(filepath.Dir(file))
	answer(refused)
	if j := e.backup(cid(id), file); j.State != JobFailed || !strings.Contains(j.Error, "Privacy & Security") || len(e.d.log) != 0 {
		t.Errorf("%+v, log %q", j, e.d.log)
	}
}

func TestWaitingForPermissionCanBeCanceled(t *testing.T) {
	e := newEnv(t)
	id, file := e.appWithFile()
	looks, _ := e.asks(filepath.Dir(file))
	e.m.askWait = time.Minute
	if err := e.m.StartBackup(context.Background(), cid(id), []string{file}); err != nil {
		t.Fatal(err)
	}
	for looks.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	if err := e.m.Cancel(); err != nil {
		t.Fatal(err)
	}
	e.m.Wait()
	if j := e.m.Status(context.Background()).Job; j.State != JobCanceled {
		t.Errorf("%+v", j)
	}
}

func TestComposeFileWithoutPermissionIsOnlyNoted(t *testing.T) {
	e := newEnv(t)
	id, _ := e.project()
	e.asks(filepath.Join(e.dataDir, "compose"))
	j := e.backup(cid(id))
	if j.State != JobDone || len(j.Notes) != 1 || !strings.Contains(j.Notes[0], "macOS") {
		t.Errorf("%+v", j)
	}
}

func TestRestoreIntoAFolderThatWaitsForPermissionChangesNothing(t *testing.T) {
	for _, mode := range []string{ModeCopy, ModeReplace} {
		e := newEnv(t)
		id, cfg, m := e.app()
		e.asks(cfg)
		j := e.restore(m.ID, mode)
		if j.State != JobFailed || !strings.Contains(j.Error, "macOS") {
			t.Errorf("%s: %+v", mode, j)
		}
		if !e.d.find(id).running || len(e.d.log) != 0 || readFolder(cfg)["a.conf"] != "v2" {
			t.Errorf("%s: something changed: %q", mode, e.d.log)
		}
	}
}

func TestLookFindsTheNearestFolder(t *testing.T) {
	dir := t.TempDir()
	if err := look(filepath.Join(dir, "not", "there")); err != nil {
		t.Error(err)
	}
	file := filepath.Join(dir, "f")
	os.WriteFile(file, nil, 0o600)
	if err := look(file); err != nil {
		t.Error(err)
	}
}
