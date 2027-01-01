package devlink

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"
)

type testDevice struct {
	st   *State
	cert tls.Certificate
	addr string
}

func identity(t *testing.T) tls.Certificate {
	t.Helper()
	c, err := Identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func listen(t *testing.T, conf *tls.Config, h http.Handler) string {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", conf)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h, ErrorLog: log.New(io.Discard, "", 0)}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().String()
}

func newDevice(t *testing.T) *testDevice {
	d := &testDevice{st: OpenState(t.TempDir()), cert: identity(t)}
	hello := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "hello "+Caller(r)) })
	d.addr = listen(t, ServerTLS(d.cert, d.st), Guard(d.st, PrintOf(d.cert.Certificate[0]), hello))
	return d
}

func call(c *http.Client, method, addr, path string) (int, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, method, "https://"+addr+path, nil)
	resp, err := c.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), nil
}

func pair(t *testing.T, d *testDevice, panel tls.Certificate) Print {
	t.Helper()
	code, err := d.st.OpenCode()
	if err != nil {
		t.Fatal(err)
	}
	p, err := Pair(context.Background(), d.addr, panel, code)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPairThenTalk(t *testing.T) {
	d, panel := newDevice(t), identity(t)
	p := pair(t, d, panel)
	if p != PrintOf(d.cert.Certificate[0]) {
		t.Error("another device")
	}
	code, body, err := call(Client(panel, p), "GET", d.addr, "/x")
	if err != nil || code != 200 || body != "hello "+PrintOf(panel.Certificate[0]).String() {
		t.Error(code, body, err)
	}
}

func TestNobodyElseGetsIn(t *testing.T) {
	d, panel, other := newDevice(t), identity(t), identity(t)
	device := PrintOf(d.cert.Certificate[0])
	if _, _, err := call(Client(panel, device), "GET", d.addr, "/x"); err == nil {
		t.Error("answered before the pairing")
	}
	pair(t, d, panel)
	if _, _, err := call(Client(other, device), "GET", d.addr, "/x"); err == nil {
		t.Error("answered another panel")
	}
	// While a code is open another certificate may connect, but only to pair.
	if _, err := d.st.OpenCode(); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "DELETE"} {
		if code, body, err := call(Client(other, device), method, d.addr, "/v1/pair"); err != nil || code != 403 {
			t.Error(method, code, body, err)
		}
	}
	if code, body, err := call(Client(other, device), "GET", d.addr, "/x"); err != nil || code != 403 {
		t.Error(code, body, err)
	}
	if code, _, err := call(Client(panel, device), "GET", d.addr, "/x"); err != nil || code != 200 {
		t.Error("the panel lost its access:", code, err)
	}
	// Without any certificate, and with an older protocol.
	for _, conf := range []*tls.Config{{InsecureSkipVerify: true}, {InsecureSkipVerify: true, MaxVersion: tls.VersionTLS12, Certificates: []tls.Certificate{panel}}} {
		c := &http.Client{Transport: &http.Transport{TLSClientConfig: conf}}
		if _, _, err := call(c, "GET", d.addr, "/x"); err == nil {
			t.Error("answered")
		}
	}
}

func TestPanelRefusesAnotherDevice(t *testing.T) {
	d, fake, panel := newDevice(t), newDevice(t), identity(t)
	p := pair(t, d, panel)
	pair(t, fake, panel)
	if _, _, err := call(Client(panel, p), "GET", fake.addr, "/x"); err == nil {
		t.Error("talked to another device at the same address")
	}
}

func TestPairErrors(t *testing.T) {
	d, panel := newDevice(t), identity(t)
	ctx := context.Background()
	if _, err := Pair(ctx, d.addr, panel, NewCode()); !errors.Is(err, ErrCode) {
		t.Error("no code open:", err)
	}
	if _, err := d.st.OpenCode(); err != nil {
		t.Fatal(err)
	}
	if _, err := Pair(ctx, d.addr, panel, NewCode()); !errors.Is(err, ErrCode) {
		t.Error("wrong code:", err)
	}
	if _, err := Pair(ctx, d.addr, panel, "short"); !errors.Is(err, ErrCode) {
		t.Error("short code:", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	if _, err := Pair(ctx, addr, panel, NewCode()); !errors.Is(err, ErrNoAnswer) {
		t.Error("nothing there:", err)
	}
	plain := &http.Server{Handler: http.NotFoundHandler()}
	ln, _ = net.Listen("tcp", "127.0.0.1:0")
	go plain.Serve(ln)
	defer plain.Close()
	if _, err := Pair(ctx, ln.Addr().String(), panel, NewCode()); !errors.Is(err, ErrNoAnswer) {
		t.Error("something else there:", err)
	}
}

// Somebody between the two passes everything on, with certificates of their own.
func TestSomebodyInTheMiddleFails(t *testing.T) {
	d, panel, middle := newDevice(t), identity(t), identity(t)
	target := &url.URL{Scheme: "https", Host: d.addr}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ErrorLog = log.New(io.Discard, "", 0)
	proxy.Transport = Client(middle, PrintOf(d.cert.Certificate[0])).Transport
	addr := listen(t, &tls.Config{Certificates: []tls.Certificate{middle}, ClientAuth: tls.RequireAnyClientCert}, proxy)
	code, err := d.st.OpenCode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Pair(context.Background(), addr, panel, code); !errors.Is(err, ErrCode) {
		t.Error(err)
	}
	if _, ok, _ := d.st.Panel(); ok {
		t.Error("the device is paired with somebody")
	}
}

// A device that answers "yes" without knowing the code.
func TestPanelChecksTheProofOfTheDevice(t *testing.T) {
	yes := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"proof":"AAAA"}`) })
	addr := listen(t, &tls.Config{Certificates: []tls.Certificate{identity(t)}, ClientAuth: tls.RequireAnyClientCert}, yes)
	if _, err := Pair(context.Background(), addr, identity(t), NewCode()); !errors.Is(err, ErrCode) {
		t.Error(err)
	}
}

func TestUnpairEndsAnOpenConnection(t *testing.T) {
	d, panel := newDevice(t), identity(t)
	c := Client(panel, pair(t, d, panel))
	if code, _, err := call(c, "GET", d.addr, "/x"); err != nil || code != 200 {
		t.Fatal(code, err)
	}
	if code, _, err := call(c, "DELETE", d.addr, "/v1/pair"); err != nil || code != 204 {
		t.Fatal(code, err)
	}
	if code, body, err := call(c, "GET", d.addr, "/x"); err == nil && code == 200 {
		t.Error("the same connection still works", body)
	}
	if _, ok, _ := d.st.Panel(); ok {
		t.Error("still paired")
	}
}

func TestSlowStrangerIsCutOff(t *testing.T) {
	old := bodyTimeout
	bodyTimeout = 100 * time.Millisecond
	defer func() { bodyTimeout = old }()
	d := newDevice(t)
	if _, err := d.st.OpenCode(); err != nil {
		t.Fatal(err)
	}
	conn, err := tls.Dial("tcp", d.addr, &tls.Config{InsecureSkipVerify: true, Certificates: []tls.Certificate{identity(t)}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "POST "+PairPath+" HTTP/1.1\r\nHost: x\r\nContent-Length: 100\r\n\r\n")
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadAll(conn); err != nil {
		t.Error("the connection stays open:", err)
	}
}

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.24": "192.0.2.24:8444", " pi.lan.example ": "pi.lan.example:8444", "192.0.2.24:9000": "192.0.2.24:9000",
		"2001:db8::1": "[2001:db8::1]:8444", "[2001:db8::1]:9000": "[2001:db8::1]:9000", "[2001:db8::1]": "[2001:db8::1]:8444",
	} {
		if got, err := Address(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"fe80::1%en0", "[fe80::1%en0]:8444", "", "https://pi", "pi/x", "pi:0", "pi:99999", "pi:x", "a b", "user@pi", strings.Repeat("a", 300)} {
		if got, err := Address(bad); err == nil {
			t.Errorf("%q: %q", bad, got)
		}
	}
}
