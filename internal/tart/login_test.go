package tart

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

const loginSecret = "Own-secret-9"

// loginEnv is a fake tart: `tart run` is a real process that holds the lock of
// the VM and shuts down when asked, everything else is answered here.
type loginEnv struct {
	t      *testing.T
	p      *Provider
	home   string
	script func(ctx context.Context) error // what the login script does; nil: works
	agent  error
	// What goes wrong when a VM is removed.
	noDelete, hangStop bool

	mu    sync.Mutex
	calls []string
	stdin []string
}

func newLoginEnv(t *testing.T) *loginEnv {
	t.Helper()
	e := &loginEnv{t: t, home: t.TempDir()}
	t.Setenv("TART_HOME", e.home)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(e.home, "tart")
	run := "#!/bin/sh\necho \"$*\" >> " + e.home + "/runs\necho 'vnc://:secret@127.0.0.1:5901'\n" +
		"MHB_FAKE_TART_RUN=ok MHB_FAKE_TART_DIR=" + e.vmDir() + " exec " + self + "\n"
	if err := os.WriteFile(bin, []byte(run), 0o700); err != nil {
		t.Fatal(err)
	}
	e.p = New(e, bin, t.TempDir())
	e.p.bridgeInterfaces = func() []string { return []string{"en0"} }
	e.p.stopGrace = 5 * time.Second
	t.Cleanup(func() { e.kill() })
	return e
}

func (e *loginEnv) vmDir() string { return filepath.Join(e.home, "vms", "mhbtest-vm") }

func (e *loginEnv) kill() {
	if st, ok, _ := e.p.runner.loadState("mhbtest-vm"); ok && pidAlive(st.PID) {
		_ = syscall.Kill(st.PID, syscall.SIGKILL)
	}
}

func (e *loginEnv) running() bool {
	st, ok, _ := e.p.runner.loadState("mhbtest-vm")
	return ok && pidAlive(st.PID)
}

// runs returns the arguments of every `tart run`.
func (e *loginEnv) runs() []string {
	b, _ := os.ReadFile(filepath.Join(e.home, "runs"))
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func (e *loginEnv) called(prefix string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.ContainsFunc(e.calls, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

func (e *loginEnv) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return e.RunInput(ctx, nil, name, args...)
}

func (e *loginEnv) RunCombined(ctx context.Context, name string, args ...string) ([]byte, error) {
	return e.RunInput(ctx, nil, name, args...)
}

func (e *loginEnv) RunInput(ctx context.Context, in []byte, _ string, args ...string) ([]byte, error) {
	e.mu.Lock()
	e.calls = append(e.calls, strings.Join(args, " "))
	if in != nil {
		e.stdin = append(e.stdin, string(in))
	}
	e.mu.Unlock()
	switch args[0] {
	case "clone":
		if err := os.MkdirAll(e.vmDir(), 0o700); err != nil {
			return nil, err
		}
		return nil, os.WriteFile(filepath.Join(e.vmDir(), "config.json"), []byte("{}"), 0o600)
	case "--version":
		return []byte("2.43.0\n"), nil
	case "get":
		return []byte(`{"OS":"linux","State":"stopped","Running":false}`), nil
	case "delete":
		if e.noDelete {
			return nil, errors.New("tart is busy")
		}
	case "stop":
		if e.hangStop {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		e.kill()
	case "exec":
		if args[len(args)-1] == "true" {
			// The guest answers once `tart run` really holds the VM.
			if _, err := os.Stat(filepath.Join(e.vmDir(), "ready")); err != nil {
				return nil, err
			}
			return nil, e.agent
		}
		if e.script != nil {
			return nil, e.script(ctx)
		}
	}
	return nil, nil
}

func loginSpec() engine.VMSpec {
	return engine.VMSpec{Name: "mhbtest-vm", Preset: "debian", StartAfterCreate: true,
		Login: &engine.VMLogin{User: "bob", Password: loginSecret}}
}

func TestCreateVMChecksTheLoginFirst(t *testing.T) {
	for name, change := range map[string]func(*engine.VMSpec){
		"missing":        func(s *engine.VMSpec) { s.Login = nil },
		"root":           func(s *engine.VMSpec) { s.Login.User = "root" },
		"flag as user":   func(s *engine.VMSpec) { s.Login.User = "-rf" },
		"short password": func(s *engine.VMSpec) { s.Login.Password = "short" },
		"line break":     func(s *engine.VMSpec) { s.Login.Password = "longenough\nroot:x" },
		"macOS has none": func(s *engine.VMSpec) { s.Preset = "macos-tahoe" },
		"own image has none": func(s *engine.VMSpec) {
			s.Preset, s.Source, s.CPU, s.MemoryMB, s.DiskGB = "", "x.example/y:1", 2, 2048, 20
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newLoginEnv(t)
			spec := loginSpec()
			change(&spec)
			if _, err := e.p.CreateVM(context.Background(), spec, nil); !errors.Is(err, engine.ErrInvalid) {
				t.Errorf("err = %v, want ErrInvalid", err)
			}
			if e.called("clone") {
				t.Error("the image was downloaded first")
			}
		})
	}
}

func TestCreateVMSetsTheLogin(t *testing.T) {
	e := newLoginEnv(t)
	var stages []string
	if _, err := e.p.CreateVM(context.Background(), loginSpec(), func(s string, _ int) { stages = append(stages, s) }); err != nil {
		t.Fatal(err)
	}
	if want := []string{"bob:" + loginSecret + "\n"}; !slices.Equal(e.stdin, want) {
		t.Errorf("stdin = %q, want %q", e.stdin, want)
	}
	for _, c := range e.calls {
		if strings.Contains(c, loginSecret) {
			t.Errorf("the password is in the command %q", c)
		}
	}
	if !slices.Contains(stages, "login") {
		t.Errorf("stages = %q", stages)
	}
	if !e.running() || len(e.runs()) != 1 {
		t.Errorf("running %v after the runs %q, want one start", e.running(), e.runs())
	}
	if m, _, _ := e.p.meta.load("mhbtest-vm"); m.LoginUser != "bob" || m.Unfinished || m.OS != "linux" {
		t.Errorf("meta = %+v", m)
	}
}

// The password of the image is known to everybody: it must never be reachable
// from the network.
func TestCreateBridgedVMSetsTheLoginWithNAT(t *testing.T) {
	e := newLoginEnv(t)
	spec := loginSpec()
	spec.Network, spec.BridgeIf = "bridged", "en0"
	if _, err := e.p.CreateVM(context.Background(), spec, nil); err != nil {
		t.Fatal(err)
	}
	runs := e.runs()
	if len(runs) != 2 || strings.Contains(runs[0], "bridged") || !strings.Contains(runs[1], "--net-bridged=en0") {
		t.Errorf("runs = %q, want NAT first and then bridged", runs)
	}
	if !e.running() {
		t.Error("the VM is off")
	}
}

func TestCreateVMWithoutStartEndsShutDown(t *testing.T) {
	e := newLoginEnv(t)
	spec := loginSpec()
	spec.StartAfterCreate = false
	if _, err := e.p.CreateVM(context.Background(), spec, nil); err != nil {
		t.Fatal(err)
	}
	if e.running() || e.called("stop") {
		t.Errorf("running %v, power cut %v; want a clean shutdown", e.running(), e.called("stop"))
	}
	if len(e.stdin) != 1 {
		t.Error("the login was not set")
	}
}

func TestCreateVMRemovesAVMWithoutItsLogin(t *testing.T) {
	gone := func(t *testing.T, e *loginEnv) {
		t.Helper()
		if e.running() || !e.called("delete -- mhbtest-vm") {
			t.Error("the VM with the known password is still there")
		}
		if _, ok, _ := e.p.meta.load("mhbtest-vm"); ok {
			t.Error("its settings are still there")
		}
	}
	t.Run("script fails", func(t *testing.T) {
		e := newLoginEnv(t)
		e.script = func(context.Context) error {
			return &execx.ExitError{Code: 1, Stderr: "The user name docker is taken by the system. Choose another one.\n"}
		}
		_, err := e.p.CreateVM(context.Background(), loginSpec(), nil)
		if want := "The user name docker is taken by the system. Choose another one."; err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "tart exec") {
			t.Errorf("err = %v, want %q", err, want)
		}
		gone(t, e)
	})
	t.Run("agent never answers", func(t *testing.T) {
		e := newLoginEnv(t)
		e.agent, e.p.agentWait = errors.New("no agent"), 50*time.Millisecond
		if _, err := e.p.CreateVM(context.Background(), loginSpec(), nil); err == nil {
			t.Error("created without a login")
		}
		gone(t, e)
	})
	t.Run("canceled", func(t *testing.T) {
		e := newLoginEnv(t)
		ctx, cancel := context.WithCancel(context.Background())
		e.script = func(ctx context.Context) error { cancel(); return ctx.Err() }
		if _, err := e.p.CreateVM(ctx, loginSpec(), nil); !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
		gone(t, e)
	})
}

// MacHarbor was killed while it set the login.
func TestUnfinishedVMDoesNotStart(t *testing.T) {
	e := newLoginEnv(t)
	e.script = func(context.Context) error {
		if m, _, _ := e.p.meta.load("mhbtest-vm"); !m.Unfinished {
			t.Error("not marked while the login is being set")
		}
		return nil
	}
	if _, err := e.p.CreateVM(context.Background(), loginSpec(), nil); err != nil {
		t.Fatal(err)
	}
	e.kill()
	if err := e.p.meta.save(vmMeta{Name: "mhbtest-vm", Unfinished: true}); err != nil {
		t.Fatal(err)
	}
	var ce *engine.ConflictError
	if err := e.p.Start(context.Background(), testVM); !errors.As(err, &ce) || !strings.Contains(ce.Detail, "Delete") {
		t.Errorf("Start = %v, want a conflict that says to delete it", err)
	}
}

// Whatever goes wrong, a VM with the known password stays marked until it is
// really gone.
func TestRollbackKeepsTheMarkOfAVMThatIsStillThere(t *testing.T) {
	e := newLoginEnv(t)
	e.noDelete = true
	e.script = func(context.Context) error { return &execx.ExitError{Code: 1, Stderr: "no"} }
	_, err := e.p.CreateVM(context.Background(), loginSpec(), nil)
	if err == nil || !strings.Contains(err.Error(), "could not be removed") {
		t.Errorf("err = %v, want it to say that the VM is still there", err)
	}
	if m, _, _ := e.p.meta.load("mhbtest-vm"); !m.Unfinished {
		t.Fatal("the mark is gone, so the VM could be started")
	}
	if _, err := e.p.Archive(context.Background(), testVM); err == nil {
		t.Error("an unfinished VM can be backed up")
	}
	// The next start of MacHarbor removes it.
	e.noDelete = false
	e.p.RemoveUnfinished()
	if _, ok, _ := e.p.meta.load("mhbtest-vm"); ok {
		t.Error("still there after the next start")
	}
}

func TestRollbackDoesNotWaitForAHangingStop(t *testing.T) {
	e := newLoginEnv(t)
	e.hangStop, e.p.rollbackStop = true, 50*time.Millisecond
	e.script = func(context.Context) error { return &execx.ExitError{Code: 1, Stderr: "no"} }
	if _, err := e.p.CreateVM(context.Background(), loginSpec(), nil); err == nil {
		t.Fatal("created")
	}
	if e.running() || !e.called("delete -- mhbtest-vm") {
		t.Error("the VM is still there")
	}
}

// MacHarbor was killed: `tart run` goes on without it.
func TestRemoveUnfinished(t *testing.T) {
	e := newLoginEnv(t)
	if _, err := e.p.CreateVM(context.Background(), loginSpec(), nil); err != nil {
		t.Fatal(err)
	}
	e.p.RemoveUnfinished()
	if !e.running() || e.called("delete") {
		t.Fatal("a finished VM was removed")
	}
	m, _, _ := e.p.meta.load("mhbtest-vm")
	m.Unfinished = true
	if err := e.p.meta.save(m); err != nil {
		t.Fatal(err)
	}
	e.p.RemoveUnfinished()
	if e.running() || !e.called("delete -- mhbtest-vm") {
		t.Error("the unfinished VM is still there")
	}
}

func TestSetLoginTimeoutHasAReason(t *testing.T) {
	e := newLoginEnv(t)
	e.p.loginWait = 50 * time.Millisecond
	e.script = func(ctx context.Context) error { <-ctx.Done(); return &execx.ExitError{Code: -1} }
	if _, err := e.p.CreateVM(context.Background(), loginSpec(), nil); err == nil || !strings.Contains(err.Error(), "took too long") {
		t.Errorf("err = %v", err)
	}
}

func TestCreateVMKeepsAChangeOfAutoStart(t *testing.T) {
	e := newLoginEnv(t)
	e.script = func(context.Context) error {
		m, _, _ := e.p.meta.load("mhbtest-vm")
		m.AutoStart = true
		return e.p.meta.save(m)
	}
	if _, err := e.p.CreateVM(context.Background(), loginSpec(), nil); err != nil {
		t.Fatal(err)
	}
	if m, _, _ := e.p.meta.load("mhbtest-vm"); !m.AutoStart || m.Unfinished {
		t.Errorf("meta = %+v", m)
	}
}

func TestSetLoginScript(t *testing.T) {
	for _, tc := range []struct{ name, user, uid, want string }{
		{"new user", "bob", "", "useradd -m -s /bin/bash bob|usermod -aG wheel bob|chpasswd bob:pw|usermod -L admin|"},
		{"existing user", "debian", "1001", "usermod -aG wheel debian|chpasswd debian:pw|usermod -L admin|"},
		{"admin itself", "admin", "1000", "usermod -aG wheel admin|chpasswd admin:pw|"},
		{"system account", "daemon", "1", "The user name daemon is taken by the system. Choose another one.|"},
		{"nobody", "nobody", "65534", "The user name nobody is taken by the system. Choose another one.|"},
		{"name of a group", "docker", "group", "The user name docker is taken by the system. Choose another one.|"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tool := func(name, body string) {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			tool("id", map[string]string{"": "exit 1", "group": "exit 1"}[tc.uid]+"\necho "+tc.uid)
			tool("getent", `[ "$2" = docker ] && echo docker:x:9: && exit 0; [ "$2" = sudo ] && echo wheel:x:10:admin; exit 2`)
			tool("useradd", `echo useradd "$@"`)
			tool("usermod", `echo usermod "$@"`)
			tool("chpasswd", `read -r l; echo chpasswd "$l"`)
			tool("sync", ``)
			cmd := exec.Command("/bin/sh", "-c", setLoginScript, "sh", tc.user)
			cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin"}
			cmd.Stdin = strings.NewReader(tc.user + ":pw\n")
			out, _ := cmd.CombinedOutput()
			if got := strings.ReplaceAll(string(out), "\n", "|"); got != tc.want {
				t.Errorf("ran %q, want %q", got, tc.want)
			}
		})
	}
}
