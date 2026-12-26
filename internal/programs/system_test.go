package programs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// The script runs here without root, with fake pkgutil and installer.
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
		script := strings.NewReplacer("TEAM", "927JGANW46", "/usr/sbin/pkgutil", pkgutil, "/usr/sbin/installer", installer).Replace(rootScript)
		out, err := exec.Command("/bin/sh", "-c", script, "sh", pkg).CombinedOutput()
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
