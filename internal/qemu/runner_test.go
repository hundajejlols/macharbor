package qemu

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// The test binary doubles as a fake QEMU, see fakeQEMUMain.
func TestMain(m *testing.M) {
	if mode := os.Getenv("MHB_FAKE_QEMU"); mode != "" {
		fakeQEMUMain(mode)
		return
	}
	os.Exit(m.Run())
}

// fakeQEMUMain serves QMP on the -qmp socket and writes every request to
// "requests" in its working directory. Modes: "ok" shuts down on
// system_powerdown, "stubborn" and "paused" ignore it, "fail" exits at once.
func fakeQEMUMain(mode string) {
	if mode == "fail" {
		fmt.Fprintln(os.Stderr, "qemu: could not set up host forwarding rule")
		os.Exit(1)
	}
	arg := os.Args[slices.Index(os.Args, "-qmp")+1]
	sock := strings.TrimSuffix(strings.TrimPrefix(arg, "unix:"), ",server=on,wait=off")
	vnc, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		panic(err)
	}
	// Like QEMU: one client at a time and almost no queue, so that further
	// connections are refused.
	if raw, err := ln.(*net.UnixListener).SyscallConn(); err == nil {
		raw.Control(func(fd uintptr) { syscall.Listen(int(fd), 1) })
	}
	log, _ := os.Create("requests")
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		fmt.Fprintln(conn, `{"QMP":{}}`)
		sc := bufio.NewScanner(conn)
		for sc.Scan() {
			fmt.Fprintln(log, sc.Text())
			var req qmpRequest
			json.Unmarshal(sc.Bytes(), &req)
			ret := `{}`
			switch req.Execute {
			case "query-status":
				ret = `{"status":"running"}`
				if mode == "paused" {
					ret = `{"status":"paused"}`
				}
			case "query-vnc":
				_, port, _ := net.SplitHostPort(vnc.Addr().String())
				ret = `{"enabled":true,"host":"127.0.0.1","service":"` + port + `"}`
			}
			fmt.Fprintln(conn, `{"return":`+ret+`}`)
			if req.Execute == "quit" || req.Execute == "system_powerdown" && mode == "ok" {
				os.Exit(0)
			}
		}
		conn.Close()
		time.Sleep(20 * time.Millisecond)
	}
}

func fakeRunner(t *testing.T, mode string) (*Runner, VMConfig) {
	t.Helper()
	t.Setenv("MHB_FAKE_QEMU", mode)
	s := testStore(t)
	vars := filepath.Join(t.TempDir(), "v")
	os.WriteFile(vars, nil, 0o600)
	cfg := VMConfig{Name: "mhbtest-r", CPU: 1, MemoryMB: 512, DiskGB: 1, Network: "nat"}
	if err := s.Create(&cfg, vars); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(s, func() (Env, error) { return Env{QEMUBin: os.Args[0]}, nil })
	r.stopGrace = 300 * time.Millisecond
	t.Cleanup(func() { r.Kill(context.Background(), cfg.Name) })
	return r, cfg
}

func TestRunnerStartSetsVNCPasswordOverQMP(t *testing.T) {
	r, cfg := fakeRunner(t, "ok")
	ctx := context.Background()
	st, err := r.Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.VNCPassword) != 8 {
		t.Fatalf("password length = %d, want the 8 characters VNC uses", len(st.VNCPassword))
	}
	dir := r.store.Dir(cfg.Name)
	reqs, _ := os.ReadFile(filepath.Join(dir, "requests"))
	if !strings.Contains(string(reqs), `"password":"`+st.VNCPassword+`"`) {
		t.Fatalf("password not set over QMP: %s", reqs)
	}
	ps, err := exec.Command("ps", "-ww", "-o", "command=", "-p", fmt.Sprint(st.PID)).Output()
	if err != nil || strings.Contains(string(ps), st.VNCPassword) {
		t.Fatalf("password visible in ps, or no process: %v", err)
	}
	if perm(t, filepath.Join(dir, "run.json")) != 0o600 {
		t.Fatal("run.json is readable by others")
	}

	// A new runner, as after a daemon restart, finds the VM again.
	again := NewRunner(r.store, r.env)
	if got := again.Status(ctx, cfg.Name); got != engine.StateRunning {
		t.Fatalf("status after restart = %q", got)
	}
	d, err := again.Display(ctx, cfg.Name)
	if err != nil || d.Addr != st.VNCAddr || d.Password != st.VNCPassword {
		t.Fatalf("Display = %+v, %v", d, err)
	}
	var conflict *engine.ConflictError
	if _, err := again.Start(ctx, cfg); !errors.As(err, &conflict) {
		t.Fatalf("second Start = %v, want a conflict", err)
	}
	if err := again.Stop(ctx, cfg.Name); err != nil {
		t.Fatal(err)
	}
	if got := again.Status(ctx, cfg.Name); got != engine.StateStopped {
		t.Fatalf("status after Stop = %q", got)
	}
	if _, err := again.Display(ctx, cfg.Name); err == nil {
		t.Fatal("Display works on a stopped VM")
	}
}

// The panel polls the state all the time while the user works with the VM.
func TestRunnerWorksWhileTheStateIsPolled(t *testing.T) {
	r, cfg := fakeRunner(t, "ok")
	ctx := context.Background()
	cfg.ISOPath = "/iso/a.iso"
	if err := r.store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Start(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	stop, polled := make(chan struct{}), make(chan int)
	for range 3 {
		go func() {
			wrong := 0
			for {
				select {
				case <-stop:
					polled <- wrong
					return
				default:
					if r.Status(ctx, cfg.Name) != engine.StateRunning {
						wrong++
					}
				}
			}
		}()
	}
	err := r.Eject(ctx, cfg.Name)
	time.Sleep(300 * time.Millisecond)
	close(stop)
	for range 3 {
		if wrong := <-polled; wrong > 0 {
			t.Errorf("a running VM was reported as not running %d times", wrong)
		}
	}
	if err != nil {
		t.Fatalf("Eject = %v", err)
	}
	if err := r.Stop(ctx, cfg.Name); err != nil {
		t.Fatal(err)
	}
	reqs, _ := os.ReadFile(filepath.Join(r.store.Dir(cfg.Name), "requests"))
	if !strings.Contains(string(reqs), "system_powerdown") {
		t.Fatal("the guest was not asked to shut down")
	}
}

func TestRunnerStopForcesAStubbornGuest(t *testing.T) {
	r, cfg := fakeRunner(t, "stubborn")
	if _, err := r.Start(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if err := r.Stop(context.Background(), cfg.Name); err != nil {
		t.Fatal(err)
	}
	if got := r.Status(context.Background(), cfg.Name); got != engine.StateStopped {
		t.Fatalf("status = %q", got)
	}
}

func TestRunnerStartShowsWhyQEMUFailed(t *testing.T) {
	r, cfg := fakeRunner(t, "fail")
	_, err := r.Start(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "host forwarding rule") {
		t.Fatalf("err = %v", err)
	}
	if got := r.Status(context.Background(), cfg.Name); got != engine.StateStopped {
		t.Fatalf("status = %q", got)
	}
}

// After a reboot the saved PID can belong to any program.
func TestRunnerNeverSignalsAReusedPID(t *testing.T) {
	r, cfg := fakeRunner(t, "ok")
	other := exec.Command("sleep", "60")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { other.Process.Kill(); other.Wait() }()
	if err := r.store.saveRun(cfg.Name, RunState{PID: other.Process.Pid}); err != nil {
		t.Fatal(err)
	}
	if got := r.Status(context.Background(), cfg.Name); got != engine.StateStopped {
		t.Fatalf("status = %q", got)
	}
	r.Stop(context.Background(), cfg.Name)
	r.Kill(context.Background(), cfg.Name)
	if !pidAlive(other.Process.Pid) {
		t.Fatal("killed an unrelated process")
	}
}

func TestBuildArgv(t *testing.T) {
	env := Env{QEMUBin: "/q/qemu", FirmwareCode: "/q/code.fd", SocketVMNetClient: "/v/client", SocketVMNetDir: "/v"}
	paths := VMPaths{Dir: "/d,x/vm", QMP: "/d,x/q", Serial: "/d,x/c"}
	cfg := VMConfig{Name: "haos", CPU: 2, MemoryMB: 4096, Network: "nat", MACAddr: "52:54:00:00:00:01"}

	bin, args := BuildArgv(env, cfg, paths)
	line := strings.Join(args, " ")
	if bin != "/q/qemu" {
		t.Fatalf("bin = %q", bin)
	}
	for _, want := range []string{
		"-machine virt", "-accel hvf", "-cpu host", "-smp 2", "-m 4096",
		"if=pflash,format=raw,readonly=on,file=/q/code.fd",
		"if=pflash,format=raw,file=/d,,x/vm/efivars.fd",
		"file=/d,,x/vm/disk.qcow2",
		"user,id=net0",
		"mac=52:54:00:00:00:01",
		"-vnc 127.0.0.1:1000,to=1999,password=on",
		"unix:/d,,x/q,server=on,wait=off",
		"path=/d,,x/c,server=on,wait=off",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("argv misses %q:\n%s", want, line)
		}
	}
	if strings.Contains(line, "scsi-cd") {
		t.Error("CD drive without an ISO")
	}

	cfg.ISOPath = "/iso/a.iso"
	_, args = BuildArgv(env, cfg, paths)
	if line = strings.Join(args, " "); !strings.Contains(line, "media=cdrom,readonly=on,format=raw,file=/iso/a.iso") || !strings.Contains(line, "scsi-cd,id=cd0") {
		t.Errorf("ISO missing:\n%s", line)
	}

	cfg.Network, cfg.BridgeIf = "bridged", "en0"
	bin, args = BuildArgv(env, cfg, paths)
	if bin != "/v/client" || args[0] != "/v/socket_vmnet.bridged.en0" || args[1] != "/q/qemu" {
		t.Fatalf("bridged command = %q %q", bin, args[:2])
	}
	if line = strings.Join(args, " "); !strings.Contains(line, "socket,id=net0,fd=3") {
		t.Errorf("bridged network:\n%s", line)
	}
}
