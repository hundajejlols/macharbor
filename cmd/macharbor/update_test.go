package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/update"
)

func fakeBinary(v string) string { return "#!/bin/sh\necho 'macharbor " + v + "'\n" }

// updateEnv is an installed binary v0.2.0 and a fake GitHub whose latest
// release is v0.2.1.
type updateEnv struct {
	d         updateDeps
	exe       string
	out, errs bytes.Buffer
	api       atomic.Int32 // requests for the latest release
	downloads atomic.Int32 // requests for release files
	apiCode   int
	latest    string
	stall     atomic.Bool   // the binary download stops halfway
	stalled   chan struct{} // closed once it has stopped
	release   chan struct{} // close to end the stopped download
}

func newUpdateEnv(t *testing.T) *updateEnv {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &updateEnv{exe: filepath.Join(dir, "macharbor"), apiCode: http.StatusOK, latest: "v0.2.1"}
	e.stalled, e.release = make(chan struct{}), make(chan struct{})
	e.put(t, e.exe, fakeBinary("v0.2.0"))
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	bin := []byte(fakeBinary("v0.2.1"))
	sums := fmt.Appendf(nil, "%x  macharbor-darwin-arm64\n%x  macharbor-darwin-amd64\n", sha256.Sum256(bin), sha256.Sum256(bin))
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		e.api.Add(1)
		w.WriteHeader(e.apiCode)
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": e.latest, "body": "- A new \x1b[2Jthing."})
	})
	mux.HandleFunc("/dl/v0.2.1/", func(w http.ResponseWriter, r *http.Request) {
		e.downloads.Add(1)
		switch filepath.Base(r.URL.Path) {
		case "SHA256SUMS":
			_, _ = w.Write(sums)
		case "SHA256SUMS.sig":
			_, _ = io.WriteString(w, base64.StdEncoding.EncodeToString(ed25519.Sign(priv, sums))+"\n")
		default:
			if e.stall.Load() {
				_, _ = w.Write(bin[:5])
				_ = http.NewResponseController(w).Flush()
				close(e.stalled)
				<-e.release
				return
			}
			_, _ = w.Write(bin)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	e.d = updateDeps{
		version:     "v0.2.0",
		exe:         e.exe,
		stdin:       strings.NewReader(""),
		stdout:      &e.out,
		stderr:      &e.errs,
		isTTY:       func() bool { return true },
		agentLoaded: func() bool { return false },
		endpoint:    srv.URL + "/latest",
		base:        srv.URL + "/dl/",
		key:         pub,
	}
	return e
}

func (e *updateEnv) put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

// run answers the question with input and checks the exit code.
func (e *updateEnv) run(t *testing.T, wantCode int, input string, args ...string) {
	t.Helper()
	e.out.Reset()
	e.errs.Reset()
	e.d.stdin = strings.NewReader(input)
	if code := updateCmd(context.Background(), "macharbor", args, e.d); code != wantCode {
		t.Fatalf("update %q = %d, want %d\nstdout: %s\nstderr: %s", args, code, wantCode, &e.out, &e.errs)
	}
}

func (e *updateEnv) wantExe(t *testing.T, v string) {
	t.Helper()
	b, err := os.ReadFile(e.exe)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != fakeBinary(v) {
		t.Fatalf("the installed binary is %q, want %s", b, v)
	}
}

func (e *updateEnv) wantNoDownload(t *testing.T) {
	t.Helper()
	if n := e.downloads.Load(); n != 0 {
		t.Fatalf("%d download requests, want none", n)
	}
	e.wantExe(t, "v0.2.0")
}

func wantText(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Fatalf("output lacks %q:\n%s", w, got)
		}
	}
}

func TestUpdateCheck(t *testing.T) {
	e := newUpdateEnv(t)
	e.run(t, 10, "", "--check")
	wantText(t, e.out.String(), "MacHarbor v0.2.0 -> v0.2.1")
	e.wantNoDownload(t)

	e.latest = "v0.2.0"
	e.run(t, 0, "", "--check")
	wantText(t, e.out.String(), "MacHarbor v0.2.0 is up to date.")
	e.run(t, 0, "")
	wantText(t, e.out.String(), "MacHarbor v0.2.0 is up to date.")

	e.apiCode = http.StatusForbidden
	e.run(t, 1, "", "--check")
	wantText(t, e.errs.String(), "403")
	e.wantNoDownload(t)
}

func TestUpdateYes(t *testing.T) {
	for _, answer := range []string{"y\n", "YES\n", " yes \n"} {
		e := newUpdateEnv(t)
		e.run(t, 0, answer)
		e.wantExe(t, "v0.2.1")
		wantText(t, e.out.String(),
			"MacHarbor v0.2.0 -> v0.2.1\n\n- A new [2Jthing.\n\nInstall? [y/N] ",
			"Downloading...\nVerifying...\nInstalling...\nUpdated to v0.2.1.",
			"to go back, run: "+e.exe+" update --rollback\n",
			"Stop `macharbor serve` and start it again.")
	}
}

func TestUpdateRestartHintForAgent(t *testing.T) {
	e := newUpdateEnv(t)
	e.d.agentLoaded = func() bool { return true }
	e.run(t, 0, "y\n")
	wantText(t, e.out.String(), "\n  launchctl kickstart -k gui/$(id -u)/com.macharbor.serve\n")
}

func TestUpdateDeclined(t *testing.T) {
	for _, answer := range []string{"\n", "n\n", "yep\n", ""} {
		e := newUpdateEnv(t)
		e.run(t, 1, answer)
		wantText(t, e.out.String(), "Nothing was changed.")
		e.wantNoDownload(t)
	}
}

// Ctrl-C at the question ends the command although nothing was typed.
func TestUpdateInterruptedAtQuestion(t *testing.T) {
	e := newUpdateEnv(t)
	r, w := io.Pipe()
	defer w.Close()
	e.d.stdin = r
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- updateCmd(ctx, "macharbor", nil, e.d) }()
	for i := 0; e.api.Load() == 0 && i < 500; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // reach the question
	cancel()
	select {
	case code := <-done:
		if code != 1 {
			t.Fatalf("exit code %d, want 1", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting for an answer")
	}
	e.wantNoDownload(t)
}

func TestUpdateNeedsTerminal(t *testing.T) {
	e := newUpdateEnv(t)
	e.d.isTTY = func() bool { return false }
	e.run(t, 1, "y\n")
	wantText(t, e.errs.String(), "--yes")
	e.wantNoDownload(t)
	e.run(t, 0, "", "--yes")
	e.wantExe(t, "v0.2.1")
}

func TestUpdateBrew(t *testing.T) {
	e := newUpdateEnv(t)
	dir := filepath.Join(filepath.Dir(e.exe), "Cellar", "macharbor", "0.2.0", "bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	e.exe = filepath.Join(dir, "macharbor")
	e.d.exe = e.exe
	e.put(t, e.exe, fakeBinary("v0.2.0"))
	e.put(t, e.exe+".old", fakeBinary("v0.1.9"))
	for _, args := range [][]string{nil, {"--yes"}, {"--rollback"}, {"--rollback", "--yes"}} {
		e.run(t, 1, "y\n", args...)
		e.wantNoDownload(t)
		if args == nil {
			wantText(t, e.out.String(), update.BrewCommand)
		}
	}
	e.run(t, 10, "", "--check")
}

func TestUpdateLocalBuild(t *testing.T) {
	for _, v := range []string{"dev", "v0.2.0-3-gabc1234"} {
		e := newUpdateEnv(t)
		e.d.version = v
		for _, args := range [][]string{nil, {"--check"}} {
			e.run(t, 1, "y\n", args...)
			wantText(t, e.errs.String(), "This is a local build ("+v+"). Only releases can be updated.")
		}
		if e.api.Load() != 0 {
			t.Fatal("a local build asked GitHub")
		}
	}
}

func TestUpdateThroughSymlink(t *testing.T) {
	e := newUpdateEnv(t)
	link := filepath.Join(t.TempDir(), "mhb")
	if err := os.Symlink(e.exe, link); err != nil {
		t.Fatal(err)
	}
	e.d.exe = link
	e.run(t, 0, "y\n")
	e.wantExe(t, "v0.2.1")
	if target, err := os.Readlink(link); err != nil || target != e.exe {
		t.Fatalf("the link became %q, %v", target, err)
	}
}

func TestUpdateUnwritableDir(t *testing.T) {
	e := newUpdateEnv(t)
	dir := filepath.Dir(e.exe)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	e.run(t, 1, "y\n")
	wantText(t, e.errs.String(), "cannot write to "+dir)
	if strings.Contains(e.out.String(), "Install?") {
		t.Fatal("asked although the folder cannot be written to")
	}
	e.wantNoDownload(t)
}

func TestUpdateRollback(t *testing.T) {
	e := newUpdateEnv(t)
	e.run(t, 1, "y\n", "--rollback")
	wantText(t, e.errs.String(), "no previous version")

	e.run(t, 0, "y\n")
	e.d.version = "v0.2.1"
	e.run(t, 1, "n\n", "--rollback")
	e.wantExe(t, "v0.2.1")
	e.run(t, 0, "y\n", "--rollback")
	wantText(t, e.out.String(), "MacHarbor v0.2.1 -> v0.2.0", "Restore? [y/N] ", "Restored v0.2.0.", "start it again")
	e.wantExe(t, "v0.2.0")
}

// Closing the terminal window during a download must not leave files behind.
func TestUpdateHangupCleansUp(t *testing.T) {
	if exe := os.Getenv("MACHARBOR_TEST_UPDATE_EXE"); exe != "" {
		key, _ := base64.StdEncoding.DecodeString(os.Getenv("MACHARBOR_TEST_UPDATE_KEY"))
		url := os.Getenv("MACHARBOR_TEST_UPDATE_URL")
		os.Exit(runUpdate("macharbor", []string{"--yes"}, updateDeps{
			version: "v0.2.0", exe: exe, stdin: strings.NewReader(""), stdout: os.Stdout, stderr: os.Stderr,
			isTTY: func() bool { return false }, agentLoaded: func() bool { return false },
			endpoint: url + "/latest", base: url + "/dl/", key: key,
		}))
	}
	e := newUpdateEnv(t)
	e.stall.Store(true)
	defer close(e.release)
	cmd := exec.Command(os.Args[0], "-test.run=^TestUpdateHangupCleansUp$")
	cmd.Env = append(os.Environ(),
		"MACHARBOR_TEST_UPDATE_EXE="+e.exe,
		"MACHARBOR_TEST_UPDATE_KEY="+base64.StdEncoding.EncodeToString(e.d.key),
		"MACHARBOR_TEST_UPDATE_URL="+strings.TrimSuffix(e.d.endpoint, "/latest"))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	select {
	case <-e.stalled:
	case <-time.After(10 * time.Second):
		t.Fatal("the download did not start")
	}
	if err := cmd.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if code := cmd.ProcessState.ExitCode(); code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	ents, err := os.ReadDir(filepath.Dir(e.exe))
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 1 {
		t.Fatalf("files left: %v", ents)
	}
	e.wantExe(t, "v0.2.0")
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"/opt/mac-harbor_1.0/macharbor": "/opt/mac-harbor_1.0/macharbor",
		"/My Apps/macharbor":            "'/My Apps/macharbor'",
		"/it's/$x":                      `'/it'\''s/$x'`,
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestUpdateUsage(t *testing.T) {
	e := newUpdateEnv(t)
	for _, args := range [][]string{{"--check", "--rollback"}, {"--check", "--yes"}, {"v0.2.1"}, {"--nope"}} {
		e.run(t, 2, "", args...)
	}
	e.wantNoDownload(t)
}

func TestUsageMentionsUpdate(t *testing.T) {
	var b bytes.Buffer
	usage(&b)
	wantText(t, b.String(), "update    install the latest release (--check, --yes, --rollback)")
}

func TestPrintableStripsControls(t *testing.T) {
	for in, want := range map[string]string{
		"a\x1b[2Jb\tc\r\nd\u009be": "a[2Jb\tc\nde",
		"\u202eabc\u2066":          "abc",
		"x\x9by\x00\x07\x7f":       "x\ufffdy",
	} {
		if got := printable(in); got != want {
			t.Errorf("printable(%q) = %q, want %q", in, got, want)
		}
	}
}
