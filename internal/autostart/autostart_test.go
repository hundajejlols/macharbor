package autostart

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/execx"
)

func TestPlistMatchesInstallScript(t *testing.T) {
	home := t.TempDir()
	home, err := filepath.EvalSymlinks(home) // the script uses pwd -P
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "a & b")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "macharbor")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A launchctl that knows no login session: the script stops after writing.
	fake := t.TempDir()
	if err := os.WriteFile(filepath.Join(fake, "launchctl"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	args := []string{"--listen", ":9443", "--data-dir", "/tmp/<x>"}
	cmd := exec.Command("/bin/sh", append([]string{"../../deploy/launchd/install.sh", bin}, args...)...)
	cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+fake+":/usr/bin:/bin")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	plist := filepath.Join(home, "Library", "LaunchAgents", Label+".plist")
	want, err := os.ReadFile(plist)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(plist); err != nil {
		t.Fatal(err)
	}
	a := Agent{Home: home, Exe: bin, Args: args}
	if err := a.Write(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(plist)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("plist differs from install.sh\n--- got\n%s\n--- want\n%s", got, want)
	}
	st, err := os.Stat(a.LogPath())
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("log file: %v, %v", st, err)
	}
}

func testAgent(r execx.Runner) Agent {
	return Agent{Home: "/h", Exe: "/x/macharbor", UID: 7, Runner: r, wait: func(time.Duration) {}}
}

func TestStart(t *testing.T) {
	f := execx.NewFake()
	f.Set("/bin/launchctl print gui/7", nil, nil)
	f.Set("/bin/launchctl print gui/7/"+Label, nil, errors.New("not loaded"))
	f.Set("/bin/launchctl enable gui/7/"+Label, nil, nil)
	f.Set("/bin/launchctl bootstrap gui/7 /h/Library/LaunchAgents/"+Label+".plist", nil, nil)
	if err := testAgent(f).Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if last := f.Calls[len(f.Calls)-1]; !strings.Contains(last, "bootstrap") {
		t.Fatal(f.Calls)
	}
}

func TestStartWithoutLoginSession(t *testing.T) {
	f := execx.NewFake()
	f.Set("/bin/launchctl print gui/7", nil, errors.New("no domain"))
	if err := testAgent(f).Start(context.Background()); !errors.Is(err, ErrNoSession) {
		t.Fatal(err)
	}
}

func TestStartReportsRefusedBootstrap(t *testing.T) {
	f := execx.NewFake()
	f.Set("/bin/launchctl print gui/7", nil, nil)
	f.Set("/bin/launchctl print gui/7/"+Label, nil, errors.New("not loaded"))
	f.Set("/bin/launchctl enable gui/7/"+Label, nil, nil)
	key := "/bin/launchctl bootstrap gui/7 /h/Library/LaunchAgents/" + Label + ".plist"
	f.Set(key, nil, errors.New("boom"))
	err := testAgent(f).Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatal(err)
	}
	n := 0
	for _, c := range f.Calls {
		if c == key {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("%d attempts, want 3", n)
	}
}
