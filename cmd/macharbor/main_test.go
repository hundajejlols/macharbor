package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/auth"
)

func TestRunUnknownSubcommand(t *testing.T) {
	var errb bytes.Buffer
	if code := runWith([]string{"bogus"}, nil, &errb); code != 2 {
		t.Fatal(code)
	}
	if code := runWith(nil, nil, io.Discard); code != 2 {
		t.Fatal(code)
	}
}

func TestServeRelativeDataDir(t *testing.T) {
	var errb bytes.Buffer
	if code := runWith([]string{"serve", "--data-dir", "relative/dir"}, nil, &errb); code != 1 {
		t.Fatal(code, errb.String())
	}
}

func TestServeRequiresAdminPassword(t *testing.T) {
	var errb bytes.Buffer
	dir := t.TempDir()
	code := runWith([]string{"serve", "--data-dir", dir, "--listen", "127.0.0.1:0"}, nil, &errb)
	if code != 1 {
		t.Fatal(code)
	}
	if !strings.Contains(errb.String(), "Set a password first: macharbor admin set-password --user admin") {
		t.Fatal(errb.String())
	}
}

// An open SSE stream (a panel tab) must not delay shutdown: the stop signal
// cancels in-flight requests and serve exits 0 promptly.
func TestServeShutsDownWithOpenEventStream(t *testing.T) {
	dir := t.TempDir()
	st, err := auth.OpenStore(filepath.Join(dir, "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	st.SetCost(4)
	if err := st.SetPassword("admin", "correct-horse-battery"); err != nil {
		t.Fatal(err)
	}

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	addrc := make(chan string, 1)
	done := make(chan int, 1)
	go func() {
		done <- serveCtx(ctx, []string{"--data-dir", dir, "--listen", "127.0.0.1:0"}, io.Discard, func(a string) { addrc <- a })
	}()
	var addr string
	select {
	case addr = <-addrc:
	case code := <-done:
		t.Fatalf("serve exited early: %d", code)
	case <-time.After(10 * time.Second):
		t.Fatal("server did not start")
	}

	jar, _ := cookiejar.New(nil)
	// One connection only: a spare pre-dialled connection that never sends a
	// request is kept by http.Server.Shutdown for up to 5 s (StateNew rule),
	// which would make the timing assertion flaky.
	client := &http.Client{Jar: jar, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		MaxConnsPerHost: 1,
	}}
	base := "https://" + addr
	resp, err := client.Post(base+"/api/login", "application/json", strings.NewReader(`{"username":"admin","password":"correct-horse-battery"}`))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login status %d", resp.StatusCode)
	}
	resp, err = client.Get(base + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("events status %d", resp.StatusCode)
	}
	if _, err := bufio.NewReader(resp.Body).ReadString('\n'); err != nil {
		t.Fatalf("read first event: %v", err)
	}

	start := time.Now()
	stop()
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("exit code %d, want 0", code)
		}
		if el := time.Since(start); el > 3*time.Second {
			t.Errorf("shutdown took %v", el)
		}
		if _, err := os.Stat(filepath.Join(dir, "metrics.json")); err != nil {
			t.Errorf("metrics not saved on shutdown: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("serve did not return")
	}
}

func TestServeAcceptsAllowTailscaleFlag(t *testing.T) {
	dir := t.TempDir()
	st, err := auth.OpenStore(filepath.Join(dir, "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	st.SetCost(4)
	if err := st.SetPassword("admin", "correct-horse-battery"); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	addrc := make(chan string, 1)
	done := make(chan int, 1)
	go func() {
		done <- serveCtx(ctx, []string{"--data-dir", dir, "--listen", "127.0.0.1:0", "--allow-tailscale"}, io.Discard, func(a string) { addrc <- a })
	}()
	select {
	case <-addrc:
	case code := <-done:
		t.Fatalf("serve exited early: %d", code)
	case <-time.After(10 * time.Second):
		t.Fatal("server did not start")
	}
	stop()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("no shutdown")
	}
}

func TestUsageMentionsAllowTailscale(t *testing.T) {
	var b strings.Builder
	usage(&b)
	if !strings.Contains(b.String(), "--allow-tailscale") {
		t.Errorf("usage: %q", b.String())
	}
}

func TestUsageMentionsConsoleIdle(t *testing.T) {
	var b strings.Builder
	usage(&b)
	if !strings.Contains(b.String(), "--console-idle") {
		t.Errorf("usage: %q", b.String())
	}
}

func TestServeConsoleIdleFlagTooShort(t *testing.T) {
	var b strings.Builder
	code := serveCtx(context.Background(), []string{"--data-dir", t.TempDir(), "--listen", "127.0.0.1:0", "--console-idle", "10s"}, &b, nil)
	if code != 1 {
		t.Errorf("code = %d, want 1", code)
	}
	if !strings.Contains(b.String(), "--console-idle must be at least 30s") {
		t.Errorf("stderr: %q", b.String())
	}
}

func TestServeConsoleIdleFlagParses(t *testing.T) {
	dir := t.TempDir()
	st, err := auth.OpenStore(filepath.Join(dir, "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	st.SetCost(4)
	if err := st.SetPassword("admin", "correct-horse-battery"); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	addrc := make(chan string, 1)
	done := make(chan int, 1)
	go func() {
		done <- serveCtx(ctx, []string{"--data-dir", dir, "--listen", "127.0.0.1:0", "--console-idle", "1m"}, io.Discard, func(a string) { addrc <- a })
	}()
	select {
	case <-addrc:
	case code := <-done:
		t.Fatalf("serve exited early: %d", code)
	case <-time.After(10 * time.Second):
		t.Fatal("server did not start")
	}
	stop()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("no shutdown")
	}
}

func TestServeFailsOnCorruptConsoleLogins(t *testing.T) {
	dir := t.TempDir()
	st, err := auth.OpenStore(filepath.Join(dir, "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	st.SetCost(4)
	if err := st.SetPassword("admin", "correct-horse-battery"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "console-logins.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	code := serveCtx(context.Background(), []string{"--data-dir", dir, "--listen", "127.0.0.1:0"}, &b, nil)
	if code != 1 {
		t.Errorf("code = %d, want 1", code)
	}
	if !strings.Contains(b.String(), "console-logins.json") {
		t.Errorf("stderr: %q", b.String())
	}
}
