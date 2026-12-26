package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/config"
	"github.com/hundajejlols/macharbor/internal/macsetup"
	"github.com/hundajejlols/macharbor/internal/programs"
)

// lockedBuffer is written by the server and read by the test.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type setupRun struct {
	t      *testing.T
	dir    string
	out    lockedBuffer
	opened chan string
	addrs  chan string
	done   chan int
	stop   context.CancelFunc
	client *http.Client
	csrf   string
}

// startSetup runs serve in an empty data folder with the browser and the
// launchd agent replaced.
func startSetup(t *testing.T, agentStarts bool, extra ...string) (*setupRun, *[]string) {
	t.Helper()
	r := &setupRun{t: t, dir: t.TempDir(), opened: make(chan string, 1), addrs: make(chan string, 3), done: make(chan int, 1)}
	var agentCalls []string
	oldOpen, oldWrite, oldStart := openBrowser, writeAgent, startAgent
	openBrowser = func(_ context.Context, url string) { r.opened <- url }
	writeAgent = func(args []string) error {
		agentCalls = append(agentCalls, "write "+strings.Join(args, " "))
		return nil
	}
	startAgent = func(context.Context, []string) (string, error) {
		agentCalls = append(agentCalls, "start")
		if !agentStarts {
			return "", os.ErrPermission
		}
		return "/x/macharbor.log", nil
	}
	ctx, stop := context.WithCancel(context.Background())
	r.stop = stop
	args := append([]string{"--data-dir", r.dir, "--listen", "127.0.0.1:0", "--no-update-check"}, extra...)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		r.done <- serveCtx(ctx, args, &r.out, func(a string) { r.addrs <- a })
	}()
	t.Cleanup(func() {
		stop()
		<-ended
		openBrowser, writeAgent, startAgent = oldOpen, oldWrite, oldStart
	})
	jar, _ := cookiejar.New(nil)
	r.client = &http.Client{Jar: jar, Transport: &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
		DisableKeepAlives: true,
	}}
	return r, &agentCalls
}

func (r *setupRun) addr() string {
	r.t.Helper()
	select {
	case a := <-r.addrs:
		return a
	case code := <-r.done:
		r.t.Fatalf("serve exited with %d: %s", code, r.out.String())
	case <-time.After(15 * time.Second):
		r.t.Fatal("not listening: " + r.out.String())
	}
	return ""
}

func (r *setupRun) exit() int {
	r.t.Helper()
	select {
	case code := <-r.done:
		return code
	case <-time.After(15 * time.Second):
		r.t.Fatal("serve did not return")
		return -1
	}
}

func (r *setupRun) send(method, url, code, body string) int {
	r.t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		r.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Setup-Code", code)
	req.Header.Set("X-CSRF-Token", r.csrf)
	resp, err := r.client.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	var answer struct {
		CSRF string `json:"csrf"`
	}
	if json.NewDecoder(resp.Body).Decode(&answer) == nil && answer.CSRF != "" {
		r.csrf = answer.CSRF
	}
	return resp.StatusCode
}

var linkCode = regexp.MustCompile(`/setup#([a-z2-7-]{19})`)

func (r *setupRun) code() string {
	r.t.Helper()
	m := linkCode.FindStringSubmatch(r.out.String())
	if m == nil {
		r.t.Fatal("no setup link in: " + r.out.String())
	}
	return m[1]
}

const account = `{"username":"admin","password":"correct-horse-battery"}`

// createAccount does the first step and logs in to the normal server, whose
// address it returns.
func (r *setupRun) createAccount() string {
	r.t.Helper()
	base := "https://" + r.addr()
	if got := r.send("POST", base+"/api/setup", r.code(), account); got != http.StatusNoContent {
		r.t.Fatal(got)
	}
	base = "https://" + r.addr()
	if got := r.send("POST", base+"/api/login", "", account); got != http.StatusOK {
		r.t.Fatal(got)
	}
	return base
}

func (r *setupRun) settings() config.Settings {
	r.t.Helper()
	s, err := config.LoadSettings(filepath.Join(r.dir, "settings.json"))
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

func TestServeSetupThenNormalServer(t *testing.T) {
	t.Setenv("SSH_CONNECTION", "")
	r, agent := startSetup(t, true)
	base := "https://" + r.addr()
	code := r.code()
	select {
	case url := <-r.opened:
		if url != base+"/setup#"+code {
			t.Fatal(url)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("browser not opened")
	}
	if got := r.send("GET", base+"/api/me", "", ""); got != http.StatusConflict {
		t.Fatal(got)
	}
	if got := r.send("POST", base+"/api/setup", code, account); got != http.StatusNoContent {
		t.Fatal(got)
	}
	base = "https://" + r.addr() // the normal server
	if got := r.send("GET", base+"/api/me", "", ""); got != http.StatusUnauthorized {
		t.Fatal(got)
	}
	if s := r.settings(); !s.SetupPending || s.AllowTailscale {
		t.Fatal(s)
	}
	if got := r.send("POST", base+"/api/login", "", account); got != http.StatusOK {
		t.Fatal(got)
	}
	if got := r.send("POST", base+"/api/first-run", "", `{"allowTailscale":true,"autostart":false}`); got != http.StatusOK {
		t.Fatal(got)
	}
	if s := r.settings(); s.SetupPending || !s.AllowTailscale {
		t.Fatal(s)
	}
	// The same server and session go on.
	if got := r.send("GET", base+"/api/me", "", ""); got != http.StatusOK {
		t.Fatal(got)
	}
	if len(*agent) != 0 {
		t.Fatal(*agent)
	}
	r.stop()
	if c := r.exit(); c != 0 {
		t.Fatal(c)
	}
}

func TestServeSetupHandsOverToLaunchd(t *testing.T) {
	r, agent := startSetup(t, true)
	base := r.createAccount()
	if got := r.send("POST", base+"/api/first-run", "", `{"allowTailscale":false,"autostart":true}`); got != http.StatusOK {
		t.Fatal(got)
	}
	if c := r.exit(); c != 0 {
		t.Fatal(c)
	}
	want := []string{"write --data-dir " + r.dir + " --listen 127.0.0.1:0 --no-update-check", "start"}
	if !slices.Equal(*agent, want) {
		t.Fatal(*agent)
	}
	if !strings.Contains(r.out.String(), "You can close this window") {
		t.Fatal(r.out.String())
	}
}

// An installation must not be cut off by the hand-over.
func TestServeSetupHandsOverAfterInstalls(t *testing.T) {
	installing := make(chan struct{})
	old := waitInstalls
	waitInstalls = func(ctx context.Context, _ *programs.Manager, _ *macsetup.Manager) {
		select {
		case <-installing:
		case <-ctx.Done():
		}
	}
	defer func() { waitInstalls = old; signal.Reset(syscall.SIGHUP) }()
	r, agent := startSetup(t, true)
	base := r.createAccount()
	if got := r.send("POST", base+"/api/first-run", "", `{"allowTailscale":false,"autostart":true}`); got != http.StatusOK {
		t.Fatal(got)
	}
	// The setup said that the terminal can be closed.
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if got := r.send("GET", base+"/api/me", "", ""); got != http.StatusOK {
		t.Fatal("the panel stopped:", got)
	}
	close(installing)
	if c := r.exit(); c != 0 || !slices.Contains(*agent, "start") {
		t.Fatal(c, *agent)
	}
}

func TestServeSetupKeepsRunningWhenLaunchdRefuses(t *testing.T) {
	r, _ := startSetup(t, false)
	base := r.createAccount()
	if got := r.send("POST", base+"/api/first-run", "", `{"allowTailscale":false,"autostart":true}`); got != http.StatusOK {
		t.Fatal(got)
	}
	base = "https://" + r.addr()
	if got := r.send("POST", base+"/api/login", "", account); got != http.StatusOK {
		t.Fatal(got)
	}
	if got := r.send("GET", base+"/api/first-run", "", ""); got != http.StatusConflict {
		t.Fatal("the setup is asked again:", got)
	}
	if !strings.Contains(r.out.String(), "Keep this window open") {
		t.Fatal(r.out.String())
	}
}

func TestServeSetupStops(t *testing.T) {
	r, _ := startSetup(t, true)
	r.addr()
	r.stop()
	if c := r.exit(); c != 0 {
		t.Fatal(c)
	}
	if st, _ := auth.OpenStore(filepath.Join(r.dir, "admin.json")); st.Configured() {
		t.Fatal("configured")
	}
}

func TestServeSetupDoesNotOpenBrowserOverSSH(t *testing.T) {
	t.Setenv("SSH_CONNECTION", "192.0.2.1 5 192.0.2.2 22")
	r, _ := startSetup(t, true)
	r.addr()
	r.stop()
	r.exit()
	if len(r.opened) != 0 {
		t.Fatal("browser opened")
	}
}

func TestPanelURLs(t *testing.T) {
	ips := []netip.Addr{netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("100.64.0.9"), netip.MustParseAddr("fd7a:115c:a1e0::9")}
	for _, tc := range []struct {
		addr, mdns string
		want       []string
	}{
		{"[::]:8443", "Mac.local", []string{"https://localhost:8443", "https://Mac.local:8443", "https://100.64.0.9:8443"}},
		{"[::]:8443", "", []string{"https://localhost:8443", "https://100.64.0.9:8443"}},
		{"127.0.0.1:9000", "Mac.local", []string{"https://127.0.0.1:9000"}},
		{"100.64.0.9:9000", "Mac.local", []string{"https://100.64.0.9:9000"}},
	} {
		var got []string
		for _, u := range panelURLs(tc.addr, tc.mdns, ips) {
			got = append(got, u.URL)
			if u.Tailscale != strings.Contains(u.URL, "100.64") {
				t.Errorf("%+v", u)
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.addr, got, tc.want)
		}
	}
}
