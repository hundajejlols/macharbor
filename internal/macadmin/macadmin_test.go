package macadmin

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The AppleScript runs here without the password window and without root.
func TestWindowPassesScriptAndArguments(t *testing.T) {
	script := strings.NewReplacer(asAdministrator, "", "with prompt msg", "").Replace(window(`for a in "$@"; do printf '<%s>\n' "$a" | /usr/bin/grep -E "^<.*>\$"; done`))
	if strings.Contains(script, "administrator") {
		t.Fatal("this would ask for the password")
	}
	for _, args := range [][]string{nil, {"sleep"}, {`it's a "file" $(id) \`, "two words", "ssh"}} {
		out, err := exec.Command("/usr/bin/osascript", append([]string{"-e", script, "the prompt"}, args...)...).CombinedOutput()
		want := ""
		for _, a := range args {
			want += "<" + a + ">\n"
		}
		// AppleScript turns line ends into \r.
		if got := strings.TrimSpace(strings.ReplaceAll(string(out), "\r", "\n")); err != nil || got != strings.TrimSpace(want) {
			t.Errorf("%q: %v %q", args, err, got)
		}
	}
}

func TestWindowError(t *testing.T) {
	closed, wrong := errors.New("0:1: execution error: User canceled. (-128)"), errors.New("0:92: execution error: The administrator user name or password was incorrect. (-60007)")
	if windowError(closed, false) != ErrClosed || windowError(wrong, true) != ErrNoWindow || windowError(wrong, false) != wrong || windowError(nil, true) != nil {
		t.Fatal()
	}
}

func TestCancelEndsTheWholeGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Exec(ctx, nil, "/bin/sh", "-c", `(trap "" TERM; sleep 60) & echo $! > "$0.new"; mv "$0.new" "$0"; wait`, pidFile)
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

func TestExecTellsTheReason(t *testing.T) {
	err := Exec(context.Background(), nil, "/bin/sh", "-c", "echo start; echo 'Error: no space left'; echo hint; exit 1")
	if err == nil || err.Error() != "no space left" {
		t.Fatal(err)
	}
}
