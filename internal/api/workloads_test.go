package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/vmid"
)

type fake struct {
	avail   bool
	ws      []engine.Workload
	err     error
	calls   []string
	logTail int
	creator bool
}

func (f *fake) Name() string { return "orbstack" }
func (f *fake) Status(context.Context) engine.EngineStatus {
	return engine.EngineStatus{Engine: "orbstack", Available: f.avail, Reason: "r"}
}
func (f *fake) List(context.Context) ([]engine.Workload, error) { return f.ws, f.err }
func (f *fake) rec(op, id string) error                         { f.calls = append(f.calls, op+" "+id); return f.err }
func (f *fake) Start(_ context.Context, id string) error        { return f.rec("start", id) }
func (f *fake) Stop(_ context.Context, id string) error         { return f.rec("stop", id) }
func (f *fake) Restart(_ context.Context, id string) error      { return f.rec("restart", id) }
func (f *fake) Remove(_ context.Context, id string) error       { return f.rec("remove", id) }
func (f *fake) Logs(_ context.Context, id string, tail int) ([]byte, error) {
	f.logTail = tail
	if f.err != nil {
		return nil, f.err
	}
	return []byte("log line"), nil
}

func do(t *testing.T, f *fake, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return newTestServer(t, engine.NewRegistry(f)).do(method, path, body)
}

func errText(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var m map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return m["error"]
}

func TestListWorkloadsIncludesEngineStatus(t *testing.T) {
	rec := do(t, &fake{avail: false}, "GET", "/api/workloads", "")
	if rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	var raw map[string]json.RawMessage
	json.Unmarshal(rec.Body.Bytes(), &raw)
	if string(raw["workloads"]) != "[]" {
		t.Fatalf("workloads = %s", raw["workloads"])
	}
	var p Payload
	json.Unmarshal(rec.Body.Bytes(), &p)
	if len(p.Engines) != 1 || p.Engines[0].Available {
		t.Fatal(p.Engines)
	}
}

func TestListEnginesEmptyArray(t *testing.T) {
	rec := newTestServer(t, engine.NewRegistry()).do("GET", "/api/engines", "")
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatal(rec.Body.String())
	}
}

func TestWorkloadsJSONFieldNames(t *testing.T) {
	f := &fake{avail: true, ws: []engine.Workload{{ID: "orbstack/container/a", Name: "a", HasStats: true}}}
	rec := do(t, f, "GET", "/api/workloads", "")
	body := rec.Body.String()
	if !strings.Contains(body, `"composeProject"`) || !strings.Contains(body, `"cpuPercent"`) || !strings.Contains(body, `"hasStats":true`) {
		t.Fatal(body)
	}
}

func TestListErrorMapping(t *testing.T) {
	rec := do(t, &fake{avail: true, err: &execx.ExitError{Code: 1, Stderr: "boom"}}, "GET", "/api/workloads", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Could not fetch the list: boom") ||
		!strings.Contains(rec.Body.String(), `"available":false`) {
		t.Fatal(rec.Code, rec.Body.String())
	}
}

func TestStopRoutesToProvider(t *testing.T) {
	f := &fake{}
	rec := do(t, f, "POST", "/api/workloads/orbstack/container/abc/stop", "")
	if rec.Code != 204 || len(f.calls) != 1 || f.calls[0] != "stop orbstack/container/abc" {
		t.Fatal(rec.Code, f.calls)
	}
}

func TestRemoveAndRestart(t *testing.T) {
	f := &fake{}
	if rec := do(t, f, "DELETE", "/api/workloads/orbstack/container/abc", ""); rec.Code != 204 {
		t.Fatal(rec.Code)
	}
	if rec := do(t, f, "POST", "/api/workloads/orbstack/container/abc/restart", ""); rec.Code != 204 {
		t.Fatal(rec.Code)
	}
	if f.calls[0] != "remove orbstack/container/abc" || f.calls[1] != "restart orbstack/container/abc" {
		t.Fatal(f.calls)
	}
}

func TestUnknownWorkload404(t *testing.T) {
	for _, p := range []string{
		"/api/workloads/nope/container/abc/stop",
		"/api/workloads/orbstack/container/stop",
		"/api/workloads/orbstack/container/abc/def/stop",
	} {
		rec := do(t, &fake{}, "POST", p, "")
		if rec.Code != 404 {
			t.Fatalf("%s: %d", p, rec.Code)
		}
	}
	rec := do(t, &fake{}, "DELETE", "/api/workloads/orbstack/container", "")
	if rec.Code != 404 || errText(t, rec) == "" {
		t.Fatal(rec.Code)
	}
}

func TestExecErrorIs502WithStderr(t *testing.T) {
	f := &fake{err: &execx.ExitError{Code: 1, Stderr: "boom"}}
	rec := do(t, f, "POST", "/api/workloads/orbstack/container/abc/start", "")
	if rec.Code != 502 || !strings.Contains(errText(t, rec), "boom") {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatal(ct)
	}
}

func TestErrorMessagesAreEnglish(t *testing.T) {
	cases := []struct {
		err  error
		code int
		msg  string
	}{
		{engine.Invalid("name is required"), 400, "Invalid data: name is required"},
		{fmt.Errorf("wrap: %w", engine.Invalid("bad value")), 400, "Invalid data: bad value"},
		{engine.ErrInvalid, 400, "Invalid data"},
		{fmt.Errorf("%w: %q", engine.ErrNotFound, "orbstack/container/secret-id"), 404, "Object not found"},
		{engine.ErrUnsupported, 501, "Operation not supported"},
	}
	for _, c := range cases {
		rec := do(t, &fake{err: c.err}, "POST", "/api/workloads/orbstack/container/a/stop", "")
		if rec.Code != c.code || errText(t, rec) != c.msg {
			t.Errorf("%v: %d %q, want %d %q", c.err, rec.Code, errText(t, rec), c.code, c.msg)
		}
	}
}

func TestStatusMapping(t *testing.T) {
	cases := map[string]int{"invalid": 400, "nf": 404, "unsup": 501, "other": 500}
	errs := map[string]error{
		"invalid": engine.ErrInvalid, "nf": engine.ErrNotFound,
		"unsup": engine.ErrUnsupported, "other": context.DeadlineExceeded,
	}
	for k, want := range cases {
		rec := do(t, &fake{err: errs[k]}, "POST", "/api/workloads/orbstack/container/a/stop", "")
		if rec.Code != want {
			t.Fatalf("%s: %d", k, rec.Code)
		}
		if k == "other" && errText(t, rec) != "Internal error" {
			t.Fatal(errText(t, rec))
		}
	}
}

func TestLogsUnsupported501(t *testing.T) {
	rec := do(t, &fake{err: engine.ErrUnsupported}, "GET", "/api/workloads/orbstack/machine/m/logs", "")
	if rec.Code != 501 {
		t.Fatal(rec.Code)
	}
}

func TestLogsTail(t *testing.T) {
	f := &fake{}
	rec := do(t, f, "GET", "/api/workloads/orbstack/container/a/logs", "")
	if rec.Code != 200 || f.logTail != 200 || rec.Body.String() != "log line" ||
		!strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatal(rec.Code, f.logTail, rec.Header())
	}
	do(t, f, "GET", "/api/workloads/orbstack/container/a/logs?tail=5000", "")
	if f.logTail != 5000 {
		t.Fatal(f.logTail)
	}
	for _, q := range []string{"0", "5001", "abc", "-1", ""} {
		if q == "" {
			continue
		}
		rec := do(t, &fake{}, "GET", "/api/workloads/orbstack/container/a/logs?tail="+q, "")
		if rec.Code != 400 {
			t.Fatalf("tail=%s: %d", q, rec.Code)
		}
	}
}

type creatorFake struct {
	fake
	spec    engine.ContainerSpec
	project string
	yaml    string
	distro  string
	mname   string
	muser   string
	mpass   string
	creates int
}

func (c *creatorFake) CreateContainer(_ context.Context, s engine.ContainerSpec) (string, error) {
	c.spec = s
	c.creates++
	return "orbstack/container/new", c.err
}
func (c *creatorFake) CreateCompose(_ context.Context, p string, y []byte) error {
	c.project, c.yaml = p, string(y)
	c.creates++
	return c.err
}
func (c *creatorFake) CreateMachine(_ context.Context, d, n, u, p string) error {
	c.distro, c.mname, c.muser, c.mpass = d, n, u, p
	c.creates++
	return c.err
}
func (c *creatorFake) Distros() []string { return []string{"ubuntu", "debian"} }

func doC(t *testing.T, c *creatorFake, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return newTestServer(t, engine.NewRegistry(c)).do(method, path, body)
}

func TestCreateContainer(t *testing.T) {
	c := &creatorFake{}
	rec := doC(t, c, "POST", "/api/containers", `{"name":"jf","image":"jellyfin","ports":["8096:8096"]}`)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"id":"orbstack/container/new"`) || c.spec.Image != "jellyfin" {
		t.Fatal(rec.Code, rec.Body.String())
	}
}

func TestCreateBodyValidation(t *testing.T) {
	c := &creatorFake{}
	for _, b := range []string{`{bad`, `{"name":"a","bogus":1}`} {
		if rec := doC(t, c, "POST", "/api/containers", b); rec.Code != 400 {
			t.Fatalf("%s: %d", b, rec.Code)
		}
	}
	big := `{"name":"` + strings.Repeat("a", 2<<20) + `"}`
	if rec := doC(t, c, "POST", "/api/containers", big); rec.Code != 400 && rec.Code != 413 {
		t.Fatal(rec.Code)
	}
}

func TestCreateComposeMachineDistros(t *testing.T) {
	c := &creatorFake{}
	if rec := doC(t, c, "POST", "/api/compose", `{"project":"p","yaml":"services: {}"}`); rec.Code != 201 || c.project != "p" || c.yaml != "services: {}" {
		t.Fatal(rec.Code)
	}
	if rec := doC(t, c, "POST", "/api/machines", `{"distro":"ubuntu","name":"m"}`); rec.Code != 201 || c.distro != "ubuntu" || c.mname != "m" {
		t.Fatal(rec.Code)
	}
	rec := doC(t, c, "GET", "/api/machines/distros", "")
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `["ubuntu","debian"]` {
		t.Fatal(rec.Body.String())
	}
}

func TestCreateWithoutCreator503(t *testing.T) {
	for _, p := range []string{"/api/containers", "/api/compose", "/api/machines"} {
		rec := do(t, &fake{}, "POST", p, `{}`)
		if rec.Code != 503 || errText(t, rec) != "No engine that can create objects" {
			t.Fatalf("%s: %d", p, rec.Code)
		}
	}
	if rec := do(t, &fake{}, "GET", "/api/machines/distros", ""); rec.Code != 503 {
		t.Fatal(rec.Code)
	}
}

type ctxFake struct {
	creatorFake
	deadlines map[string]time.Time
}

func (c *ctxFake) note(op string, ctx context.Context) {
	if c.deadlines == nil {
		c.deadlines = map[string]time.Time{}
	}
	if d, ok := ctx.Deadline(); ok {
		c.deadlines[op] = d
	}
}
func (c *ctxFake) CreateContainer(ctx context.Context, s engine.ContainerSpec) (string, error) {
	c.note("container", ctx)
	return "orbstack/container/new", nil
}
func (c *ctxFake) CreateCompose(ctx context.Context, p string, y []byte) error {
	c.note("compose", ctx)
	return nil
}
func (c *ctxFake) CreateMachine(ctx context.Context, d, n, _, _ string) error {
	c.note("machine", ctx)
	return nil
}
func (c *ctxFake) Start(ctx context.Context, id string) error   { c.note("start", ctx); return nil }
func (c *ctxFake) Stop(ctx context.Context, id string) error    { c.note("stop", ctx); return nil }
func (c *ctxFake) Restart(ctx context.Context, id string) error { c.note("restart", ctx); return nil }
func (c *ctxFake) Remove(ctx context.Context, id string) error  { c.note("remove", ctx); return nil }
func (c *ctxFake) Logs(ctx context.Context, id string, tail int) ([]byte, error) {
	c.note("logs", ctx)
	return []byte("x"), nil
}

func TestCreateContextAllowsLongOps(t *testing.T) {
	c := &ctxFake{}
	s := newTestServer(t, engine.NewRegistry(c))
	s.do("POST", "/api/containers", `{"name":"a","image":"b"}`)
	s.do("POST", "/api/compose", `{"project":"p","yaml":"x"}`)
	s.do("POST", "/api/machines", `{"distro":"ubuntu","name":"m"}`)
	for _, op := range []string{"container", "compose", "machine"} {
		d, ok := c.deadlines[op]
		if !ok || time.Until(d) < 14*time.Minute {
			t.Fatalf("%s: deadline %v ok=%v, want >= 14m", op, time.Until(d), ok)
		}
	}
}

func TestActionContextBounded(t *testing.T) {
	c := &ctxFake{}
	s := newTestServer(t, engine.NewRegistry(c))
	s.do("POST", "/api/workloads/orbstack/container/a/start", "")
	s.do("POST", "/api/workloads/orbstack/container/a/stop", "")
	s.do("POST", "/api/workloads/orbstack/container/a/restart", "")
	s.do("DELETE", "/api/workloads/orbstack/container/a", "")
	s.do("GET", "/api/workloads/orbstack/container/a/logs", "")
	for _, op := range []string{"start", "stop", "restart", "remove", "logs"} {
		d, ok := c.deadlines[op]
		if !ok || time.Until(d) > 2*time.Minute || time.Until(d) < time.Minute {
			t.Fatalf("%s: deadline %v ok=%v, want ~2m", op, time.Until(d), ok)
		}
	}
}

func TestWorkloadsJSONIncludesVMID(t *testing.T) {
	f := &fake{avail: true, ws: []engine.Workload{
		{ID: "orbstack/container/abc", Name: "web", Kind: engine.KindContainer, Engine: "orbstack"},
	}}
	reg := engine.NewRegistry(f)
	reg.SetVMIDs(vmid.NewMemory())

	rec := newTestServer(t, reg).do("GET", "/api/workloads", "")
	if rec.Code != 200 {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"vmid":100`) {
		t.Fatalf("body = %s, want \"vmid\":100", rec.Body.String())
	}
}

func TestRemoveDeletesVMID(t *testing.T) {
	f := &fake{avail: true, ws: []engine.Workload{
		{ID: "orbstack/container/abc", Name: "web", Kind: engine.KindContainer, Engine: "orbstack"},
	}}
	vmids := vmid.NewMemory()
	reg := engine.NewRegistry(f)
	reg.SetVMIDs(vmids)

	if _, _, err := reg.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	key := vmid.Key("orbstack", engine.KindContainer, "web")
	if id, ok := vmids.Lookup(key); !ok || id != 100 {
		t.Fatalf("pre-delete Lookup(%q) = (%d, %v), want (100, true)", key, id, ok)
	}

	srv := newTestServerOpts(t, reg, func(o *Options) {
		o.VMIDs = vmids
	})
	rec := srv.do("DELETE", "/api/workloads/orbstack/container/abc", "")
	if rec.Code != 204 {
		t.Fatalf("DELETE status = %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := vmids.Lookup(key); ok {
		t.Fatalf("Lookup(%q) = true after DELETE, want false", key)
	}
}
