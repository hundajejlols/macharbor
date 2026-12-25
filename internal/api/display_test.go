package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/hundajejlols/macharbor/internal/engine"
)

const displayID = "tart/vm/mhbtest-vm"
const displayOtherID = "tart/vm/mhbtest-other"
const displayTestPass = "mhbtest-vnc-pass-1"

// fakeDisplayer is a race-safe fake VM provider implementing engine.Displayer.
type fakeDisplayer struct {
	*fake
	mu    sync.Mutex
	state engine.State
	spec  engine.DisplaySpec
	err   error
}

func (f *fakeDisplayer) Name() string { return "tart" }

func (f *fakeDisplayer) Status(context.Context) engine.EngineStatus {
	return engine.EngineStatus{Engine: "tart", Available: true}
}

func (f *fakeDisplayer) List(context.Context) ([]engine.Workload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return []engine.Workload{
		{
			ID:         displayID,
			Name:       "mhbtest-vm",
			Kind:       engine.KindVM,
			Engine:     "tart",
			State:      f.state,
			HasDisplay: f.state == engine.StateRunning,
		},
		{
			ID:         displayOtherID,
			Name:       "mhbtest-other",
			Kind:       engine.KindVM,
			Engine:     "tart",
			State:      engine.StateRunning,
			HasDisplay: true,
		},
	}, nil
}

func (f *fakeDisplayer) Display(_ context.Context, id string) (engine.DisplaySpec, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return engine.DisplaySpec{}, f.err
	}
	if id != displayID && id != displayOtherID {
		return engine.DisplaySpec{}, engine.ErrNotFound
	}
	return f.spec, nil
}

func (f *fakeDisplayer) setState(st engine.State) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state = st
}

// startFakeVNC starts a loopback TCP server simulating an RFB handshake + echo.
// If onConn is non-nil it runs per accepted connection instead of default echo.
func startFakeVNC(t *testing.T, onConn func(net.Conn)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var conns []net.Conn
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		for _, c := range conns {
			c.Close()
		}
		mu.Unlock()
		wg.Wait()
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
			wg.Add(1)
			go func(conn net.Conn) {
				defer wg.Done()
				defer conn.Close()
				if onConn != nil {
					onConn(conn)
					return
				}
				if _, err := conn.Write([]byte("RFB 003.008\n")); err != nil {
					return
				}
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	return ln.Addr().String()
}

type displayEnv struct {
	t        *testing.T
	ts       *tsrv
	srv      *httptest.Server
	prov     *fakeDisplayer
	displays *Consoles
	cancel   context.CancelFunc
}

func newDisplayEnv(t *testing.T, vncAddr string, mod func(*Options)) *displayEnv {
	t.Helper()
	prov := &fakeDisplayer{
		fake:  &fake{avail: true},
		state: engine.StateRunning,
		spec: engine.DisplaySpec{
			Addr:     vncAddr,
			Password: displayTestPass,
		},
	}
	return newDisplayEnvProvider(t, prov, mod)
}

func newDisplayEnvProvider(t *testing.T, p engine.Provider, mod func(*Options)) *displayEnv {
	t.Helper()
	displays := NewConsoles()
	ts := newTestServerOpts(t, engine.NewRegistry(p), func(o *Options) {
		o.Displays = displays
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
		displays.Wait(10 * time.Second)
		srv.Close()
	})
	fd, _ := p.(*fakeDisplayer)
	return &displayEnv{t: t, ts: ts, srv: srv, prov: fd, displays: displays, cancel: cancel}
}

func (e *displayEnv) host() string { return strings.TrimPrefix(e.srv.URL, "http://") }

func (e *displayEnv) header(origin string) http.Header {
	h := http.Header{}
	h.Set("Cookie", cookieName+"="+e.ts.cookie.Value)
	if origin != "" {
		h.Set("Origin", origin)
	}
	return h
}

func (e *displayEnv) requestTicket(id string) (string, string, *httptest.ResponseRecorder) {
	e.t.Helper()
	rec := e.ts.do("POST", "/api/workloads/"+id+"/display-ticket", "")
	if rec.Code != http.StatusOK {
		return "", "", rec
	}
	var resp struct {
		Ticket   string `json:"ticket"`
		Password string `json:"password"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		e.t.Fatalf("decode ticket response: %v (%s)", err, rec.Body.String())
	}
	return resp.Ticket, resp.Password, rec
}

func (e *displayEnv) dialDisplay(id, ticket string, h http.Header, subprotocols []string) (*websocket.Conn, *http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	u := "ws://" + e.host() + "/api/workloads/" + id + "/display"
	if ticket != "" {
		u += "?ticket=" + url.QueryEscape(ticket)
	}
	return websocket.Dial(ctx, u, &websocket.DialOptions{
		HTTPHeader:   h,
		Subprotocols: subprotocols,
	})
}

func readBinaryExact(t *testing.T, c *websocket.Conn, want []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var buf bytes.Buffer
	for buf.Len() < len(want) {
		typ, data, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("read waiting for %q (got %q): %v", want, buf.Bytes(), err)
		}
		if typ != websocket.MessageBinary {
			t.Fatalf("frame type = %v, want binary", typ)
		}
		buf.Write(data)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Fatalf("got %q, want %q", buf.Bytes(), want)
	}
}

func TestDisplayTicketAndWebSocketRelay(t *testing.T) {
	vncAddr := startFakeVNC(t, nil)
	e := newDisplayEnv(t, vncAddr, nil)

	ticket, pass, rec := e.requestTicket(displayID)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST display-ticket = %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if ticket == "" {
		t.Fatal("empty ticket")
	}
	if pass != displayTestPass {
		t.Fatalf("password = %q, want %q", pass, displayTestPass)
	}

	c, _, err := e.dialDisplay(displayID, ticket, e.header("http://"+e.host()), []string{"binary"})
	if err != nil {
		t.Fatalf("dialDisplay: %v", err)
	}
	defer c.CloseNow()
	if c.Subprotocol() != "binary" {
		t.Fatalf("subprotocol = %q, want binary", c.Subprotocol())
	}

	readBinaryExact(t, c, []byte("RFB 003.008\n"))

	payload := []byte{0x00, 0x01, 0x02, 0xfe, 0xff, 'R', 'F', 'B'}
	send(t, c, websocket.MessageBinary, string(payload))
	readBinaryExact(t, c, payload)

	// Reusing the same ticket must fail with 401 or 403.
	_, resp, err := e.dialDisplay(displayID, ticket, e.header("http://"+e.host()), []string{"binary"})
	if err == nil {
		t.Fatal("ticket reuse succeeded")
	}
	if resp == nil || (resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden) {
		t.Fatalf("reuse status = %v, want 401/403 (%v)", resp, err)
	}
}

func TestDisplayRejectsCrossOriginAndWrongSession(t *testing.T) {
	vncAddr := startFakeVNC(t, nil)
	e := newDisplayEnv(t, vncAddr, nil)

	ticket, _, rec := e.requestTicket(displayID)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST display-ticket = %d", rec.Code)
	}

	// Cross-origin rejected with 403.
	_, resp, err := e.dialDisplay(displayID, ticket, e.header("http://evil.example"), []string{"binary"})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin = %v (%v), want 403", resp, err)
	}

	// Missing Origin rejected with 403.
	_, resp, err = e.dialDisplay(displayID, ticket, e.header(""), []string{"binary"})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("missing origin = %v (%v), want 403", resp, err)
	}

	// Session B cannot consume Session A's ticket.
	recB := e.ts.login(testUser, testPass, "192.0.2.2:1234")
	if recB.Code != http.StatusOK {
		t.Fatalf("second login = %d", recB.Code)
	}
	var cookieB *http.Cookie
	for _, c := range recB.Result().Cookies() {
		if c.Name == cookieName {
			cookieB = c
		}
	}
	if cookieB == nil {
		t.Fatal("missing session B cookie")
	}
	hB := http.Header{}
	hB.Set("Cookie", cookieName+"="+cookieB.Value)
	hB.Set("Origin", "http://"+e.host())
	_, resp, err = e.dialDisplay(displayID, ticket, hB, []string{"binary"})
	if err == nil || resp == nil || (resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden) {
		t.Fatalf("wrong session = %v (%v), want 401/403", resp, err)
	}

	// Session A cannot consume ticket on a different workload ID.
	_, resp, err = e.dialDisplay(displayOtherID, ticket, e.header("http://"+e.host()), []string{"binary"})
	if err == nil || resp == nil || (resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden) {
		t.Fatalf("wrong workload = %v (%v), want 401/403", resp, err)
	}

	// Session A's ticket was not burned by rejected attempts and still works once.
	c, _, err := e.dialDisplay(displayID, ticket, e.header("http://"+e.host()), []string{"binary"})
	if err != nil {
		t.Fatalf("valid session dial failed after rejected probes: %v", err)
	}
	defer c.CloseNow()
	readBinaryExact(t, c, []byte("RFB 003.008\n"))
}

func TestDisplayRejectsNonLoopbackTarget(t *testing.T) {
	badAddrs := []string{
		"192.0.2.10:5900",
		"0.0.0.0:5900",
		"localhost:5900",
		"[2001:db8::1]:5900",
		"127.0.0.1",
		"127.0.0.1:0",
		"127.0.0.1:99999",
		"",
	}
	for _, addr := range badAddrs {
		t.Run(addr, func(t *testing.T) {
			e := newDisplayEnv(t, addr, nil)
			_, _, rec := e.requestTicket(displayID)
			if rec.Code != http.StatusBadGateway && rec.Code != http.StatusInternalServerError {
				t.Fatalf("addr %q: status = %d %s, want 500/502", addr, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestDisplayStoppedWorkloadReturns409(t *testing.T) {
	vncAddr := startFakeVNC(t, nil)
	e := newDisplayEnv(t, vncAddr, nil)
	e.prov.setState(engine.StateStopped)

	_, _, rec := e.requestTicket(displayID)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d %s, want 409", rec.Code, rec.Body.String())
	}
}

func TestDisplayEnforcesDisplayMax(t *testing.T) {
	vncAddr := startFakeVNC(t, nil)
	e := newDisplayEnv(t, vncAddr, func(o *Options) { o.DisplayMax = 2 })

	openOne := func() *websocket.Conn {
		t.Helper()
		ticket, _, rec := e.requestTicket(displayID)
		if rec.Code != http.StatusOK {
			t.Fatalf("ticket = %d %s", rec.Code, rec.Body.String())
		}
		c, _, err := e.dialDisplay(displayID, ticket, e.header("http://"+e.host()), []string{"binary"})
		if err != nil {
			t.Fatalf("dialDisplay: %v", err)
		}
		t.Cleanup(func() { c.CloseNow() })
		readBinaryExact(t, c, []byte("RFB 003.008\n"))
		return c
	}

	c1 := openOne()
	c2 := openOne()

	// 3rd connection exceeds DisplayMax=2 and must close with closeTooMany (4002).
	ticket3, _, rec := e.requestTicket(displayID)
	if rec.Code != http.StatusOK {
		t.Fatalf("ticket3 = %d %s", rec.Code, rec.Body.String())
	}
	c3, _, err := e.dialDisplay(displayID, ticket3, e.header("http://"+e.host()), []string{"binary"})
	if err != nil {
		t.Fatalf("dial 3rd: %v", err)
	}
	defer c3.CloseNow()
	wantClose(t, c3, closeTooMany, "Too many open displays")

	// Closing one display frees a slot for a new connection.
	_ = c1.Close(websocket.StatusNormalClosure, "")
	_ = c2.Close(websocket.StatusNormalClosure, "")
	if !e.displays.Wait(5 * time.Second) {
		t.Fatal("displays still counted after close")
	}
	c4 := openOne()
	send(t, c4, websocket.MessageBinary, "ok")
	readBinaryExact(t, c4, []byte("ok"))
}

func TestDisplayUnsupportedEngineReturns501(t *testing.T) {
	// Engine not implementing engine.Displayer.
	f := &fake{avail: true, ws: []engine.Workload{{ID: consoleID, State: engine.StateRunning}}}
	e := newDisplayEnvProvider(t, f, nil)
	_, _, rec := e.requestTicket(consoleID)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("non-Displayer status = %d %s, want 501", rec.Code, rec.Body.String())
	}

	// Engine implementing engine.Displayer returning ErrUnsupported.
	vncAddr := startFakeVNC(t, nil)
	e2 := newDisplayEnv(t, vncAddr, nil)
	e2.prov.err = engine.ErrUnsupported
	_, _, rec2 := e2.requestTicket(displayID)
	if rec2.Code != http.StatusNotImplemented {
		t.Fatalf("ErrUnsupported status = %d %s, want 501", rec2.Code, rec2.Body.String())
	}
}

func TestDisplayAuthCSRFUpgradeAndQueryValidation(t *testing.T) {
	vncAddr := startFakeVNC(t, nil)
	e := newDisplayEnv(t, vncAddr, nil)

	// Unauthenticated POST display-ticket -> 401.
	req := httptest.NewRequest("POST", "/api/workloads/"+displayID+"/display-ticket", nil)
	rec := httptest.NewRecorder()
	e.ts.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth POST = %d, want 401", rec.Code)
	}

	// Missing CSRF on POST display-ticket -> 403.
	req = httptest.NewRequest("POST", "/api/workloads/"+displayID+"/display-ticket", nil)
	req.AddCookie(e.ts.cookie)
	rec = httptest.NewRecorder()
	e.ts.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("no CSRF POST = %d, want 403", rec.Code)
	}

	ticket, _, rec := e.requestTicket(displayID)
	if rec.Code != http.StatusOK {
		t.Fatalf("ticket = %d", rec.Code)
	}

	// Password in query string must be rejected with 400 and never burn ticket.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx,
		"ws://"+e.host()+"/api/workloads/"+displayID+"/display?ticket="+url.QueryEscape(ticket)+"&password=nope",
		&websocket.DialOptions{HTTPHeader: e.header("http://" + e.host())})
	if err == nil || resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("password query = %v (%v), want 400", resp, err)
	}

	// Non-WebSocket GET returns 426 and does not burn ticket.
	httpReq, _ := http.NewRequest("GET", e.srv.URL+"/api/workloads/"+displayID+"/display?ticket="+url.QueryEscape(ticket), nil)
	httpReq.Header = e.header("http://" + e.host())
	httpResp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		t.Fatal(err)
	}
	httpResp.Body.Close()
	if httpResp.StatusCode != http.StatusUpgradeRequired {
		t.Fatalf("non-ws GET = %d, want 426", httpResp.StatusCode)
	}

	// Missing ticket returns 403.
	_, resp, err = e.dialDisplay(displayID, "", e.header("http://"+e.host()), nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("missing ticket = %v (%v), want 403", resp, err)
	}

	// Unauthenticated GET display -> 401.
	hNoAuth := http.Header{"Origin": {"http://" + e.host()}}
	_, resp, err = e.dialDisplay(displayID, ticket, hNoAuth, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth GET = %v (%v), want 401", resp, err)
	}
}

func TestDisplayTicketExpiry(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	store := newDisplayTicketStore(displayTicketTTL, func() time.Time { return now })

	tok, err := store.issue("sess-a", displayID, "127.0.0.1:5900")
	if err != nil || tok == "" {
		t.Fatalf("issue: %q %v", tok, err)
	}
	now = now.Add(displayTicketTTL + time.Second)
	if _, ok := store.consume(tok, "sess-a", displayID); ok {
		t.Fatal("expired ticket was accepted")
	}
}

func TestDisplayIdleLogoutShutdownAndAudit(t *testing.T) {
	t.Run("idle", func(t *testing.T) {
		vncAddr := startFakeVNC(t, nil)
		e := newDisplayEnv(t, vncAddr, func(o *Options) { o.ConsoleIdle = 200 * time.Millisecond })
		ticket, _, _ := e.requestTicket(displayID)
		c, _, err := e.dialDisplay(displayID, ticket, e.header("http://"+e.host()), []string{"binary"})
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseNow()
		readBinaryExact(t, c, []byte("RFB 003.008\n"))
		wantClose(t, c, closeIdle, "Idle timeout")
	})

	t.Run("logout", func(t *testing.T) {
		vncAddr := startFakeVNC(t, nil)
		e := newDisplayEnv(t, vncAddr, func(o *Options) { o.SessionCheck = 50 * time.Millisecond })
		ticket, _, _ := e.requestTicket(displayID)
		c, _, err := e.dialDisplay(displayID, ticket, e.header("http://"+e.host()), []string{"binary"})
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseNow()
		readBinaryExact(t, c, []byte("RFB 003.008\n"))
		if rec := e.ts.do("POST", "/api/logout", ""); rec.Code != http.StatusNoContent {
			t.Fatal(rec.Code)
		}
		wantClose(t, c, closeLoggedOut, "Logged out")
	})

	t.Run("shutdown and audit redaction", func(t *testing.T) {
		h := &recordHandler{}
		old := slog.Default()
		slog.SetDefault(slog.New(h))
		t.Cleanup(func() { slog.SetDefault(old) })

		vncAddr := startFakeVNC(t, nil)
		e := newDisplayEnv(t, vncAddr, nil)
		ticket, _, _ := e.requestTicket(displayID)
		c, _, err := e.dialDisplay(displayID, ticket, e.header("http://"+e.host()), []string{"binary"})
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseNow()
		readBinaryExact(t, c, []byte("RFB 003.008\n"))
		send(t, c, websocket.MessageBinary, "SECRET_FRAME_PAYLOAD")
		readBinaryExact(t, c, []byte("SECRET_FRAME_PAYLOAD"))

		e.cancel()
		wantClose(t, c, websocket.StatusGoingAway, "Server shutting down")
		if !e.displays.Wait(5 * time.Second) {
			t.Fatal("display still counted after shutdown")
		}

		for _, msg := range []string{"display opened", "display closed"} {
			r := h.find(msg)
			if r == nil {
				t.Fatalf("missing %q log record", msg)
			}
			if r["user"] != testUser || r["workload"] != displayID || r["remote"] != "127.0.0.1" {
				t.Fatalf("%s: %v", msg, r)
			}
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, r := range h.recs {
			s := fmt.Sprint(r)
			if strings.Contains(s, displayTestPass) || strings.Contains(s, ticket) || strings.Contains(s, "SECRET_FRAME_PAYLOAD") {
				t.Fatalf("audit record leaked secret/payload: %v", r)
			}
		}
	})
}

func TestDisplayBackendDisconnect(t *testing.T) {
	t.Run("running", func(t *testing.T) {
		vncAddr := startFakeVNC(t, func(c net.Conn) {
			_, _ = c.Write([]byte("RFB 003.008\n"))
			// Close immediately after banner.
		})
		e := newDisplayEnv(t, vncAddr, nil)
		ticket, _, _ := e.requestTicket(displayID)
		c, _, err := e.dialDisplay(displayID, ticket, e.header("http://"+e.host()), []string{"binary"})
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseNow()
		wantClose(t, c, websocket.StatusNormalClosure, "Display disconnected")
	})

	t.Run("stopped", func(t *testing.T) {
		proceed := make(chan struct{})
		vncAddr := startFakeVNC(t, func(c net.Conn) {
			_, _ = c.Write([]byte("RFB 003.008\n"))
			<-proceed
		})
		e := newDisplayEnv(t, vncAddr, nil)
		ticket, _, _ := e.requestTicket(displayID)
		c, _, err := e.dialDisplay(displayID, ticket, e.header("http://"+e.host()), []string{"binary"})
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseNow()
		readBinaryExact(t, c, []byte("RFB 003.008\n"))
		e.prov.setState(engine.StateStopped)
		close(proceed)
		wantClose(t, c, closeStopped, "Object stopped")
	})
}

func TestDisplayShutdownWaitsForTeardown(t *testing.T) {
	h := &recordHandler{}
	old := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(old) })

	vncClosed := make(chan struct{})
	vncAddr := startFakeVNC(t, func(c net.Conn) {
		defer close(vncClosed)
		_, _ = c.Write([]byte("RFB 003.008\n"))
		_, _ = io.Copy(io.Discard, c)
	})
	e := newDisplayEnv(t, vncAddr, nil)
	ticket, _, rec := e.requestTicket(displayID)
	if rec.Code != http.StatusOK {
		t.Fatalf("ticket = %d", rec.Code)
	}
	c, _, err := e.dialDisplay(displayID, ticket, e.header("http://"+e.host()), []string{"binary"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	readBinaryExact(t, c, []byte("RFB 003.008\n"))

	// Trigger shutdown while the client has not yet answered the close frame.
	e.cancel()
	if e.displays.Wait(100 * time.Millisecond) {
		t.Fatal("Displays.Wait returned before WebSocket close handshake finished")
	}

	// Completing the close handshake allows teardown and Displays.release to finish.
	wantClose(t, c, websocket.StatusGoingAway, "Server shutting down")
	if !e.displays.Wait(5 * time.Second) {
		t.Fatal("Displays.Wait did not finish after close handshake")
	}
	select {
	case <-vncClosed:
	case <-time.After(time.Second):
		t.Fatal("VNC TCP connection was not closed during teardown")
	}
	if closed := h.find("display closed"); closed == nil || closed["reason"] != "Server shutting down" {
		t.Fatalf("display closed audit record = %v", closed)
	}
}
