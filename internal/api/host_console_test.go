package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/hundajejlols/macharbor/internal/engine"
)

func TestResolveHostShell(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "mysh")
	if err := os.WriteFile(good, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	nonExec := filepath.Join(dir, "noexec")
	if err := os.WriteFile(nonExec, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	fb := filepath.Join(dir, "fallback")
	if err := os.WriteFile(fb, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		env       string
		fallbacks []string
		want      string
		wantErr   bool
	}{
		{"valid env", good, []string{fb}, good, false},
		{"empty env uses fallback", "", []string{fb}, fb, false},
		{"relative env ignored", "zsh", []string{fb}, fb, false},
		{"directory ignored", dir, []string{fb}, fb, false},
		{"non-executable ignored", nonExec, []string{fb}, fb, false},
		{"missing env uses fallback", filepath.Join(dir, "nope"), []string{fb}, fb, false},
		{"none usable errors", "", []string{filepath.Join(dir, "nope"), dir, nonExec}, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveHostShell(tc.env, tc.fallbacks)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("got %q, want error", got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got (%q, %v), want (%q, nil)", got, err, tc.want)
			}
		})
	}
}

func TestDefaultHostShell(t *testing.T) {
	dir := t.TempDir()
	fakeShell := filepath.Join(dir, "zsh")
	if err := os.WriteFile(fakeShell, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("SHELL", fakeShell)

	spec, err := defaultHostShell()
	if err != nil {
		t.Fatalf("defaultHostShell: %v", err)
	}
	if len(spec.Argv) != 2 || spec.Argv[0] != fakeShell || spec.Argv[1] != "-l" {
		t.Fatalf("Argv = %v, want [%s -l]", spec.Argv, fakeShell)
	}
	if spec.Dir != dir {
		t.Fatalf("Dir = %q, want %q", spec.Dir, dir)
	}

	// Invalid SHELL falls back and sets SHELL in Env.
	t.Setenv("SHELL", dir)
	spec, err = defaultHostShell()
	if err != nil {
		t.Fatalf("defaultHostShell fallback: %v", err)
	}
	if len(spec.Argv) != 2 || spec.Argv[1] != "-l" || !filepath.IsAbs(spec.Argv[0]) {
		t.Fatalf("fallback Argv = %v", spec.Argv)
	}
	wantEnv := "SHELL=" + spec.Argv[0]
	if !slices.Contains(spec.Env, wantEnv) {
		t.Fatalf("Env = %v, want %q", spec.Env, wantEnv)
	}
}

func TestDefaultHostShellWithEnv(t *testing.T) {
	dir := t.TempDir()
	fakeShell := filepath.Join(dir, "zsh")
	if err := os.WriteFile(fakeShell, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("SHELL", fakeShell)
	t.Setenv("PATH", "/usr/bin:/bin")

	dataDir := "/tmp/my data"
	binDir := "/tmp/my data/bin"
	spec, err := defaultHostShellWith(dataDir, binDir)
	if err != nil {
		t.Fatalf("defaultHostShellWith: %v", err)
	}
	if !slices.Contains(spec.Env, "MACHARBOR_DATA_DIR="+dataDir) {
		t.Fatalf("Env = %v, want MACHARBOR_DATA_DIR=%s", spec.Env, dataDir)
	}
	var gotPath string
	for _, kv := range spec.Env {
		if strings.HasPrefix(kv, "PATH=") {
			gotPath = strings.TrimPrefix(kv, "PATH=")
		}
	}
	if gotPath == "" {
		t.Fatalf("Env = %v, want PATH entry", spec.Env)
	}
	if !slices.Contains(filepath.SplitList(gotPath), binDir) {
		t.Fatalf("PATH = %q, want %q in entries", gotPath, binDir)
	}

	// Calling again when binDir is already on PATH must not duplicate it.
	t.Setenv("PATH", gotPath)
	spec2, err := defaultHostShellWith(dataDir, binDir)
	if err != nil {
		t.Fatalf("defaultHostShellWith (existing PATH): %v", err)
	}
	var gotPath2 string
	for _, kv := range spec2.Env {
		if strings.HasPrefix(kv, "PATH=") {
			gotPath2 = strings.TrimPrefix(kv, "PATH=")
		}
	}
	var count int
	for _, p := range filepath.SplitList(gotPath2) {
		if p == binDir {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("PATH = %q, want %q exactly once (got %d)", gotPath2, binDir, count)
	}
}

func TestHostShellZshLoginPreservesMHBOnPathWithSpaces(t *testing.T) {
	if _, err := os.Stat("/bin/zsh"); err != nil {
		t.Skip("no /bin/zsh")
	}
	dir := filepath.Join(t.TempDir(), "Mac Harbor")
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	mhb := filepath.Join(binDir, "mhb")
	if err := os.WriteFile(mhb, []byte("#!/bin/sh\necho \"mhb-ok:$MACHARBOR_DATA_DIR\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(binDir, "mhb-path-probe")
	if err := os.WriteFile(probe, []byte("#!/bin/sh\necho \"mhb-ok:$MACHARBOR_DATA_DIR\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("SHELL", "/bin/zsh")

	spec, err := defaultHostShellWith(dir, binDir)
	if err != nil {
		t.Fatalf("defaultHostShellWith: %v", err)
	}
	spec.Argv = []string{"/bin/zsh", "-l", "-c", "whence -a mhb && mhb-path-probe"}
	sess, err := startConsole(spec)
	if err != nil {
		t.Fatalf("startConsole: %v", err)
	}
	defer sess.Close()

	col := collect(sess)
	out := col.waitFor(t, "mhb-ok:"+dir)
	if !strings.Contains(out, mhb) {
		t.Fatalf("output = %q, want resolved mhb path %q", out, mhb)
	}
}

func TestHostPromptName(t *testing.T) {
	if got := hostPromptName("Mac", func() (string, error) { return "ignored", nil }); got != "Mac" {
		t.Fatalf("got %q, want Mac", got)
	}
	if got := hostPromptName("", func() (string, error) { return "Mac.lan.example", nil }); got != "Mac.lan.example" {
		t.Fatalf("got %q, want Mac.lan.example", got)
	}
	if got := hostPromptName("", func() (string, error) { return "", errors.New("boom") }); got != "host" {
		t.Fatalf("got %q, want host", got)
	}
	if got := hostPromptName("", func() (string, error) { return "   ", nil }); got != "host" {
		t.Fatalf("got %q, want host", got)
	}
}

func newHostConsoleEnv(t *testing.T, mod func(*Options)) *consoleEnv {
	t.Helper()
	spec, _ := helperSpec(t, false)
	return newConsoleEnv(t, false, func(o *Options) {
		o.HostShell = func() (engine.ConsoleSpec, error) { return spec, nil }
		o.HostName = "Mac"
		if mod != nil {
			mod(o)
		}
	})
}

func dialHostPath(e *consoleEnv, h http.Header, client *http.Client) (*websocket.Conn, *http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return websocket.Dial(ctx, "ws://"+e.host()+"/api/host/console",
		&websocket.DialOptions{HTTPHeader: h, HTTPClient: client})
}

func dialHostRaw(t *testing.T, e *consoleEnv) *websocket.Conn {
	t.Helper()
	c, _, err := dialHostPath(e, e.header("http://"+e.host()), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.SetReadLimit(1 << 20)
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func dialHost(t *testing.T, e *consoleEnv) *websocket.Conn {
	t.Helper()
	c := dialHostRaw(t, e)
	newTermReader(t, c).login("Mac", testUser, testPass)
	return c
}

func TestHostConsolePreUpgradeErrors(t *testing.T) {
	want := func(t *testing.T, e *consoleEnv, h http.Header, code int) {
		t.Helper()
		_, resp, err := dialHostPath(e, h, nil)
		if err == nil {
			t.Fatal("dial succeeded")
		}
		if resp == nil || resp.StatusCode != code {
			t.Fatalf("resp = %v, want %d (%v)", resp, code, err)
		}
	}

	t.Run("no session", func(t *testing.T) {
		e := newHostConsoleEnv(t, nil)
		h := http.Header{}
		h.Set("Origin", "http://"+e.host())
		want(t, e, h, 401)
	})
	t.Run("missing origin", func(t *testing.T) {
		e := newHostConsoleEnv(t, nil)
		want(t, e, e.header(""), 403)
	})
	t.Run("bad origin", func(t *testing.T) {
		e := newHostConsoleEnv(t, nil)
		want(t, e, e.header("http://evil.example"), 403)
	})
	t.Run("not websocket", func(t *testing.T) {
		e := newHostConsoleEnv(t, nil)
		req, _ := http.NewRequest("GET", e.srv.URL+"/api/host/console", nil)
		req.Header = e.header("http://" + e.host())
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 426 {
			t.Fatalf("status = %d, want 426", resp.StatusCode)
		}
	})
}

func TestHostConsoleLoginAndEcho(t *testing.T) {
	h := captureLogs(t)
	e := newHostConsoleEnv(t, nil)
	c := dialHostRaw(t, e)
	r := newTermReader(t, c)

	prompt := r.expect("Mac login: ")
	if !strings.Contains(prompt, "Use the panel account.") || !strings.Contains(prompt, "Mac login: ") {
		t.Fatalf("unexpected prompt: %q", prompt)
	}
	if strings.Contains(prompt, "No console login is set") {
		t.Fatalf("unexpected workload hint in prompt: %q", prompt)
	}

	send(t, c, websocket.MessageText, `{"type":"resize","cols":111,"rows":33}`)
	r.send(testUser + "\r")
	r.expect("Password: ")
	r.send(testPass + "\r")

	r.send("size\n")
	r.expect("SIZE 111 33")
	r.send("hello host\n")
	r.expect("ECHO hello host")
	send(t, c, websocket.MessageText, `{"type":"resize","cols":90,"rows":25}`)
	r.send("size\n")
	r.expect("SIZE 90 25")

	r.send("exit 0\n")
	wantClose(t, c, websocket.StatusNormalClosure, "Shell exited")

	if strings.Contains(r.all.String(), testPass) {
		t.Fatalf("password echoed in output: %q", r.all.String())
	}

	closed := waitRecord(t, h, "console closed")
	opened := waitRecord(t, h, "console opened")
	if opened["user"] != testUser || opened["workload"] != "host" || opened["login"] != "panel" || opened["remote"] != "127.0.0.1" {
		t.Fatalf("opened = %v", opened)
	}
	if closed["user"] != testUser || closed["workload"] != "host" || closed["remote"] != "127.0.0.1" ||
		closed["reason"] != "Shell exited" || closed["duration"] == "" {
		t.Fatalf("closed = %v", closed)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, rec := range h.recs {
		s := fmt.Sprint(rec)
		if strings.Contains(s, "ECHO") || strings.Contains(s, "hello host") || strings.Contains(s, testPass) {
			t.Fatalf("audit log leaks console data: %v", rec)
		}
	}
}

func TestHostConsoleEmptyHostNameUsesHostname(t *testing.T) {
	e := newHostConsoleEnv(t, func(o *Options) { o.HostName = "" })
	c := dialHostRaw(t, e)
	r := newTermReader(t, c)

	wantName := "host"
	if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
		wantName = strings.TrimSpace(hn)
	}
	got := r.expect(" login: ")
	if !strings.HasSuffix(got, wantName+" login: ") {
		t.Fatalf("prompt = %q, want suffix %q", got, wantName+" login: ")
	}
}

func TestHostConsoleDefaultHostShell(t *testing.T) {
	dir := t.TempDir()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	fakeShell := filepath.Join(dir, "mysh")
	if err := os.WriteFile(fakeShell, []byte("#!/bin/sh\necho \"ARGS:$*\"\necho \"PWD:$(pwd)\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("SHELL", fakeShell)

	e := newHostConsoleEnv(t, func(o *Options) { o.HostShell = nil })
	c := dialHost(t, e)
	r := newTermReader(t, c)
	r.expect("ARGS:-l")
	r.expect("PWD:" + resolved)
	wantClose(t, c, websocket.StatusNormalClosure, "Shell exited")
}

func TestHostConsoleLoginFailuresAndLimiter(t *testing.T) {
	t.Run("three failures close 4005 and share panel limiter", func(t *testing.T) {
		h := captureLogs(t)
		e := newHostConsoleEnv(t, nil)
		c := dialHostRaw(t, e)
		r := newTermReader(t, c)
		r.fail("Mac", testUser, "nope-1")
		r.fail("Mac", testUser, "nope-2")
		r.fail("Mac", testUser, "nope-3")
		wantClose(t, c, 4005, "Login failed")
		if !e.consoles.Wait(3 * time.Second) {
			t.Fatal("console still counted")
		}
		failed := waitRecord(t, h, "console login failed")
		if failed["workload"] != "host" || failed["user"] != testUser || failed["remote"] != "127.0.0.1" {
			t.Fatalf("failed = %v", failed)
		}

		// Two more failures on /api/login from the same IP exhaust the shared bucket (5 total).
		for i := range 2 {
			rec := e.ts.login(testUser, fmt.Sprintf("nope-%d", i+4), "127.0.0.1:1234")
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("panel login attempt %d = %d, want 401", i+4, rec.Code)
			}
		}
		if rec := e.ts.login(testUser, testPass, "127.0.0.1:1234"); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("panel login after host+panel failures = %d, want 429", rec.Code)
		}

		// Subsequent host console login sees 4006.
		c2 := dialHostRaw(t, e)
		r2 := newTermReader(t, c2)
		r2.login("Mac", testUser, testPass)
		r2.expect("Too many attempts, try again in a few minutes\r\n")
		wantClose(t, c2, 4006, "Too many login attempts")
		if !e.consoles.Wait(3 * time.Second) {
			t.Fatal("console still counted")
		}
	})

	t.Run("panel login failures exhaust host console limiter", func(t *testing.T) {
		e := newHostConsoleEnv(t, nil)
		for i := range 5 {
			rec := e.ts.login(testUser, fmt.Sprintf("bad-%d", i), "127.0.0.1:1234")
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("panel login %d = %d, want 401", i, rec.Code)
			}
		}
		c := dialHostRaw(t, e)
		r := newTermReader(t, c)
		r.login("Mac", testUser, testPass)
		r.expect("Too many attempts, try again in a few minutes\r\n")
		wantClose(t, c, 4006, "Too many login attempts")
		if !e.consoles.Wait(3 * time.Second) {
			t.Fatal("console still counted")
		}
	})

	t.Run("login timeout closes 4000", func(t *testing.T) {
		e := newHostConsoleEnv(t, func(o *Options) { o.ConsoleLoginTimeout = 200 * time.Millisecond })
		c := dialHostRaw(t, e)
		wantClose(t, c, 4000, "Idle timeout")
		if !e.consoles.Wait(3 * time.Second) {
			t.Fatal("console still counted")
		}
	})
}

func TestHostConsoleExitAndLifecycle(t *testing.T) {
	t.Run("normal exit 0", func(t *testing.T) {
		e := newHostConsoleEnv(t, nil)
		c := dialHost(t, e)
		send(t, c, websocket.MessageBinary, "exit 0\n")
		wantClose(t, c, websocket.StatusNormalClosure, "Shell exited")
		if !e.consoles.Wait(3 * time.Second) {
			t.Fatal("console still counted")
		}
	})

	t.Run("non-zero exit", func(t *testing.T) {
		e := newHostConsoleEnv(t, nil)
		c := dialHost(t, e)
		e.prov.setState(engine.StateStopped)
		send(t, c, websocket.MessageBinary, "exit 7\n")
		wantClose(t, c, websocket.StatusNormalClosure, "Shell exited (status 7)")
		if !e.consoles.Wait(3 * time.Second) {
			t.Fatal("console still counted")
		}
	})

	t.Run("idle timeout", func(t *testing.T) {
		e := newHostConsoleEnv(t, func(o *Options) { o.ConsoleIdle = 200 * time.Millisecond })
		c := dialHost(t, e)
		wantClose(t, c, 4000, "Idle timeout")
		if !e.consoles.Wait(3 * time.Second) {
			t.Fatal("console still counted")
		}
	})

	t.Run("session logout", func(t *testing.T) {
		e := newHostConsoleEnv(t, func(o *Options) { o.SessionCheck = 50 * time.Millisecond })
		c := dialHost(t, e)
		send(t, c, websocket.MessageBinary, "hi\n")
		readUntil(t, c, "ECHO hi")
		if rec := e.ts.do("POST", "/api/logout", ""); rec.Code != 204 {
			t.Fatalf("logout = %d", rec.Code)
		}
		wantClose(t, c, 4001, "Logged out")
		if !e.consoles.Wait(3 * time.Second) {
			t.Fatal("console still counted")
		}
	})
}

func TestHostConsoleSharedCap(t *testing.T) {
	e := newHostConsoleEnv(t, func(o *Options) { o.ConsoleMax = 2 })
	c1 := e.dial()
	send(t, c1, websocket.MessageBinary, "hi\n")
	readUntil(t, c1, "ECHO hi")

	c2 := dialHost(t, e)
	send(t, c2, websocket.MessageBinary, "hi\n")
	readUntil(t, c2, "ECHO hi")

	c3 := dialHostRaw(t, e)
	wantClose(t, c3, 4002, "Too many open consoles")
}

func TestHostConsoleStartErrorReleasesSlot(t *testing.T) {
	t.Run("HostShell error", func(t *testing.T) {
		spec, _ := helperSpec(t, false)
		var calls atomic.Int32
		e := newHostConsoleEnv(t, func(o *Options) {
			o.ConsoleMax = 1
			o.HostShell = func() (engine.ConsoleSpec, error) {
				if calls.Add(1) == 1 {
					return engine.ConsoleSpec{}, errors.New("no shell")
				}
				return spec, nil
			}
		})
		c1 := dialHost(t, e)
		wantClose(t, c1, 4003, "Could not start the shell: no shell")
		if !e.consoles.Wait(3 * time.Second) {
			t.Fatal("console still counted after HostShell error")
		}
		c2 := dialHost(t, e)
		send(t, c2, websocket.MessageBinary, "hi\n")
		readUntil(t, c2, "ECHO hi")
	})

	t.Run("startConsole error", func(t *testing.T) {
		spec, _ := helperSpec(t, false)
		var calls atomic.Int32
		e := newHostConsoleEnv(t, func(o *Options) {
			o.ConsoleMax = 1
			o.HostShell = func() (engine.ConsoleSpec, error) {
				if calls.Add(1) == 1 {
					return engine.ConsoleSpec{Argv: []string{"/nonexistent/host-shell-cli"}}, nil
				}
				return spec, nil
			}
		})
		c1 := dialHost(t, e)
		code, reason := readClose(t, c1, 5*time.Second)
		if code != 4003 || !strings.HasPrefix(reason, "Could not start the shell: ") {
			t.Fatalf("close = %d %q, want 4003", code, reason)
		}
		if !e.consoles.Wait(3 * time.Second) {
			t.Fatal("console still counted after startConsole error")
		}
		c2 := dialHost(t, e)
		send(t, c2, websocket.MessageBinary, "hi\n")
		readUntil(t, c2, "ECHO hi")
	})
}

func TestHostConsoleDisconnectAndShutdownCleanup(t *testing.T) {
	t.Run("disconnect kills child and releases slot", func(t *testing.T) {
		e := newHostConsoleEnv(t, nil)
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
		c, _, err := dialHostPath(e, e.header("http://"+e.host()), client)
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseNow()
		newTermReader(t, c).login("Mac", testUser, testPass)

		pidPath := filepath.Join(t.TempDir(), "pid")
		send(t, c, websocket.MessageBinary, "pidfile "+pidPath+"\n")
		readUntil(t, c, "PIDFILE ok")
		b, err := os.ReadFile(pidPath)
		if err != nil {
			t.Fatal(err)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil || pid <= 0 {
			t.Fatalf("bad pidfile %q: %v", b, err)
		}

		mu.Lock()
		raw.Close()
		mu.Unlock()

		deadline := time.Now().Add(3 * time.Second)
		for syscall.Kill(pid, 0) == nil {
			if time.Now().After(deadline) {
				t.Fatalf("helper %d still alive", pid)
			}
			time.Sleep(20 * time.Millisecond)
		}
		if !e.consoles.Wait(3 * time.Second) {
			t.Fatal("console still counted")
		}
	})

	t.Run("shutdown closes 1001 and releases slot", func(t *testing.T) {
		e := newHostConsoleEnv(t, nil)
		c := dialHost(t, e)
		send(t, c, websocket.MessageBinary, "hi\n")
		readUntil(t, c, "ECHO hi")
		e.cancel()
		wantClose(t, c, websocket.StatusGoingAway, "Server shutting down")
		if !e.consoles.Wait(3 * time.Second) {
			t.Fatal("console still counted")
		}
	})
}
