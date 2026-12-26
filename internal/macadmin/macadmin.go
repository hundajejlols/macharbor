// Package macadmin runs commands on the Mac, also as root through the password
// window of macOS. MacHarbor never sees the password.
package macadmin

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

var (
	// ErrClosed means that the user closed the password window.
	ErrClosed = errors.New("the password window on the Mac was closed")
	// ErrNoWindow means that macOS shows no window to this process, because it
	// was started over SSH.
	ErrNoWindow = errors.New("macOS shows no password window when MacHarbor was started over SSH")
)

// lastLines keeps the end of the output of a command, for its error.
type lastLines struct{ b []byte }

func (l *lastLines) Write(p []byte) (int, error) {
	l.b = append(l.b, p...)
	if n := len(l.b) - 8<<10; n > 0 {
		l.b = append(l.b[:0], l.b[n:]...)
	}
	return len(p), nil
}

// reason is the last line that says "Error:", else the last line.
func (l *lastLines) reason() string {
	last := ""
	for line := range bytes.Lines(l.b) {
		if s := strings.TrimSpace(string(line)); strings.HasPrefix(s, "Error: ") {
			last = s
		} else if s != "" && !strings.HasPrefix(last, "Error: ") {
			last = s
		}
	}
	return strings.TrimPrefix(last, "Error: ")
}

// Exec runs a command in its own process group. Canceling ends the whole group:
// Homebrew downloads with curl, which would go on alone. setup, when not nil,
// changes the command first.
func Exec(ctx context.Context, setup func(*exec.Cmd), name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	var out lastLines
	cmd.Stdout = &out
	if setup != nil {
		setup(cmd)
	}
	if w := cmd.Stdout; w != io.Writer(&out) {
		cmd.Stdout = io.MultiWriter(&out, w)
	}
	cmd.Stderr = cmd.Stdout
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // what ignored the first signal
		}
		return ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if why := out.reason(); why != "" {
			return errors.New(why)
		}
	}
	return err
}

// asAdministrator makes macOS show its password window.
const asAdministrator = " with administrator privileges"

// window is the AppleScript that runs a shell script as root. Its arguments
// are the text of the window and the arguments of the shell script.
func window(script string) string {
	quote := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `on run argv
set msg to item 1 of argv
set cmd to "/bin/sh -c " & quoted form of "` + quote.Replace(script) + `" & " sh"
repeat with a in rest of argv
set cmd to cmd & " " & quoted form of (a as text)
end repeat
with timeout of 86400 seconds
do shell script cmd with prompt msg` + asAdministrator + `
end timeout
end run`
}

// Run runs a shell script as root, after the user has typed the Mac password
// into the window of macOS. The script must be fixed; what changes goes into args.
func Run(ctx context.Context, prompt, script string, args ...string) error {
	err := Exec(ctx, nil, "/usr/bin/osascript", append([]string{"-e", window(script), prompt}, args...)...)
	return windowError(err, os.Getenv("SSH_CONNECTION") != "")
}

// windowError names the errors of the password window. A process that was
// started over SSH cannot show one; macOS then only says "incorrect".
func windowError(err error, ssh bool) error {
	switch {
	case err != nil && strings.Contains(err.Error(), "(-128)"):
		return ErrClosed
	case err != nil && ssh && strings.Contains(err.Error(), "(-60007)"):
		return ErrNoWindow
	}
	return err
}
