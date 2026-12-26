package qemu

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/config"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

const fakeImgScript = `#!/bin/sh
echo "$@" >> "$0.log"
case "$1" in
info) [ -f "$0.info" ] && cat "$0.info" || echo '{}' ;;
create) eval "f=\${$(($#-1))}"; echo disk > "$f" ;;
convert) eval "f=\${$#}"; echo disk > "$f" ;;
esac
`

// testProvider uses the fake QEMU of runner_test.go and a fake qemu-img.
func testProvider(t *testing.T) (*Provider, *execx.FakeRunner, string) {
	t.Helper()
	t.Setenv("MHB_FAKE_QEMU", "ok")
	root := fakePrefix(t, "bin/qemu-img", fwCode, fwVars)
	if err := os.Symlink(os.Args[0], filepath.Join(root, "bin/qemu-system-aarch64")); err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(root, "bin/qemu-img")
	if err := os.WriteFile(img, []byte(fakeImgScript), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "mhb")
	if err != nil {
		t.Fatal(err)
	}
	cfg := prefixConfig(root)
	cfg.DataDir = dir
	fake := execx.NewFake()
	p := New(fake, cfg)
	p.runner.stopGrace = 300 * time.Millisecond
	t.Cleanup(func() {
		l, _ := p.store.List()
		for _, c := range l {
			p.runner.Kill(context.Background(), c.Name)
		}
		os.RemoveAll(dir)
	})
	return p, fake, img
}

func isoSpec(name string) engine.VMSpec {
	return engine.VMSpec{Engine: "qemu", Name: name, ISO: "a.iso", CPU: 1, MemoryMB: 512, DiskGB: 4}
}

func mustCreate(t *testing.T, p *Provider, spec engine.VMSpec) string {
	t.Helper()
	if _, err := p.isos.Path("a.iso"); err != nil {
		if _, err := p.isos.Save("a.iso", strings.NewReader("iso"), 3); err != nil {
			t.Fatal(err)
		}
	}
	id, err := p.CreateVM(context.Background(), spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func one(t *testing.T, p *Provider) engine.Workload {
	t.Helper()
	l, err := p.List(context.Background())
	if err != nil || len(l) != 1 {
		t.Fatalf("List = %+v, %v", l, err)
	}
	return l[0]
}

func TestProviderCustomISOLifecycleAndEject(t *testing.T) {
	p, _, _ := testProvider(t)
	ctx := context.Background()
	spec := isoSpec("mhbtest-iso")
	spec.StartAfterCreate, spec.AutoStart = true, true
	id := mustCreate(t, p, spec)
	if id != "qemu/vm/mhbtest-iso" {
		t.Fatalf("id = %q", id)
	}
	w := one(t, p)
	if w.State != engine.StateRunning || !w.HasDisplay || w.ISO != "a.iso" || !w.AutoStart || !w.CreatedByTool || w.Kind != engine.KindVM {
		t.Fatalf("workload = %+v", w)
	}
	var conflict *engine.ConflictError
	if err := p.DeleteISO("a.iso"); !errors.As(err, &conflict) {
		t.Fatalf("deleting an ISO in use = %v", err)
	}
	if err := p.EjectISO(ctx, id); err != nil {
		t.Fatal(err)
	}
	reqs, _ := os.ReadFile(filepath.Join(p.store.Dir("mhbtest-iso"), "requests"))
	if !strings.Contains(string(reqs), `"execute":"eject"`) {
		t.Fatalf("no QMP eject: %s", reqs)
	}
	if w = one(t, p); w.ISO != "" {
		t.Fatalf("ISO still attached: %q", w.ISO)
	}
	if err := p.DeleteISO("a.iso"); err != nil {
		t.Fatal(err)
	}
	c, err := p.Console(id)
	if _, serial := p.store.Sockets("mhbtest-iso"); err != nil || c.DialUnix != serial {
		t.Fatalf("Console = %+v, %v", c, err)
	}
	if err := p.Remove(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.store.Dir("mhbtest-iso")); !os.IsNotExist(err) {
		t.Fatal("VM folder still there")
	}
	if err := p.Start(ctx, id); !errors.Is(err, engine.ErrNotFound) {
		t.Fatalf("Start after Remove = %v", err)
	}
}

func TestProviderCreateRejectsBadInput(t *testing.T) {
	p, _, _ := testProvider(t)
	p.isos.Save("a.iso", strings.NewReader("iso"), 3)
	for name, change := range map[string]func(*engine.VMSpec){
		"name":           func(s *engine.VMSpec) { s.Name = "../x" },
		"no ISO":         func(s *engine.VMSpec) { s.ISO = "" },
		"unknown ISO":    func(s *engine.VMSpec) { s.ISO = "b.iso" },
		"ISO path":       func(s *engine.VMSpec) { s.ISO = "/etc/passwd" },
		"host path":      func(s *engine.VMSpec) { s.Source = "/etc/passwd" },
		"cpu":            func(s *engine.VMSpec) { s.CPU = 0 },
		"memory":         func(s *engine.VMSpec) { s.MemoryMB = 1 },
		"disk":           func(s *engine.VMSpec) { s.DiskGB = 0 },
		"network":        func(s *engine.VMSpec) { s.Network = "x" },
		"no bridge here": func(s *engine.VMSpec) { s.Network = "bridged" },
		"login":          func(s *engine.VMSpec) { s.Login = &engine.VMLogin{User: "bob", Password: "longenough"} },
		"preset":         func(s *engine.VMSpec) { s.Preset = "x" },
		"bridge path":    func(s *engine.VMSpec) { s.Network, s.BridgeIf = "bridged", "../x" },
	} {
		spec := isoSpec("mhbtest-bad")
		change(&spec)
		if _, err := p.CreateVM(context.Background(), spec, nil); !errors.Is(err, engine.ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if l, _ := p.List(context.Background()); len(l) != 0 {
		t.Fatalf("VMs left: %+v", l)
	}
}

func TestProviderDiskImageIsCopiedUnlessItNamesOtherFiles(t *testing.T) {
	p, _, img := testProvider(t)
	p.isos.Save("d.qcow2", strings.NewReader("q"), 1)
	spec := isoSpec("mhbtest-img")
	spec.ISO = "d.qcow2"
	for _, info := range []string{`{"backing-filename":"/etc/passwd"}`, `{"format-specific":{"data":{"data-file":"/etc/passwd"}}}`} {
		os.WriteFile(img+".info", []byte(info), 0o600)
		if _, err := p.CreateVM(context.Background(), spec, nil); !errors.Is(err, engine.ErrInvalid) {
			t.Fatalf("%s: err = %v", info, err)
		}
	}
	if b, _ := os.ReadFile(img + ".log"); strings.Contains(string(b), "convert") {
		t.Fatalf("converted a dangerous image: %s", b)
	}
	os.Remove(img + ".info")
	mustCreate(t, p, spec)
	if w := one(t, p); w.ISO != "" {
		t.Fatalf("disk image attached as a CD: %+v", w)
	}
}

func TestProviderCreateRollsBackWhenStartFails(t *testing.T) {
	p, _, _ := testProvider(t)
	t.Setenv("MHB_FAKE_QEMU", "fail")
	p.isos.Save("a.iso", strings.NewReader("iso"), 3)
	spec := isoSpec("mhbtest-fail")
	spec.StartAfterCreate = true
	if _, err := p.CreateVM(context.Background(), spec, nil); err == nil {
		t.Fatal("no error")
	}
	if _, err := os.Stat(p.store.Dir("mhbtest-fail")); !os.IsNotExist(err) {
		t.Fatal("failed VM left behind")
	}
}

func TestProviderCreateNeverDeletesAnExistingVM(t *testing.T) {
	p, _, _ := testProvider(t)
	mustCreate(t, p, isoSpec("mhbtest-keep"))
	var conflict *engine.ConflictError
	if _, err := p.CreateVM(context.Background(), isoSpec("mhbtest-keep"), nil); !errors.As(err, &conflict) {
		t.Fatalf("err = %v", err)
	}
	one(t, p)
}

func TestProviderAutoStartContinuesOnSingleFailure(t *testing.T) {
	p, _, _ := testProvider(t)
	for _, n := range []string{"a-broken", "b-good", "c-off"} {
		spec := isoSpec(n)
		spec.AutoStart = n != "c-off"
		mustCreate(t, p, spec)
	}
	os.Mkdir(filepath.Join(p.store.Dir("a-broken"), "qemu.log"), 0o700) // Start cannot open its log
	if err := p.SetAutoStart(context.Background(), workloadID("c-off"), true); err != nil {
		t.Fatal(err)
	}
	if err := p.SetAutoStart(context.Background(), workloadID("c-off"), false); err != nil {
		t.Fatal(err)
	}
	told := map[string]bool{}
	p.AutoStart(context.Background(), func(name string, start func() error) error {
		err := start()
		told[name] = err == nil
		return err
	})
	if len(told) != 2 || told["a-broken"] || !told["b-good"] {
		t.Errorf("recorded %v", told)
	}
	for n, want := range map[string]engine.State{"a-broken": engine.StateStopped, "b-good": engine.StateRunning, "c-off": engine.StateStopped} {
		if got := p.runner.Status(context.Background(), n); got != want {
			t.Errorf("%s = %q, want %q", n, got, want)
		}
	}
}

func TestProviderHidesUnfinishedVMsAndCleansThemUp(t *testing.T) {
	p, _, _ := testProvider(t)
	mustCreate(t, p, isoSpec("mhbtest-done"))
	if err := p.store.Create(&VMConfig{Name: "mhbtest-half"}, os.Args[0]); err != nil {
		t.Fatal(err)
	}
	one(t, p)
	p.CleanUp()
	if _, err := os.Stat(p.store.Dir("mhbtest-half")); !os.IsNotExist(err) {
		t.Fatal("unfinished VM not removed")
	}
	one(t, p)
}

func TestParseARPForMAC(t *testing.T) {
	out := []byte("? (192.0.2.7) at 52:54:0:ab:cd:e on en0 ifscope [ethernet]\n? (192.0.2.42) at 52:54:0:ab:cd:ef on en0 ifscope [ethernet]\n? (192.0.2.9) at (incomplete) on en0\n")
	if got := parseARP(out, "52:54:00:ab:cd:ef"); got != "192.0.2.42" {
		t.Fatalf("got %q", got)
	}
	if got := parseARP(out, "52:54:00:00:00:01"); got != "" {
		t.Fatalf("got %q for an unknown MAC", got)
	}
}

func TestProviderBridgedIPComesFromARP(t *testing.T) {
	p, fake, _ := testProvider(t)
	id := mustCreate(t, p, isoSpec("mhbtest-ip"))
	if err := p.Start(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	cfg, _ := p.store.Load("mhbtest-ip")
	cfg.Network, cfg.BridgeIf, cfg.MACAddr = "bridged", "en0", "52:54:00:ab:cd:ef"
	p.store.Save(cfg)
	// The Mac learns the address only after a packet to the VM.
	probed := make(chan string, 10)
	p.probe = func(iface string) { probed <- iface }
	fake.Set("/usr/sbin/arp -an", nil, nil)
	for range 3 {
		if w := one(t, p); w.IP != "" {
			t.Fatalf("IP = %q", w.IP)
		}
	}
	if got := <-probed; got != "en0" {
		t.Fatalf("probed %q", got)
	}
	time.Sleep(50 * time.Millisecond)
	if len(probed) != 0 {
		t.Fatal("the network is probed at every refresh")
	}
	p.arpAt = time.Time{}
	fake.Set("/usr/sbin/arp -an", []byte("? (192.0.2.42) at 52:54:0:ab:cd:ef on en0\n"), nil)
	if w := one(t, p); w.IP != "192.0.2.42" {
		t.Fatalf("IP = %q", w.IP)
	}
}

func TestProviderWithoutQEMU(t *testing.T) {
	p := New(execx.NewFake(), config.Config{DataDir: t.TempDir(), QEMUBin: "/none/qemu"})
	st := p.Status(context.Background())
	if st.Available || !strings.Contains(st.Reason, "Programs in the panel") {
		t.Fatalf("Status = %+v", st)
	}
	info := p.VMInfo(context.Background())
	if info.Available || info.Reason != st.Reason || len(info.Presets) != 0 {
		t.Fatalf("VMInfo = %+v", info)
	}
}

func TestSubnetHosts(t *testing.T) {
	_, small, _ := net.ParseCIDR("192.0.2.0/29")
	got := subnetHosts(small)
	if len(got) != 6 || got[0].String() != "192.0.2.1" || got[5].String() != "192.0.2.6" {
		t.Fatalf("got %v", got)
	}
	for _, cidr := range []string{"192.0.0.0/16", "192.0.2.4/32", "2001:db8::/120"} {
		if _, n, _ := net.ParseCIDR(cidr); len(subnetHosts(n)) != 0 {
			t.Errorf("%s must not be probed", cidr)
		}
	}
}
