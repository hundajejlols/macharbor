package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"path/filepath"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/autostart"
	"github.com/hundajejlols/macharbor/internal/config"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestListenFallsBack(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	if _, err := listen(taken.Addr().String(), ""); err == nil {
		t.Fatal("opened a port that is in use")
	}
	ln, err := listen(taken.Addr().String(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	if checkPort(taken.Addr().(*net.TCPAddr).Port) == nil {
		t.Fatal("checkPort allows a port that is in use")
	}
}

// serveSaved runs serve without --listen, so the saved port counts.
func serveSaved(t *testing.T, dir string) *setupRun {
	t.Helper()
	r := &setupRun{t: t, dir: dir, addrs: make(chan string, 3), done: make(chan int, 1)}
	ctx, stop := context.WithCancel(context.Background())
	r.stop = stop
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		r.done <- serveCtx(ctx, []string{"--data-dir", dir, "--no-update-check"}, &r.out, func(a string) { r.addrs <- a })
	}()
	t.Cleanup(func() { stop(); <-ended })
	jar, _ := cookiejar.New(nil)
	r.client = &http.Client{Jar: jar, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DisableKeepAlives: true}}
	return r
}

func shownCert(t *testing.T, addr string) []byte {
	t.Helper()
	c, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.ConnectionState().PeerCertificates[0].Raw
}

func TestServeMovesRenewsAndEnds(t *testing.T) {
	oldHost, oldRead, oldRemove := panelHost, readAgent, removeAgent
	removed := 0
	panelHost = "127.0.0.1"
	readAgent = func([]string) (autostart.State, error) { return autostart.On, nil }
	removeAgent = func([]string) error { removed++; return nil }
	t.Cleanup(func() { panelHost, readAgent, removeAgent = oldHost, oldRead, oldRemove })

	dir := t.TempDir()
	st, err := auth.OpenStore(filepath.Join(dir, "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	st.SetCost(4)
	if err := st.SetPassword("admin", "correct-horse-battery"); err != nil {
		t.Fatal(err)
	}
	first, second := freePort(t), freePort(t)
	if err := config.SaveSettings(filepath.Join(dir, "settings.json"), config.Settings{Port: first}); err != nil {
		t.Fatal(err)
	}

	r := serveSaved(t, dir)
	addr := r.addr()
	if addr != fmt.Sprintf("127.0.0.1:%d", first) {
		t.Fatalf("listens on %s, want port %d", addr, first)
	}
	base := "https://" + addr
	want := func(code int, method, path, body string) {
		t.Helper()
		if got := r.send(method, base+path, "", body); got != code {
			t.Fatalf("%s %s: %d, want %d", method, path, got, code)
		}
	}
	want(200, "POST", "/api/login", account)
	before := shownCert(t, addr)
	want(204, "POST", "/api/settings/certificate", "")
	if bytes.Equal(before, shownCert(t, addr)) {
		t.Fatal("still the old certificate")
	}
	want(202, "POST", "/api/settings/port", fmt.Sprintf(`{"port":%d}`, second))
	if code := r.exit(); code != exitUpdateRestart {
		t.Fatalf("exit code %d, want a restart", code)
	}

	r = serveSaved(t, dir)
	addr = r.addr()
	if addr != fmt.Sprintf("127.0.0.1:%d", second) {
		t.Fatalf("listens on %s, want port %d", addr, second)
	}
	base = "https://" + addr
	want(200, "POST", "/api/login", account)
	want(202, "POST", "/api/settings/remove", "")
	select {
	case code := <-r.done:
		if code != 0 || removed != 1 {
			t.Fatalf("exit code %d, agent removed %d times", code, removed)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("still runs")
	}
}
