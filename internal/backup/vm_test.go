package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// leftovers lists what a job of VMs must not leave behind.
func (e *env) leftovers() []string {
	var out []string
	filepath.WalkDir(e.home, func(p string, _ os.DirEntry, _ error) error {
		n := filepath.Base(p)
		if n == cloneFolder || strings.HasPrefix(n, partialPrefix) || strings.Contains(n, ".macharbor-old") || filepath.Base(filepath.Dir(p)) == "staging" {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func (e *env) clean() {
	e.t.Helper()
	if l := e.leftovers(); len(l) > 0 {
		e.t.Errorf("left behind: %v", l)
	}
}

func (e *env) unpacked(m Manifest, file string) string {
	e.t.Helper()
	r, done, err := openGzip(filepath.Join(e.folder, m.ID), file+".gz")
	if err != nil {
		e.t.Fatal(err)
	}
	defer done()
	b, err := io.ReadAll(r)
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

func TestBackupVMRunsAgainBeforeItIsCompressed(t *testing.T) {
	e := newEnv(t)
	id := e.tart.add("web", "before", true)
	e.tart.onStart = func() { writeFolder(e.tart.dir("web"), files{"disk.img": "after"}) }
	m := e.mustBackup(id)
	if e.tart.calls() != "shutdown web, start web" || !e.tart.on("web") {
		t.Errorf("calls = %s", e.tart.calls())
	}
	if e.unpacked(m, "disk.img") != "before" || e.tart.disk("web") != "after" {
		t.Errorf("saved = %q, now = %q", e.unpacked(m, "disk.img"), e.tart.disk("web"))
	}
	e.clean()
}

func TestBackupVMFiles(t *testing.T) {
	e := newEnv(t)
	e.qemu.skipped, e.qemu.settings = []string{"/isos/a.iso"}, []byte(`{"a":1}`)
	m := e.mustBackup(e.qemu.add("web", "data", true))
	if m.Kind != KindQEMU || m.Name != "web" || m.VM == nil || !m.VM.Running || m.VM.DiskBytes <= 0 || len(m.VM.Files) != 2 || m.Bytes <= 0 {
		t.Fatalf("manifest = %+v, vm = %+v", m, m.VM)
	}
	if !reflect.DeepEqual(m.Skipped, e.qemu.skipped) || !strings.Contains(string(m.VM.Settings), `"a": 1`) {
		t.Errorf("skipped = %v, settings = %s", m.Skipped, m.VM.Settings)
	}
	if e.unpacked(m, "config.json") != "web" || m.VM.Files[1].RawBytes != 4 {
		t.Errorf("files = %+v", m.VM.Files)
	}
	if err := verify(context.Background(), filepath.Join(e.folder, m.ID), m, nil); err != nil {
		t.Error(err)
	}
	p, err := e.m.Plan(context.Background(), e.qemu.id("web"))
	if err != nil || p.Kind != KindQEMU || !p.Running || p.AppBytes <= 0 {
		t.Errorf("plan = %+v, %v", p, err)
	}
}

func TestBackupStoppedVM(t *testing.T) {
	e := newEnv(t)
	m := e.mustBackup(e.tart.add("web", "data", false))
	if m.VM.Running || e.tart.calls() != "" || e.tart.on("web") {
		t.Errorf("vm = %+v, calls = %s", m.VM, e.tart.calls())
	}
	e.clean()
}

func TestBackupVMThatDoesNotShutDown(t *testing.T) {
	e := newEnv(t)
	id := e.tart.add("web", "data", true)
	e.tart.mode["web"] = "stubborn"
	j := e.backup(id)
	if j.State != JobFailed || j.Error != "“web” did not shut down within 3 minutes, so it was not backed up. Shut it down yourself and try again." {
		t.Errorf("job = %+v", j)
	}
	if len(j.Notes) != 1 || !strings.Contains(j.Notes[0], "may still shut down") || !e.tart.on("web") {
		t.Errorf("notes = %q, on = %v", j.Notes, e.tart.on("web"))
	}
	if n := len(e.m.Status(context.Background()).Backups); n != 0 {
		t.Errorf("%d backups", n)
	}
	e.clean()
}

func TestBackupVMThatShutsDownLate(t *testing.T) {
	e := newEnv(t)
	id := e.tart.add("web", "data", true)
	e.tart.mode["web"] = "late"
	if j := e.backup(id); j.State != JobFailed || len(j.Notes) != 0 || !e.tart.on("web") || !strings.Contains(e.tart.calls(), "start web") {
		t.Errorf("job = %+v, calls = %s", j, e.tart.calls())
	}
}

func TestCancelDuringShutdownAndCompression(t *testing.T) {
	for _, during := range []string{"shutdown", "compression"} {
		e := newEnv(t)
		id := e.tart.add("web", "data", true)
		cancel := func() {
			if err := e.m.Cancel(); err != nil {
				t.Errorf("%s: %v", during, err)
			}
		}
		if during == "shutdown" {
			e.tart.mode["web"], e.tart.onAsk = "late", cancel
		} else {
			e.tart.onStart = cancel
		}
		if j := e.backup(id); j.State != JobCanceled || !e.tart.on("web") {
			t.Errorf("%s: job = %+v, on = %v", during, j, e.tart.on("web"))
		}
		e.clean()
	}
}

func TestBackupVMChecksFirst(t *testing.T) {
	e := newEnv(t)
	id := e.tart.add("web", "data", true)
	os.Truncate(filepath.Join(e.tart.dir("web"), "disk.img"), 1<<50) // a hole: 1/200 of it does not fit either
	if err := e.m.StartBackup(context.Background(), id, nil); err == nil || !strings.Contains(err.Error(), "Not enough space") {
		t.Errorf("no space: %v", err)
	}
	os.Truncate(filepath.Join(e.tart.dir("web"), "disk.img"), 4)
	e.tart.fail["archive"] = engine.Conflict("suspended")
	if err := e.m.StartBackup(context.Background(), id, nil); err == nil || err.Error() != "suspended" {
		t.Errorf("refused by the engine: %v", err)
	}
	if err := e.m.StartBackup(context.Background(), "tart/vm/gone", nil); !errors.Is(err, engine.ErrNotFound) {
		t.Errorf("gone: %v", err)
	}
	if e.tart.calls() != "" {
		t.Errorf("calls = %s", e.tart.calls())
	}
}

func TestSameNameInBothEngines(t *testing.T) {
	e := newEnv(t)
	a, b := e.tart.add("x", "tart", false), e.qemu.add("x", "qemu", false)
	for range 2 {
		for _, id := range []string{a, b} {
			ended, err := e.m.startBackup(context.Background(), id, nil, TriggerAuto, 1)
			if err != nil {
				t.Fatal(err)
			}
			if j := <-ended; j.State != JobDone {
				t.Fatalf("job = %+v", j)
			}
			e.m.Wait()
		}
	}
	got := map[string]string{}
	for _, m := range e.m.Status(context.Background()).Backups {
		got[m.Kind] += e.unpacked(m, "disk.img")
	}
	if !reflect.DeepEqual(got, map[string]string{KindTart: "tart", KindQEMU: "qemu"}) {
		t.Errorf("backups = %v", got)
	}
}

func TestManifestRefusesBadVM(t *testing.T) {
	good := func() Manifest {
		return Manifest{Format: 1, ID: "x-1", Kind: KindQEMU, Name: "x", VM: &vmEntry{Files: []vmFile{{Name: "disk.img", File: File{Name: "disk.img.gz"}}}}}
	}
	if err := good().check("x-1"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../x", "a/b", "", "..", ".x"} {
		m := good()
		m.VM.Files[0].Name = name
		if m.check("x-1") == nil {
			t.Errorf("file %q was accepted", name)
		}
		m = good()
		m.VM.Files[0].File.Name = name
		if m.check("x-1") == nil {
			t.Errorf("stored file %q was accepted", name)
		}
	}
	m := good()
	m.VM.Files = append(m.VM.Files, m.VM.Files[0])
	if m.check("x-1") == nil {
		t.Error("the same file twice was accepted")
	}
	m.VM = nil
	if m.check("x-1") == nil {
		t.Error("no VM was accepted")
	}
}

func (e *env) interrupted(j journal) {
	e.t.Helper()
	raw, _ := json.Marshal(j)
	if err := os.WriteFile(filepath.Join(e.dataDir, "backup-job.json"), raw, 0o600); err != nil {
		e.t.Fatal(err)
	}
	e.open()
}

func TestRecoverStartsTheVM(t *testing.T) {
	for _, on := range []bool{false, true} { // still on: it is about to go off
		e := newEnv(t)
		e.d.fail["containers"] = errors.New("no OrbStack")
		id := e.tart.add("web", "data", on)
		clone := filepath.Join(e.tart.dir("web"), cloneFolder)
		os.MkdirAll(clone, 0o700)
		os.MkdirAll(filepath.Join(e.folder, partialPrefix+"web-1"), 0o700)
		e.interrupted(journal{Action: "backup", Kind: KindTart, Name: "web", VM: id, Clone: clone, Folder: e.folder, Partial: partialPrefix + "web-1"})
		if on {
			e.tart.onStart = nil
			go e.tart.off("web")
		}
		if err := e.m.Recover(context.Background()); err != nil {
			t.Fatal(err)
		}
		if j := e.m.Status(context.Background()).Job; j == nil || j.State != JobFailed || !e.tart.on("web") {
			t.Errorf("job = %+v, on = %v", j, e.tart.on("web"))
		}
		e.clean()
		if e.m.Recover(context.Background()) != nil || e.m.journal != nil {
			t.Error("the journal is still there")
		}
	}
}

func TestRecoverWhenTheVMIsGone(t *testing.T) {
	e := newEnv(t)
	e.interrupted(journal{Action: "backup", Kind: KindTart, Name: "web", VM: "tart/vm/web"})
	if err := e.m.Recover(context.Background()); err != nil || e.tart.calls() != "" {
		t.Errorf("err = %v, calls = %s", err, e.tart.calls())
	}
}

func TestRecoverDeletesOnlyItsOwnClone(t *testing.T) {
	e := newEnv(t)
	dir := e.folderWith("precious", files{"a": "b"})
	e.interrupted(journal{Action: "backup", Kind: KindTart, Name: "web", Clone: dir})
	if err := e.m.Recover(context.Background()); err != nil || readFolder(dir)["a"] != "b" {
		t.Errorf("err = %v, folder = %v", err, readFolder(dir))
	}
}

func TestUnpackSparse(t *testing.T) {
	const size = 64 << 20
	raw := make([]byte, size)
	for i := range 1 << 20 {
		raw[20<<20+i+3] = byte(i) | 1
	}
	dir := t.TempDir()
	if _, _, err := writeGzip(dir, "d.gz", &countReader{ctx: context.Background(), r: bytes.NewReader(raw)}); err != nil {
		t.Fatal(err)
	}
	dst, sum := filepath.Join(dir, "d"), int64(0)
	if err := unpackSparse(context.Background(), dir, "d.gz", dst, size, func(n int64) { sum += n }); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	used, _, _ := allocated(dst)
	if !bytes.Equal(got, raw) || used > 4<<20 || sum != size {
		t.Errorf("equal = %v, used = %d, progress = %d", bytes.Equal(got, raw), used, sum)
	}
	if err := unpackSparse(context.Background(), dir, "d.gz", dst, size, nil); err == nil {
		t.Error("an existing file was overwritten")
	}
	for i, wrong := range []int64{size - 1, size + 1} {
		if err := unpackSparse(context.Background(), dir, "d.gz", dst+strings.Repeat("x", i+1), wrong, nil); err == nil {
			t.Errorf("size %d was accepted", wrong)
		}
	}
}

func TestRestoreVMAsACopy(t *testing.T) {
	e := newEnv(t)
	e.tart.settings = []byte(`{"a":1}`)
	m := e.mustBackup(e.tart.add("web", "old", true))
	writeFolder(e.tart.dir("web"), files{"disk.img": "new"})
	for _, want := range []string{"web-copy", "web-copy2"} {
		if j := e.restore(m.ID, ModeCopy); j.State != JobDone || j.Result != want {
			t.Fatalf("job = %+v", j)
		}
		if e.tart.disk(want) != "old" || e.tart.on(want) || !e.tart.copied || !strings.Contains(string(e.tart.got), `"a": 1`) {
			t.Errorf("%s: disk = %q, on = %v, copied = %v, settings = %s", want, e.tart.disk(want), e.tart.on(want), e.tart.copied, e.tart.got)
		}
	}
	if e.tart.disk("web") != "new" || strings.Count(e.tart.calls(), "shutdown") != 1 {
		t.Errorf("the original: %q, calls = %s", e.tart.disk("web"), e.tart.calls())
	}
	e.clean()
}

func TestReplaceVM(t *testing.T) {
	for _, on := range []bool{true, false} {
		e := newEnv(t)
		m := e.mustBackup(e.tart.add("web", "old", false))
		writeFolder(e.tart.dir("web"), files{"disk.img": "new"})
		e.tart.running["web"] = on
		if j := e.restore(m.ID, ModeReplace); j.State != JobDone || j.Result != "web" || len(j.Notes) > 0 {
			t.Fatalf("job = %+v", j)
		}
		if e.tart.disk("web") != "old" || e.tart.on("web") != on || e.tart.copied {
			t.Errorf("disk = %q, on = %v, copied = %v", e.tart.disk("web"), e.tart.on("web"), e.tart.copied)
		}
		if b := e.newest(); b.Trigger != TriggerBeforeRestore || e.unpacked(b, "disk.img") != "new" {
			t.Errorf("before the restore: %+v", b)
		}
		if on && strings.Count(e.tart.calls(), "start") != 1 {
			t.Errorf("started more than once: %s", e.tart.calls())
		}
		e.clean()
	}
}

func TestReplaceVMThatIsGone(t *testing.T) {
	e := newEnv(t)
	m := e.mustBackup(e.tart.add("web", "old", true))
	os.RemoveAll(e.tart.dir("web"))
	e.tart.off("web")
	if j := e.restore(m.ID, ModeReplace); j.State != JobDone || j.Result != "web" || e.tart.disk("web") != "old" || !e.tart.on("web") || e.tart.copied {
		t.Errorf("job = %+v, disk = %q, on = %v", j, e.tart.disk("web"), e.tart.on("web"))
	}
	e.clean()
}

func TestReplaceVMGoesBackAfterAnError(t *testing.T) {
	for _, op := range []string{"prepare", "commit", "archive"} {
		e := newEnv(t)
		m := e.mustBackup(e.tart.add("web", "old", true))
		writeFolder(e.tart.dir("web"), files{"disk.img": "new"})
		e.tart.fail[op] = errors.New("no luck")
		if j := e.restore(m.ID, ModeReplace); j.State != JobFailed || !strings.Contains(j.Error, "no luck") {
			t.Errorf("%s: job = %+v", op, j)
		}
		if e.tart.disk("web") != "new" || !e.tart.on("web") {
			t.Errorf("%s: disk = %q, on = %v", op, e.tart.disk("web"), e.tart.on("web"))
		}
		if op != "commit" && strings.Count(e.tart.calls(), "shutdown") != 1 {
			t.Errorf("%s: shut down for nothing: %s", op, e.tart.calls())
		}
		e.clean()
	}
}

func TestReplaceVMThatDoesNotShutDown(t *testing.T) {
	e := newEnv(t)
	m := e.mustBackup(e.tart.add("web", "old", true))
	writeFolder(e.tart.dir("web"), files{"disk.img": "new"})
	e.tart.mode["web"] = "stubborn"
	if j := e.restore(m.ID, ModeReplace); j.State != JobFailed || e.tart.disk("web") != "new" || !e.tart.on("web") {
		t.Errorf("job = %+v, disk = %q", j, e.tart.disk("web"))
	}
	e.clean()
}

func TestRecoverDuringTheSwap(t *testing.T) {
	for _, done := range []bool{false, true} {
		e := newEnv(t)
		id := e.tart.add("web", "restored", false)
		old := e.tart.dir("web") + ".macharbor-old"
		writeFolder(old, files{"disk.img": "current"})
		_, staging, _ := e.tart.VMFolders("web")
		os.MkdirAll(staging, 0o700)
		e.interrupted(journal{Action: ModeReplace, Kind: KindTart, Name: "web", VM: id, Staging: staging, Done: done,
			Aside: []aside{{From: e.tart.dir("web"), To: old}}})
		if err := e.m.Recover(context.Background()); err != nil {
			t.Fatal(err)
		}
		want := map[bool]string{false: "current", true: "restored"}[done]
		if e.tart.disk("web") != want || !e.tart.on("web") {
			t.Errorf("done %v: disk = %q, on = %v", done, e.tart.disk("web"), e.tart.on("web"))
		}
		e.clean()
	}
	e := newEnv(t)
	dir := e.folderWith("precious", files{"a": "b"})
	e.interrupted(journal{Action: ModeCopy, Kind: KindTart, Name: "web", Staging: dir})
	if err := e.m.Recover(context.Background()); err != nil || readFolder(dir)["a"] != "b" {
		t.Errorf("a folder that is not for restores: %v, %v", err, readFolder(dir))
	}
}

func TestRestoreVMChecks(t *testing.T) {
	e := newEnv(t)
	m := e.mustBackup(e.tart.add("web", "old", false))
	edit := func(change func(*Manifest)) string {
		x := m
		vm := *m.VM
		x.VM = &vm
		change(&x)
		raw, _ := json.Marshal(x)
		os.WriteFile(filepath.Join(e.folder, m.ID, manifestName), raw, 0o600)
		return e.restore(m.ID, ModeCopy).Error
	}
	if msg := edit(func(x *Manifest) { x.Name = "../../x" }); msg != "invalid VM name" {
		t.Errorf("bad name: %q", msg)
	}
	if msg := edit(func(x *Manifest) { x.VM.DiskBytes = 1 << 60 }); !strings.Contains(msg, "Not enough space") {
		t.Errorf("space: %q", msg)
	}
	e.tart.fail["status"] = errors.New("x")
	if msg := edit(func(*Manifest) {}); msg != "Tart is not available, so this VM cannot be restored." {
		t.Errorf("no engine: %q", msg)
	}
	delete(e.tart.fail, "status")
	// Something that Tart does not list stands where the VM goes.
	os.MkdirAll(filepath.Join(e.tart.root, "vms"), 0o700)
	if msg := edit(func(x *Manifest) { x.Name = "in.macharbor-old" }); msg != "" {
		t.Errorf("free name: %q", msg)
	}
	if n, _ := os.ReadDir(e.tart.root); len(n) > 2 {
		t.Errorf("unexpected folders: %v", n)
	}
}

// replacing has a backup "old" of the running VM "web", which is "new" now.
func replacing(t *testing.T) (*env, Manifest) {
	e := newEnv(t)
	m := e.mustBackup(e.tart.add("web", "old", true))
	writeFolder(e.tart.dir("web"), files{"disk.img": "new"})
	return e, m
}

func (e *env) stillCurrent(j Job) {
	e.t.Helper()
	if j.State != JobFailed || e.tart.disk("web") != "new" || !e.tart.on("web") {
		e.t.Errorf("job = %+v, disk = %q, on = %v", j, e.tart.disk("web"), e.tart.on("web"))
	}
	e.clean()
}

func TestReplaceVMRunsAgainWhenTheBackupCannotBeFinished(t *testing.T) {
	e, m := replacing(t)
	// The manifest is written last; something is in its way.
	e.tart.onAsk = func() {
		p, _ := filepath.Glob(filepath.Join(e.folder, partialPrefix+"*"))
		os.MkdirAll(filepath.Join(p[0], manifestName), 0o700)
	}
	e.stillCurrent(e.restore(m.ID, ModeReplace))
}

func TestReplaceVMThatWasStartedMeanwhile(t *testing.T) {
	e, m := replacing(t)
	asked := 0
	e.tart.onAsk = func() { asked = 1 }
	e.tart.onList = func(int) {
		if asked == 1 && !e.tart.running["web"] { // somebody starts it once it is off
			e.tart.running["web"], asked = true, 2
		}
	}
	j := e.restore(m.ID, ModeReplace)
	e.stillCurrent(j)
	if !strings.Contains(j.Error, "was started") || len(j.Notes) > 0 {
		t.Errorf("job = %+v", j)
	}
}

func TestBackupVMRefusedBeforeItWasAsked(t *testing.T) {
	e := newEnv(t)
	id := e.tart.add("web", "data", true)
	e.tart.fail["shutdown"] = engine.Conflict("busy")
	if j := e.backup(id); j.State != JobFailed || j.Error != "busy" || len(j.Notes) > 0 {
		t.Errorf("job = %+v", j)
	}
}

func TestStartingAgainIsRetried(t *testing.T) {
	e := newEnv(t)
	id := e.tart.add("web", "data", true)
	e.tart.failStarts = 3
	if j := e.backup(id); j.State != JobDone || len(j.Notes) > 0 || !e.tart.on("web") {
		t.Errorf("job = %+v, on = %v", j, e.tart.on("web"))
	}
}

func TestReplaceKeepsTheOldVMWhenTheJournalCannotBeSaved(t *testing.T) {
	e, m := replacing(t)
	e.tart.fail["commit"] = nil
	calls := 0
	e.m.failSave = func(j journal) error {
		if j.Done {
			calls++
			return errors.New("disk full")
		}
		return nil
	}
	e.stillCurrent(e.restore(m.ID, ModeReplace))
	if calls != 1 {
		t.Errorf("the end was saved %d times", calls)
	}
}

func TestRecoverKeepsTheJournalWhenItIsInterrupted(t *testing.T) {
	e := newEnv(t)
	id := e.tart.add("web", "data", true) // about to go off
	e.interrupted(journal{Action: "backup", Kind: KindTart, Name: "web", VM: id})
	if !e.m.Blocks(id) || e.m.Blocks("tart/vm/other") {
		t.Error("the VM can be used during the recovery")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := e.m.Recover(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	e.open()
	e.tart.off("web")
	if err := e.m.Recover(context.Background()); err != nil || !e.tart.on("web") {
		t.Errorf("err = %v, on = %v", err, e.tart.on("web"))
	}
}

func TestRecoverSaysWhichVMIsOff(t *testing.T) {
	for _, done := range []bool{false, true} {
		e := newEnv(t)
		id := e.tart.add("web", "data", false)
		e.tart.fail["start"] = errors.New("no luck")
		e.interrupted(journal{Action: ModeReplace, Kind: KindTart, Name: "web", VM: id, Done: done})
		if err := e.m.Recover(context.Background()); err != nil {
			t.Fatal(err)
		}
		if j := e.m.Status(context.Background()).Job; j == nil || !strings.Contains(j.Error, "“web” is off and could not be started: no luck") {
			t.Errorf("done %v: %+v", done, j)
		}
	}
}

func TestFoldersAreBackBeforeAnythingCanStart(t *testing.T) {
	e := newEnv(t)
	id := e.tart.add("web", "restored", false)
	old := e.tart.dir("web") + ".macharbor-old"
	writeFolder(old, files{"disk.img": "current"})
	e.interrupted(journal{Action: ModeReplace, Kind: KindTart, Name: "web", VM: id, Aside: []aside{{From: e.tart.dir("web"), To: old}}})
	if e.tart.disk("web") != "current" { // without Recover: VMs start with the Mac before it
		t.Errorf("disk = %q", e.tart.disk("web"))
	}
}

func TestUnpackLeavesSpaceFree(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := writeGzip(dir, "d.gz", &countReader{ctx: context.Background(), r: strings.NewReader("data")}); err != nil {
		t.Fatal(err)
	}
	defer func(n int64) { restoreReserve = n }(restoreReserve)
	restoreReserve = 1 << 60
	if err := unpackSparse(context.Background(), dir, "d.gz", filepath.Join(dir, "d"), 4, nil); err == nil || !strings.Contains(err.Error(), "Not enough space") {
		t.Errorf("err = %v", err)
	}
}
