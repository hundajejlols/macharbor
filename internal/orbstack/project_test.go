package orbstack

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
	"github.com/hundajejlols/macharbor/internal/execx"
)

const (
	oldJobID   = "b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90a1b"
	inspectCmd = "docker --context orbstack inspect --type container --format {{.Id}} {{json .HostConfig.PortBindings}} "
)

func countCalls(f *execx.FakeRunner, prefix string) (n int) {
	for _, c := range f.Calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func TestListKeepsThePortsOfStoppedContainers(t *testing.T) {
	f := newFake(t)
	f.Set(inspectCmd+oldJobID, []byte(oldJobID+` {"53/udp":[{"HostIp":"","HostPort":"5353"}],"80/tcp":[{"HostIp":"","HostPort":"9925"},{"HostIp":"192.0.2.1","HostPort":"9926"}],"81/tcp":[{"HostIp":"","HostPort":""}],"82/tcp":null}`+"\n"), nil)
	c := &Containers{R: f, Bin: "docker"}
	want := []string{"5353->53/udp", "9925->80/tcp", "192.0.2.1:9926->80/tcp"}
	for range 2 {
		ws, err := c.List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got := find(ws, "old-job").Ports; !reflect.DeepEqual(got, want) {
			t.Fatalf("ports = %q, want %q", got, want)
		}
	}
	if n := countCalls(f, "docker --context orbstack inspect"); n != 1 {
		t.Errorf("%d inspect calls, want 1: the ports of a container never change", n)
	}
}

// One container may disappear between ps and inspect: docker then fails but
// still prints the others.
func TestListReadsPortsWhenAnotherContainerIsGone(t *testing.T) {
	f := newFake(t)
	f.Set(inspectCmd+oldJobID, []byte(oldJobID+` {"80/tcp":[{"HostPort":"9925"}]}`+"\n"), &execx.ExitError{Code: 1, Stderr: "no such object"})
	ws, err := (&Containers{R: f, Bin: "docker"}).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := find(ws, "old-job").Ports; !reflect.DeepEqual(got, []string{"9925->80/tcp"}) {
		t.Errorf("ports = %q", got)
	}
}

func TestListSurvivesAFailingInspect(t *testing.T) {
	ws, err := (&Containers{R: newFake(t), Bin: "docker"}).List(context.Background())
	if err != nil || len(ws) != 4 {
		t.Fatal(err, len(ws))
	}
}

func TestProjectContainers(t *testing.T) {
	p := New(newFake(t), "", "", t.TempDir())
	ids, err := p.ProjectContainers(context.Background(), "media")
	want := []string{"orbstack/container/c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c"}
	if err != nil || !reflect.DeepEqual(ids, want) {
		t.Errorf("%q, %v", ids, err)
	}
	// docker compose reports success for a project that does not exist.
	for _, name := range []string{"nosuch", "", "--all", "Media", "a/b"} {
		if _, err := p.ProjectContainers(context.Background(), name); !errors.Is(err, engine.ErrNotFound) {
			t.Errorf("%q: %v, want ErrNotFound", name, err)
		}
	}
}

func TestProjectActions(t *testing.T) {
	f := newFake(t)
	p := New(f, "", "", t.TempDir())
	for action, run := range map[string]func(context.Context, string) error{"start": p.StartProject, "stop": p.StopProject, "restart": p.RestartProject} {
		cmd := "docker --context orbstack compose -p media " + action
		f.Set(cmd, nil, nil)
		if err := run(context.Background(), "media"); err != nil || countCalls(f, cmd) != 1 {
			t.Errorf("%s: %v, calls %q", action, err, f.Calls)
		}
		if err := run(context.Background(), "--all"); !errors.Is(err, engine.ErrNotFound) {
			t.Errorf("%s --all: %v, want ErrNotFound", action, err)
		}
	}
}

const detailsCmd = `docker --context orbstack inspect --type container --format {"created":{{json .Created}},"started":{{json .State.StartedAt}},"running":{{json .State.Running}},"mounts":{{json .Mounts}}} `

func TestDetailsOfAProject(t *testing.T) {
	f := execx.NewFake()
	f.Set(detailsCmd+"aaa bbb ccc", []byte(`{"created":"2026-10-03T10:00:00.5Z","started":"2026-12-01T08:00:00Z","running":true,"mounts":[{"Type":"bind","Source":"/srv/b"},{"Type":"volume","Source":"/var/lib/x"},{"Type":"bind","Source":"/srv/a"}]}
{"created":"2026-10-02T10:00:00Z","started":"2026-12-13T08:00:00Z","running":true,"mounts":[{"Type":"bind","Source":"/srv/a"}]}
{"created":"2026-10-04T10:00:00Z","started":"2026-12-20T08:00:00Z","running":false,"mounts":null}
`), nil)
	d, err := New(f, "", "", t.TempDir()).Details(context.Background(), []string{"orbstack/container/aaa", "orbstack/container/bbb", "orbstack/container/ccc"})
	want := engine.Details{
		Created:   time.Date(2026, 10, 2, 10, 0, 0, 0, time.UTC),
		StartedAt: time.Date(2026, 12, 13, 8, 0, 0, 0, time.UTC), // the last start of one that runs
		Folders:   []string{"/srv/a", "/srv/b"},
	}
	if err != nil || !reflect.DeepEqual(d, want) {
		t.Errorf("%+v, %v; want %+v", d, err, want)
	}
}

func TestDetailsOfAStoppedContainer(t *testing.T) {
	f := execx.NewFake()
	f.Set(detailsCmd+"aaa", []byte(`{"created":"2026-10-03T10:00:00Z","started":"2026-12-01T08:00:00Z","running":false,"mounts":[]}`), nil)
	d, err := New(f, "", "", t.TempDir()).Details(context.Background(), []string{"orbstack/container/aaa"})
	if err != nil || !d.StartedAt.IsZero() || d.Folders == nil {
		t.Errorf("%+v, %v", d, err)
	}
}

func TestDetailsRefusesOtherIDs(t *testing.T) {
	f := execx.NewFake()
	p := New(f, "", "", t.TempDir())
	if _, err := p.Details(context.Background(), []string{"orbstack/machine/dev"}); !errors.Is(err, engine.ErrUnsupported) {
		t.Errorf("machine: %v", err)
	}
	for _, ids := range [][]string{{"orbstack/container/--all"}, {}} {
		if _, err := p.Details(context.Background(), ids); !errors.Is(err, engine.ErrNotFound) {
			t.Errorf("%q: %v", ids, err)
		}
	}
	if len(f.Calls) != 0 {
		t.Errorf("calls %q", f.Calls)
	}
}

const downCmd = "docker --context orbstack compose -p web down --remove-orphans"

func removableProject(t *testing.T) (p *Provider, f *execx.FakeRunner, file string) {
	f = execx.NewFake()
	f.Set(psCmd, nil, nil)
	f.Set(downCmd, nil, nil)
	dir := t.TempDir()
	file = filepath.Join(dir, "web", "compose.yaml")
	if err := os.Mkdir(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("services: {}"), 0o600); err != nil {
		t.Fatal(err)
	}
	return New(f, "", "", dir), f, file
}

func TestRemoveProjectFreesItsName(t *testing.T) {
	p, f, file := removableProject(t)
	if err := p.RemoveProject(context.Background(), "web"); err != nil || countCalls(f, downCmd) != 1 {
		t.Fatalf("%v, calls %q", err, f.Calls)
	}
	if _, err := os.Stat(filepath.Dir(file)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the project folder is still there: %v", err)
	}
}

// A compose file may use ./data, which is inside the project folder.
func TestRemoveProjectKeepsData(t *testing.T) {
	p, _, file := removableProject(t)
	data := filepath.Join(filepath.Dir(file), "data")
	if err := os.Mkdir(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := p.RemoveProject(context.Background(), "web"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(data); err != nil {
		t.Error("data was deleted:", err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Error("the compose file still blocks the name:", err)
	}
}

func TestRemoveProjectKeepsTheFileWhenItFails(t *testing.T) {
	left := []byte(`{"ID":"aaa","Names":"web-1","State":"running","Labels":"com.docker.compose.project=web"}`)
	for name, prepare := range map[string]func(*execx.FakeRunner){
		"down fails":      func(f *execx.FakeRunner) { f.Set(downCmd, nil, &execx.ExitError{Code: 1, Stderr: "boom"}) },
		"containers left": func(f *execx.FakeRunner) { f.Set(psCmd, left, nil) },
	} {
		p, f, file := removableProject(t)
		prepare(f)
		if err := p.RemoveProject(context.Background(), "web"); err == nil {
			t.Errorf("%s: no error", name)
		}
		if _, err := os.Stat(file); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	p, f, _ := removableProject(t)
	for _, bad := range []string{"", "..", "../web", "--all"} {
		if err := p.RemoveProject(context.Background(), bad); !errors.Is(err, engine.ErrNotFound) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if len(f.Calls) != 0 {
		t.Errorf("calls %q", f.Calls)
	}
}

func TestContainerListKnowsTheAppAndAsksForNoStats(t *testing.T) {
	f := execx.NewFake()
	f.Set(psCmd, []byte(`{"ID":"a1","Names":"kuma-app-1","Image":"x:1","State":"running","Ports":"0.0.0.0:3001->3001/tcp","Labels":"com.docker.compose.project=kuma,macharbor.app=uptime-kuma"}`), nil)
	p, _ := newProvider(t, f)
	ws, err := p.ContainerList(context.Background())
	if err != nil || len(ws) != 1 || ws[0].App != "uptime-kuma" || ws[0].ComposeProject != "kuma" {
		t.Fatalf("%+v, %v", ws, err)
	}
	if n := countCalls(f, statsCmd); n != 0 {
		t.Error("asked for stats")
	}
}

func TestVolumeNames(t *testing.T) {
	f := execx.NewFake()
	f.Set("docker --context orbstack volume ls -q", []byte("a_data\nb\n"), nil)
	p, _ := newProvider(t, f)
	if got, err := p.VolumeNames(context.Background()); err != nil || !reflect.DeepEqual(got, []string{"a_data", "b"}) {
		t.Fatal(got, err)
	}
}

func TestReserveUpAndDiscardAProject(t *testing.T) {
	ctx := context.Background()
	const install = "0123456789abcdef"
	f := newFake(t)
	p, dir := newProvider(t, f)
	path := filepath.Join(dir, "films", "compose.yaml")
	if p.HasProjectFile("films") {
		t.Fatal("there is no file yet")
	}
	if err := p.ReserveProject(ctx, "films", []byte("label: "+install)); err != nil || !p.HasProjectFile("films") {
		t.Fatal(err)
	}
	if err := p.ReserveProject(ctx, "films", []byte("other")); !errors.Is(err, engine.ErrInvalid) {
		t.Fatalf("second time: %v", err)
	}
	f.Set("docker --context orbstack compose -p films -f "+path+" up -d", nil, nil)
	if err := p.UpProject(ctx, "films"); err != nil {
		t.Fatal(err)
	}

	const docker, filter = "docker --context orbstack ", " --filter label=macharbor.install=" + install
	f.Set(docker+"ps -a -q --no-trunc"+filter, []byte("c1\n"), nil)
	f.Set(docker+"rm -f -v c1", nil, nil)
	f.Set(docker+"network ls -q --no-trunc"+filter, []byte("n1\n"), nil)
	f.Set(docker+"network rm n1", nil, nil)
	f.Set(docker+"volume ls -q"+filter, []byte("films_a\nfilms_b\n"), nil)
	f.Set(docker+"volume rm films_a films_b", nil, &execx.ExitError{Code: 1, Stderr: "OrbStack is gone"})
	// What is still there must stay known: the file keeps the name.
	if err := p.DiscardProject(ctx, "films", install); err == nil || !p.HasProjectFile("films") {
		t.Fatal(err)
	}
	f.Set(docker+"volume rm films_a films_b", nil, nil)
	if err := p.DiscardProject(ctx, "films", install); err != nil || p.HasProjectFile("films") {
		t.Fatal(err)
	}

	// The user has made something else with the same name meanwhile.
	for _, list := range []string{"ps -a -q --no-trunc", "network ls -q --no-trunc", "volume ls -q"} {
		f.Set(docker+list+filter, nil, nil)
	}
	if err := p.ReserveProject(ctx, "films", []byte("services: {}")); err != nil {
		t.Fatal(err)
	}
	calls := len(f.Calls)
	if err := p.DiscardProject(ctx, "films", install); err != nil || !p.HasProjectFile("films") || len(f.Calls) != calls+3 {
		t.Fatalf("%v, %q", err, f.Calls[calls:])
	}
	if err := p.DiscardProject(ctx, "films", ""); err == nil || len(f.Calls) != calls+3 {
		t.Fatal("without an install every unlabelled object would match")
	}
}
