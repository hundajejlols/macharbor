package orbstack

import (
	"bytes"
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

const (
	psCmd    = "docker --context orbstack ps -a --no-trunc --format {{json .}}"
	statsCmd = "docker --context orbstack stats --no-stream --no-trunc --format {{json .}}"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func newFake(t *testing.T) *execx.FakeRunner {
	f := execx.NewFake()
	f.Set(psCmd, fixture(t, "docker_ps.jsonl"), nil)
	f.Set(statsCmd, fixture(t, "docker_stats.jsonl"), nil)
	return f
}

func find(ws []engine.Workload, name string) engine.Workload {
	for _, w := range ws {
		if w.Name == name {
			return w
		}
	}
	return engine.Workload{}
}

func TestListParsesContainers(t *testing.T) {
	c := &Containers{R: newFake(t), Bin: "docker"}
	ws, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Count(bytes.TrimSpace(fixture(t, "docker_ps.jsonl")), []byte("\n")) + 1
	if len(ws) != lines {
		t.Fatalf("got %d workloads, want %d", len(ws), lines)
	}
	for _, w := range ws {
		if !strings.HasPrefix(w.ID, "orbstack/container/") || w.Engine != "orbstack" || w.Kind != engine.KindContainer {
			t.Errorf("bad workload %+v", w)
		}
	}
	if s := find(ws, "old-job").State; s != engine.StateStopped {
		t.Errorf("old-job state = %q", s)
	}
	if p := find(ws, "media-jellyfin-1").ComposeProject; p != "media" {
		t.Errorf("compose project = %q", p)
	}
	if !find(ws, "managed-app").CreatedByTool || find(ws, "web").CreatedByTool {
		t.Error("CreatedByTool wrong")
	}
	if got := find(ws, "web").Ports; len(got) != 2 {
		t.Errorf("ports = %v", got)
	}
}

func TestListMergesStats(t *testing.T) {
	c := &Containers{R: newFake(t), Bin: "docker"}
	ws, _ := c.List(context.Background())
	w := find(ws, "web")
	if w.CPUPercent != 0.15 || w.MemBytes != 13107200 {
		t.Errorf("web stats = %v %v", w.CPUPercent, w.MemBytes)
	}
	if m := find(ws, "managed-app"); m.MemBytes != 3200000 || m.CPUPercent != 0 {
		t.Errorf("managed-app stats = %v %v", m.CPUPercent, m.MemBytes)
	}
	if find(ws, "old-job").MemBytes != 0 {
		t.Error("stopped container should have no stats")
	}
}

func TestListHasStatsOnlyWhenCPUAndMemParse(t *testing.T) {
	c := &Containers{R: newFake(t), Bin: "docker"}
	ws, _ := c.List(context.Background())
	for name, want := range map[string]bool{
		"web":              true,  // both parse
		"media-jellyfin-1": true,  // both parse
		"managed-app":      false, // CPU "--"
		"old-job":          false, // stopped, no stats row
	} {
		if got := find(ws, name).HasStats; got != want {
			t.Errorf("%s HasStats = %v, want %v", name, got, want)
		}
	}
}

func TestListHasStatsFalseWhenMemoryDoesNotParse(t *testing.T) {
	f := newFake(t)
	f.Set(statsCmd, []byte(`{"ID":"a1b2c3d4e5f6","Name":"web","CPUPerc":"1.00%","MemUsage":"-- / --"}`+"\n"), nil)
	ws, _ := (&Containers{R: f, Bin: "docker"}).List(context.Background())
	if w := find(ws, "web"); w.HasStats || w.CPUPercent != 1 {
		t.Errorf("web = %+v, want CPU 1 without HasStats", w)
	}
}

func TestListSurvivesStatsFailure(t *testing.T) {
	f := newFake(t)
	f.Set(statsCmd, nil, &execx.ExitError{Code: 1, Stderr: "boom"})
	ws, err := (&Containers{R: f, Bin: "docker"}).List(context.Background())
	if err != nil || len(ws) != 4 {
		t.Fatalf("err=%v len=%d", err, len(ws))
	}
	for _, w := range ws {
		if w.MemBytes != 0 || w.HasStats {
			t.Errorf("%s: expected no stats, got %+v", w.Name, w)
		}
	}
}

func TestListSkipsStatsWhenNoneRunning(t *testing.T) {
	f := execx.NewFake()
	f.Set(psCmd, []byte(`{"ID":"x1","Names":"a","Image":"i","State":"exited","Ports":"","Labels":""}`+"\n"), nil)
	if _, err := (&Containers{R: f, Bin: "docker"}).List(context.Background()); err != nil {
		t.Fatal(err)
	}
	if countCalls(f, statsCmd) != 0 {
		t.Errorf("calls = %v", f.Calls)
	}
}

func TestStopCallsDocker(t *testing.T) {
	f := execx.NewFake()
	f.Set("docker --context orbstack stop abc", nil, nil)
	if err := (&Containers{R: f, Bin: "docker"}).Stop(context.Background(), "abc"); err != nil {
		t.Fatal(err)
	}
	if len(f.Calls) != 1 || f.Calls[0] != "docker --context orbstack stop abc" {
		t.Errorf("calls = %v", f.Calls)
	}
}

func TestOtherCommands(t *testing.T) {
	f := execx.NewFake()
	f.Set("docker --context orbstack start a", nil, nil)
	f.Set("docker --context orbstack restart a", nil, nil)
	f.Set("docker --context orbstack rm -f a", nil, nil)
	f.Set("docker --context orbstack logs --tail 50 --timestamps a", []byte("log"), nil)
	c := &Containers{R: f, Bin: "docker"}
	ctx := context.Background()
	for _, err := range []error{c.Start(ctx, "a"), c.Restart(ctx, "a"), c.Remove(ctx, "a")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	out, err := c.Logs(ctx, "a", 50)
	if err != nil || string(out) != "log" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestDockerErrorSurfacesStderr(t *testing.T) {
	f := execx.NewFake()
	f.Set("docker --context orbstack stop x", nil, &execx.ExitError{Code: 1, Stderr: "No such container: x"})
	err := (&Containers{R: f, Bin: "docker"}).Stop(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "No such container: x") {
		t.Fatalf("err = %v", err)
	}
	var ee *execx.ExitError
	if !errors.As(err, &ee) {
		t.Error("ExitError not unwrappable")
	}
}

func TestParseSize(t *testing.T) {
	cases := map[string]uint64{"12.5MiB": 13107200, "1GiB": 1 << 30, "512B": 512, "2kB": 2000, "3MB": 3000000, "1GB": 1000000000, "4KiB": 4096}
	for in, want := range cases {
		got, err := parseSize(in)
		if err != nil || got != want {
			t.Errorf("%s: %d %v", in, got, err)
		}
	}
	if _, err := parseSize("abc"); err == nil {
		t.Error("expected error")
	}
}

func TestLogsUsesRunCombined(t *testing.T) {
	r := &combinedSpy{FakeRunner: execx.NewFake()}
	r.Set("docker --context orbstack logs --tail 5 --timestamps a", []byte("out\nerr\n"), nil)
	out, err := (&Containers{R: r, Bin: "docker"}).Logs(context.Background(), "a", 5)
	if err != nil || string(out) != "out\nerr\n" || !r.combined {
		t.Fatalf("out=%q err=%v combined=%v", out, err, r.combined)
	}
}

type combinedSpy struct {
	*execx.FakeRunner
	combined bool
}

func (s *combinedSpy) RunCombined(ctx context.Context, name string, args ...string) ([]byte, error) {
	s.combined = true
	return s.FakeRunner.RunCombined(ctx, name, args...)
}

// Every docker invocation must target the OrbStack engine explicitly, so a
// Docker Desktop context (desktop-linux) never receives our commands.
func TestEveryDockerCallUsesOrbstackContext(t *testing.T) {
	r := &recordingRunner{}
	p := New(r, "docker", "orb", t.TempDir())
	c := p.c
	ctx := context.Background()
	r.out = []byte(`{"ID":"x1","Names":"a","Image":"i","State":"running","Ports":"","Labels":""}` + "\n")
	_, _ = c.List(ctx) // ps + stats
	r.out = nil
	_ = c.Start(ctx, "a")
	_ = c.Stop(ctx, "a")
	_ = c.Restart(ctx, "a")
	_ = c.Remove(ctx, "a")
	_, _ = c.Logs(ctx, "a", 5)
	r.out = []byte("deadbeef")
	_, _ = p.CreateContainer(ctx, engine.ContainerSpec{Name: "n", Image: "nginx"})
	r.out = nil
	_ = p.CreateCompose(ctx, "proj", []byte("services: {}"))
	want := []string{"ps", "stats", "start", "stop", "restart", "rm", "logs", "create", "start", "ps", "compose"}
	if len(r.calls) != len(want) {
		t.Fatalf("calls = %v", r.calls)
	}
	for i, call := range r.calls {
		if len(call) < 4 || call[0] != "docker" || call[1] != "--context" || call[2] != "orbstack" || call[3] != want[i] {
			t.Errorf("call %d = %v, want docker --context orbstack %s ...", i, call, want[i])
		}
	}
}

type recordingRunner struct {
	out   []byte
	calls [][]string
}

func (r *recordingRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string{name}, args...))
	return r.out, nil
}

func (r *recordingRunner) RunInput(ctx context.Context, _ []byte, name string, args ...string) ([]byte, error) {
	return r.Run(ctx, name, args...)
}

func (r *recordingRunner) RunCombined(ctx context.Context, name string, args ...string) ([]byte, error) {
	return r.Run(ctx, name, args...)
}

func TestCreatedByToolLabel(t *testing.T) {
	for labels, want := range map[string]bool{
		"macharbor.managed=true":    true,
		"a=b,macharbor.managed=yes": false,
		"":                          false,
	} {
		if got := createdByTool(parseLabels(labels)); got != want {
			t.Errorf("%q: got %v, want %v", labels, got, want)
		}
	}
}

func TestRedactEnv(t *testing.T) {
	in := []string{"run", "-e", "A=1", "--env", "B=2", "--env=C=3", "-eD=4", "-e", "PLAIN", "--entrypoint", "x=y", "--label", "k=v", "img"}
	want := []string{"run", "-e", "A=***", "--env", "B=***", "--env=C=***", "-eD=***", "-e", "PLAIN", "--entrypoint", "x=y", "--label", "k=v", "img"}
	if got := redactEnv(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	if in[2] != "A=1" {
		t.Fatal("input modified")
	}
}

func TestRunErrorRedactsEnvValues(t *testing.T) {
	f := execx.NewFake()
	key := "docker --context orbstack run -d -e DB_PASSWORD=hunter2-secret --env=TOKEN=abc123 -e PLAIN nginx"
	f.Set(key, nil, context.DeadlineExceeded)
	c := &Containers{R: f}
	_, err := c.run(context.Background(), "run", "-d", "-e", "DB_PASSWORD=hunter2-secret", "--env=TOKEN=abc123", "-e", "PLAIN", "nginx")
	if err == nil {
		t.Fatal("want error")
	}
	msg := err.Error()
	for _, secret := range []string{"hunter2-secret", "abc123"} {
		if strings.Contains(msg, secret) {
			t.Fatalf("error leaks %q: %s", secret, msg)
		}
	}
	for _, keep := range []string{"DB_PASSWORD=***", "--env=TOKEN=***", "-e PLAIN", "nginx"} {
		if !strings.Contains(msg, keep) {
			t.Fatalf("error lacks %q: %s", keep, msg)
		}
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cause lost: %v", err)
	}
}

func TestListHidesInternalContainers(t *testing.T) {
	f := execx.NewFake()
	f.Set("docker --context orbstack ps -a --no-trunc --format {{json .}}", []byte(`{"ID":"a","Names":"macharbor-loader-1","State":"created","Labels":"macharbor.internal=true"}`+"\n"+`{"ID":"b","Names":"web","State":"exited","Labels":""}`), nil)
	c := &Containers{R: f}
	ws, err := c.List(context.Background())
	if err != nil || len(ws) != 1 || ws[0].Name != "web" {
		t.Errorf("%+v %v", ws, err)
	}
}
