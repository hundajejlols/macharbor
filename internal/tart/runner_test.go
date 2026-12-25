package tart

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

func TestParseVNCURL(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		wantAddr string
		wantPass string
		wantOK   bool
	}{
		{
			name:     "standard tart ipv4 loopback",
			line:     "VNC server is running at vnc://:alpha-beta-gamma-delta@127.0.0.1:65111",
			wantAddr: "127.0.0.1:65111",
			wantPass: "alpha-beta-gamma-delta",
			wantOK:   true,
		},
		{
			name:     "localhost with trailing punctuation",
			line:     "Listening on vnc://:one-two-three-four@localhost:5900.",
			wantAddr: "localhost:5900",
			wantPass: "one-two-three-four",
			wantOK:   true,
		},
		{
			name:     "ipv6 loopback",
			line:     "vnc://:north-south-east-west@[::1]:5901",
			wantAddr: "[::1]:5901",
			wantPass: "north-south-east-west",
			wantOK:   true,
		},
		{
			name:   "reject wildcard 0.0.0.0",
			line:   "vnc://:alpha-beta-gamma-delta@0.0.0.0:5900",
			wantOK: false,
		},
		{
			name:   "reject remote rfc5737 ip",
			line:   "vnc://:alpha-beta-gamma-delta@192.0.2.10:5900",
			wantOK: false,
		},
		{
			name:   "reject remote hostname",
			line:   "vnc://:alpha-beta-gamma-delta@example.com:5900",
			wantOK: false,
		},
		{
			name:   "reject ipv6 wildcard",
			line:   "vnc://:alpha-beta-gamma-delta@[::]:5900",
			wantOK: false,
		},
		{
			name:   "reject missing password",
			line:   "vnc://127.0.0.1:5900",
			wantOK: false,
		},
		{
			name:   "reject empty password",
			line:   "vnc://:@127.0.0.1:5900",
			wantOK: false,
		},
		{
			name:   "reject invalid port",
			line:   "vnc://:alpha-beta-gamma-delta@127.0.0.1:99999",
			wantOK: false,
		},
		{
			name:   "unrelated log line",
			line:   "Starting virtual machine...",
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			addr, pass, ok := parseVNCURL(tc.line)
			if ok != tc.wantOK {
				t.Fatalf("parseVNCURL(%q) ok = %v, want %v (addr=%q)", tc.line, ok, tc.wantOK, addr)
			}
			if !ok {
				return
			}
			if addr != tc.wantAddr || pass != tc.wantPass {
				t.Errorf("parseVNCURL(%q) = (%q, %q), want (%q, %q)", tc.line, addr, pass, tc.wantAddr, tc.wantPass)
			}
		})
	}
}

func writeFakeTartScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-tart")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatalf("write fake tart: %v", err)
	}
	return path
}

func TestDetachedRunnerLifecycle(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}

	argsFile := filepath.Join(t.TempDir(), "args.txt")
	fakeBin := writeFakeTartScript(t, fmt.Sprintf(`
printf '%%s\n' "$@" > %q
echo "Booting VM..."
echo "VNC server is running at vnc://:alpha-beta-gamma-delta@127.0.0.1:%s"
exec sleep 60
`, argsFile, port))

	dataDir := t.TempDir()
	f := execx.NewFake()
	f.Set(fakeBin+" get --format json -- mhbtest-vm", []byte(`{"OS":"linux","CPU":2,"Memory":4096,"Disk":20,"Size":12,"State":"stopped","Running":false}`), nil)

	p := New(f, fakeBin, dataDir)

	// Start with a cancellable context to verify the detached process survives
	// after Start's context is cancelled.
	startCtx, cancelStart := context.WithTimeout(context.Background(), 5*time.Second)
	if err := p.Start(startCtx, "tart/vm/mhbtest-vm"); err != nil {
		cancelStart()
		t.Fatalf("Start: %v", err)
	}
	cancelStart()
	f.Set(fakeBin+" get --format json -- mhbtest-vm", []byte(`{"OS":"linux","CPU":2,"Memory":4096,"Disk":20,"Size":12,"State":"running","Running":true}`), nil)

	runsDir := filepath.Join(dataDir, "tart-runs")
	runJSON := filepath.Join(runsDir, "mhbtest-vm.json")
	runLog := filepath.Join(runsDir, "mhbtest-vm.log")

	// Verify 0700 directory and 0600 state/log files.
	if info, err := os.Stat(runsDir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("tart-runs dir mode = %v (err=%v), want 0700", info.Mode().Perm(), err)
	}
	for _, path := range []string{runJSON, runLog} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %o, want 0600", path, info.Mode().Perm())
		}
	}

	// Verify VNC passphrase was scrubbed from the on-disk log file.
	logBytes, err := os.ReadFile(runLog)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if strings.Contains(string(logBytes), "alpha-beta-gamma-delta") {
		t.Errorf("run log leaked VNC passphrase: %q", string(logBytes))
	}

	// Verify spawned args.
	gotArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args: %v", err)
	}
	wantArgs := "run\n--no-graphics\n--vnc-experimental\nmhbtest-vm\n"
	if string(gotArgs) != wantArgs {
		t.Errorf("tart args = %q, want %q", string(gotArgs), wantArgs)
	}

	// Load PID and ensure cleanup when test ends.
	st, ok, err := p.runner.loadState("mhbtest-vm")
	if err != nil || !ok {
		t.Fatalf("loadState: ok=%v err=%v", ok, err)
	}
	t.Cleanup(func() {
		if st.PID > 0 {
			_ = syscall.Kill(st.PID, syscall.SIGKILL)
		}
	})

	// Detached process must be its own session/process-group leader and still alive.
	if pgid, err := syscall.Getpgid(st.PID); err != nil || pgid != st.PID {
		t.Errorf("pgid(%d) = %d (err=%v), want detached session leader", st.PID, pgid, err)
	}
	if err := syscall.Kill(st.PID, 0); err != nil {
		t.Fatalf("detached process died after Start context cancel: %v", err)
	}

	// Display() returns valid DisplaySpec while PID, Tart state, and port are live.
	spec, err := p.Display(context.Background(), "tart/vm/mhbtest-vm")
	if err != nil {
		t.Fatalf("Display: %v", err)
	}
	if spec.Addr != "127.0.0.1:"+port || spec.Password != "alpha-beta-gamma-delta" {
		t.Errorf("Display = %+v, want addr 127.0.0.1:%s", spec, port)
	}

	// Case 1: Dead port (listener closed) -> Display fails and cleans up stale state.
	_ = ln.Close()
	if _, err := p.Display(context.Background(), "tart/vm/mhbtest-vm"); !errors.Is(err, engine.ErrNotFound) && !errors.Is(err, engine.ErrUnsupported) {
		t.Errorf("Display(dead port) err = %v, want ErrNotFound or ErrUnsupported", err)
	}
	if _, err := os.Stat(runJSON); !os.IsNotExist(err) {
		t.Errorf("stale %s should be removed after dead port, stat err = %v", runJSON, err)
	}

	// Reopen a listener for remaining stale-state checks.
	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen 2: %v", err)
	}
	defer ln2.Close()

	// Case 2: Active PID + open port, but Tart reports stopped -> fails and cleans up.
	st2 := st
	st2.VNCAddr = ln2.Addr().String()
	if err := p.runner.saveState("mhbtest-vm", st2); err != nil {
		t.Fatalf("saveState: %v", err)
	}
	f.Set(fakeBin+" get --format json -- mhbtest-vm", []byte(`{"OS":"linux","State":"stopped","Running":false}`), nil)
	if _, err := p.Display(context.Background(), "tart/vm/mhbtest-vm"); !errors.Is(err, engine.ErrNotFound) && !errors.Is(err, engine.ErrUnsupported) {
		t.Errorf("Display(stopped in tart) err = %v, want ErrNotFound or ErrUnsupported", err)
	}
	if _, err := os.Stat(runJSON); !os.IsNotExist(err) {
		t.Errorf("stale %s should be removed when Tart reports stopped, stat err = %v", runJSON, err)
	}

	// Case 3: Dead PID -> fails and cleans up.
	_ = syscall.Kill(st.PID, syscall.SIGKILL)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(st.PID, 0) != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	f.Set(fakeBin+" get --format json -- mhbtest-vm", []byte(`{"OS":"linux","State":"running","Running":true}`), nil)
	if err := p.runner.saveState("mhbtest-vm", st2); err != nil {
		t.Fatalf("saveState dead pid: %v", err)
	}
	if _, err := p.Display(context.Background(), "tart/vm/mhbtest-vm"); !errors.Is(err, engine.ErrNotFound) && !errors.Is(err, engine.ErrUnsupported) {
		t.Errorf("Display(dead pid) err = %v, want ErrNotFound or ErrUnsupported", err)
	}
	if _, err := os.Stat(runJSON); !os.IsNotExist(err) {
		t.Errorf("stale %s should be removed after dead PID, stat err = %v", runJSON, err)
	}
}

func TestDetachedRunnerBridgedAndEarlyExit(t *testing.T) {
	t.Run("bridged flag passed from metadata", func(t *testing.T) {
		argsFile := filepath.Join(t.TempDir(), "args.txt")
		fakeBin := writeFakeTartScript(t, fmt.Sprintf(`
printf '%%s\n' "$@" > %q
echo "VNC server is running at vnc://:one-two-three-four@127.0.0.1:5999"
exec sleep 60
`, argsFile))

		dataDir := t.TempDir()
		p := New(execx.NewFake(), fakeBin, dataDir)
		if err := p.meta.save(vmMeta{
			Name:     "mhbtest-bridged",
			Network:  "bridged",
			BridgeIf: "en0",
		}); err != nil {
			t.Fatalf("save meta: %v", err)
		}

		if err := p.Start(context.Background(), "tart/vm/mhbtest-bridged"); err != nil {
			t.Fatalf("Start: %v", err)
		}
		st, ok, err := p.runner.loadState("mhbtest-bridged")
		if err != nil || !ok {
			t.Fatalf("loadState: ok=%v err=%v", ok, err)
		}
		t.Cleanup(func() { _ = syscall.Kill(st.PID, syscall.SIGKILL) })

		gotArgs, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatalf("read args: %v", err)
		}
		wantArgs := "run\n--no-graphics\n--vnc-experimental\n--net-bridged=en0\nmhbtest-bridged\n"
		if string(gotArgs) != wantArgs {
			t.Errorf("args = %q, want %q", string(gotArgs), wantArgs)
		}
	})

	t.Run("early process exit returns error without leaving run state", func(t *testing.T) {
		fakeBin := writeFakeTartScript(t, `
echo "Error: Maximum number of macOS VMs reached" >&2
exit 1
`)
		dataDir := t.TempDir()
		p := New(execx.NewFake(), fakeBin, dataDir)

		err := p.Start(context.Background(), "tart/vm/mhbtest-fail")
		if err == nil {
			t.Fatal("Start succeeded, want error")
		}
		if !strings.Contains(err.Error(), "Maximum number of macOS VMs reached") {
			t.Errorf("error = %q, want process stderr excerpt", err.Error())
		}
		runJSON := filepath.Join(dataDir, "tart-runs", "mhbtest-fail.json")
		if _, statErr := os.Stat(runJSON); !os.IsNotExist(statErr) {
			t.Errorf("run state should not exist after failed start, stat err = %v", statErr)
		}
	})

	t.Run("startup timeout kills hung process without leaving run state", func(t *testing.T) {
		pidFile := filepath.Join(t.TempDir(), "pid.txt")
		fakeBin := writeFakeTartScript(t, fmt.Sprintf(`
echo $$ > %q
exec sleep 60
`, pidFile))
		dataDir := t.TempDir()
		p := New(execx.NewFake(), fakeBin, dataDir)
		p.runner.startupTimeout = 200 * time.Millisecond

		err := p.Start(context.Background(), "tart/vm/mhbtest-hang")
		if err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("Start err = %v, want timeout error", err)
		}
		runJSON := filepath.Join(dataDir, "tart-runs", "mhbtest-hang.json")
		if _, statErr := os.Stat(runJSON); !os.IsNotExist(statErr) {
			t.Errorf("run state should not exist after timeout, stat err = %v", statErr)
		}
		if b, rerr := os.ReadFile(pidFile); rerr == nil {
			var pid int
			if _, serr := fmt.Sscanf(strings.TrimSpace(string(b)), "%d", &pid); serr == nil && pid > 0 {
				if syscall.Kill(pid, 0) == nil {
					_ = syscall.Kill(pid, syscall.SIGKILL)
					t.Errorf("hung process pid %d was still alive after timeout", pid)
				}
			}
		}
	})
}

func TestScanCompleteLinesForVNC(t *testing.T) {
	// Partial trailing write without newline must NOT match truncated port 651.
	partial := []byte("Booting...\nVNC server is running at vnc://:alpha-beta-gamma-delta@127.0.0.1:651")
	if addr, _, ok := scanCompleteLinesForVNC(partial); ok {
		t.Fatalf("scanCompleteLinesForVNC matched incomplete trailing line: addr=%q", addr)
	}

	// Once newline arrives, full port 65111 matches.
	complete := append(append([]byte(nil), partial...), []byte("11\n")...)
	addr, pass, ok := scanCompleteLinesForVNC(complete)
	if !ok || addr != "127.0.0.1:65111" || pass != "alpha-beta-gamma-delta" {
		t.Fatalf("scanCompleteLinesForVNC(complete) = (%q, %q, %v), want (127.0.0.1:65111, alpha-beta-gamma-delta, true)", addr, pass, ok)
	}
}

func TestDetachedRunnerWaitsForCompleteVNCLine(t *testing.T) {
	fakeBin := writeFakeTartScript(t, `
printf 'VNC server is running at vnc://:alpha-beta-gamma-delta@127.0.0.1:651'
sleep 0.12
printf '11\n'
exec sleep 60
`)
	dataDir := t.TempDir()
	p := New(execx.NewFake(), fakeBin, dataDir)

	if err := p.Start(context.Background(), "tart/vm/mhbtest-partial"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	st, ok, err := p.runner.loadState("mhbtest-partial")
	if err != nil || !ok {
		t.Fatalf("loadState: ok=%v err=%v", ok, err)
	}
	t.Cleanup(func() { _ = syscall.Kill(st.PID, syscall.SIGKILL) })

	if st.VNCAddr != "127.0.0.1:65111" {
		t.Errorf("VNCAddr = %q, want 127.0.0.1:65111 (must not match partial write 651)", st.VNCAddr)
	}
}

func TestDetachedRunnerStartPreservesRunningVMStateAndLogs(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())

	fakeBin := writeFakeTartScript(t, fmt.Sprintf(`
echo "unique-boot-marker"
echo "VNC server is running at vnc://:alpha-beta-gamma-delta@127.0.0.1:%s"
exec sleep 60
`, port))

	dataDir := t.TempDir()
	f := execx.NewFake()
	f.Set(fakeBin+" get --format json -- mhbtest-dup", []byte(`{"OS":"linux","State":"stopped","Running":false}`), nil)
	p := New(f, fakeBin, dataDir)

	if err := p.Start(context.Background(), "tart/vm/mhbtest-dup"); err != nil {
		t.Fatalf("first Start: %v", err)
	}
	f.Set(fakeBin+" get --format json -- mhbtest-dup", []byte(`{"OS":"linux","State":"running","Running":true}`), nil)

	stBefore, ok, err := p.runner.loadState("mhbtest-dup")
	if err != nil || !ok {
		t.Fatalf("loadState before: ok=%v err=%v", ok, err)
	}
	t.Cleanup(func() { _ = syscall.Kill(stBefore.PID, syscall.SIGKILL) })

	logPath := filepath.Join(dataDir, "tart-runs", "mhbtest-dup.log")
	logBefore, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log before: %v", err)
	}

	// Second Start while already running must fail with Conflict and leave state + log intact.
	err = p.Start(context.Background(), "tart/vm/mhbtest-dup")
	var ce *engine.ConflictError
	if !errors.As(err, &ce) {
		t.Fatalf("second Start err = %v, want *engine.ConflictError", err)
	}

	stAfter, ok, err := p.runner.loadState("mhbtest-dup")
	if err != nil || !ok || stAfter.PID != stBefore.PID || stAfter.VNCAddr != stBefore.VNCAddr {
		t.Errorf("runState altered by duplicate Start: before=%+v after=%+v ok=%v err=%v", stBefore, stAfter, ok, err)
	}
	logAfter, err := os.ReadFile(logPath)
	if err != nil || string(logAfter) != string(logBefore) {
		t.Errorf("log altered by duplicate Start: before=%q after=%q err=%v", string(logBefore), string(logAfter), err)
	}
	spec, err := p.Display(context.Background(), "tart/vm/mhbtest-dup")
	if err != nil || spec.Addr != "127.0.0.1:"+port {
		t.Errorf("Display after duplicate Start = (%+v, %v), want intact display", spec, err)
	}

	// Externally running VM (no runState, Tart reports Running: true) must also reject Start without truncating log.
	extLogPath := filepath.Join(dataDir, "tart-runs", "mhbtest-extrun.log")
	if err := os.WriteFile(extLogPath, []byte("previous run log\n"), 0o600); err != nil {
		t.Fatalf("write ext log: %v", err)
	}
	f.Set(fakeBin+" get --format json -- mhbtest-extrun", []byte(`{"OS":"linux","State":"running","Running":true}`), nil)
	err = p.Start(context.Background(), "tart/vm/mhbtest-extrun")
	if !errors.As(err, &ce) {
		t.Fatalf("Start(externally running) err = %v, want *engine.ConflictError", err)
	}
	if b, rerr := os.ReadFile(extLogPath); rerr != nil || string(b) != "previous run log\n" {
		t.Errorf("externally running VM log was truncated/modified: %q (err=%v)", string(b), rerr)
	}
}

func TestDetachedRunnerConcurrentStartRejected(t *testing.T) {
	fakeBin := writeFakeTartScript(t, `
sleep 0.2
echo "VNC server is running at vnc://:alpha-beta-gamma-delta@127.0.0.1:65122"
exec sleep 60
`)
	dataDir := t.TempDir()
	p := New(execx.NewFake(), fakeBin, dataDir)

	errCh := make(chan error, 2)
	go func() { errCh <- p.Start(context.Background(), "tart/vm/mhbtest-conc") }()
	time.Sleep(40 * time.Millisecond)
	go func() { errCh <- p.Start(context.Background(), "tart/vm/mhbtest-conc") }()

	err1 := <-errCh
	err2 := <-errCh

	st, ok, err := p.runner.loadState("mhbtest-conc")
	if ok && st.PID > 0 {
		t.Cleanup(func() { _ = syscall.Kill(st.PID, syscall.SIGKILL) })
	}

	var ce *engine.ConflictError
	oneOK := (err1 == nil && errors.As(err2, &ce)) || (err2 == nil && errors.As(err1, &ce))
	if !oneOK {
		t.Fatalf("concurrent Starts returned (%v, %v), want one nil and one *engine.ConflictError", err1, err2)
	}
	if err != nil || !ok || st.VNCAddr != "127.0.0.1:65122" {
		t.Errorf("winner state missing/corrupted: st=%+v ok=%v err=%v", st, ok, err)
	}
}
