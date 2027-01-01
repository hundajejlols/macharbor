package api

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/hundajejlols/macharbor/internal/devices"
	"github.com/hundajejlols/macharbor/internal/devlink"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

// pairedEnv is a panel with one device; both are real but for the engines.
type pairedEnv struct {
	*tsrv
	dev   *deviceEnv
	st    *devlink.State
	addr  string
	id    string
	tasks *tasklog.Log
	list  *devices.Manager
	odd   atomic.Pointer[http.HandlerFunc] // answers instead of the service when set
}

func newPairedEnv(t *testing.T) *pairedEnv {
	t.Helper()
	e := &pairedEnv{dev: newDeviceEnv(t), st: devlink.OpenState(t.TempDir()), tasks: tasklog.Open("")}
	cert, err := devlink.Identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", devlink.ServerTLS(cert, e.st))
	if err != nil {
		t.Fatal(err)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("X-CSRF-Token") != "" {
			t.Error("the device got the login of the browser")
		}
		if odd := e.odd.Load(); odd != nil && r.URL.Path != "/api/events" && r.URL.Path != "/api/device" {
			(*odd)(w, r)
			return
		}
		e.dev.h.ServeHTTP(w, r)
	})
	srv := &http.Server{Handler: devlink.Guard(e.st, devlink.PrintOf(cert.Certificate[0]), h), ErrorLog: log.New(io.Discard, "", 0)}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	e.addr = ln.Addr().String()
	if e.list, err = devices.Open(t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.list.Close)
	e.tsrv = newTestServerOpts(t, engine.NewRegistry(&fake{avail: true}), func(o *Options) { o.Devices, o.Tasks = e.list, e.tasks })
	return e
}

func (e *pairedEnv) answer(h http.HandlerFunc) { e.odd.Store(&h) }

func (e *pairedEnv) add() {
	e.t.Helper()
	code, err := e.st.OpenCode()
	if err != nil {
		e.t.Fatal(err)
	}
	rec := e.do("POST", "/api/devices", `{"address":"`+e.addr+`","code":"`+code+`"}`)
	if rec.Code != 201 {
		e.t.Fatal(rec.Code, rec.Body)
	}
	e.id = jsonField(e.t, rec.Body.Bytes(), "id")
	for range 300 {
		if d, _ := e.list.Get(e.id); d.Listed != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("no list from the device")
}

func TestDevicesNeedALogin(t *testing.T) {
	e := newPairedEnv(t)
	for _, r := range [][2]string{{"GET", "/api/devices"}, {"POST", "/api/devices"}, {"DELETE", "/api/devices/x"}, {"GET", "/api/devices/x/workloads/" + deviceBox + "/console"}} {
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, httptest.NewRequest(r[0], r[1], nil))
		if rec.Code != 401 {
			t.Error(r, rec.Code)
		}
	}
}

func TestDeviceAddErrorsNameTheField(t *testing.T) {
	e := newPairedEnv(t)
	for _, tt := range []struct{ addr, field, text string }{
		{"!", "address", "for example"},
		{"127.0.0.1:1", "address", "No answer from 127.0.0.1:1"},
		{e.addr, "code", "not accepted"},
	} {
		rec := e.do("POST", "/api/devices", `{"address":"`+tt.addr+`","code":"0000-0000-0000-0000"}`)
		if rec.Code < 400 || jsonField(t, rec.Body.Bytes(), "field") != tt.field || !strings.Contains(rec.Body.String(), tt.text) {
			t.Error(tt.addr, rec.Code, rec.Body)
		}
	}
}

func TestCallsReachTheDevice(t *testing.T) {
	e := newPairedEnv(t)
	e.add()
	base := "/api/devices/" + e.id
	for _, tt := range []struct {
		method, path, body string
		code               int
		want               string
	}{
		{"GET", "/workloads", "", 200, deviceBox},
		{"GET", "/metrics?target=host&range=hour", "", 200, "points"},
		{"GET", "/metrics?target=" + deviceBox + "&range=hour", "", 200, "points"},
		{"GET", "/workloads/" + deviceBox + "/logs?tail=5", "", 200, "log line"},
		{"GET", "/workloads/" + deviceBox + "/details", "", 200, "/srv/a"},
		{"POST", "/workloads/" + deviceBox + "/stop", "", 204, ""},
		{"POST", "/containers", `{"name":"web","image":"nginx"}`, 201, "docker/container/new"},
		{"POST", "/containers", `{"name":"web","image":"nginx","console":{"user":"a","password":"b"}}`, 400, "console logins"},
		{"POST", "/compose", `{"project":"media","yaml":"services: {}"}`, 201, "media"},
		{"DELETE", "/workloads/" + deviceBox, "", 204, ""},

		{"POST", "/workloads/" + deviceBox + "/autostart", "", 404, ""},
		{"GET", "/workloads/orbstack/container/a/logs", "", 404, ""},
		{"GET", "/workloads/docker/container/a%2F..%2Fb/logs", "", 404, ""},
		{"GET", "/workloads/docker/container/%2e%2e/logs", "", 404, ""},
		{"DELETE", "/projects/a%3Fb", "", 404, ""},
		{"POST", "/machines", "{}", 404, ""},
		{"GET", "/device", "", 404, ""},
	} {
		rec := e.do(tt.method, base+tt.path, tt.body)
		if rec.Code != tt.code || !strings.Contains(rec.Body.String(), tt.want) {
			t.Errorf("%s %s: %d %s", tt.method, tt.path, rec.Code, rec.Body)
		}
	}
	if got := strings.Join(e.dev.prov.made, ","); got != "web,media" {
		t.Error(got)
	}
	var log []string
	for _, x := range e.tasks.Since(0).Tasks {
		log = append(log, x.Action+" "+x.Kind+" "+x.Name+" "+x.State+" "+x.User)
	}
	want := "stop container a on pi done admin; create container web on pi done admin; create compose media on pi done admin; delete container a on pi done admin"
	if strings.Join(log, "; ") != want {
		t.Error(strings.Join(log, "; "))
	}
	if rec := e.do("GET", "/api/devices/nope/workloads", ""); rec.Code != 404 {
		t.Error(rec.Code)
	}
}

func TestOddAnswersOfADevice(t *testing.T) {
	e := newPairedEnv(t)
	e.add()
	for name, h := range map[string]http.HandlerFunc{
		"401":      func(w http.ResponseWriter, r *http.Request) { writeErrMsg(w, 401, "log in") },
		"redirect": func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "https://192.0.2.1/", 302) },
		"html": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<script>")
		},
		"cookie": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Set-Cookie", "mh_session=x")
			w.WriteHeader(500)
		},
	} {
		e.answer(h)
		rec := e.do("GET", "/api/devices/"+e.id+"/workloads/"+deviceBox+"/details", "")
		if rec.Code != 502 || !strings.Contains(rec.Body.String(), "does not understand") || rec.Header().Get("Set-Cookie") != "" || rec.Header().Get("Location") != "" {
			t.Error(name, rec.Code, rec.Header(), rec.Body)
		}
	}
}

func TestDeviceGone(t *testing.T) {
	e := newPairedEnv(t)
	e.add()
	if err := e.st.Forget(); err != nil {
		t.Fatal(err)
	}
	rec := e.do("POST", "/api/devices/"+e.id+"/workloads/"+deviceBox+"/stop", "")
	if rec.Code != 502 || !strings.Contains(rec.Body.String(), "pi does not accept this Mac any more") {
		t.Error(rec.Code, rec.Body)
	}
	if l := e.tasks.Since(0).Tasks; len(l) != 1 || l[0].State != tasklog.StateFailed {
		t.Error(l)
	}
	if rec := e.do("DELETE", "/api/devices/"+e.id, ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"told":true`) {
		t.Error(rec.Code, rec.Body)
	}
	if rec := e.do("GET", "/api/devices", ""); strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Error(rec.Body)
	}
}

func TestEventsCarryDevices(t *testing.T) {
	e := newPairedEnv(t)
	e.add()
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/events", nil)
	req.AddCookie(e.cookie)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	seen := map[string]string{}
	for sc, event := bufio.NewScanner(resp.Body), ""; (seen["devices"] == "" || seen["device-hosts"] == "") && sc.Scan(); {
		if v, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
			event = v
		} else if v, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
			seen[event] = v
		}
	}
	var list []devices.State
	if err := json.Unmarshal([]byte(seen["devices"]), &list); err != nil || len(list) != 1 || list[0].Name != "pi" || len(list[0].Workloads) != 1 {
		t.Error(err, seen["devices"])
	}
	if !strings.Contains(seen["device-hosts"], e.id) {
		t.Error(seen["device-hosts"])
	}
}

func TestConsoleOfADevice(t *testing.T) {
	e := newPairedEnv(t)
	e.add()
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	h := http.Header{"Origin": {srv.URL}, "Cookie": {e.cookie.String()}}
	dial := func() *websocket.Conn {
		c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/devices/"+e.id+"/workloads/"+deviceBox+"/console", &websocket.DialOptions{HTTPHeader: h})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := dial()
	defer c.CloseNow()
	send(t, c, websocket.MessageText, `{"type":"resize","cols":101,"rows":33}`)
	readUntil(t, c, "a on pi login: ")
	send(t, c, websocket.MessageBinary, testUser+"\r")
	readUntil(t, c, "Password: ")
	send(t, c, websocket.MessageBinary, testPass+"\r")
	send(t, c, websocket.MessageBinary, "size\n")
	readUntil(t, c, "SIZE 101 33")
	// The shell ends with its own words.
	c2 := dial()
	defer c2.CloseNow()
	readUntil(t, c2, "a on pi login: ")
	send(t, c2, websocket.MessageBinary, testUser+"\r"+testPass+"\r"+"exit 0\n")
	for {
		if _, _, err := c2.Read(ctx); err != nil {
			if !strings.Contains(err.Error(), "Shell exited") {
				t.Error(err)
			}
			break
		}
	}
	// Unpairing ends it.
	e.dev.allowed.Store(false)
	for {
		if _, _, err := c.Read(ctx); err != nil {
			if websocket.CloseStatus(err) != websocket.StatusNormalClosure {
				t.Error(err)
			}
			return
		}
	}
}

func TestSlowDeviceIsNotCalledDead(t *testing.T) {
	old := deviceExtra
	deviceExtra = 300*time.Millisecond - defaultActionTimeout
	defer func() { deviceExtra = old }()
	e := newPairedEnv(t)
	e.add()
	e.answer(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	rec := e.do("POST", "/api/devices/"+e.id+"/workloads/"+deviceBox+"/stop", "")
	if rec.Code != http.StatusGatewayTimeout || !strings.Contains(rec.Body.String(), "has not finished in time") {
		t.Fatal(rec.Code, rec.Body)
	}
}

// macOS refuses a program without the permission for the local network at once,
// with this error. A device that is off gives a timeout.
func TestBlockedByMacOS(t *testing.T) {
	err := devices.Explain(&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.EHOSTUNREACH)})
	for _, address := range []string{"", "192.0.2.24"} {
		var a answer
		if !errors.As(deviceError(err, "pi", address), &a) || !strings.Contains(a.msg, "Local Network") {
			t.Errorf("%q: %+v", address, a)
		}
	}
	if a := deviceError(devices.Explain(os.ErrDeadlineExceeded), "pi", "192.0.2.24").(answer); !strings.Contains(a.msg, "No answer") {
		t.Error(a.msg)
	}
}
