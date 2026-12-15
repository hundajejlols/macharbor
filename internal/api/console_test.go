package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/bcrypt"

	"github.com/hundajejlols/macharbor/internal/consolelogin"
	"github.com/hundajejlols/macharbor/internal/engine"
)

const consoleID = "orbstack/container/a"

// fakeConsoler is the fake provider with a console and a race-safe List.
type fakeConsoler struct {
	*fake
	mu    sync.Mutex
	state engine.State
	spec  engine.ConsoleSpec
	// wl is the listed workload (State comes from state); zero means the
	// container "a" with ID consoleID.
	wl engine.Workload
}

func (f *fakeConsoler) List(context.Context) ([]engine.Workload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := f.wl
	if w.ID == "" {
		w = engine.Workload{ID: consoleID, Name: "a", Kind: engine.KindContainer}
	}
	w.State = f.state
	return []engine.Workload{w}, nil
}

func (f *fakeConsoler) setState(st engine.State) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state = st
}

func (f *fakeConsoler) Console(id string) (engine.ConsoleSpec, error) {
	if !validID(id) {
		return engine.ConsoleSpec{}, engine.ErrNotFound
	}
	return f.spec, nil
}

// consoleEnv is a logged-in server behind a real listener.
type consoleEnv struct {
	t        *testing.T
	ts       *tsrv
	srv      *httptest.Server
	prov     *fakeConsoler
	consoles *Consoles
	cleaned  <-chan string
	cancel   context.CancelFunc // cancels the server's base context
	logins   *consolelogin.Store
}

func newConsoleEnv(t *testing.T, marker bool, mod func(*Options)) *consoleEnv {
	t.Helper()
	spec, cleaned := helperSpec(t, marker)
	prov := &fakeConsoler{fake: &fake{avail: true}, state: engine.StateRunning, spec: spec}
	return newConsoleEnvProvider(t, prov, cleaned, mod)
}

func newConsoleEnvProvider(t *testing.T, p engine.Provider, cleaned <-chan string, mod func(*Options)) *consoleEnv {
	t.Helper()
	consoles := NewConsoles()
	logins := consolelogin.NewMemory()
	logins.SetCost(bcrypt.MinCost)
	ts := newTestServerOpts(t, engine.NewRegistry(p), func(o *Options) {
		o.Consoles = consoles
		o.ConsoleLogins = logins
		o.ConsoleLoginFailDelay = time.Millisecond
		if mod != nil {
			mod(o)
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	srv := httptest.NewUnstartedServer(ts.h)
	srv.Config.BaseContext = func(net.Listener) context.Context { return ctx }
	srv.Start()
	t.Cleanup(func() {
		cancel()
		consoles.Wait(10 * time.Second)
		srv.Close()
	})
	fc, _ := p.(*fakeConsoler)
	return &consoleEnv{t: t, ts: ts, srv: srv, prov: fc, consoles: consoles, cleaned: cleaned, cancel: cancel, logins: logins}
}

func (e *consoleEnv) host() string { return strings.TrimPrefix(e.srv.URL, "http://") }

func (e *consoleEnv) header(origin string) http.Header {
	h := http.Header{}
	h.Set("Cookie", cookieName+"="+e.ts.cookie.Value)
	if origin != "" {
		h.Set("Origin", origin)
	}
	return h
}

func (e *consoleEnv) dialPath(id string, h http.Header, client *http.Client) (*websocket.Conn, *http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return websocket.Dial(ctx, "ws://"+e.host()+"/api/workloads/"+id+"/console",
		&websocket.DialOptions{HTTPHeader: h, HTTPClient: client})
}

// dial opens a console on consoleID and logs in with the panel account (the
// default fake workload has no console login).
func (e *consoleEnv) dial() *websocket.Conn {
	e.t.Helper()
	c := e.dialRaw(consoleID)
	newTermReader(e.t, c).login("a", testUser, testPass)
	return c
}

// dialRaw opens a console on id without logging in.
func (e *consoleEnv) dialRaw(id string) *websocket.Conn {
	e.t.Helper()
	c, _, err := e.dialPath(id, e.header("http://"+e.host()), nil)
	if err != nil {
		e.t.Fatal(err)
	}
	c.SetReadLimit(1 << 20)
	e.t.Cleanup(func() { c.CloseNow() })
	return c
}

func send(t *testing.T, c *websocket.Conn, typ websocket.MessageType, s string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Write(ctx, typ, []byte(s)); err != nil {
		t.Fatal(err)
	}
}

// readUntil reads binary frames until the accumulated output contains want.
func readUntil(t *testing.T, c *websocket.Conn, want string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out bytes.Buffer
	for !strings.Contains(out.String(), want) {
		typ, data, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("waiting for %q (got %q): %v", want, out.String(), err)
		}
		if typ != websocket.MessageBinary {
			t.Fatalf("frame type %v", typ)
		}
		if bytes.Contains(data, []byte(engine.PIDMarkerPrefix)) {
			t.Fatalf("frame contains the PID marker: %q", data)
		}
		out.Write(data)
	}
	return out.String()
}

// readClose reads until the server closes and returns the close status.
func readClose(t *testing.T, c *websocket.Conn, timeout time.Duration) (websocket.StatusCode, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	for {
		_, _, err := c.Read(ctx)
		if err == nil {
			continue
		}
		var ce websocket.CloseError
		if !errors.As(err, &ce) {
			t.Fatalf("expected a close frame: %v", err)
		}
		return ce.Code, ce.Reason
	}
}

func wantClose(t *testing.T, c *websocket.Conn, code websocket.StatusCode, reason string) {
	t.Helper()
	gotCode, gotReason := readClose(t, c, 10*time.Second)
	if gotCode != code || gotReason != reason {
		t.Fatalf("close = %d %q, want %d %q", gotCode, gotReason, code, reason)
	}
}

func wantStatus(t *testing.T, e *consoleEnv, id string, h http.Header, code int) {
	t.Helper()
	_, resp, err := e.dialPath(id, h, nil)
	if err == nil {
		t.Fatal("dial succeeded")
	}
	if resp == nil || resp.StatusCode != code {
		t.Fatalf("resp = %v, want %d (%v)", resp, code, err)
	}
}

func TestConsoleNoSession(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	h := http.Header{}
	h.Set("Origin", "http://"+e.host())
	wantStatus(t, e, consoleID, h, 401)
}

func TestConsoleBadOrigin(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	wantStatus(t, e, consoleID, e.header("http://evil.example"), 403)
}

func TestConsoleMissingOrigin(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	wantStatus(t, e, consoleID, e.header(""), 403)
}

func TestConsoleUnknownID(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	wantStatus(t, e, "orbstack/container/nope", e.header("http://"+e.host()), 404)
}

func TestConsoleMalformedID(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	for _, id := range []string{"orbstack", "orbstack/container/a/b", "other/container/a"} {
		wantStatus(t, e, id, e.header("http://"+e.host()), 404)
	}
}

func TestConsoleStopped(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	e.prov.setState(engine.StateStopped)
	wantStatus(t, e, consoleID, e.header("http://"+e.host()), 409)
}

func TestConsoleUnsupportedEngine(t *testing.T) {
	f := &fake{avail: true, ws: []engine.Workload{{ID: consoleID, State: engine.StateRunning}}}
	e := newConsoleEnvProvider(t, f, nil, nil)
	wantStatus(t, e, consoleID, e.header("http://"+e.host()), 501)
}

func TestConsoleNotWebSocket(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/workloads/"+consoleID+"/console", nil)
	req.Header = e.header("http://" + e.host())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 426 {
		t.Fatal(resp.StatusCode)
	}
}

func TestConsoleLogsRouteStillWorks(t *testing.T) {
	rec := do(t, &fake{}, "GET", "/api/workloads/"+consoleID+"/logs", "")
	if rec.Code != 200 || rec.Body.String() != "log line" {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if rec := do(t, &fake{}, "GET", "/api/workloads/"+consoleID+"/other", ""); rec.Code != 404 {
		t.Fatal(rec.Code)
	}
}

func TestConsoleEcho(t *testing.T) {
	e := newConsoleEnv(t, true, nil)
	c := e.dial()
	send(t, c, websocket.MessageBinary, "hi\n")
	readUntil(t, c, "ECHO hi")
}

func TestConsoleResize(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	c := e.dial()
	send(t, c, websocket.MessageText, `{"type":"resize","cols":100,"rows":30}`)
	send(t, c, websocket.MessageText, `{"type":"resize","cols":0,"rows":30}`)    // ignored
	send(t, c, websocket.MessageText, `{"type":"resize","cols":1001,"rows":30}`) // ignored
	send(t, c, websocket.MessageText, `not json`)                                // ignored
	send(t, c, websocket.MessageBinary, "size\n")
	readUntil(t, c, "SIZE 100 30")
}

func TestConsoleLargeInput(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	c := e.dial()
	path := filepath.Join(t.TempDir(), "raw.bin")
	send(t, c, websocket.MessageBinary, "raw "+path+"\n")
	readUntil(t, c, "RAW ok")

	const frame = 32 << 10
	var data []byte
	data = append(data, bytes.Repeat([]byte("a"), frame-1)...)
	data = append(data, "€"...) // 3 bytes split across the first frame boundary
	for len(data) < 200<<10 {
		data = append(data, "Grüße, ñandú, 日本語 🙂 \x00\x03\x1b[A\r\n"...)
	}
	for off := 0; off < len(data); off += frame {
		send(t, c, websocket.MessageBinary, string(data[off:min(off+frame, len(data))]))
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, _ := os.ReadFile(path)
		if len(got) >= len(data) {
			if !bytes.Equal(got, data) {
				t.Fatalf("file differs: %d bytes, want %d", len(got), len(data))
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("file has %d of %d bytes", len(got), len(data))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestConsoleShellExit(t *testing.T) {
	for _, tc := range []struct {
		n      int
		reason string
	}{{0, "Shell exited"}, {2, "Shell exited (status 2)"}} {
		e := newConsoleEnv(t, false, nil)
		c := e.dial()
		send(t, c, websocket.MessageBinary, "exit "+strconv.Itoa(tc.n)+"\n")
		wantClose(t, c, websocket.StatusNormalClosure, tc.reason)
	}
}

func TestConsoleObjectStopped(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	c := e.dial()
	e.prov.setState(engine.StateStopped)
	send(t, c, websocket.MessageBinary, "exit 137\n")
	wantClose(t, c, 4004, "Object stopped")
}

func TestConsoleIdle(t *testing.T) {
	e := newConsoleEnv(t, false, func(o *Options) { o.ConsoleIdle = 200 * time.Millisecond })
	c := e.dial()
	wantClose(t, c, 4000, "Idle timeout")
}

func TestConsoleLogoutCloses(t *testing.T) {
	e := newConsoleEnv(t, false, func(o *Options) { o.SessionCheck = 50 * time.Millisecond })
	c := e.dial()
	send(t, c, websocket.MessageBinary, "hi\n")
	readUntil(t, c, "ECHO hi")
	if rec := e.ts.do("POST", "/api/logout", ""); rec.Code != 204 {
		t.Fatal(rec.Code)
	}
	code, reason := readClose(t, c, time.Second)
	if code != 4001 || reason != "Logged out" {
		t.Fatal(code, reason)
	}
}

func TestConsoleCap(t *testing.T) {
	e := newConsoleEnv(t, false, func(o *Options) { o.ConsoleMax = 1 })
	c1 := e.dial()
	send(t, c1, websocket.MessageBinary, "hi\n")
	readUntil(t, c1, "ECHO hi")
	c2 := e.dialRaw(consoleID)
	wantClose(t, c2, 4002, "Too many open consoles")
}

func TestConsoleCapReleasedAfterClose(t *testing.T) {
	e := newConsoleEnv(t, false, func(o *Options) { o.ConsoleMax = 1 })
	c1 := e.dial()
	send(t, c1, websocket.MessageBinary, "hi\n")
	readUntil(t, c1, "ECHO hi")
	c1.Close(websocket.StatusNormalClosure, "")
	if !e.consoles.Wait(5 * time.Second) {
		t.Fatal("console still counted")
	}
	c2 := e.dial()
	send(t, c2, websocket.MessageBinary, "again\n")
	readUntil(t, c2, "ECHO again")
}

func TestConsoleAbruptDisconnectCleansUp(t *testing.T) {
	e := newConsoleEnv(t, true, nil)
	var mu sync.Mutex
	var raw net.Conn
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
			mu.Lock()
			raw = c
			mu.Unlock()
			return c, err
		},
	}}
	c, _, err := e.dialPath(consoleID, e.header("http://"+e.host()), client)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	newTermReader(t, c).login("a", testUser, testPass)
	pidPath := filepath.Join(t.TempDir(), "pid")
	send(t, c, websocket.MessageBinary, "pidfile "+pidPath+"\n")
	readUntil(t, c, "PIDFILE ok")
	b, err := os.ReadFile(pidPath)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(string(b))

	mu.Lock()
	raw.Close() // no close frame
	mu.Unlock()

	deadline := time.Now().Add(3 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("helper %d still alive", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case got := <-e.cleaned:
		if got != strconv.Itoa(pid) {
			t.Fatalf("cleanup pid %q, want %d", got, pid)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cleanup not called")
	}
	if !e.consoles.Wait(3 * time.Second) {
		t.Fatal("console still counted")
	}
}

func TestConsoleShutdown(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	c := e.dial()
	send(t, c, websocket.MessageBinary, "hi\n")
	readUntil(t, c, "ECHO hi")
	e.cancel()
	wantClose(t, c, websocket.StatusGoingAway, "Server shutting down")
	if !e.consoles.Wait(8 * time.Second) {
		t.Fatal("console still counted")
	}
}

// recordHandler collects slog records as flat text.
type recordHandler struct {
	mu   sync.Mutex
	recs []map[string]string
}

func (h *recordHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *recordHandler) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h *recordHandler) WithGroup(string) slog.Handler            { return h }
func (h *recordHandler) Handle(_ context.Context, r slog.Record) error {
	m := map[string]string{"msg": r.Message}
	r.Attrs(func(a slog.Attr) bool {
		m[a.Key] = a.Value.String()
		return true
	})
	h.mu.Lock()
	h.recs = append(h.recs, m)
	h.mu.Unlock()
	return nil
}

func (h *recordHandler) find(msg string) map[string]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range h.recs {
		if r["msg"] == msg {
			return r
		}
	}
	return nil
}

func TestConsoleAudit(t *testing.T) {
	h := &recordHandler{}
	old := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(old) })

	e := newConsoleEnv(t, false, nil)
	c := e.dial()
	send(t, c, websocket.MessageBinary, "hi\n")
	readUntil(t, c, "ECHO hi")
	send(t, c, websocket.MessageBinary, "exit 0\n")
	wantClose(t, c, websocket.StatusNormalClosure, "Shell exited")

	deadline := time.Now().Add(10 * time.Second)
	for h.find("console closed") == nil {
		if time.Now().After(deadline) {
			t.Fatal("no console closed record")
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, msg := range []string{"console opened", "console closed"} {
		r := h.find(msg)
		if r == nil {
			t.Fatalf("no %q record", msg)
		}
		if r["user"] != testUser || r["workload"] != consoleID || r["remote"] != "127.0.0.1" {
			t.Fatalf("%s: %v", msg, r)
		}
	}
	if got := h.find("console opened")["login"]; got != "panel" {
		t.Fatalf("console opened login = %q, want panel", got)
	}
	closed := h.find("console closed")
	if closed["duration"] == "" || closed["reason"] != "Shell exited" {
		t.Fatalf("closed: %v", closed)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range h.recs {
		if strings.Contains(fmt.Sprint(r), "ECHO") || strings.Contains(fmt.Sprint(r), "hi\n") {
			t.Fatalf("record leaks console data: %v", r)
		}
	}
}

// Shutdown waits for the consoles and then exits, so the audit record must be
// written before the console stops counting as open, even when the client never
// answers the close frame.
func TestConsoleAuditBeforeRelease(t *testing.T) {
	h := &recordHandler{}
	old := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(old) })

	e := newConsoleEnv(t, false, nil)
	c := e.dial()
	send(t, c, websocket.MessageBinary, "hi\n")
	readUntil(t, c, "ECHO hi")
	e.cancel() // the client reads nothing more
	if !e.consoles.Wait(8 * time.Second) {
		t.Fatal("console still counted")
	}
	closed := h.find("console closed")
	if closed == nil {
		t.Fatal("no console closed record when the console was released")
	}
	if closed["reason"] != "Server shutting down" {
		t.Fatalf("closed: %v", closed)
	}
}

func TestCloseForExit(t *testing.T) {
	for _, tc := range []struct {
		code    int
		running bool
		want    websocket.StatusCode
		reason  string
	}{
		{0, true, 1000, "Shell exited"},
		{2, true, 1000, "Shell exited (status 2)"},
		{0, false, 4004, "Object stopped"},
	} {
		c, r := closeForExit(tc.code, tc.running)
		if c != tc.want || r != tc.reason {
			t.Errorf("closeForExit(%d, %v) = %d %q", tc.code, tc.running, c, r)
		}
	}
}

func TestStartFailedReason(t *testing.T) {
	r := startFailedReason(errors.New(strings.Repeat("é", 200)))
	if len(r) > 123 || !strings.HasPrefix(r, "Could not start the shell: ") || !strings.HasSuffix(r, "é") {
		t.Fatalf("%d %q", len(r), r)
	}
}

func TestConsoleStartFails(t *testing.T) {
	prov := &fakeConsoler{fake: &fake{avail: true}, state: engine.StateRunning,
		spec: engine.ConsoleSpec{Argv: []string{"/nonexistent/console-cli"}}}
	e := newConsoleEnvProvider(t, prov, nil, nil)
	c := e.dial()
	code, reason := readClose(t, c, 5*time.Second)
	if code != 4003 || !strings.HasPrefix(reason, "Could not start the shell: ") {
		t.Fatal(code, reason)
	}
	if !e.consoles.Wait(time.Second) {
		t.Fatal("console still counted")
	}
}
