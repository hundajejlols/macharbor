package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/config"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/orbstack"
	"github.com/hundajejlols/macharbor/internal/qemu"
	"github.com/hundajejlols/macharbor/internal/tart"
)

type fakeEnterProvider struct {
	*orbstack.Provider
	status    engine.EngineStatus
	workloads []engine.Workload
	listErr   error
}

func newFakeEnterProvider(t *testing.T, status engine.EngineStatus, workloads []engine.Workload) *fakeEnterProvider {
	t.Helper()
	return &fakeEnterProvider{
		Provider:  orbstack.New(execx.NewFake(), "/x/docker", "/x/orb", t.TempDir()),
		status:    status,
		workloads: workloads,
	}
}

func (f *fakeEnterProvider) Status(context.Context) engine.EngineStatus {
	return f.status
}

func (f *fakeEnterProvider) List(context.Context) ([]engine.Workload, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	out := make([]engine.Workload, len(f.workloads))
	copy(out, f.workloads)
	return out, nil
}

func TestProgName(t *testing.T) {
	cases := []struct {
		arg0 string
		want string
	}{
		{arg0: "/path/to/mhb", want: "mhb"},
		{arg0: "mhb", want: "mhb"},
		{arg0: "/path/to/macharbor", want: "macharbor"},
		{arg0: "macharbor", want: "macharbor"},
		{arg0: "", want: "macharbor"},
	}
	for _, tc := range cases {
		if got := progName(tc.arg0); got != tc.want {
			t.Errorf("progName(%q) = %q, want %q", tc.arg0, got, tc.want)
		}
	}
}

func TestIsPositiveDigits(t *testing.T) {
	cases := []struct {
		in     string
		wantN  int
		wantOK bool
	}{
		{"", 0, false},
		{"0", 0, false},
		{"00", 0, false},
		{"-1", 0, false},
		{"+100", 0, false},
		{"101a", 0, false},
		{"100", 100, true},
		{"101", 101, true},
	}
	for _, tc := range cases {
		n, ok := isPositiveDigits(tc.in)
		if n != tc.wantN || ok != tc.wantOK {
			t.Errorf("isPositiveDigits(%q) = (%d, %v), want (%d, %v)", tc.in, n, ok, tc.wantN, tc.wantOK)
		}
	}
}

func TestMergeEnv(t *testing.T) {
	base := []string{"PATH=/usr/bin", "TERM=vt100", "HOME=/Users/test"}
	extra := []string{"DOCKER_CLI_HINTS=false", "TERM=xterm-256color"}
	got := mergeEnv(base, extra)
	want := []string{"PATH=/usr/bin", "TERM=xterm-256color", "HOME=/Users/test", "DOCKER_CLI_HINTS=false"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mergeEnv = %q, want %q", got, want)
	}
}

func TestResolveDataDirPrecedence(t *testing.T) {
	flagDir := t.TempDir()
	envDir := t.TempDir()

	got, err := resolveDataDir(flagDir, func(k string) string {
		if k == "MACHARBOR_DATA_DIR" {
			return envDir
		}
		return ""
	})
	if err != nil {
		t.Fatalf("flag precedence err: %v", err)
	}
	if got != flagDir {
		t.Errorf("flag precedence got %q, want %q", got, flagDir)
	}

	got, err = resolveDataDir("", func(k string) string {
		if k == "MACHARBOR_DATA_DIR" {
			return envDir
		}
		return ""
	})
	if err != nil {
		t.Fatalf("env precedence err: %v", err)
	}
	if got != envDir {
		t.Errorf("env precedence got %q, want %q", got, envDir)
	}

	got, err = resolveDataDir("", func(string) string { return "" })
	if err != nil {
		t.Fatalf("default precedence err: %v", err)
	}
	if want := config.Default().DataDir; got != want {
		t.Errorf("default got %q, want %q", got, want)
	}

	var stderr bytes.Buffer
	deps := cliDeps{
		stdout: &bytes.Buffer{},
		stderr: &stderr,
		getenv: func(string) string { return "" },
	}
	if code := lsCmd("mhb", []string{"--data-dir", "relative/dir"}, deps); code != 1 {
		t.Errorf("relative --data-dir exit = %d, want 1 (stderr: %q)", code, stderr.String())
	}

	stderr.Reset()
	deps.getenv = func(k string) string {
		if k == "MACHARBOR_DATA_DIR" {
			return "relative/env"
		}
		return ""
	}
	if code := lsCmd("mhb", nil, deps); code != 1 {
		t.Errorf("relative MACHARBOR_DATA_DIR exit = %d, want 1 (stderr: %q)", code, stderr.String())
	}
}

func TestLSFormatsAlignedTableSortedByVMID(t *testing.T) {
	dir := t.TempDir()
	// Pre-seed vmids.json so VMID order differs from alphabetical Name order.
	vmidsJSON := `{"next":103,"items":{"orbstack/machine/ubuntu":100,"orbstack/container/jellyfin":101,"orbstack/container/nginx":102}}`
	if err := os.WriteFile(filepath.Join(dir, "vmids.json"), []byte(vmidsJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	prov := newFakeEnterProvider(t, engine.EngineStatus{Engine: orbstack.EngineName, Available: true}, []engine.Workload{
		{ID: "orbstack/container/hash2", Name: "nginx", Kind: engine.KindContainer, Engine: orbstack.EngineName, State: engine.StateStopped},
		{ID: "orbstack/machine/ubuntu", Name: "ubuntu", Kind: engine.KindMachine, Engine: orbstack.EngineName, State: engine.StateRunning},
		{ID: "orbstack/container/hash1", Name: "jellyfin", Kind: engine.KindContainer, Engine: orbstack.EngineName, State: engine.StateRunning},
	})

	var stdout, stderr bytes.Buffer
	deps := cliDeps{
		providerFactory: func(config.Config) enterProvider { return prov },
		stdout:          &stdout,
		stderr:          &stderr,
		getenv:          func(string) string { return "" },
	}

	code := lsCmd("mhb", []string{"--data-dir", dir}, deps)
	if code != 0 {
		t.Fatalf("ls exit = %d, stderr: %q", code, stderr.String())
	}

	want := strings.Join([]string{
		"ID   TYPE       STATE    NAME",
		"100  machine    running  ubuntu",
		"101  container  running  jellyfin",
		"102  container  stopped  nginx",
	}, "\n") + "\n"
	if stdout.String() != want {
		t.Errorf("ls output:\n%s\nwant:\n%s", stdout.String(), want)
	}
}

func TestLSEmptyAndEngineUnavailable(t *testing.T) {
	dir := t.TempDir()
	provEmpty := newFakeEnterProvider(t, engine.EngineStatus{Engine: orbstack.EngineName, Available: true}, nil)
	var stdout, stderr bytes.Buffer
	deps := cliDeps{
		providerFactory: func(config.Config) enterProvider { return provEmpty },
		stdout:          &stdout,
		stderr:          &stderr,
		getenv:          func(string) string { return "" },
	}
	if code := lsCmd("mhb", []string{"--data-dir", dir}, deps); code != 0 {
		t.Fatalf("empty ls exit = %d, stderr: %q", code, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != "No containers or machines found." {
		t.Errorf("empty ls stdout = %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	provDown := newFakeEnterProvider(t, engine.EngineStatus{
		Engine:    orbstack.EngineName,
		Available: false,
		Reason:    "OrbStack is not running",
	}, nil)
	deps.providerFactory = func(config.Config) enterProvider { return provDown }
	if code := lsCmd("mhb", []string{"--data-dir", dir}, deps); code != 1 {
		t.Fatalf("unavailable ls exit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "OrbStack is not running") {
		t.Errorf("unavailable stderr = %q, want reason", stderr.String())
	}
}

func TestEnterByNumericID(t *testing.T) {
	dir := t.TempDir()
	vmidsJSON := `{"next":102,"items":{"orbstack/container/jellyfin":100,"orbstack/container/nginx":101}}`
	if err := os.WriteFile(filepath.Join(dir, "vmids.json"), []byte(vmidsJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	prov := newFakeEnterProvider(t, engine.EngineStatus{Engine: orbstack.EngineName, Available: true}, []engine.Workload{
		{ID: "orbstack/container/hash100", Name: "jellyfin", Kind: engine.KindContainer, Engine: orbstack.EngineName, State: engine.StateRunning},
		{ID: "orbstack/container/hash101", Name: "nginx", Kind: engine.KindContainer, Engine: orbstack.EngineName, State: engine.StateRunning},
	})

	var gotArgv, gotEnv []string
	var stderr bytes.Buffer
	deps := cliDeps{
		providerFactory: func(config.Config) enterProvider { return prov },
		isTTY:           func() bool { return true },
		execFn: func(argv, env []string) error {
			gotArgv = argv
			gotEnv = env
			return nil
		},
		stdout:  &bytes.Buffer{},
		stderr:  &stderr,
		getenv:  func(string) string { return "" },
		environ: func() []string { return []string{"PATH=/usr/bin"} },
	}

	code := enterCmd("mhb", []string{"--data-dir", dir, "101"}, deps)
	if code != 0 {
		t.Fatalf("enter exit = %d, stderr: %q", code, stderr.String())
	}
	wantArgv := []string{
		"/x/docker", "--context", "orbstack", "exec", "-it", "hash101",
		"sh", "-c", "command -v bash >/dev/null 2>&1 && exec bash || exec sh",
	}
	if !reflect.DeepEqual(gotArgv, wantArgv) {
		t.Errorf("argv = %q, want %q", gotArgv, wantArgv)
	}
	for _, a := range gotArgv {
		if strings.Contains(a, engine.PIDMarkerPrefix) {
			t.Errorf("argv leaked PID marker: %q", a)
		}
	}
	wantEnv := []string{"PATH=/usr/bin", "DOCKER_CLI_HINTS=false", "TERM=xterm-256color"}
	if !reflect.DeepEqual(gotEnv, wantEnv) {
		t.Errorf("env = %q, want %q", gotEnv, wantEnv)
	}

	// When TERM is already set, TERM=xterm-256color must NOT overwrite it.
	gotEnv = nil
	deps.getenv = func(k string) string {
		if k == "TERM" {
			return "screen-256color"
		}
		return ""
	}
	deps.environ = func() []string { return []string{"PATH=/usr/bin", "TERM=screen-256color"} }
	if code := enterCmd("mhb", []string{"--data-dir", dir, "101"}, deps); code != 0 {
		t.Fatalf("enter with TERM set exit = %d, stderr: %q", code, stderr.String())
	}
	wantEnvSet := []string{"PATH=/usr/bin", "TERM=screen-256color", "DOCKER_CLI_HINTS=false"}
	if !reflect.DeepEqual(gotEnv, wantEnvSet) {
		t.Errorf("env with TERM set = %q, want %q", gotEnv, wantEnvSet)
	}
}

func TestEnterByExactName(t *testing.T) {
	dir := t.TempDir()
	vmidsJSON := `{"next":103,"items":{"orbstack/machine/ubuntu":102}}`
	if err := os.WriteFile(filepath.Join(dir, "vmids.json"), []byte(vmidsJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	prov := newFakeEnterProvider(t, engine.EngineStatus{Engine: orbstack.EngineName, Available: true}, []engine.Workload{
		{ID: "orbstack/machine/ubuntu", Name: "ubuntu", Kind: engine.KindMachine, Engine: orbstack.EngineName, State: engine.StateRunning},
	})

	var gotArgv []string
	var stderr bytes.Buffer
	deps := cliDeps{
		providerFactory: func(config.Config) enterProvider { return prov },
		isTTY:           func() bool { return true },
		execFn: func(argv, _ []string) error {
			gotArgv = argv
			return nil
		},
		stdout: &bytes.Buffer{},
		stderr: &stderr,
		getenv: func(k string) string {
			if k == "TERM" {
				return "xterm-256color"
			}
			return ""
		},
	}

	code := enterCmd("mhb", []string{"--data-dir", dir, "ubuntu"}, deps)
	if code != 0 {
		t.Fatalf("enter machine exit = %d, stderr: %q", code, stderr.String())
	}
	wantArgv := []string{"/x/orb", "run", "-m", "ubuntu", "sh", "-c", `cd && exec "${SHELL:-/bin/sh}" -l`}
	if !reflect.DeepEqual(gotArgv, wantArgv) {
		t.Errorf("argv = %q, want %q", gotArgv, wantArgv)
	}
}

func TestEnterEdgeCases(t *testing.T) {
	dir := t.TempDir()
	vmidsJSON := `{"next":103,"items":{"orbstack/container/web":100,"orbstack/machine/web":101,"orbstack/container/nginx":102}}`
	if err := os.WriteFile(filepath.Join(dir, "vmids.json"), []byte(vmidsJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	baseWorkloads := []engine.Workload{
		{ID: "orbstack/container/web", Name: "web", Kind: engine.KindContainer, Engine: orbstack.EngineName, State: engine.StateRunning},
		{ID: "orbstack/machine/web", Name: "web", Kind: engine.KindMachine, Engine: orbstack.EngineName, State: engine.StateRunning},
		{ID: "orbstack/container/nginx", Name: "nginx", Kind: engine.KindContainer, Engine: orbstack.EngineName, State: engine.StateStopped},
	}

	t.Run("missing and extra args", func(t *testing.T) {
		for _, args := range [][]string{nil, {"--data-dir", dir}, {"--data-dir", dir, "100", "extra"}} {
			var stderr bytes.Buffer
			deps := cliDeps{stderr: &stderr, getenv: func(string) string { return "" }}
			if code := enterCmd("mhb", args, deps); code != 2 {
				t.Errorf("args %q: code = %d, want 2", args, code)
			}
			if !strings.Contains(stderr.String(), "usage: mhb enter") {
				t.Errorf("args %q: stderr = %q, want usage", args, stderr.String())
			}
		}
	})

	t.Run("non-TTY stdin", func(t *testing.T) {
		var stderr bytes.Buffer
		execCalled := false
		deps := cliDeps{
			isTTY:  func() bool { return false },
			execFn: func(_, _ []string) error { execCalled = true; return nil },
			stderr: &stderr,
			getenv: func(string) string { return "" },
		}
		if code := enterCmd("mhb", []string{"--data-dir", dir, "100"}, deps); code != 1 {
			t.Errorf("code = %d, want 1", code)
		}
		if !strings.Contains(stderr.String(), "enter requires an interactive terminal") {
			t.Errorf("stderr = %q", stderr.String())
		}
		if execCalled {
			t.Error("execFn was called for non-TTY")
		}
	})

	t.Run("unknown ID and zero or negative", func(t *testing.T) {
		prov := newFakeEnterProvider(t, engine.EngineStatus{Engine: orbstack.EngineName, Available: true}, baseWorkloads)
		for _, target := range []string{"999", "0", "-1"} {
			var stderr bytes.Buffer
			execCalled := false
			deps := cliDeps{
				providerFactory: func(config.Config) enterProvider { return prov },
				isTTY:           func() bool { return true },
				execFn:          func(_, _ []string) error { execCalled = true; return nil },
				stderr:          &stderr,
				getenv:          func(string) string { return "" },
			}
			if code := enterCmd("mhb", []string{"--data-dir", dir, target}, deps); code != 1 {
				t.Errorf("target %q: code = %d, want 1", target, code)
			}
			wantMsg := `object "` + target + `" not found (run "mhb ls" to list objects)`
			if !strings.Contains(stderr.String(), wantMsg) {
				t.Errorf("target %q: stderr = %q, want %q", target, stderr.String(), wantMsg)
			}
			if execCalled {
				t.Errorf("target %q: execFn called", target)
			}
		}

		// Even if a workload has VMID == 0 (e.g. from resolveTarget directly),
		// "0" and "-1" must never match it.
		var stderr bytes.Buffer
		unassigned := []engine.Workload{{ID: "orbstack/container/zero", Name: "zero", Kind: engine.KindContainer, State: engine.StateRunning, VMID: 0}}
		for _, target := range []string{"0", "-1"} {
			stderr.Reset()
			if _, code := resolveTarget("macharbor", target, unassigned, &stderr); code != 1 {
				t.Errorf("resolveTarget(%q) code = %d, want 1", target, code)
			}
			if !strings.Contains(stderr.String(), `run "macharbor ls" to list objects`) {
				t.Errorf("resolveTarget(%q) stderr = %q", target, stderr.String())
			}
		}
	})

	t.Run("ambiguous name", func(t *testing.T) {
		prov := newFakeEnterProvider(t, engine.EngineStatus{Engine: orbstack.EngineName, Available: true}, baseWorkloads)
		var stderr bytes.Buffer
		execCalled := false
		deps := cliDeps{
			providerFactory: func(config.Config) enterProvider { return prov },
			isTTY:           func() bool { return true },
			execFn:          func(_, _ []string) error { execCalled = true; return nil },
			stderr:          &stderr,
			getenv:          func(string) string { return "" },
		}
		if code := enterCmd("mhb", []string{"--data-dir", dir, "web"}, deps); code != 1 {
			t.Errorf("code = %d, want 1", code)
		}
		msg := stderr.String()
		if !strings.Contains(msg, "100 (container)") || !strings.Contains(msg, "101 (machine)") {
			t.Errorf("stderr = %q, want both 100 (container) and 101 (machine)", msg)
		}
		if !strings.Contains(strings.ToLower(msg), "numeric id") {
			t.Errorf("stderr = %q, want numeric ID instruction", msg)
		}
		if execCalled {
			t.Error("execFn called on ambiguous name")
		}
	})

	t.Run("stopped workload", func(t *testing.T) {
		prov := newFakeEnterProvider(t, engine.EngineStatus{Engine: orbstack.EngineName, Available: true}, baseWorkloads)
		var stderr bytes.Buffer
		execCalled := false
		deps := cliDeps{
			providerFactory: func(config.Config) enterProvider { return prov },
			isTTY:           func() bool { return true },
			execFn:          func(_, _ []string) error { execCalled = true; return nil },
			stderr:          &stderr,
			getenv:          func(string) string { return "" },
		}
		if code := enterCmd("mhb", []string{"--data-dir", dir, "102"}, deps); code != 1 {
			t.Errorf("code = %d, want 1", code)
		}
		want := "102 (nginx) is stopped; start it first"
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr = %q, want %q", stderr.String(), want)
		}
		if execCalled {
			t.Error("execFn called on stopped workload")
		}
	})
}

func TestSortWorkloadsByVMIDNonPositive(t *testing.T) {
	// Distinct non-positive VMIDs (0, -1, -2) must normalize to 0 so sorting
	// remains strictly antisymmetric and orders them after positive VMIDs by Name.
	input := []engine.Workload{
		{ID: "id-z", Name: "zulu", Kind: engine.KindContainer, VMID: -2},
		{ID: "id-b", Name: "bravo", Kind: engine.KindContainer, VMID: 0},
		{ID: "id-200", Name: "alpha", Kind: engine.KindContainer, VMID: 200},
		{ID: "id-a", Name: "alpha", Kind: engine.KindContainer, VMID: -1},
		{ID: "id-100", Name: "zulu", Kind: engine.KindMachine, VMID: 100},
	}
	sortWorkloadsByVMID(input)
	var gotIDs []string
	for _, w := range input {
		gotIDs = append(gotIDs, w.ID)
	}
	wantIDs := []string{"id-100", "id-200", "id-a", "id-b", "id-z"}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("sorted IDs = %v, want %v", gotIDs, wantIDs)
	}

	// Verify reverse initial order yields the exact same deterministic result.
	rev := []engine.Workload{
		{ID: "id-100", Name: "zulu", Kind: engine.KindMachine, VMID: 100},
		{ID: "id-a", Name: "alpha", Kind: engine.KindContainer, VMID: -1},
		{ID: "id-200", Name: "alpha", Kind: engine.KindContainer, VMID: 200},
		{ID: "id-b", Name: "bravo", Kind: engine.KindContainer, VMID: 0},
		{ID: "id-z", Name: "zulu", Kind: engine.KindContainer, VMID: -2},
	}
	sortWorkloadsByVMID(rev)
	gotIDs = nil
	for _, w := range rev {
		gotIDs = append(gotIDs, w.ID)
	}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("reverse sorted IDs = %v, want %v", gotIDs, wantIDs)
	}
}

type fakeTartEnterProvider struct {
	*tart.Provider
	status    engine.EngineStatus
	workloads []engine.Workload
}

func newFakeTartEnterProvider(t *testing.T, status engine.EngineStatus, workloads []engine.Workload) *fakeTartEnterProvider {
	t.Helper()
	return &fakeTartEnterProvider{
		Provider:  tart.New(execx.NewFake(), "/x/tart", t.TempDir()),
		status:    status,
		workloads: workloads,
	}
}

func (f *fakeTartEnterProvider) Status(context.Context) engine.EngineStatus {
	return f.status
}

func (f *fakeTartEnterProvider) List(context.Context) ([]engine.Workload, error) {
	out := make([]engine.Workload, len(f.workloads))
	copy(out, f.workloads)
	return out, nil
}

func TestMhbLsAndEnterWithVM(t *testing.T) {
	dir := t.TempDir()
	vmidsJSON := `{"next":102,"items":{"tart/vm/mhbtest-ubuntu":100,"orbstack/container/jellyfin":101}}`
	if err := os.WriteFile(filepath.Join(dir, "vmids.json"), []byte(vmidsJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	orbProv := newFakeEnterProvider(t, engine.EngineStatus{Engine: orbstack.EngineName, Available: true}, []engine.Workload{
		{ID: "orbstack/container/hash101", Name: "jellyfin", Kind: engine.KindContainer, Engine: orbstack.EngineName, State: engine.StateRunning},
	})
	tartProv := newFakeTartEnterProvider(t, engine.EngineStatus{Engine: tart.EngineName, Available: true}, []engine.Workload{
		{ID: "tart/vm/mhbtest-ubuntu", Name: "mhbtest-ubuntu", Kind: engine.KindVM, Engine: tart.EngineName, State: engine.StateRunning},
	})

	var stdout, stderr bytes.Buffer
	deps := cliDeps{
		providersFactory: func(config.Config) []engine.Provider {
			return []engine.Provider{orbProv, tartProv}
		},
		stdout: &stdout,
		stderr: &stderr,
		getenv: func(string) string { return "" },
	}

	// mhb ls lists both OrbStack container and Tart VM sorted by VMID.
	if code := lsCmd("mhb", []string{"--data-dir", dir}, deps); code != 0 {
		t.Fatalf("ls exit = %d, stderr: %q", code, stderr.String())
	}
	want := strings.Join([]string{
		"ID   TYPE       STATE    NAME",
		"100  vm         running  mhbtest-ubuntu",
		"101  container  running  jellyfin",
	}, "\n") + "\n"
	if stdout.String() != want {
		t.Errorf("ls output:\n%s\nwant:\n%s", stdout.String(), want)
	}

	// mhb enter <vmid> dispatches to Tart's EnterSpec.
	var gotArgv []string
	stderr.Reset()
	deps.isTTY = func() bool { return true }
	deps.execFn = func(argv, _ []string) error {
		gotArgv = argv
		return nil
	}
	if code := enterCmd("mhb", []string{"--data-dir", dir, "100"}, deps); code != 0 {
		t.Fatalf("enter VM by VMID exit = %d, stderr: %q", code, stderr.String())
	}
	wantArgv := []string{"/x/tart", "exec", "-it", "mhbtest-ubuntu", "/bin/sh"}
	if !reflect.DeepEqual(gotArgv, wantArgv) {
		t.Errorf("enter VM argv = %q, want %q", gotArgv, wantArgv)
	}

	// mhb enter <name> also dispatches to Tart's EnterSpec.
	gotArgv = nil
	stderr.Reset()
	if code := enterCmd("mhb", []string{"--data-dir", dir, "mhbtest-ubuntu"}, deps); code != 0 {
		t.Fatalf("enter VM by name exit = %d, stderr: %q", code, stderr.String())
	}
	if !reflect.DeepEqual(gotArgv, wantArgv) {
		t.Errorf("enter VM by name argv = %q, want %q", gotArgv, wantArgv)
	}

	// defaultCLIDeps registers every engine.
	def := defaultCLIDeps(nil, &stderr)
	provs := def.providersFactory(config.Config{DataDir: dir, DockerBin: "/x/docker", OrbBin: "/x/orb", TartBin: "/x/tart"})
	if len(provs) != 3 || provs[0].Name() != orbstack.EngineName || provs[1].Name() != tart.EngineName || provs[2].Name() != qemu.EngineName {
		t.Fatalf("defaultCLIDeps providers = %v, want [orbstack tart qemu]", provs)
	}

	// mhb ls succeeds with only OrbStack workloads when Tart is not installed.
	stdout.Reset()
	stderr.Reset()
	tartMissing := newFakeTartEnterProvider(t, engine.EngineStatus{
		Engine:    tart.EngineName,
		Available: false,
		Reason:    "Tart is not installed (brew install cirruslabs/cli/tart)",
	}, nil)
	deps.providersFactory = func(config.Config) []engine.Provider {
		return []engine.Provider{orbProv, tartMissing}
	}
	if code := lsCmd("mhb", []string{"--data-dir", dir}, deps); code != 0 {
		t.Fatalf("ls with missing tart exit = %d, stderr: %q", code, stderr.String())
	}
	wantOrbOnly := strings.Join([]string{
		"ID   TYPE       STATE    NAME",
		"101  container  running  jellyfin",
	}, "\n") + "\n"
	if stdout.String() != wantOrbOnly {
		t.Errorf("ls with missing tart:\n%s\nwant:\n%s", stdout.String(), wantOrbOnly)
	}
}
