package qemu

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

func requests(r *Runner, name string) string {
	b, _ := os.ReadFile(filepath.Join(r.store.Dir(name), "requests"))
	return string(b)
}

func TestShutDownNeverForces(t *testing.T) {
	r, cfg := fakeRunner(t, "stubborn")
	if _, err := r.Start(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if err := r.ShutDown(context.Background(), cfg.Name, 200*time.Millisecond); !errors.Is(err, engine.ErrStillOn) {
		t.Fatalf("err = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := r.ShutDown(ctx, cfg.Name, time.Minute); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("after the end of ctx: %v", err)
	}
	log := requests(r, cfg.Name)
	if !strings.Contains(log, "system_powerdown") || strings.Contains(log, `"quit"`) || !r.alive(cfg.Name) {
		t.Fatalf("alive = %v, requests = %s", r.alive(cfg.Name), log)
	}
	if _, err := r.store.loadRun(cfg.Name); err != nil {
		t.Fatalf("the run state is gone: %v", err)
	}
}

func TestShutDown(t *testing.T) {
	r, cfg := fakeRunner(t, "ok")
	if err := r.ShutDown(context.Background(), cfg.Name, time.Second); err != nil {
		t.Fatalf("a VM that is off: %v", err)
	}
	if _, err := r.Start(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if err := r.ShutDown(context.Background(), cfg.Name, 10*time.Second); err != nil || r.alive(cfg.Name) {
		t.Fatalf("err = %v, alive = %v", err, r.alive(cfg.Name))
	}
	if _, err := r.store.loadRun(cfg.Name); err == nil {
		t.Fatal("the run state is still there")
	}
}

func TestArchive(t *testing.T) {
	p, _, _ := testProvider(t)
	id := mustCreate(t, p, isoSpec("mhbtest-a"))
	iso, _ := p.isos.Path("a.iso")
	got, err := p.Archive(context.Background(), id)
	want := engine.VMArchive{Dir: p.store.Dir("mhbtest-a"), Files: []string{"vm.json", "efivars.fd", "disk.qcow2"}, Skipped: []string{iso}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Archive = %+v, %v", got, err)
	}
	if err := p.EjectISO(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if got, err := p.Archive(context.Background(), id); err != nil || got.Skipped != nil {
		t.Fatalf("without a disc: %+v, %v", got, err)
	}
	if _, err := p.Archive(context.Background(), workloadID("mhbtest-gone")); !errors.Is(err, engine.ErrNotFound) {
		t.Fatalf("a VM that is gone: %v", err)
	}
	t.Setenv("MHB_FAKE_QEMU", "paused")
	if err := p.Start(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Archive(context.Background(), id); err == nil || err.Error() != "This VM is paused. Resume it or shut it down, and try again." {
		t.Fatalf("paused: %v", err)
	}
}

func TestVMFoldersRefusesPaths(t *testing.T) {
	p, _, _ := testProvider(t)
	for _, n := range []string{"", ".", "..", "../x", "a/b", ".s", ".restore", "A", "-x"} {
		if _, _, err := p.VMFolders(n); err == nil {
			t.Errorf("%q was accepted", n)
		}
	}
	live, staging, err := p.VMFolders("web")
	if err != nil || live != p.store.Dir("web") || staging != filepath.Join(filepath.Dir(live), ".restore", "web") {
		t.Errorf("VMFolders = %q, %q, %v", live, staging, err)
	}
}

// prepare saves cfg as the settings in a backup and prepares it as name.
func prepare(t *testing.T, p *Provider, cfg VMConfig, name string, copied bool) (VMConfig, []string, error) {
	t.Helper()
	cfg.Name = "mhbtest-old"
	_ = p.store.Delete(cfg.Name)
	if err := os.MkdirAll(p.store.Dir(cfg.Name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := p.store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	dir := p.store.Dir(cfg.Name)
	for _, f := range []string{"efivars.fd", "disk.qcow2"} {
		os.WriteFile(filepath.Join(dir, f), nil, 0o600)
	}
	commit, notes, err := p.PrepareVM(context.Background(), dir, name, nil, copied)
	if err != nil {
		return VMConfig{}, nil, err
	}
	_ = os.RemoveAll(p.store.Dir(name))
	if err := os.Rename(dir, p.store.Dir(name)); err != nil {
		t.Fatal(err)
	}
	if err := commit(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(p.store.Dir(name), "vm.json"))
	if !strings.Contains(string(b), `"name": "`+name+`"`) {
		t.Errorf("vm.json keeps the old name: %s", b)
	}
	got, err := p.store.Load(name)
	return got, notes, err
}

func goodConfig() VMConfig {
	return VMConfig{Network: "bridged", BridgeIf: "en9", MACAddr: "52:54:00:01:02:03", CPU: 2, MemoryMB: 1024, DiskGB: 4, AutoStart: true}
}

func TestPrepareVM(t *testing.T) {
	p, _, _ := testProvider(t)
	got, notes, err := prepare(t, p, goodConfig(), "mhbtest-copy", true)
	if err != nil || len(notes) > 0 || got.AutoStart || got.MACAddr == "52:54:00:01:02:03" || !strings.HasPrefix(got.MACAddr, "52:54:00:") || got.BridgeIf != "en9" {
		t.Errorf("copy = %+v, %v, %v", got, notes, err)
	}
	want := goodConfig()
	want.Name = "mhbtest-same"
	if got, _, err := prepare(t, p, goodConfig(), "mhbtest-same", false); err != nil || got != want {
		t.Errorf("replace = %+v, %v", got, err)
	}
}

func TestPrepareWantsExactlyTheFilesOfAVM(t *testing.T) {
	p, _, _ := testProvider(t)
	mustCreate(t, p, isoSpec("mhbtest-a"))
	dir := p.store.Dir("mhbtest-a")
	check := func(ok bool) {
		t.Helper()
		_, _, err := p.PrepareVM(context.Background(), dir, "mhbtest-a", nil, false)
		if (err == nil) != ok || err != nil && err.Error() != "The backup is damaged: it does not have the files of a VM." {
			t.Errorf("err = %v", err)
		}
	}
	check(true)
	os.WriteFile(filepath.Join(dir, "run.json"), nil, 0o600)
	check(false)
	os.Remove(filepath.Join(dir, "run.json"))
	os.Remove(filepath.Join(dir, "efivars.fd"))
	check(false)
}

func TestPrepareDropsAMissingISO(t *testing.T) {
	p, _, _ := testProvider(t)
	mustCreate(t, p, isoSpec("mhbtest-a"))
	iso, _ := p.isos.Path("a.iso")
	cfg := goodConfig()
	cfg.ISOPath = iso
	if got, notes, err := prepare(t, p, cfg, "mhbtest-x", false); err != nil || got.ISOPath != iso || len(notes) > 0 {
		t.Errorf("in the library: %+v, %v, %v", got, notes, err)
	}
	for _, path := range []string{filepath.Join(filepath.Dir(iso), "gone.iso"), "/etc/passwd"} {
		cfg.ISOPath = path
		got, notes, err := prepare(t, p, cfg, "mhbtest-x", false)
		want := "The installer disc " + filepath.Base(path) + " is no longer on this Mac and was taken out."
		if err != nil || got.ISOPath != "" || !reflect.DeepEqual(notes, []string{want}) {
			t.Errorf("%s: %+v, %v, %v", path, got, notes, err)
		}
	}
}

func TestPrepareRefusesBadBackups(t *testing.T) {
	p, _, img := testProvider(t)
	for what, change := range map[string]func(*VMConfig){
		"cpu": func(c *VMConfig) { c.CPU = 0 }, "memory": func(c *VMConfig) { c.MemoryMB = 1 },
		"network": func(c *VMConfig) { c.Network = "x" }, "interface": func(c *VMConfig) { c.BridgeIf = "../x" },
		"mac": func(c *VMConfig) { c.MACAddr = "52:54:00:01:02:03,x=y" },
	} {
		cfg := goodConfig()
		change(&cfg)
		if _, _, err := prepare(t, p, cfg, "mhbtest-x", false); err == nil || err.Error() != "The backup is damaged: the settings of the VM cannot be used." {
			t.Errorf("%s: %v", what, err)
		}
	}
	for _, info := range []string{`{"backing-filename":"/etc/passwd"}`, `{"format-specific":{"data":{"data-file":"/etc/passwd"}}}`} {
		os.WriteFile(img+".info", []byte(info), 0o600)
		if _, _, err := prepare(t, p, goodConfig(), "mhbtest-x", false); err == nil || err.Error() != "The backup is damaged: the disk image depends on another file" {
			t.Errorf("%s: %v", info, err)
		}
	}
}
