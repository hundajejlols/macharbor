package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/devlink"
	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/netx"
)

func command(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := run(context.Background(), args, &out, &out, nil)
	return code, out.String()
}

// start runs the service until the test ends, and returns its address and a
// function that stops it.
func start(t *testing.T, dir string) (addr string, stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	up, done := make(chan string, 1), make(chan int, 1)
	var out bytes.Buffer
	go func() {
		done <- run(ctx, []string{"run", "--data-dir", dir, "--listen", "127.0.0.1:0"}, &out, &out, func(a string) { up <- a })
	}()
	stopped := false
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case code := <-done:
			if code != 0 {
				t.Errorf("exit %d: %s", code, out.String())
			}
		case <-time.After(10 * time.Second):
			t.Error("does not stop")
		}
	}
	t.Cleanup(stop)
	select {
	case addr = <-up:
	case code := <-done:
		done <- code
		t.Fatalf("exit %d: %s", code, out.String())
	}
	return addr, stop
}

var codeRe = regexp.MustCompile(`[0-9A-Z]{4}(-[0-9A-Z]{4}){3}`)

func TestPairWithTheServiceAndStop(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	addr, stop := start(t, dir)
	exit, out := command(t, "pair", "--data-dir", dir)
	_, port, _ := strings.Cut(addr, ":")
	if exit != 0 || !strings.Contains(out, "10 minutes") || !strings.Contains(out, "Address") || strings.Contains(out, "does not run") {
		t.Fatal(exit, out)
	}
	panel, err := devlink.Identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	device, err := devlink.Pair(context.Background(), addr, panel, codeRe.FindString(out))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := devlink.Client(panel, device).Get("https://" + addr + "/api/device")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"protocol":1`) {
		t.Error(resp.StatusCode, string(body))
	}
	if len(addresses()) > 0 && !strings.Contains(out, ":"+port) {
		t.Error("the port is not the usual one, and nobody says so:", out)
	}
	if _, out := command(t, "status", "--data-dir", dir); !strings.Contains(out, "Paired with a panel") {
		t.Error(out)
	}
	stop()
	if _, err := os.Stat(filepath.Join(dir, "metrics.json")); err != nil {
		t.Error("the history was not saved:", err)
	}
	if exit, out := command(t, "pair", "--data-dir", dir); exit != 0 || !strings.Contains(out, "does not run") {
		t.Error("nobody can use this code now:", exit, out)
	}
	if exit, out := command(t, "unpair", "--data-dir", dir); exit != 0 || !strings.Contains(out, "Containers keep running") {
		t.Error(exit, out)
	}
	if _, out := command(t, "status", "--data-dir", dir); !strings.Contains(out, "Not paired") {
		t.Error(out)
	}
}

func TestCommandsWithoutTheService(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "none")
	for _, name := range []string{"pair", "unpair", "status"} {
		if exit, out := command(t, name, "--data-dir", dir); exit != 1 || !strings.Contains(out, "has not run yet") {
			t.Error(name, exit, out)
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("a command made the folder of the service")
	}
}

type fakeListener struct{ conns chan net.Conn }

func (l fakeListener) Accept() (net.Conn, error) {
	c, ok := <-l.conns
	if !ok {
		return nil, net.ErrClosed
	}
	return c, nil
}
func (fakeListener) Close() error   { return nil }
func (fakeListener) Addr() net.Addr { return nil }

type fakeConn struct {
	net.Conn
	from   string
	closed chan struct{}
}

func (c fakeConn) Close() error {
	select {
	case <-c.closed:
	default:
		close(c.closed)
	}
	return nil
}
func (c fakeConn) RemoteAddr() net.Addr { a, _ := net.ResolveTCPAddr("tcp", c.from); return a }

func TestListenerDropsStrangersAndCrowds(t *testing.T) {
	in := fakeListener{make(chan net.Conn, 20)}
	add := func(from string) fakeConn {
		c := fakeConn{from: from, closed: make(chan struct{})}
		in.conns <- c
		return c
	}
	l := &localListener{Listener: in, allowed: func(a string) bool { return netx.IsLocalPeer(a, nil) }, perHost: 2}
	outside, tailscale := add("192.0.2.1:1"), add("100.64.0.1:1")
	add("10.0.0.1:1")
	first, _ := l.Accept()
	<-outside.closed
	<-tailscale.closed
	add("10.0.0.1:2")
	l.Accept()
	third := add("10.0.0.1:3")
	add("10.0.0.2:1")
	if c, _ := l.Accept(); c.RemoteAddr().String() != "10.0.0.2:1" {
		t.Error("another computer has to wait:", c.RemoteAddr())
	}
	<-third.closed
	first.Close()
	first.Close() // counted once
	add("10.0.0.1:4")
	if c, _ := l.Accept(); c.RemoteAddr().String() != "10.0.0.1:4" {
		t.Error(c.RemoteAddr())
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"x"}, {"pair", "extra"}, {"run", "--nope"}} {
		if exit, out := command(t, args...); exit != 2 || !strings.Contains(out, "usage") && !strings.Contains(out, "Usage") {
			t.Error(args, exit, out)
		}
	}
	if exit, out := command(t, "version"); exit != 0 || out != "macharbor-agent dev\n" {
		t.Error(exit, out)
	}
}

func TestDamagedPairingStopsTheStart(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "panel.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if exit, out := command(t, "run", "--data-dir", dir, "--listen", "127.0.0.1:0"); exit != 1 || !strings.Contains(out, "panel.json") {
		t.Error(exit, out)
	}
}

func TestSystemName(t *testing.T) {
	for in, want := range map[string]string{
		"NAME=Debian\nPRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\nID=debian\n": "Debian GNU/Linux 13 (trixie)",
		"PRETTY_NAME='Some Linux'\n": "Some Linux",
		"ID=x\n":                     "Linux",
		"":                           "Linux",
	} {
		if got := systemName([]byte(in), false); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	if got := systemName([]byte("PRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\n"), true); got != "DietPi, Debian GNU/Linux 13 (trixie)" {
		t.Error(got)
	}
}

// DietPi installs Docker without Compose.
func TestComposeIsThere(t *testing.T) {
	f := execx.NewFake()
	f.Set("docker compose version", nil, &execx.ExitError{Code: 1, Stderr: "docker: unknown command: docker compose"})
	if hasCompose(context.Background(), f, "docker") {
		t.Error("missing, but found")
	}
	f.Set("docker compose version", []byte("Docker Compose version v5\n"), nil)
	if !hasCompose(context.Background(), f, "docker") {
		t.Error("not found")
	}
}

func TestMemoryIsMeasured(t *testing.T) {
	const call = "docker info --format {{.MemoryLimit}}"
	for out, want := range map[string]bool{"true\n": true, "false\n": false} {
		f := execx.NewFake()
		f.Set(call, []byte(out), nil)
		if got := memoryMeasured(context.Background(), f, "docker"); got != want {
			t.Error(out, got)
		}
	}
}
