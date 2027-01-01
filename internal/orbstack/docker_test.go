package orbstack

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

func newDocker(t *testing.T, f *execx.FakeRunner) *Provider {
	p := NewDocker(f, "docker", t.TempDir())
	p.portTaken = func(string, string) bool { return false }
	return p
}

const dockerStatus = "docker version --format {{.Server.Version}}"

func TestDockerStatus(t *testing.T) {
	for name, tt := range map[string]struct {
		out    string
		err    error
		reason string
	}{
		"running":       {out: "29.1.0\n"},
		"not installed": {err: exec.ErrNotFound, reason: "Docker is not installed"},
		"stopped":       {err: &execx.ExitError{Code: 1, Stderr: "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?"}, reason: "Docker is not running"},
		"not allowed":   {err: &execx.ExitError{Code: 1, Stderr: "permission denied while trying to connect to the Docker daemon socket"}, reason: "No permission to use Docker"},
	} {
		t.Run(name, func(t *testing.T) {
			f := execx.NewFake()
			f.Set(dockerStatus, []byte(tt.out), tt.err)
			s := newDocker(t, f).Status(context.Background())
			if s.Engine != "docker" || s.Available != (tt.reason == "") || s.Reason != tt.reason {
				t.Errorf("%+v", s)
			}
		})
	}
}

func TestDockerListHasItsOwnIDsAndNoContext(t *testing.T) {
	f := execx.NewFake()
	f.Set("docker ps -a --no-trunc --format {{json .}}", []byte(`{"ID":"abc","Names":"web","Image":"nginx","State":"running","Ports":"","Labels":""}`), nil)
	f.Set("docker stats --no-stream --no-trunc --format {{json .}}", []byte(`{"ID":"abc","CPUPerc":"1.5%","MemUsage":"10MiB / 1GiB"}`), nil)
	p := newDocker(t, f)
	ws, err := p.List(context.Background())
	if err != nil || len(ws) != 1 || ws[0].ID != "docker/container/abc" || ws[0].Engine != "docker" || !ws[0].HasStats {
		t.Fatalf("%+v %v", ws, err)
	}
	if p.Name() != "docker" {
		t.Error(p.Name())
	}
}

func TestDockerKnowsOnlyItsOwnContainers(t *testing.T) {
	f := execx.NewFake()
	f.Set("docker stop abc", nil, nil)
	p := newDocker(t, f)
	ctx := context.Background()
	if err := p.Stop(ctx, "docker/container/abc"); err != nil {
		t.Error(err)
	}
	for _, id := range []string{"orbstack/container/abc", "docker/machine/abc"} {
		if err := p.Stop(ctx, id); !errors.Is(err, engine.ErrNotFound) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if err := p.CreateMachine(ctx, "debian", "box", "user", "long-password"); !errors.Is(err, engine.ErrUnsupported) {
		t.Error(err)
	}
	if d := p.Distros(); len(d) != 0 {
		t.Error(d)
	}
	o, _ := newProvider(t, f)
	if err := o.Stop(ctx, "docker/container/abc"); !errors.Is(err, engine.ErrNotFound) {
		t.Error(err)
	}
}

func TestDockerCreate(t *testing.T) {
	f := execx.NewFake()
	f.Set("docker create --name web --restart unless-stopped --label macharbor.managed=true -v /srv/web:/data nginx", []byte("abc\n"), nil)
	f.Set("docker start abc", nil, nil)
	p := newDocker(t, f)
	ctx := context.Background()
	id, err := p.CreateContainer(ctx, engine.ContainerSpec{Name: "web", Image: "nginx", Volumes: []string{"/srv/web:/data"}})
	if err != nil || id != "docker/container/abc" {
		t.Errorf("%q %v", id, err)
	}
	// "~" would be the home of the service, which is not what anybody means.
	if _, err := p.CreateContainer(ctx, engine.ContainerSpec{Name: "web", Image: "nginx", Volumes: []string{"~/web:/data"}}); !errors.Is(err, engine.ErrInvalid) {
		t.Error(err)
	}
	p.portTaken = func(string, string) bool { return true }
	_, err = p.CreateContainer(ctx, engine.ContainerSpec{Name: "web", Image: "nginx", Ports: []string{"80:80"}})
	var ce *engine.ConflictError
	if !errors.As(err, &ce) || !strings.Contains(ce.Detail, "on this device") {
		t.Error(err)
	}
}

func TestDockerConsoleHasNoContext(t *testing.T) {
	p := newDocker(t, execx.NewFake())
	for _, open := range []func(string) (engine.ConsoleSpec, error){p.Console, p.EnterSpec} {
		spec, err := open("docker/container/abc")
		if err != nil || spec.Argv[1] != "exec" || slices.Contains(spec.Argv, "--context") {
			t.Errorf("%v %v", spec.Argv, err)
		}
	}
}
