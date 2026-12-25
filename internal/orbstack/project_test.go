package orbstack

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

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
