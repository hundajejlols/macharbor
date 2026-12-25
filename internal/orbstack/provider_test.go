package orbstack

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

func newProvider(t *testing.T, f *execx.FakeRunner) (*Provider, string) {
	dir := t.TempDir()
	p := New(f, "docker", "orb", dir)
	p.portTaken = func(string, string) bool { return false } // not the ports of this Mac
	return p, dir
}

func TestStatusNotInstalled(t *testing.T) {
	f := execx.NewFake()
	f.Set("orb status", nil, exec.ErrNotFound)
	p, _ := newProvider(t, f)
	s := p.Status(context.Background())
	if s.Available || s.Reason != "OrbStack is not installed" || s.Engine != "orbstack" {
		t.Errorf("%+v", s)
	}
}

func TestStatusStopped(t *testing.T) {
	f := execx.NewFake()
	f.Set("orb status", []byte("Stopped\n"), nil)
	p, _ := newProvider(t, f)
	s := p.Status(context.Background())
	if s.Available || s.Reason != "OrbStack is not running" {
		t.Errorf("%+v", s)
	}
}

func TestStatusRunningAndOther(t *testing.T) {
	f := execx.NewFake()
	f.Set("orb status", []byte("Running\n"), nil)
	p, _ := newProvider(t, f)
	if s := p.Status(context.Background()); !s.Available {
		t.Errorf("%+v", s)
	}
	f.Set("orb status", nil, &execx.ExitError{Code: 1, Stderr: "no session"})
	if s := p.Status(context.Background()); s.Available || s.Reason != "OrbStack is waiting for the user to sign in" {
		t.Errorf("%+v", s)
	}
	f.Set("orb status", []byte("???"), nil)
	if s := p.Status(context.Background()); s.Available || s.Reason != "OrbStack is waiting for the user to sign in" {
		t.Errorf("%+v", s)
	}
}

func TestProviderListDoesNotCallStatus(t *testing.T) {
	// Registry.Snapshot already gates List on Status; List must not run
	// `orb status` a second time.
	f := newFake(t)
	f.Set("orb list --format json", fixture(t, "orb_list.json"), nil)
	p, _ := newProvider(t, f)
	if _, err := p.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.Calls {
		if c == "orb status" {
			t.Fatalf("List called orb status: %v", f.Calls)
		}
	}
}

func TestStatusContextExpired(t *testing.T) {
	f := execx.NewFake()
	f.Set("orb status", nil, context.DeadlineExceeded)
	p, _ := newProvider(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := p.Status(ctx)
	if s.Available || s.Reason != "Timed out waiting for OrbStack" {
		t.Errorf("%+v", s)
	}
}

func TestStatusStoppedWithNonZeroExit(t *testing.T) {
	f := execx.NewFake()
	f.Set("orb status", []byte("Stopped\n"), &execx.ExitError{Code: 1})
	p, _ := newProvider(t, f)
	if s := p.Status(context.Background()); s.Available || s.Reason != "OrbStack is not running" {
		t.Errorf("%+v", s)
	}
	f.Set("orb status", []byte(" Running \n"), &execx.ExitError{Code: 1})
	if s := p.Status(context.Background()); !s.Available {
		t.Errorf("%+v", s)
	}
}

func TestProviderListMerges(t *testing.T) {
	f := newFake(t)
	f.Set("orb list --format json", fixture(t, "orb_list.json"), nil)
	p, _ := newProvider(t, f)
	ws, err := p.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var m, c int
	for _, w := range ws {
		if w.Kind == engine.KindMachine {
			m++
		} else {
			c++
		}
	}
	if m != 3 || c == 0 {
		t.Errorf("machines=%d containers=%d", m, c)
	}
}

func TestProviderRoutesByID(t *testing.T) {
	f := execx.NewFake()
	f.Set("orb stop dev", nil, nil)
	f.Set("docker --context orbstack stop abc", nil, nil)
	p, _ := newProvider(t, f)
	ctx := context.Background()
	if err := p.Stop(ctx, "orbstack/machine/dev"); err != nil {
		t.Fatal(err)
	}
	if err := p.Stop(ctx, "orbstack/container/abc"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(f.Calls, "|") != "orb stop dev|docker --context orbstack stop abc" {
		t.Errorf("calls: %v", f.Calls)
	}
	for _, id := range []string{"foo/container/x", "orbstack/vm/x", "orbstack/machine/", "garbage", "orbstack/container/"} {
		if err := p.Stop(ctx, id); !errors.Is(err, engine.ErrNotFound) {
			t.Errorf("%q: %v", id, err)
		}
	}
	if _, err := p.Logs(ctx, "orbstack/machine/dev", 10); !errors.Is(err, engine.ErrUnsupported) {
		t.Errorf("logs: %v", err)
	}
}

func TestMachineLifecycleCommands(t *testing.T) {
	f := execx.NewFake()
	for _, k := range []string{"orb start dev", "orb stop dev", "orb delete -f dev"} {
		f.Set(k, nil, nil)
	}
	p, _ := newProvider(t, f)
	ctx := context.Background()
	if err := p.Start(ctx, "orbstack/machine/dev"); err != nil {
		t.Fatal(err)
	}
	if err := p.Restart(ctx, "orbstack/machine/dev"); err != nil {
		t.Fatal(err)
	}
	if err := p.Remove(ctx, "orbstack/machine/dev"); err != nil {
		t.Fatal(err)
	}
	want := "orb start dev|orb stop dev|orb start dev|orb delete -f dev"
	if strings.Join(f.Calls, "|") != want {
		t.Errorf("calls: %v", f.Calls)
	}
}

func TestCreateContainerArgs(t *testing.T) {
	f := execx.NewFake()
	t.Setenv("HOME", "/home/x")
	f.Set("docker --context orbstack create --name jelly --restart unless-stopped --label macharbor.managed=true -p 8096:8096 -e A=1 -e TZ=UTC -v /h:/c -v /home/x/media:/m:ro -v cache:/cache jellyfin/jellyfin", []byte("deadbeef\n"), nil)
	f.Set("docker --context orbstack start deadbeef", nil, nil)
	p, _ := newProvider(t, f)
	id, err := p.CreateContainer(context.Background(), engine.ContainerSpec{
		Name: "jelly", Image: "jellyfin/jellyfin", Ports: []string{"8096:8096"},
		Env: map[string]string{"TZ": "UTC", "A": "1"}, Volumes: []string{"/h:/c", "~/media:/m:ro", "cache:/cache"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if id != "orbstack/container/deadbeef" {
		t.Errorf("id %q", id)
	}
}

const createWeb = "docker --context orbstack create --name web --restart unless-stopped --label macharbor.managed=true -p 18080:80 nginx"

// A container that cannot start must not stay behind: it would hold the name.
func TestCreateContainerRemovesWhatDidNotStart(t *testing.T) {
	f := execx.NewFake()
	f.Set(createWeb, []byte("abc\n"), nil)
	f.Set("docker --context orbstack start abc", nil, &execx.ExitError{Code: 1, Stderr: "Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint web (1f): Bind for :::18080 failed: port is already allocated"})
	f.Set("docker --context orbstack rm -f abc", nil, nil)
	p, _ := newProvider(t, f)
	_, err := p.CreateContainer(context.Background(), engine.ContainerSpec{Name: "web", Image: "nginx", Ports: []string{"18080:80"}})
	var ce *engine.ConflictError
	if !errors.As(err, &ce) || ce.Field != "ports" || !strings.Contains(ce.Detail, "18080") {
		t.Errorf("err = %#v", err)
	}
	if countCalls(f, "docker --context orbstack rm -f abc") != 1 {
		t.Errorf("calls %q", f.Calls)
	}
}

func TestCreateContainerKeepsOtherErrors(t *testing.T) {
	f := execx.NewFake()
	f.Set(createWeb, []byte("abc\n"), nil)
	f.Set("docker --context orbstack start abc", nil, &execx.ExitError{Code: 1, Stderr: "no such command"})
	f.Set("docker --context orbstack rm -f abc", nil, nil)
	p, _ := newProvider(t, f)
	_, err := p.CreateContainer(context.Background(), engine.ContainerSpec{Name: "web", Image: "nginx", Ports: []string{"18080:80"}})
	var ee *execx.ExitError
	if !errors.As(err, &ee) || ee.Stderr != "no such command" {
		t.Errorf("err = %v", err)
	}
}

// OrbStack starts a container whose port belongs to a program of the Mac, but
// nothing reaches it.
func TestCreateContainerRefusesAPortOfAProgram(t *testing.T) {
	f := execx.NewFake()
	p, _ := newProvider(t, f)
	p.portTaken = func(network, addr string) bool { return network == "udp" && addr == "192.0.2.1:53" }
	_, err := p.CreateContainer(context.Background(), engine.ContainerSpec{Name: "web", Image: "nginx", Ports: []string{"18080:80", "192.0.2.1:53:53/udp"}})
	var ce *engine.ConflictError
	if !errors.As(err, &ce) || ce.Field != "ports" || !strings.Contains(ce.Detail, "port 53") || len(f.Calls) != 0 {
		t.Errorf("err = %v, calls %q", err, f.Calls)
	}
}

func TestPortTaken(t *testing.T) {
	for _, network := range []string{"tcp4", "tcp6"} {
		l, err := net.Listen(network, map[string]string{"tcp4": "0.0.0.0:0", "tcp6": "[::]:0"}[network])
		if err != nil {
			t.Skip(network, err)
		}
		_, port, _ := net.SplitHostPort(l.Addr().String())
		if !portTaken("tcp", ":"+port) {
			t.Errorf("%s: port %s counts as free", network, port)
		}
		l.Close()
		if portTaken("tcp", ":"+port) {
			t.Errorf("%s: port %s counts as taken after close", network, port)
		}
	}
	u, err := net.ListenPacket("udp4", "0.0.0.0:0")
	if err != nil {
		t.Skip(err)
	}
	defer u.Close()
	if _, port, _ := net.SplitHostPort(u.LocalAddr().String()); !portTaken("udp", ":"+port) {
		t.Error("a UDP port counts as free")
	}
}

func TestCreateContainerValidation(t *testing.T) {
	f := execx.NewFake()
	p, _ := newProvider(t, f)
	for _, s := range []engine.ContainerSpec{
		{Name: "Bad Name", Image: "x"},
		{Name: "ok", Image: ""},
	} {
		if _, err := p.CreateContainer(context.Background(), s); !errors.Is(err, engine.ErrInvalid) {
			t.Errorf("%+v: %v", s, err)
		}
	}
	if len(f.Calls) != 0 {
		t.Errorf("calls: %v", f.Calls)
	}
}

func TestCreateComposeRejectsBadProjectName(t *testing.T) {
	f := execx.NewFake()
	p, dir := newProvider(t, f)
	for _, n := range []string{"Bad Name!", "", "../x", "-a"} {
		err := p.CreateCompose(context.Background(), n, []byte("services: {}"))
		if !errors.Is(err, engine.ErrInvalid) {
			t.Errorf("%q: %v", n, err)
		}
	}
	if len(f.Calls) != 0 {
		t.Errorf("calls: %v", f.Calls)
	}
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Errorf("files written: %v", es)
	}
}

func TestCreateComposeWritesAndRuns(t *testing.T) {
	f := execx.NewFake()
	p, dir := newProvider(t, f)
	path := filepath.Join(dir, "web", "compose.yaml")
	f.Set(psCmd, fixture(t, "docker_ps.jsonl"), nil)
	f.Set("docker --context orbstack compose -p web -f "+path+" up -d", nil, nil)
	if err := p.CreateCompose(context.Background(), "web", []byte("services: {}")); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "services: {}" {
		t.Fatalf("%q %v", b, err)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v", st.Mode())
	}
	sd, _ := os.Stat(filepath.Dir(path))
	if sd.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %v", sd.Mode())
	}
}

func TestCreateMachine(t *testing.T) {
	f := execx.NewFake()
	f.Set("orb create -u tester ubuntu dev", nil, nil)
	f.Set("orb run -m dev -u root chpasswd", nil, nil)
	f.Set("orb run -m dev -u root sh -c "+emptyPwCheck, nil, nil)
	p, _ := newProvider(t, f)
	ctx := context.Background()
	if err := p.CreateMachine(ctx, "ubuntu", "dev", "tester", "Secret-123"); err != nil {
		t.Fatal(err)
	}
	if err := p.CreateMachine(ctx, "gentoo", "dev", "tester", "Secret-123"); !errors.Is(err, engine.ErrInvalid) {
		t.Errorf("distro: %v", err)
	}
	if err := p.CreateMachine(ctx, "ubuntu", "Bad Name", "tester", "Secret-123"); !errors.Is(err, engine.ErrInvalid) {
		t.Errorf("name: %v", err)
	}
	if len(f.Calls) != 3 {
		t.Errorf("calls: %v", f.Calls)
	}
	if got := strings.Join(p.Distros(), ","); got != "alpine,arch,debian,fedora,ubuntu" {
		t.Errorf("distros %s", got)
	}
}

var (
	_ engine.Provider = (*Provider)(nil)
	_ engine.Creator  = (*Provider)(nil)
)

func TestCreateContainerRejectsBadImage(t *testing.T) {
	f := execx.NewFake()
	p, _ := newProvider(t, f)
	for _, img := range []string{"--privileged", "-v/:/h", " -x", "a b", "img\t--x"} {
		_, err := p.CreateContainer(context.Background(), engine.ContainerSpec{Name: "ok", Image: img})
		if !errors.Is(err, engine.ErrInvalid) {
			t.Errorf("%q: %v", img, err)
		}
	}
	if len(f.Calls) != 0 {
		t.Errorf("calls: %v", f.Calls)
	}
}

func TestCreateContainerTrimsImage(t *testing.T) {
	f := execx.NewFake()
	f.Set("docker --context orbstack create --name ok --restart unless-stopped --label macharbor.managed=true nginx:1", []byte("abc"), nil)
	f.Set("docker --context orbstack start abc", nil, nil)
	p, _ := newProvider(t, f)
	if _, err := p.CreateContainer(context.Background(), engine.ContainerSpec{Name: "ok", Image: " nginx:1 "}); err != nil {
		t.Fatal(err)
	}
}

func TestRouteRejectsFlagLikeNames(t *testing.T) {
	f := execx.NewFake()
	p, _ := newProvider(t, f)
	ctx := context.Background()
	ids := []string{
		"orbstack/machine/-f", "orbstack/machine/--all", "orbstack/machine/Bad Name",
		"orbstack/container/-f", "orbstack/container/--all", "orbstack/container/a b",
	}
	for _, id := range ids {
		for name, fn := range map[string]func() error{
			"start":   func() error { return p.Start(ctx, id) },
			"stop":    func() error { return p.Stop(ctx, id) },
			"restart": func() error { return p.Restart(ctx, id) },
			"remove":  func() error { return p.Remove(ctx, id) },
			"logs":    func() error { _, err := p.Logs(ctx, id, 5); return err },
		} {
			if err := fn(); !errors.Is(err, engine.ErrNotFound) {
				t.Errorf("%s %q: %v", name, id, err)
			}
		}
	}
	if len(f.Calls) != 0 {
		t.Errorf("calls: %v", f.Calls)
	}
}

func TestCreateComposeRefusesExistingProjectFile(t *testing.T) {
	f := execx.NewFake()
	f.Set(psCmd, nil, nil)
	p, dir := newProvider(t, f)
	path := filepath.Join(dir, "web", "compose.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := p.CreateCompose(context.Background(), "web", []byte("services: {}"))
	if !errors.Is(err, engine.ErrInvalid) || !strings.Contains(err.Error(), "a project with this name already exists") {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "original" {
		t.Errorf("compose file overwritten: %q", b)
	}
	for _, c := range f.Calls {
		if strings.Contains(c, " compose ") {
			t.Errorf("compose called: %v", f.Calls)
		}
	}
}

func TestCreateComposeRefusesProjectWithContainers(t *testing.T) {
	f := execx.NewFake()
	f.Set(psCmd, fixture(t, "docker_ps.jsonl"), nil) // has project "media"
	p, dir := newProvider(t, f)
	err := p.CreateCompose(context.Background(), "media", []byte("services: {}"))
	if !errors.Is(err, engine.ErrInvalid) || !strings.Contains(err.Error(), "a project with this name already exists") {
		t.Fatalf("err = %v", err)
	}
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Errorf("files written: %v", es)
	}
	if strings.Join(f.Calls, "|") != psCmd {
		t.Errorf("calls: %v", f.Calls)
	}
}

func TestValidationMessagesAreEnglish(t *testing.T) {
	f := execx.NewFake()
	p, _ := newProvider(t, f)
	ctx := context.Background()
	_, e1 := p.CreateContainer(ctx, engine.ContainerSpec{Name: "Bad Name", Image: "x"})
	_, e2 := p.CreateContainer(ctx, engine.ContainerSpec{Name: "ok", Image: ""})
	_, e3 := p.CreateContainer(ctx, engine.ContainerSpec{Name: "ok", Image: "-x"})
	e4 := p.CreateCompose(ctx, "Bad!", nil)
	e5 := p.CreateMachine(ctx, "gentoo", "dev", "tester", "Secret-123")
	e6 := p.CreateMachine(ctx, "ubuntu", "Bad Name", "tester", "Secret-123")
	want := []string{
		"invalid container name",
		"image is required",
		"invalid image name",
		"invalid project name",
		"unsupported distribution",
		"invalid machine name",
	}
	for i, err := range []error{e1, e2, e3, e4, e5, e6} {
		var ie *engine.InvalidError
		if !errors.As(err, &ie) || !strings.HasPrefix(ie.Detail, want[i]) {
			t.Errorf("%d: %v, want detail starting %q", i, err, want[i])
		}
	}
}

// hookRunner wraps FakeRunner so a test can react to (and fail) specific calls.
type hookRunner struct {
	*execx.FakeRunner
	onRun func(ctx context.Context, key string) (handled bool, out []byte, err error)
}

func (h *hookRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	key := strings.Join(append([]string{name}, args...), " ")
	if h.onRun != nil {
		if ok, out, err := h.onRun(ctx, key); ok {
			h.FakeRunner.Calls = append(h.FakeRunner.Calls, key)
			return out, err
		}
	}
	return h.FakeRunner.Run(ctx, name, args...)
}

func (h *hookRunner) RunCombined(ctx context.Context, name string, args ...string) ([]byte, error) {
	return h.Run(ctx, name, args...)
}

func TestCreateComposeCleansUpWhenUpFailsAndRetrySucceeds(t *testing.T) {
	f := execx.NewFake()
	dir := t.TempDir()
	path := filepath.Join(dir, "web", "compose.yaml")
	up := "docker --context orbstack compose -p web -f " + path + " up -d"
	upErr := errors.New("yaml: bad")
	f.Set(psCmd, nil, nil)
	f.Set(up, nil, upErr)
	p := New(f, "docker", "orb", dir)
	err := p.CreateCompose(context.Background(), "web", []byte("bad: ["))
	if err == nil || !errors.Is(err, upErr) {
		t.Fatalf("err = %v", err)
	}
	if _, serr := os.Stat(path); !errors.Is(serr, os.ErrNotExist) {
		t.Errorf("compose.yaml left behind: %v", serr)
	}
	if _, serr := os.Stat(filepath.Dir(path)); !errors.Is(serr, os.ErrNotExist) {
		t.Errorf("project dir left behind: %v", serr)
	}
	// Retry with corrected YAML.
	f.Set(up, nil, nil)
	f.Calls = nil
	if err := p.CreateCompose(context.Background(), "web", []byte("services: {}")); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if !strings.Contains(strings.Join(f.Calls, "|"), up) {
		t.Errorf("compose up not called on retry: %v", f.Calls)
	}
}

func TestCreateComposeKeepsFileWhenPartiallyStarted(t *testing.T) {
	f := execx.NewFake()
	dir := t.TempDir()
	path := filepath.Join(dir, "media", "compose.yaml")
	up := "docker --context orbstack compose -p media -f " + path + " up -d"
	upErr := errors.New("pull failed")
	f.Set(psCmd, nil, nil)
	f.Set(up, nil, upErr)
	h := &hookRunner{FakeRunner: f, onRun: func(_ context.Context, key string) (bool, []byte, error) {
		if key == up {
			// A container of the project exists after the failed up.
			f.Set(psCmd, fixture(t, "docker_ps.jsonl"), nil)
		}
		return false, nil, nil
	}}
	p := New(h, "docker", "orb", dir)
	err := p.CreateCompose(context.Background(), "media", []byte("services: {}"))
	if !errors.Is(err, upErr) {
		t.Fatalf("err = %v", err)
	}
	if _, serr := os.Stat(path); serr != nil {
		t.Errorf("compose.yaml removed despite project containers: %v", serr)
	}
}

func TestCreateComposeKeepsFileWhenRecheckFails(t *testing.T) {
	f := execx.NewFake()
	dir := t.TempDir()
	path := filepath.Join(dir, "web", "compose.yaml")
	up := "docker --context orbstack compose -p web -f " + path + " up -d"
	upErr := errors.New("boom")
	f.Set(psCmd, nil, nil)
	f.Set(up, nil, upErr)
	h := &hookRunner{FakeRunner: f, onRun: func(_ context.Context, key string) (bool, []byte, error) {
		if key == up {
			f.Set(psCmd, nil, errors.New("docker down"))
		}
		return false, nil, nil
	}}
	p := New(h, "docker", "orb", dir)
	if err := p.CreateCompose(context.Background(), "web", []byte("services: {}")); !errors.Is(err, upErr) {
		t.Fatalf("err = %v", err)
	}
	if _, serr := os.Stat(path); serr != nil {
		t.Errorf("compose.yaml removed although recheck failed: %v", serr)
	}
}

func TestCreateComposeCleansUpAfterTimeout(t *testing.T) {
	f := execx.NewFake()
	dir := t.TempDir()
	path := filepath.Join(dir, "web", "compose.yaml")
	up := "docker --context orbstack compose -p web -f " + path + " up -d"
	f.Set(psCmd, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	psCtxErrs := []error{}
	h := &hookRunner{FakeRunner: f, onRun: func(c context.Context, key string) (bool, []byte, error) {
		switch key {
		case up:
			cancel() // the deadline fired during compose up
			return true, nil, context.DeadlineExceeded
		case psCmd:
			psCtxErrs = append(psCtxErrs, c.Err())
		}
		return false, nil, nil
	}}
	p := New(h, "docker", "orb", dir)
	err := p.CreateCompose(ctx, "web", []byte("services: {}"))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	if len(psCtxErrs) != 2 || psCtxErrs[1] != nil {
		t.Errorf("cleanup check ran with a cancelled ctx: %v", psCtxErrs)
	}
	if _, serr := os.Stat(filepath.Dir(path)); !errors.Is(serr, os.ErrNotExist) {
		t.Errorf("project dir left behind: %v", serr)
	}
}

const (
	cmdCreate = "orb create -u tester ubuntu dev"
	cmdChpw   = "orb run -m dev -u root chpasswd"
	cmdEmpty  = "orb run -m dev -u root sh -c " + emptyPwCheck
	cmdDelete = "orb delete -f dev"
)

func TestCreateMachineWithUser(t *testing.T) {
	f := execx.NewFake()
	for _, k := range []string{cmdCreate, cmdChpw, cmdEmpty} {
		f.Set(k, nil, nil)
	}
	p, _ := newProvider(t, f)
	if err := p.CreateMachine(context.Background(), "ubuntu", "dev", "tester", "Secret-123"); err != nil {
		t.Fatal(err)
	}
	want := []string{cmdCreate, cmdChpw, cmdEmpty}
	if strings.Join(f.Calls, "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %v", f.Calls)
	}
	if string(f.Inputs[cmdChpw]) != "tester:Secret-123\n" {
		t.Errorf("stdin = %q", f.Inputs[cmdChpw])
	}
	for _, c := range f.Calls {
		if strings.Contains(c, "Secret-123") {
			t.Errorf("password in call %q", c)
		}
	}
}

func TestCreateMachineRollsBackOnChpasswdFailure(t *testing.T) {
	f := execx.NewFake()
	f.Set(cmdCreate, nil, nil)
	f.Set(cmdChpw, nil, &execx.ExitError{Code: 1, Stderr: "boom Secret-123"})
	f.Set(cmdDelete, nil, nil)
	p, _ := newProvider(t, f)
	err := p.CreateMachine(context.Background(), "ubuntu", "dev", "tester", "Secret-123")
	if err == nil || strings.Contains(err.Error(), "Secret-123") {
		t.Fatalf("err = %v", err)
	}
	if f.Calls[len(f.Calls)-1] != cmdDelete {
		t.Errorf("calls = %v", f.Calls)
	}
}

func TestCreateMachineRollsBackOnEmptyPassword(t *testing.T) {
	f := execx.NewFake()
	f.Set(cmdCreate, nil, nil)
	f.Set(cmdChpw, nil, nil)
	f.Set(cmdEmpty, []byte("daemon\n"), &execx.ExitError{Code: 1})
	f.Set(cmdDelete, nil, nil)
	p, _ := newProvider(t, f)
	err := p.CreateMachine(context.Background(), "ubuntu", "dev", "tester", "Secret-123")
	var ce *engine.ConflictError
	if !errors.As(err, &ce) || strings.Contains(err.Error(), "Secret-123") ||
		err.Error() != "machine has accounts with an empty password: daemon; the machine was removed" {
		t.Fatalf("err = %v", err)
	}
	if f.Calls[len(f.Calls)-1] != cmdDelete {
		t.Errorf("calls = %v", f.Calls)
	}
}

func TestCreateMachineRejectsBadUser(t *testing.T) {
	f := execx.NewFake()
	p, _ := newProvider(t, f)
	for _, c := range [][2]string{{"root", "Secret-123"}, {"", "Secret-123"}, {"tester", "short"}} {
		if err := p.CreateMachine(context.Background(), "ubuntu", "dev", c[0], c[1]); !errors.Is(err, engine.ErrInvalid) {
			t.Errorf("%v: %v", c, err)
		}
	}
	if len(f.Calls) != 0 {
		t.Errorf("calls = %v", f.Calls)
	}
}

func TestLoginConsoleArgv(t *testing.T) {
	p, _ := newProvider(t, execx.NewFake())
	spec, err := p.LoginConsole("orbstack/machine/dev")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"orb", "run", "-m", "dev", "-u", "root", "login"}
	if strings.Join(spec.Argv, " ") != strings.Join(want, " ") || spec.PIDMarker || spec.Cleanup != nil || spec.Env != nil {
		t.Errorf("spec = %+v", spec)
	}
}

func TestLoginConsoleContainerUnsupported(t *testing.T) {
	p, _ := newProvider(t, execx.NewFake())
	if _, err := p.LoginConsole("orbstack/container/web"); !errors.Is(err, engine.ErrUnsupported) {
		t.Errorf("err = %v", err)
	}
}

func TestHasUser(t *testing.T) {
	f := execx.NewFake()
	p, _ := newProvider(t, f)
	ctx := context.Background()
	id := "orbstack/machine/dev"
	k := "orb run -m dev -u root id -u tester"
	f.Set(k, []byte("1000\n"), nil)
	if ok, err := p.HasUser(ctx, id, "tester"); err != nil || !ok {
		t.Errorf("exit 0: %v %v", ok, err)
	}
	f.Set(k, nil, &execx.ExitError{Code: 1})
	if ok, err := p.HasUser(ctx, id, "tester"); err != nil || ok {
		t.Errorf("exit 1: %v %v", ok, err)
	}
	f.Set(k, nil, errors.New("orb missing"))
	if _, err := p.HasUser(ctx, id, "tester"); err == nil {
		t.Error("other error not returned")
	}
	if _, err := p.HasUser(ctx, id, "root"); !errors.Is(err, engine.ErrInvalid) {
		t.Errorf("root: %v", err)
	}
}

func TestCreateMachineRejectsPasswordWithLineBreak(t *testing.T) {
	f := execx.NewFake()
	p, _ := newProvider(t, f)
	err := p.CreateMachine(context.Background(), "ubuntu", "dev", "tester", "Secret-123\nroot:xyz")
	if !errors.Is(err, engine.ErrInvalid) || len(f.Calls) != 0 {
		t.Errorf("err=%v calls=%v", err, f.Calls)
	}
}

func TestSetUserPassword(t *testing.T) {
	f := execx.NewFake()
	p, _ := newProvider(t, f)
	ctx := context.Background()
	f.Set(cmdChpw, nil, nil)
	if err := p.SetUserPassword(ctx, "orbstack/machine/dev", "tester", "Secret-123"); err != nil {
		t.Fatal(err)
	}
	if string(f.Inputs[cmdChpw]) != "tester:Secret-123\n" {
		t.Errorf("stdin = %q", f.Inputs[cmdChpw])
	}
	for _, c := range f.Calls {
		if strings.Contains(c, "Secret-123") {
			t.Errorf("password in call %q", c)
		}
	}
	if err := p.SetUserPassword(ctx, "orbstack/container/web", "tester", "Secret-123"); !errors.Is(err, engine.ErrUnsupported) {
		t.Errorf("container: %v", err)
	}
	if err := p.SetUserPassword(ctx, "orbstack/machine/dev", "root", "Secret-123"); !errors.Is(err, engine.ErrInvalid) {
		t.Errorf("root: %v", err)
	}
	if err := p.SetUserPassword(ctx, "orbstack/machine/dev", "tester", "Secret\nroot:x"); !errors.Is(err, engine.ErrInvalid) {
		t.Errorf("line break: %v", err)
	}
	f.Set(cmdChpw, nil, errors.New("boom Secret-123"))
	err := p.SetUserPassword(ctx, "orbstack/machine/dev", "tester", "Secret-123")
	if err == nil || strings.Contains(err.Error(), "Secret-123") {
		t.Errorf("err leaks or nil: %v", err)
	}
}

func TestCheckLoginSafe(t *testing.T) {
	f := execx.NewFake()
	p, _ := newProvider(t, f)
	f.Set(cmdEmpty, nil, nil)
	if err := p.CheckLoginSafe(context.Background(), "orbstack/machine/dev"); err != nil {
		t.Fatalf("clean machine: %v", err)
	}
	f.Set(cmdEmpty, []byte("guest\nadm\n"), &execx.ExitError{Code: 1})
	err := p.CheckLoginSafe(context.Background(), "orbstack/machine/dev")
	var ce *engine.ConflictError
	if !errors.As(err, &ce) || err.Error() != "machine has accounts with an empty password: guest, adm; set passwords for them first" {
		t.Fatalf("err = %v", err)
	}
	if err := p.CheckLoginSafe(context.Background(), "orbstack/container/abc"); !errors.Is(err, engine.ErrUnsupported) {
		t.Fatalf("container: %v", err)
	}
}
