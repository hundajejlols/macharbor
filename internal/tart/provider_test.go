package tart

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

var (
	_ engine.Provider  = (*Provider)(nil)
	_ engine.VMCreator = (*Provider)(nil)
	_ engine.Detailer  = (*Provider)(nil)
	_ engine.Consoler  = (*Provider)(nil)
	_ engine.Displayer = (*Provider)(nil)
)

func TestProviderStatusMissingBinary(t *testing.T) {
	f := execx.NewFake()
	f.Set("tart --version", nil, exec.ErrNotFound)
	p := New(f, "", t.TempDir())

	st := p.Status(context.Background())
	if st.Engine != EngineName {
		t.Errorf("Engine = %q, want %q", st.Engine, EngineName)
	}
	if st.Available {
		t.Error("Available = true, want false when tart binary is missing")
	}
	if !strings.Contains(st.Reason, "brew install") {
		t.Errorf("Reason = %q, want install hint containing 'brew install'", st.Reason)
	}

	// Available when version succeeds.
	f.Set("tart --version", []byte("2.24.0\n"), nil)
	st = p.Status(context.Background())
	if !st.Available {
		t.Errorf("Available = false, want true (reason=%q)", st.Reason)
	}
}

func TestProviderVMInfoPresetsAndBridges(t *testing.T) {
	f := execx.NewFake()
	f.Set("tart --version", []byte("2.24.0\n"), nil)
	p := New(f, "", t.TempDir())
	p.bridgeInterfaces = func() []string { return []string{"en0", "en1"} }

	info := p.VMInfo(context.Background())
	if info.Engine != EngineName || !info.Available || !info.AllowCustom || !info.SupportsBridge {
		t.Errorf("VMInfo = %+v", info)
	}
	if !reflect.DeepEqual(info.BridgeInterfaces, []string{"en0", "en1"}) {
		t.Errorf("BridgeInterfaces = %v, want [en0 en1]", info.BridgeInterfaces)
	}

	wantPresets := map[string]bool{
		"ubuntu":        false,
		"debian":        false,
		"fedora":        false,
		"macos-sequoia": false,
		"macos-tahoe":   false,
	}
	for _, pr := range info.Presets {
		if _, ok := wantPresets[pr.ID]; ok {
			wantPresets[pr.ID] = true
		}
		if pr.DefaultCPU <= 0 || pr.DefaultMemoryMB < 512 || pr.DefaultDiskGB <= 0 || pr.Source == "" || pr.OS == "" {
			t.Errorf("preset %q has invalid defaults: %+v", pr.ID, pr)
		}
	}
	for id, seen := range wantPresets {
		if !seen {
			t.Errorf("missing expected preset %q", id)
		}
	}
}

func TestProviderListBoundsIPAndSetsFields(t *testing.T) {
	f := execx.NewFake()
	f.Set("tart list --format json", fixture(t, "list.json"), nil)
	f.Set("tart ip --resolver=arp -- mhbtest-ubuntu", []byte("192.0.2.42\n"), nil)

	dataDir := t.TempDir()
	p := New(f, "", dataDir)

	if err := p.meta.save(vmMeta{
		Name:          "mhbtest-ubuntu",
		Source:        "ghcr.io/cirruslabs/ubuntu:latest",
		OS:            "linux",
		Network:       "bridged",
		BridgeIf:      "en0",
		CreatedByTool: true,
		CreatedAt:     time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("save meta: %v", err)
	}
	if err := p.meta.save(vmMeta{
		Name:          "mhbtest-macos",
		Source:        "ghcr.io/cirruslabs/macos-sequoia-base:latest",
		OS:            "darwin",
		CreatedByTool: false,
	}); err != nil {
		t.Fatalf("save meta 2: %v", err)
	}
	// Active run state with our own live PID so HasDisplay is true.
	if err := p.runner.saveState("mhbtest-ubuntu", runState{
		PID:         os.Getpid(),
		VNCAddr:     "127.0.0.1:65111",
		VNCPassword: "alpha-beta-gamma-delta",
		StartedAt:   time.Now().UTC(),
		Network:     "bridged",
		BridgeIf:    "en0",
	}); err != nil {
		t.Fatalf("save run state: %v", err)
	}

	ws, err := p.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(ws) != 2 {
		t.Fatalf("len(ws) = %d, want 2", len(ws))
	}

	u := ws[0]
	if u.ID != "tart/vm/mhbtest-ubuntu" || u.Kind != engine.KindVM || u.Engine != EngineName || u.State != engine.StateRunning {
		t.Errorf("ubuntu workload basics = %+v", u)
	}
	if u.IP != "192.0.2.42" || u.OS != "linux" || !u.HasDisplay || !u.CreatedByTool || u.Image != "ghcr.io/cirruslabs/ubuntu:latest" {
		t.Errorf("ubuntu workload details = %+v", u)
	}

	m := ws[1]
	if m.ID != "tart/vm/mhbtest-macos" || m.State != engine.StateStopped || m.IP != "" || m.OS != "darwin" || m.HasDisplay {
		t.Errorf("macos workload = %+v", m)
	}

	// Second List immediately uses cached IP (only one tart ip call total).
	if _, err := p.List(context.Background()); err != nil {
		t.Fatalf("List 2: %v", err)
	}
	ipCalls := 0
	for _, c := range f.Calls {
		if strings.HasPrefix(c, "tart ip") {
			ipCalls++
		}
	}
	if ipCalls != 1 {
		t.Errorf("tart ip called %d times across 2 rapid List calls, want 1 (cached)", ipCalls)
	}
}

func TestProviderListResolvesAndCachesExternalVMOS(t *testing.T) {
	f := execx.NewFake()
	f.Set("tart list --format json", []byte(`[{"Source":"local","Name":"mhbtest-ext","Disk":50,"Size":"40.5","State":"stopped","Running":false}]`), nil)
	f.Set("tart get --format json -- mhbtest-ext", []byte(`{"OS":"darwin","CPU":4,"Memory":8192,"Disk":50,"Size":"40.5","State":"stopped","Running":false}`), nil)

	p := New(f, "", t.TempDir())
	ws, err := p.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(ws) != 1 || ws[0].OS != "darwin" {
		t.Fatalf("ws = %+v, want 1 VM with OS=darwin", ws)
	}
	// Console should now know this external VM is macOS and use its login.
	spec, err := p.Console("tart/vm/mhbtest-ext")
	if err != nil {
		t.Fatalf("Console: %v", err)
	}
	if spec.Argv[len(spec.Argv)-1] != "/usr/bin/login" {
		t.Errorf("Console command = %q, want /usr/bin/login", spec.Argv[len(spec.Argv)-1])
	}
	// Second List should reuse cached OS without calling tart get again.
	if _, err := p.List(context.Background()); err != nil {
		t.Fatalf("List 2: %v", err)
	}
	getCalls := 0
	for _, c := range f.Calls {
		if strings.HasPrefix(c, "tart get") {
			getCalls++
		}
	}
	if getCalls != 1 {
		t.Errorf("tart get called %d times across 2 List calls, want 1 (cached)", getCalls)
	}
}

func TestProviderListCachesFailedIPAndGuardsCancelPoisoning(t *testing.T) {
	t.Run("failed tart ip is cached for ipMissTTL when parent ctx is active", func(t *testing.T) {
		ipCalls := 0
		r := &funcRunner{
			run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				cmd := strings.Join(append([]string{name}, args...), " ")
				switch cmd {
				case "tart list --format json":
					return []byte(`[{"Source":"local","Name":"mhbtest-booting","Disk":20,"Size":5,"State":"running","Running":true}]`), nil
				case "tart ip -- mhbtest-booting":
					ipCalls++
					return nil, context.DeadlineExceeded
				default:
					return nil, errors.New("unexpected: " + cmd)
				}
			},
		}
		p := New(r, "", t.TempDir())
		if err := p.meta.save(vmMeta{Name: "mhbtest-booting", OS: "linux"}); err != nil {
			t.Fatal(err)
		}

		ws1, err := p.List(context.Background())
		if err != nil {
			t.Fatalf("List 1: %v", err)
		}
		if len(ws1) != 1 || ws1[0].IP != "" {
			t.Fatalf("ws1 = %+v, want empty IP", ws1)
		}
		if _, err := p.List(context.Background()); err != nil {
			t.Fatalf("List 2: %v", err)
		}
		if ipCalls != 1 {
			t.Errorf("tart ip called %d times across 2 rapid List calls after timeout, want 1 (miss cached)", ipCalls)
		}
	})

	t.Run("cancelled parent ctx does not poison ip or os miss cache", func(t *testing.T) {
		cancelCtx, cancel := context.WithCancel(context.Background())
		ipCalls := 0
		getCalls := 0
		r := &funcRunner{
			run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				cmd := strings.Join(append([]string{name}, args...), " ")
				switch cmd {
				case "tart list --format json":
					return []byte(`[{"Source":"local","Name":"mhbtest-c","Disk":20,"Size":5,"State":"running","Running":true}]`), nil
				case "tart ip -- mhbtest-c":
					ipCalls++
					if ipCalls == 1 {
						cancel()
						return nil, context.Canceled
					}
					return []byte("192.0.2.55\n"), nil
				case "tart get --format json -- mhbtest-c":
					getCalls++
					if getCalls == 1 {
						cancel()
						return nil, context.Canceled
					}
					return []byte(`{"OS":"darwin","State":"running","Running":true}`), nil
				default:
					return nil, errors.New("unexpected: " + cmd)
				}
			},
		}
		p := New(r, "", t.TempDir())

		// First List gets parent context cancelled during ip/get lookups.
		if _, err := p.List(cancelCtx); err != nil {
			t.Fatalf("List 1: %v", err)
		}

		// Second List with a fresh context must NOT hit poisoned miss caches.
		ws, err := p.List(context.Background())
		if err != nil {
			t.Fatalf("List 2: %v", err)
		}
		if len(ws) != 1 || ws[0].IP != "192.0.2.55" || ws[0].OS != "darwin" {
			t.Errorf("List 2 = %+v, want IP=192.0.2.55 and OS=darwin (miss cache must not be poisoned by parent cancel)", ws)
		}
	})
}

func TestProviderCreateVMValidationAndRollback(t *testing.T) {
	t.Run("validation rejects invalid inputs", func(t *testing.T) {
		p := New(execx.NewFake(), "", t.TempDir())
		p.bridgeInterfaces = func() []string { return []string{"en0"} }

		cases := []struct {
			name string
			spec engine.VMSpec
		}{
			{"empty name", engine.VMSpec{Source: "ghcr.io/cirruslabs/ubuntu:latest", CPU: 2, MemoryMB: 2048, DiskGB: 20}},
			{"flag name", engine.VMSpec{Name: "-bad", Source: "ghcr.io/cirruslabs/ubuntu:latest", CPU: 2, MemoryMB: 2048, DiskGB: 20}},
			{"uppercase name", engine.VMSpec{Name: "BadName", Source: "ghcr.io/cirruslabs/ubuntu:latest", CPU: 2, MemoryMB: 2048, DiskGB: 20}},
			{"slash in name", engine.VMSpec{Name: "a/b", Source: "ghcr.io/cirruslabs/ubuntu:latest", CPU: 2, MemoryMB: 2048, DiskGB: 20}},
			{"zero cpu", engine.VMSpec{Name: "mhbtest-a", Source: "ghcr.io/cirruslabs/ubuntu:latest", CPU: 0, MemoryMB: 2048, DiskGB: 20}},
			{"excessive cpu", engine.VMSpec{Name: "mhbtest-a", Source: "ghcr.io/cirruslabs/ubuntu:latest", CPU: 128, MemoryMB: 2048, DiskGB: 20}},
			{"low ram", engine.VMSpec{Name: "mhbtest-a", Source: "ghcr.io/cirruslabs/ubuntu:latest", CPU: 2, MemoryMB: 128, DiskGB: 20}},
			{"zero disk", engine.VMSpec{Name: "mhbtest-a", Source: "ghcr.io/cirruslabs/ubuntu:latest", CPU: 2, MemoryMB: 2048, DiskGB: 0}},
			{"empty source", engine.VMSpec{Name: "mhbtest-a", CPU: 2, MemoryMB: 2048, DiskGB: 20}},
			{"flag source", engine.VMSpec{Name: "mhbtest-a", Source: "--evil", CPU: 2, MemoryMB: 2048, DiskGB: 20}},
			{"whitespace source", engine.VMSpec{Name: "mhbtest-a", Source: "ghcr.io/cirruslabs/ubuntu latest", CPU: 2, MemoryMB: 2048, DiskGB: 20}},
			{"unknown preset", engine.VMSpec{Name: "mhbtest-a", Preset: "windows95", CPU: 2, MemoryMB: 2048, DiskGB: 20}},
			{"invalid network", engine.VMSpec{Name: "mhbtest-a", Source: "ghcr.io/cirruslabs/ubuntu:latest", CPU: 2, MemoryMB: 2048, DiskGB: 20, Network: "host"}},
			{"bridged missing iface", engine.VMSpec{Name: "mhbtest-a", Source: "ghcr.io/cirruslabs/ubuntu:latest", CPU: 2, MemoryMB: 2048, DiskGB: 20, Network: "bridged"}},
			{"bridged flag iface", engine.VMSpec{Name: "mhbtest-a", Source: "ghcr.io/cirruslabs/ubuntu:latest", CPU: 2, MemoryMB: 2048, DiskGB: 20, Network: "bridged", BridgeIf: "-en0"}},
			{"bridged unknown iface", engine.VMSpec{Name: "mhbtest-a", Source: "ghcr.io/cirruslabs/ubuntu:latest", CPU: 2, MemoryMB: 2048, DiskGB: 20, Network: "bridged", BridgeIf: "en99"}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := p.CreateVM(context.Background(), tc.spec, nil); !errors.Is(err, engine.ErrInvalid) {
					t.Errorf("CreateVM(%s) err = %v, want ErrInvalid", tc.name, err)
				}
			})
		}
	})

	t.Run("success writes 0600 metadata and reports progress", func(t *testing.T) {
		f := execx.NewFake()
		f.Set("tart clone -- ghcr.io/cirruslabs/ubuntu:latest mhbtest-ok", nil, nil)
		f.Set("tart set --cpu 2 --memory 4096 --disk-size 20 -- mhbtest-ok", nil, nil)

		dataDir := t.TempDir()
		p := New(f, "", dataDir)
		p.bridgeInterfaces = func() []string { return []string{"en0"} }

		var stages []string
		id, err := p.CreateVM(context.Background(), engine.VMSpec{
			Name:   "mhbtest-ok",
			Source: "ghcr.io/cirruslabs/ubuntu:latest", CPU: 2, MemoryMB: 4096, DiskGB: 20,
			Network:  "bridged",
			BridgeIf: "en0",
		}, func(stage string, pct int) {
			stages = append(stages, stage)
		})
		if err != nil {
			t.Fatalf("CreateVM: %v", err)
		}
		if id != "tart/vm/mhbtest-ok" {
			t.Errorf("id = %q, want tart/vm/mhbtest-ok", id)
		}
		if len(stages) < 2 {
			t.Errorf("expected progress stages, got %v", stages)
		}

		metaDir := filepath.Join(dataDir, "tart-meta")
		metaPath := filepath.Join(metaDir, "mhbtest-ok.json")
		if info, err := os.Stat(metaDir); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("tart-meta dir mode = %v (err=%v), want 0700", info.Mode().Perm(), err)
		}
		if info, err := os.Stat(metaPath); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("meta file mode = %v (err=%v), want 0600", info.Mode().Perm(), err)
		}
		meta, ok, err := p.meta.load("mhbtest-ok")
		if err != nil || !ok {
			t.Fatalf("load meta: ok=%v err=%v", ok, err)
		}
		if !meta.CreatedByTool || meta.Network != "bridged" || meta.BridgeIf != "en0" {
			t.Errorf("meta = %+v", meta)
		}
	})

	t.Run("rollback on tart set failure deletes VM and removes meta", func(t *testing.T) {
		f := execx.NewFake()
		f.Set("tart clone -- ghcr.io/cirruslabs/ubuntu:latest mhbtest-setfail", nil, nil)
		f.Set("tart set --cpu 2 --memory 4096 --disk-size 20 -- mhbtest-setfail", nil, &execx.ExitError{Code: 1, Stderr: "disk cannot shrink"})
		f.Set("tart delete -- mhbtest-setfail", nil, nil)

		dataDir := t.TempDir()
		p := New(f, "", dataDir)
		_, err := p.CreateVM(context.Background(), engine.VMSpec{
			Name:   "mhbtest-setfail",
			Source: "ghcr.io/cirruslabs/ubuntu:latest", CPU: 2, MemoryMB: 4096, DiskGB: 20,
		}, nil)
		if err == nil {
			t.Fatal("CreateVM succeeded, want error")
		}

		wantCalls := []string{
			"tart clone -- ghcr.io/cirruslabs/ubuntu:latest mhbtest-setfail",
			"tart set --cpu 2 --memory 4096 --disk-size 20 -- mhbtest-setfail",
			"tart delete -- mhbtest-setfail",
		}
		if !reflect.DeepEqual(f.Calls, wantCalls) {
			t.Errorf("Calls = %v, want %v", f.Calls, wantCalls)
		}
		if _, err := os.Stat(filepath.Join(dataDir, "tart-meta", "mhbtest-setfail.json")); !os.IsNotExist(err) {
			t.Errorf("meta file should not remain after rollback, stat err = %v", err)
		}
	})

	t.Run("rollback on cancelled context uses non-cancelled delete context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		var deleteCtxErr error
		var calls []string

		runner := &funcRunner{
			run: func(rctx context.Context, name string, args ...string) ([]byte, error) {
				cmd := strings.Join(append([]string{name}, args...), " ")
				calls = append(calls, cmd)
				switch {
				case strings.HasPrefix(cmd, "tart clone"):
					cancel()
					return nil, context.Canceled
				case strings.HasPrefix(cmd, "tart delete"):
					deleteCtxErr = rctx.Err()
					return nil, nil
				default:
					return nil, errors.New("unexpected command: " + cmd)
				}
			},
		}

		dataDir := t.TempDir()
		p := New(runner, "", dataDir)
		_, err := p.CreateVM(ctx, engine.VMSpec{
			Name:   "mhbtest-cancel",
			Source: "ghcr.io/cirruslabs/ubuntu:latest", CPU: 2, MemoryMB: 4096, DiskGB: 20,
		}, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("CreateVM err = %v, want context.Canceled", err)
		}
		wantCalls := []string{
			"tart clone -- ghcr.io/cirruslabs/ubuntu:latest mhbtest-cancel",
			"tart delete -- mhbtest-cancel",
		}
		if !reflect.DeepEqual(calls, wantCalls) {
			t.Errorf("calls = %v, want %v", calls, wantCalls)
		}
		if deleteCtxErr != nil {
			t.Errorf("rollback delete received cancelled context: %v", deleteCtxErr)
		}
	})

	t.Run("rollback on failed StartAfterCreate deletes VM, meta, and log", func(t *testing.T) {
		fakeBin := writeFakeTartScript(t, "echo 'boot failure' >&2\nexit 1\n")
		f := execx.NewFake()
		f.Set(fakeBin+" clone -- ghcr.io/cirruslabs/ubuntu:latest mhbtest-startfail", nil, nil)
		f.Set(fakeBin+" set --cpu 2 --memory 4096 --disk-size 20 -- mhbtest-startfail", nil, nil)
		f.Set(fakeBin+" get --format json -- mhbtest-startfail", []byte(`{"OS":"linux","State":"stopped","Running":false}`), nil)
		f.Set(fakeBin+" delete -- mhbtest-startfail", nil, nil)

		dataDir := t.TempDir()
		p := New(f, fakeBin, dataDir)
		_, err := p.CreateVM(context.Background(), engine.VMSpec{
			Name:   "mhbtest-startfail",
			Source: "ghcr.io/cirruslabs/ubuntu:latest", CPU: 2, MemoryMB: 4096, DiskGB: 20,
			StartAfterCreate: true,
		}, nil)
		if err == nil {
			t.Fatal("CreateVM succeeded, want start failure error")
		}
		wantCalls := []string{
			fakeBin + " clone -- ghcr.io/cirruslabs/ubuntu:latest mhbtest-startfail",
			fakeBin + " set --cpu 2 --memory 4096 --disk-size 20 -- mhbtest-startfail",
			fakeBin + " get --format json -- mhbtest-startfail",
			fakeBin + " delete -- mhbtest-startfail",
		}
		if !reflect.DeepEqual(f.Calls, wantCalls) {
			t.Errorf("Calls = %v, want %v", f.Calls, wantCalls)
		}
		for _, gone := range []string{
			filepath.Join(dataDir, "tart-meta", "mhbtest-startfail.json"),
			filepath.Join(dataDir, "tart-runs", "mhbtest-startfail.json"),
			filepath.Join(dataDir, "tart-runs", "mhbtest-startfail.log"),
		} {
			if _, statErr := os.Stat(gone); !os.IsNotExist(statErr) {
				t.Errorf("%s should be removed after rollback, stat err = %v", gone, statErr)
			}
		}
	})
}

type funcRunner struct {
	run func(ctx context.Context, name string, args ...string) ([]byte, error)
}

func (r *funcRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return r.run(ctx, name, args...)
}

func (r *funcRunner) RunCombined(ctx context.Context, name string, args ...string) ([]byte, error) {
	return r.run(ctx, name, args...)
}

func (r *funcRunner) RunInput(ctx context.Context, _ []byte, name string, args ...string) ([]byte, error) {
	return r.run(ctx, name, args...)
}

func TestProviderConsoleAndEnterSpec(t *testing.T) {
	dataDir := t.TempDir()
	p := New(execx.NewFake(), "/x/tart", dataDir)

	if err := p.meta.save(vmMeta{Name: "mhbtest-macos", OS: "darwin"}); err != nil {
		t.Fatalf("save macos meta: %v", err)
	}
	if err := p.meta.save(vmMeta{Name: "mhbtest-ubuntu", OS: "linux"}); err != nil {
		t.Fatalf("save linux meta: %v", err)
	}

	// The console in the browser starts the login of the VM, "mhb enter" a shell.
	for _, tc := range []struct {
		name  string
		open  func(string) (engine.ConsoleSpec, error)
		start []string
	}{
		{"mhbtest-ubuntu", p.Console, []string{"/bin/sh", "-c", linuxLogin}},
		{"mhbtest-macos", p.Console, []string{"/usr/bin/login"}},
		{"mhbtest-ubuntu", p.EnterSpec, []string{"/bin/sh"}},
		{"mhbtest-macos", p.EnterSpec, []string{"/bin/zsh"}},
	} {
		spec, err := tc.open("tart/vm/" + tc.name)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		want := append([]string{"/x/tart", "exec", "-it", tc.name}, tc.start...)
		if !reflect.DeepEqual(spec.Argv, want) {
			t.Errorf("Argv = %q, want %q", spec.Argv, want)
		}
	}

	// Malformed IDs rejected with ErrNotFound.
	for _, bad := range []string{"", "garbage", "orbstack/vm/x", "tart/container/x", "tart/vm/", "tart/vm/-rm", "tart/vm/..", "tart/vm/a/b"} {
		if _, err := p.Console(bad); !errors.Is(err, engine.ErrNotFound) {
			t.Errorf("Console(%q) err = %v, want ErrNotFound", bad, err)
		}
		if _, err := p.EnterSpec(bad); !errors.Is(err, engine.ErrNotFound) {
			t.Errorf("EnterSpec(%q) err = %v, want ErrNotFound", bad, err)
		}
	}
}

func TestProviderLogsReadsTail(t *testing.T) {
	dataDir := t.TempDir()
	p := New(execx.NewFake(), "", dataDir)

	// Missing log returns ErrUnsupported.
	if _, err := p.Logs(context.Background(), "tart/vm/mhbtest-nolog", 50); !errors.Is(err, engine.ErrUnsupported) {
		t.Errorf("Logs(missing) err = %v, want ErrUnsupported", err)
	}

	// Malformed ID returns ErrNotFound.
	if _, err := p.Logs(context.Background(), "tart/vm/-bad", 50); !errors.Is(err, engine.ErrNotFound) {
		t.Errorf("Logs(bad id) err = %v, want ErrNotFound", err)
	}

	runsDir := filepath.Join(dataDir, "tart-runs")
	if err := os.MkdirAll(runsDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	content := strings.Join([]string{
		"line 1",
		"line 2",
		"line 3",
		"VNC server is running at vnc://:secret-one-two-three@127.0.0.1:5900",
		"line 5",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(runsDir, "mhbtest-vm.log"), []byte(content), 0o600); err != nil {
		t.Fatalf("write log: %v", err)
	}

	out, err := p.Logs(context.Background(), "tart/vm/mhbtest-vm", 2)
	if err != nil {
		t.Fatalf("Logs: %v", err)
	}
	got := string(out)
	if strings.Contains(got, "secret-one-two-three") {
		t.Errorf("Logs leaked VNC passphrase: %q", got)
	}
	want := "VNC server is running at vnc://:***@127.0.0.1:5900\nline 5\n"
	if got != want {
		t.Errorf("Logs(tail=2) = %q, want %q", got, want)
	}
}

func TestProviderDetailsStopRemove(t *testing.T) {
	f := execx.NewFake()
	f.Set("tart get --format json -- mhbtest-vm", []byte(`{"OS":"linux","State":"running","Running":true}`), nil)
	f.Set("tart stop -- mhbtest-vm", nil, nil)
	f.Set("tart delete -- mhbtest-vm", nil, nil)

	dataDir := t.TempDir()
	p := New(f, "", dataDir)

	createdAt := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	startedAt := time.Date(2026, 12, 25, 8, 30, 0, 0, time.UTC)
	if err := p.meta.save(vmMeta{Name: "mhbtest-vm", OS: "linux", CreatedAt: createdAt}); err != nil {
		t.Fatal(err)
	}
	if err := p.runner.saveState("mhbtest-vm", runState{
		PID:         999999,
		VNCAddr:     "127.0.0.1:5900",
		VNCPassword: "pass",
		StartedAt:   startedAt,
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "tart-runs", "mhbtest-vm.log"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	d, err := p.Details(context.Background(), []string{"tart/vm/mhbtest-vm"})
	if err != nil {
		t.Fatalf("Details: %v", err)
	}
	if !d.Created.Equal(createdAt) || !d.StartedAt.Equal(startedAt) || d.Folders == nil {
		t.Errorf("Details = %+v", d)
	}

	if err := p.Stop(context.Background(), "tart/vm/mhbtest-vm"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "tart-runs", "mhbtest-vm.json")); !os.IsNotExist(err) {
		t.Errorf("run json should be removed on Stop")
	}
	if _, err := os.Stat(filepath.Join(dataDir, "tart-runs", "mhbtest-vm.log")); err != nil {
		t.Errorf("run log should remain on Stop: %v", err)
	}

	if err := p.Remove(context.Background(), "tart/vm/mhbtest-vm"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	for _, gone := range []string{
		filepath.Join(dataDir, "tart-runs", "mhbtest-vm.log"),
		filepath.Join(dataDir, "tart-meta", "mhbtest-vm.json"),
	} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s should be removed on Remove", gone)
		}
	}
}

// linuxLogin must never end in a shell without a password.
func TestLinuxLoginScript(t *testing.T) {
	for _, tc := range []struct {
		name, uid string
		tools     []string
		want      string
	}{
		{"user with sudo", "1000", []string{"sudo", "setsid", "login"}, "sudo -n setsid -c -w login\n"},
		{"user without sudo", "1000", []string{"setsid", "login", "su"}, "box login: box login: su -l -- bob\n"},
		{"SELinux", "1000", []string{"sudo", "setsid", "login", "su", "getenforce"}, "box login: box login: su -l -- bob\n"},
		{"root with SELinux", "0", []string{"setsid", "login", "su", "getenforce"}, "This virtual machine has no login program for the console. Use Display instead.\n"},
		{"root", "0", []string{"setsid", "login", "su"}, "setsid -c -w login\n"},
		{"root without setsid", "0", []string{"login", "su"}, "This virtual machine has no login program for the console. Use Display instead.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tool := func(name, body string) {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			tool("id", `[ "$1" = -u ] && echo `+tc.uid+` || echo guest`)
			tool("uname", "echo box")
			for _, name := range tc.tools {
				if name == "getenforce" {
					tool(name, "echo Enforcing")
					continue
				}
				// "sudo -n true" and "setsid -w true" only ask what works.
				tool(name, `for a; do :; done; [ "$a" = true ] || echo `+name+` "$@"`)
			}
			cmd := exec.Command("/bin/sh", "-c", linuxLogin)
			cmd.Env = []string{"PATH=" + dir}
			cmd.Stdin = strings.NewReader("\nbob\n") // the first Enter is ignored
			out, _ := cmd.CombinedOutput()
			if string(out) != tc.want {
				t.Errorf("ran %q, want %q", out, tc.want)
			}
		})
	}
}
