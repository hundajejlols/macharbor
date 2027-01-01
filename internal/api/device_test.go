package api

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/metrics"
)

const deviceBox = "docker/container/a"

// dockerFake is the fake provider with the name of plain Docker.
type dockerFake struct {
	*fakeConsoler
	made []string
}

func (*dockerFake) Name() string { return "docker" }
func (*dockerFake) Status(context.Context) engine.EngineStatus {
	return engine.EngineStatus{Engine: "docker", Available: true}
}
func (d *dockerFake) Distros() []string { return nil }
func (d *dockerFake) CreateContainer(_ context.Context, s engine.ContainerSpec) (string, error) {
	d.made = append(d.made, s.Name)
	return "docker/container/new", nil
}
func (d *dockerFake) CreateCompose(_ context.Context, project string, _ []byte) error {
	d.made = append(d.made, project)
	return nil
}
func (d *dockerFake) CreateMachine(context.Context, string, string, string, string) error {
	panic("a device has no machines")
}
func (d *dockerFake) Details(context.Context, []string) (engine.Details, error) {
	return engine.Details{Folders: []string{"/srv/a"}}, nil
}

type deviceEnv struct {
	h       http.Handler
	prov    *dockerFake
	allowed atomic.Bool
}

func newDeviceEnv(t *testing.T) *deviceEnv {
	spec, _ := helperSpec(t, true)
	e := &deviceEnv{prov: &dockerFake{fakeConsoler: &fakeConsoler{
		fake: &fake{avail: true}, state: engine.StateRunning, spec: spec,
		wl: engine.Workload{ID: deviceBox, Name: "a", Kind: engine.KindContainer, Engine: "docker"},
	}}}
	e.allowed.Store(true)
	e.h = NewDevice(engine.NewRegistry(e.prov), DeviceOptions{
		Info:         func(context.Context) DeviceInfo { return DeviceInfo{Protocol: 1, Name: "pi"} },
		Caller:       func(*http.Request) string { return "panel" },
		Valid:        func(caller string) bool { return caller == "panel" && e.allowed.Load() },
		Host:         &fakeHost{},
		Metrics:      metrics.NewStore(),
		SessionCheck: 20 * time.Millisecond,
	})
	return e
}

func (e *deviceEnv) do(method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

func TestDeviceAnswersWhatThePanelNeeds(t *testing.T) {
	e := newDeviceEnv(t)
	for _, tt := range []struct {
		method, path, body string
		code               int
		want               string
	}{
		{"GET", "/api/device", "", 200, `"name":"pi"`},
		{"GET", "/api/workloads", "", 200, deviceBox},
		{"GET", "/api/metrics?target=host&range=hour", "", 200, "points"},
		{"GET", "/api/workloads/" + deviceBox + "/logs?tail=5", "", 200, "log line"},
		{"GET", "/api/workloads/" + deviceBox + "/details", "", 200, "/srv/a"},
		{"POST", "/api/workloads/" + deviceBox + "/start", "", 204, ""},
		{"POST", "/api/workloads/" + deviceBox + "/stop", "", 204, ""},
		{"POST", "/api/workloads/" + deviceBox + "/restart", "", 204, ""},
		{"DELETE", "/api/workloads/" + deviceBox, "", 204, ""},
		{"POST", "/api/containers", `{"name":"web","image":"nginx"}`, 201, "docker/container/new"},
		{"POST", "/api/compose", `{"project":"shop","yaml":"services: {}"}`, 201, ""},
	} {
		rec := e.do(tt.method, tt.path, tt.body)
		if rec.Code != tt.code || !strings.Contains(rec.Body.String(), tt.want) {
			t.Errorf("%s %s: %d %s", tt.method, tt.path, rec.Code, rec.Body)
		}
	}
	if got := strings.Join(e.prov.calls, ","); got != "start "+deviceBox+",stop "+deviceBox+",restart "+deviceBox+",remove "+deviceBox {
		t.Error(got)
	}
	if got := strings.Join(e.prov.made, ","); got != "web,shop" {
		t.Error(got)
	}
}

func TestDeviceHasNothingElse(t *testing.T) {
	e := newDeviceEnv(t)
	for _, path := range []string{
		"GET /", "GET /index.html", "GET /api/me", "POST /api/login", "POST /api/logout", "GET /api/settings", "PUT /api/settings",
		"GET /api/host/console", "GET /api/update", "POST /api/update", "POST /api/update/restart", "POST /api/machines",
		"GET /api/machines/distros", "POST /api/vms", "GET /api/vms/engines", "GET /api/backups", "POST /api/backups",
		"GET /api/programs", "POST /api/programs/orbstack/install", "GET /api/library", "GET /api/library-folders",
		"GET /api/server", "POST /api/server/restart", "GET /api/first-run", "GET /api/setup",
		"GET /api/workloads/" + deviceBox + "/console-login", "PUT /api/workloads/" + deviceBox + "/console-login",
		"DELETE /api/workloads/" + deviceBox + "/console-login", "PUT /api/workloads/" + deviceBox + "/autostart",
		"GET /api/workloads/" + deviceBox + "/display", "POST /api/workloads/" + deviceBox + "/display-ticket",
		"POST /api/workloads/" + deviceBox + "/eject-iso", "POST /api/workloads/orbstack/container/a/stop",
		"DELETE /api/workloads/docker/machine/a",
		"DELETE /api/workloads/docker/container/a%2Fconsole-login", "GET /api/workloads/docker/container/a%2Fconsole-login/logs",
		"POST /api/workloads/docker/container/a%2Feject-iso/stop",
	} {
		method, url, _ := strings.Cut(path, " ")
		if rec := e.do(method, url, "{}"); rec.Code != 404 && rec.Code != 405 {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	if len(e.prov.calls) != 0 {
		t.Error(e.prov.calls)
	}
}

// A console login saved on the device would be lost at its next start, and then
// the console would be open to everybody who can use the panel.
func TestDeviceRefusesAConsoleLogin(t *testing.T) {
	e := newDeviceEnv(t)
	login := `,"console":{"user":"me","password":"long-password"}}`
	for path, body := range map[string]string{
		"/api/containers": `{"name":"web","image":"nginx"` + login,
		"/api/compose":    `{"project":"shop","yaml":"services: {}"` + login,
	} {
		if rec := e.do("POST", path, body); rec.Code != 400 {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	if len(e.prov.made) != 0 {
		t.Error(e.prov.made)
	}
}

func TestDeviceStreamEndsWithThePairing(t *testing.T) {
	e := newDeviceEnv(t)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Scan()
	if sc.Text() != "event: host" {
		t.Fatal(sc.Text())
	}
	e.allowed.Store(false)
	for sc.Scan() {
	}
	if err := sc.Err(); err != nil {
		t.Error("the stream did not end by itself:", err)
	}
}

func TestDeviceConsoleAsksForNoLoginAndEndsWithThePairing(t *testing.T) {
	e := newDeviceEnv(t)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/workloads/"+deviceBox+"/console",
		&websocket.DialOptions{HTTPHeader: http.Header{"Origin": {srv.URL}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	// The shell gets the first line: nothing has asked for a login before.
	send(t, c, websocket.MessageBinary, "hi\n")
	if out := readUntil(t, c, "ECHO hi"); strings.Contains(out, "login") {
		t.Error(out)
	}
	e.allowed.Store(false)
	for err == nil {
		_, _, err = c.Read(ctx)
	}
	if websocket.CloseStatus(err) != closeLoggedOut {
		t.Error(err)
	}
}
