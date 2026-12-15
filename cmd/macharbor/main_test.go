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

func TestServeAcceptsNoUpdateCheckFlag(t *testing.T) {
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
		done <- serveCtx(ctx, []string{"--data-dir", dir, "--listen", "127.0.0.1:0", "--no-update-check"}, io.Discard, func(a string) { addrc <- a })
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
	if _, err := os.Stat(filepath.Join(dir, "update-check.json")); !os.IsNotExist(err) {
		t.Errorf("update-check.json exists with --no-update-check (err %v)", err)
	}
}

func TestUsageMentionsNoUpdateCheck(t *testing.T) {
	var b strings.Builder
	usage(&b)
	if !strings.Contains(b.String(), "--no-update-check") {
		t.Errorf("usage: %q", b.String())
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

func TestUsageMentionsLSAndEnterAndProgName(t *testing.T) {
	var b strings.Builder
	usage(&b)
	for _, want := range []string{"usage: macharbor", "ls", "enter"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("usage(&b) = %q, missing %q", b.String(), want)
		}
	}

	b.Reset()
	usageFor(&b, "mhb")
	for _, want := range []string{"usage: mhb", "ls", "enter"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("usageFor(&b, \"mhb\") = %q, missing %q", b.String(), want)
		}
	}

	var errb bytes.Buffer
	if code := runWithProg("mhb", nil, nil, &errb); code != 2 {
		t.Fatalf("runWithProg(mhb, nil) = %d, want 2", code)
	}
	if !strings.Contains(errb.String(), "usage: mhb") {
		t.Errorf("stderr = %q, want usage: mhb", errb.String())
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

func TestEnsureMHBShimCreatesAndUpdatesSymlink(t *testing.T) {
	dir := t.TempDir()
	exe1 := filepath.Join(dir, "macharbor-v1")
	exe2 := filepath.Join(dir, "macharbor-v2")
	for _, p := range []string{exe1, exe2} {
		if err := os.WriteFile(p, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	binDir, err := ensureMHBShim(dir, exe1)
	if err != nil {
		t.Fatalf("ensureMHBShim(exe1): %v", err)
	}
	wantBinDir := filepath.Join(dir, "bin")
	if binDir != wantBinDir {
		t.Fatalf("binDir = %q, want %q", binDir, wantBinDir)
	}
	info, err := os.Stat(binDir)
	if err != nil {
		t.Fatalf("stat binDir: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("binDir perm = %o, want 0700", perm)
	}
	linkPath := filepath.Join(binDir, "mhb")
	got, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("readlink: %v", err)
	}
	if got != exe1 {
		t.Fatalf("symlink target = %q, want %q", got, exe1)
	}

	if _, err := ensureMHBShim(dir, exe2); err != nil {
		t.Fatalf("ensureMHBShim(exe2): %v", err)
	}
	got, err = os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("readlink after update: %v", err)
	}
	if got != exe2 {
		t.Fatalf("updated symlink target = %q, want %q", got, exe2)
	}
}

func TestEnsureMHBShimRejectsSelfTarget(t *testing.T) {
	dir := t.TempDir()
	realExe := filepath.Join(dir, "macharbor")
	if err := os.WriteFile(realExe, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	binDir, err := ensureMHBShim(dir, realExe)
	if err != nil {
		t.Fatalf("initial ensureMHBShim: %v", err)
	}
	linkPath := filepath.Join(binDir, "mhb")

	for _, selfTarget := range []string{linkPath, filepath.Join(binDir, ".", "mhb")} {
		if _, err := ensureMHBShim(dir, selfTarget); err == nil {
			t.Fatalf("ensureMHBShim(%q) succeeded, want error", selfTarget)
		}
		got, err := os.Readlink(linkPath)
		if err != nil {
			t.Fatalf("readlink after rejected %q: %v", selfTarget, err)
		}
		if got != realExe {
			t.Fatalf("existing symlink target = %q, want %q preserved", got, realExe)
		}
	}
}

func TestServeFailsOnCorruptVMIDs(t *testing.T) {
	dir := t.TempDir()
	st, err := auth.OpenStore(filepath.Join(dir, "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	st.SetCost(4)
	if err := st.SetPassword("admin", "correct-horse-battery"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "vmids.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	code := serveCtx(context.Background(), []string{"--data-dir", dir, "--listen", "127.0.0.1:0"}, &b, nil)
	if code != 1 {
		t.Errorf("code = %d, want 1", code)
	}
	if !strings.Contains(b.String(), "vmids.json") {
		t.Errorf("stderr: %q", b.String())
	}
}
