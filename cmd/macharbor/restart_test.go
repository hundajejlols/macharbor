package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/update"
)

func TestUnderLaunchd(t *testing.T) {
	for _, tc := range []struct {
		name string
		ppid int
		want bool
	}{
		{"com.macharbor.serve", 1, true},
		{"com.macharbor.serve", 500, false}, // started in Node → Shell, which inherits the name
		{"0", 1, false},
		{"", 1, false},
		{"application.com.apple.Terminal.1", 1, false},
	} {
		if got := underLaunchd(tc.name, tc.ppid); got != tc.want {
			t.Errorf("underLaunchd(%q, %d) = %v, want %v", tc.name, tc.ppid, got, tc.want)
		}
	}
}

func TestRestartServer(t *testing.T) {
	t.Setenv("MACHARBOR_TEST_ENV", "kept")
	var path string
	var argv, env []string
	execve := func(p string, a, e []string) error {
		path, argv, env = p, a, e
		return errors.New("exec format error")
	}
	var errw bytes.Buffer
	if code := restartServer("/opt/macharbor", true, execve, &errw); code != 75 || path != "" {
		t.Errorf("under launchd: code %d, exec %q; want 75 and no exec", code, path)
	}
	// A successful exec never returns, so only a failure gets past it.
	if code := restartServer("/opt/macharbor", false, execve, &errw); code != 1 {
		t.Errorf("by hand: code %d, want 1", code)
	}
	if path != "/opt/macharbor" || !slices.Equal(argv, os.Args) || !slices.Contains(env, "MACHARBOR_TEST_ENV=kept") {
		t.Errorf("exec(%q, %q, %d variables)", path, argv, len(env))
	}
	if got := errw.String(); got != "Error: cannot start the new version: exec format error\n" {
		t.Errorf("stderr = %q", got)
	}
}

// servedUpdate is a running server that is offered the release of an
// updateEnv.
type servedUpdate struct {
	*updateEnv
	dir, addr string
	stop      context.CancelFunc
	done      chan int
	client    *http.Client
	csrf      string
}

func serveWithUpdate(t *testing.T, restartDelay time.Duration) *servedUpdate {
	t.Helper()
	s := &servedUpdate{updateEnv: newUpdateEnv(t), dir: t.TempDir(), done: make(chan int, 1)}
	st, err := auth.OpenStore(filepath.Join(s.dir, "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	st.SetCost(4)
	if err := st.SetPassword("admin", "correct-horse-battery"); err != nil {
		t.Fatal(err)
	}
	// A fresh saved check: the server does not ask GitHub.
	b, _ := json.Marshal(map[string]any{"checkedAt": time.Now(), "latest": "v0.2.1"})
	if err := os.WriteFile(filepath.Join(s.dir, "update-check.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	oldVersion, oldRunner := version, newUpdateRunner
	t.Cleanup(func() { version, newUpdateRunner = oldVersion, oldRunner })
	version = "v0.2.0"
	newUpdateRunner = func(ctx context.Context, c *update.Checker, _ string, restart func()) *update.Runner {
		r := update.NewRunner(ctx, c, &update.Installer{Exe: s.exe, Current: "v0.2.0", Base: s.d.base, Key: s.d.key}, restart)
		r.RestartDelay = restartDelay
		return r
	}

	ctx, stop := context.WithCancel(context.Background())
	s.stop = stop
	addrc := make(chan string, 1)
	go func() {
		s.done <- serveCtx(ctx, []string{"--data-dir", s.dir, "--listen", "127.0.0.1:0"}, io.Discard, func(a string) { addrc <- a })
	}()
	select {
	case s.addr = <-addrc:
	case code := <-s.done:
		t.Fatalf("serve exited early: %d", code)
	case <-time.After(10 * time.Second):
		t.Fatal("server did not start")
	}
	t.Cleanup(stop)

	jar, _ := cookiejar.New(nil)
	s.client = &http.Client{Jar: jar, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		MaxConnsPerHost: 1,
	}}
	s.csrf, _ = s.call(t, 200, "POST", "/api/login", `{"username":"admin","password":"correct-horse-battery"}`)["csrf"].(string)
	return s
}

func (s *servedUpdate) call(t *testing.T, wantCode int, method, path, body string) map[string]any {
	t.Helper()
	req, err := http.NewRequest(method, "https://"+s.addr+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", s.csrf)
	resp, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != wantCode {
		t.Fatalf("%s %s = %d %v, want %d", method, path, resp.StatusCode, m, wantCode)
	}
	return m
}

// startUpdate waits for the saved check to be loaded, then starts the update.
func (s *servedUpdate) startUpdate(t *testing.T) {
	t.Helper()
	s.waitFor(t, "available", true)
	s.call(t, 202, "POST", "/api/update", `{"tag":"v0.2.1"}`)
}

// restartUpdate waits until the update is installed, then asks for the restart.
func (s *servedUpdate) restartUpdate(t *testing.T) {
	t.Helper()
	s.waitFor(t, "state", "installed")
	s.call(t, 202, "POST", "/api/update/restart", "")
}

func (s *servedUpdate) waitFor(t *testing.T, field string, want any) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		m := s.call(t, 200, "GET", "/api/update", "")
		if m[field] == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("status = %v, want %s = %v", m, field, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (s *servedUpdate) wantExit(t *testing.T, want int) {
	t.Helper()
	select {
	case code := <-s.done:
		if code != want {
			t.Errorf("exit code %d, want %d", code, want)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("serve did not return")
	}
}

func TestServeUpdatesAndRestarts(t *testing.T) {
	s := serveWithUpdate(t, 100*time.Millisecond)
	s.startUpdate(t)
	s.restartUpdate(t)
	s.wantExit(t, 75)
	s.wantExe(t, "v0.2.1")
	if _, err := os.Stat(filepath.Join(s.dir, "metrics.json")); err != nil {
		t.Errorf("metrics not saved before the restart: %v", err)
	}
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		t.Fatalf("the port is still in use: %v", err)
	}
	ln.Close()
}

func TestServeStopBeatsUpdateRestart(t *testing.T) {
	s := serveWithUpdate(t, time.Hour)
	s.startUpdate(t)
	s.restartUpdate(t)
	s.waitFor(t, "state", "restarting")
	s.stop()
	s.wantExit(t, 0)
}

// Without the second click the old version keeps serving, and a stop is an
// ordinary stop.
func TestServeInstalledUpdateWaits(t *testing.T) {
	s := serveWithUpdate(t, time.Millisecond)
	s.startUpdate(t)
	s.waitFor(t, "state", "installed")
	s.wantExe(t, "v0.2.1")
	select {
	case code := <-s.done:
		t.Fatalf("serve stopped by itself: %d", code)
	case <-time.After(300 * time.Millisecond):
	}
	if m := s.call(t, 200, "GET", "/api/me", ""); m["version"] != "v0.2.0" {
		t.Errorf("serves %v, want v0.2.0", m["version"])
	}
	s.stop()
	s.wantExit(t, 0)
}

func TestServeStopDuringUpdate(t *testing.T) {
	s := serveWithUpdate(t, time.Hour)
	s.stall.Store(true)
	defer close(s.release)
	s.startUpdate(t)
	<-s.stalled
	s.stop()
	s.wantExit(t, 0)
	s.wantExe(t, "v0.2.0")
	ents, err := os.ReadDir(filepath.Dir(s.exe))
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 1 {
		t.Errorf("files left next to the binary: %v", ents)
	}
}
