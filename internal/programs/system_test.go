package programs

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const goodSignature = `Package "Homebrew.pkg":
   Status: signed by a developer certificate issued by Apple for distribution
   Notarization: trusted by the Apple notary service
   Certificate Chain:
    1. Developer ID Installer: Some Name (927JGANW46)
       Expires: 2029-07-02 15:50:33 +0000
    2. Developer ID Certification Authority
`

func TestSignature(t *testing.T) {
	if !signatureOK(goodSignature, "927JGANW46") {
		t.Fatal("good signature refused")
	}
	for name, out := range map[string]string{
		"other team":     strings.Replace(goodSignature, "927JGANW46", "AAAAAAAAAA", 1),
		"not notarized":  strings.Replace(goodSignature, notarized, "", 1),
		"team elsewhere": strings.Replace(goodSignature, "Some Name (927JGANW46)", "(927JGANW46) Other (AAAAAAAAAA)", 1),
		"empty":          "",
	} {
		if signatureOK(out, "927JGANW46") {
			t.Errorf("%s accepted", name)
		}
	}
}

// The AppleScript runs here without the password window and without root, with
// fake pkgutil and installer.
func TestRootScriptChecksItsOwnCopy(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "installed")
	tool := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	pkgutil := tool("pkgutil", `cat "$2"`)
	installer := tool("installer", `echo "$2" > `+log)
	for name, c := range map[string]struct {
		pkg string
		ok  bool
	}{"good": {goodSignature, true}, "bad": {strings.Replace(goodSignature, "927JGANW46", "AAAAAAAAAA", 1), false}} {
		_ = os.Remove(log)
		pkg := filepath.Join(dir, "it's a \"file\".pkg")
		if err := os.WriteFile(pkg, []byte(c.pkg), 0o600); err != nil {
			t.Fatal(err)
		}
		script := strings.NewReplacer(asAdministrator, "", "with prompt msg", "", "/usr/sbin/pkgutil", pkgutil, "/usr/sbin/installer", installer).Replace(passwordWindow("927JGANW46"))
		if strings.Contains(script, "administrator") {
			t.Fatal("this would ask for the password")
		}
		out, err := exec.Command("/usr/bin/osascript", "-e", script, pkg, "x").CombinedOutput()
		if (err == nil) != c.ok {
			t.Fatalf("%s: %v %s", name, err, out)
		}
		used, err := os.ReadFile(log)
		if (err == nil) != c.ok || strings.Contains(string(used), pkg) {
			t.Fatalf("%s: installer got %q", name, used)
		}
		if c.ok {
			if _, err := os.Stat(filepath.Dir(strings.TrimSpace(string(used)))); err == nil {
				t.Fatal("the copy is left behind")
			}
		}
	}
}

func TestDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte("hello"))
		case "/short":
			w.Header().Set("Content-Length", "10")
			_, _ = w.Write([]byte("hello"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	for path, ok := range map[string]bool{"/ok": true, "/short": false, "/gone": false} {
		file := filepath.Join(t.TempDir(), "f")
		var done, total int64
		err := download(context.Background(), srv.URL+path, file, func(d, n int64) { done, total = d, n })
		if (err == nil) != ok {
			t.Fatal(path, err)
		}
		if ok && (done != 5 || total != 5) {
			t.Fatal(done, total)
		}
	}
}

// Homebrew's curl must not outlive a canceled install.
func TestCancelEndsTheWholeGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, nil, "/bin/sh", "-c", `(trap "" TERM; sleep 60) & echo $! > "$0.new"; mv "$0.new" "$0"; wait`, pidFile)
	}()
	var pid int
	for range 500 {
		if b, err := os.ReadFile(pidFile); err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("did not start")
	}
	cancel()
	if err := <-done; err != context.Canceled {
		t.Fatal(err)
	}
	for range 200 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("a child still runs")
}

func TestRunTellsTheReason(t *testing.T) {
	err := run(context.Background(), nil, "/bin/sh", "-c", "echo start; echo 'Error: no space left'; echo hint; exit 1")
	if err == nil || err.Error() != "no space left" {
		t.Fatal(err)
	}
}

func TestDownloadFromASilentServer(t *testing.T) {
	old := stallTimeout
	stallTimeout = 50 * time.Millisecond
	defer func() { stallTimeout = old }()
	free := make(chan struct{})
	for _, headers := range []bool{false, true} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if headers {
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
			}
			select {
			case <-free:
			case <-r.Context().Done():
			}
		}))
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := download(ctx, srv.URL, filepath.Join(t.TempDir(), "f"), func(int64, int64) {})
		if err == nil || ctx.Err() != nil || !strings.Contains(err.Error(), "the server stopped answering") {
			t.Errorf("headers %v: %v", headers, err)
		}
		cancel()
		srv.Close()
	}
	close(free)
}

func TestInstallerStarted(t *testing.T) {
	dir := t.TempDir()
	pattern, me, before := filepath.Join(dir, "macharbor.*"), uint32(os.Getuid()), time.Now().Add(-time.Minute)
	if installerStarted(pattern, me, before) {
		t.Fatal("nothing is there")
	}
	if err := os.Mkdir(filepath.Join(dir, "macharbor.abc"), 0o700); err != nil {
		t.Fatal(err)
	}
	if !installerStarted(pattern, me, before) {
		t.Fatal("not noticed")
	}
	if installerStarted(pattern, me+1, before) || installerStarted(pattern, me, time.Now().Add(time.Minute)) {
		t.Fatal("of another user, or an old one")
	}
}

func TestWhyThePasswordWindowFailed(t *testing.T) {
	for in, want := range map[string]string{
		"0:1: execution error: User canceled. (-128)":                                            "was closed",
		"0:92: execution error: The administrator user name or password was incorrect. (-60007)": "started over SSH",
	} {
		if err := windowError(errors.New(in), true); !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", in, err)
		}
	}
	if err := windowError(errors.New("password was incorrect. (-60007)"), false); strings.Contains(err.Error(), "SSH") {
		t.Error(err)
	}
}
