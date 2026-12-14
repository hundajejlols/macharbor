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

var _ engine.Consoler = (*Provider)(nil)
var _ engine.LoginConsoler = (*Provider)(nil)

func TestProviderIsConsoler(t *testing.T) {
	var _ engine.Consoler = (*Provider)(nil)
}

func TestConsoleContainerArgv(t *testing.T) {
	p := New(execx.NewFake(), "/x/docker", "/x/orb", t.TempDir())
	spec, err := p.Console("orbstack/container/web")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/x/docker", "--context", "orbstack", "exec", "-it", "-e", "TERM=xterm-256color", "web", "sh", "-c",
		`printf '\033]7777;%s\007' $$; command -v bash >/dev/null 2>&1 && exec bash || exec sh`}
	if !reflect.DeepEqual(spec.Argv, want) {
		t.Errorf("Argv = %q, want %q", spec.Argv, want)
	}
	if !spec.PIDMarker {
		t.Error("PIDMarker = false, want true")
	}
	if want := []string{"DOCKER_CLI_HINTS=false"}; !reflect.DeepEqual(spec.Env, want) {
		t.Errorf("Env = %q, want %q", spec.Env, want)
	}
	if spec.Cleanup == nil {
		t.Error("Cleanup is nil")
	}
}

func TestConsoleMachineArgv(t *testing.T) {
	p := New(execx.NewFake(), "/x/docker", "/x/orb", t.TempDir())
	spec, err := p.Console("orbstack/machine/dev")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/x/orb", "run", "-m", "dev", "sh", "-c", `cd && exec "${SHELL:-/bin/sh}" -l`}
	if !reflect.DeepEqual(spec.Argv, want) {
		t.Errorf("Argv = %q, want %q", spec.Argv, want)
	}
	if spec.PIDMarker {
		t.Error("PIDMarker = true, want false")
	}
	if spec.Env != nil {
		t.Errorf("Env = %q, want nil", spec.Env)
	}
	if spec.Cleanup != nil {
		t.Error("Cleanup is not nil")
	}
}

func TestConsoleBadID(t *testing.T) {
	p := New(execx.NewFake(), "/x/docker", "/x/orb", t.TempDir())
	for _, id := range []string{"orbstack/container/-rm", "docker/container/web", "orbstack/vm/x"} {
		if _, err := p.Console(id); !errors.Is(err, engine.ErrNotFound) {
			t.Errorf("Console(%q) err = %v, want ErrNotFound", id, err)
		}
	}
}

func TestConsoleCleanupCommand(t *testing.T) {
	f := execx.NewFake()
	p := New(f, "/x/docker", "/x/orb", t.TempDir())
	spec, err := p.Console("orbstack/container/web")
	if err != nil {
		t.Fatal(err)
	}
	key := "/x/docker --context orbstack exec -u 0 web sh -c " + guestKiller + " sh 22"
	f.Set(key, nil, nil)
	if err := spec.Cleanup(context.Background(), "22"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.Calls, []string{key}) {
		t.Errorf("calls = %q, want [%q]", f.Calls, key)
	}

	f.Calls = nil
	if err := spec.Cleanup(context.Background(), "2;rm"); err == nil {
		t.Error("non-digit pid: want error")
	}
	if len(f.Calls) != 0 {
		t.Errorf("non-digit pid ran %q", f.Calls)
	}
	for _, pid := range []string{"0", "1", "00", "01"} {
		if err := spec.Cleanup(context.Background(), pid); err == nil {
			t.Errorf("pid %q: want error", pid)
		}
	}
	if len(f.Calls) != 0 {
		t.Errorf("init pid ran %q", f.Calls)
	}
}

func TestEnterSpecContainer(t *testing.T) {
	p := New(execx.NewFake(), "/x/docker", "/x/orb", t.TempDir())
	spec, err := p.EnterSpec("orbstack/container/abc123")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/x/docker", "--context", "orbstack", "exec", "-it", "abc123", "sh", "-c",
		`command -v bash >/dev/null 2>&1 && exec bash || exec sh`}
	if !reflect.DeepEqual(spec.Argv, want) {
		t.Errorf("Argv = %q, want %q", spec.Argv, want)
	}
	for _, a := range spec.Argv {
		if strings.Contains(a, "\033]7777;") {
			t.Errorf("Argv contains web PID marker: %q", a)
		}
	}
	if spec.PIDMarker {
		t.Error("PIDMarker = true, want false")
	}
	if spec.Cleanup != nil {
		t.Error("Cleanup is not nil")
	}
	if wantEnv := []string{"DOCKER_CLI_HINTS=false"}; !reflect.DeepEqual(spec.Env, wantEnv) {
		t.Errorf("Env = %q, want %q", spec.Env, wantEnv)
	}
}

func TestEnterSpecMachine(t *testing.T) {
	p := New(execx.NewFake(), "/x/docker", "/x/orb", t.TempDir())
	spec, err := p.EnterSpec("orbstack/machine/ubuntu")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/x/orb", "run", "-m", "ubuntu", "sh", "-c", `cd && exec "${SHELL:-/bin/sh}" -l`}
	if !reflect.DeepEqual(spec.Argv, want) {
		t.Errorf("Argv = %q, want %q", spec.Argv, want)
	}
	if spec.PIDMarker {
		t.Error("PIDMarker = true, want false")
	}
	if spec.Cleanup != nil {
		t.Error("Cleanup is not nil")
	}
	if spec.Env != nil {
		t.Errorf("Env = %q, want nil", spec.Env)
	}
}

func TestEnterSpecErrors(t *testing.T) {
	p := New(execx.NewFake(), "/x/docker", "/x/orb", t.TempDir())
	for _, id := range []string{"orbstack/container/-rm", "docker/container/web", "orbstack/machine/", "garbage", ""} {
		if _, err := p.EnterSpec(id); !errors.Is(err, engine.ErrNotFound) {
			t.Errorf("EnterSpec(%q) err = %v, want ErrNotFound", id, err)
		}
	}
	if _, err := p.EnterSpec("orbstack/vm/x"); !errors.Is(err, engine.ErrUnsupported) {
		t.Errorf("EnterSpec(%q) err = %v, want ErrUnsupported", "orbstack/vm/x", err)
	}
}
