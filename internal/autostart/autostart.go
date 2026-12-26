// Package autostart installs MacHarbor as a launchd user agent, the same one
// that deploy/launchd/install.sh installs.
package autostart

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hundajejlols/macharbor/internal/execx"
)

// Label names the agent.
const Label = "com.macharbor.serve"

const launchctl = "/bin/launchctl"

// ErrNoSession means that the user has no login session, so launchd can start
// the agent only at the next login.
var ErrNoSession = errors.New("no login session for this user right now")

// Agent describes the launchd agent of one user.
type Agent struct {
	Home   string   // home folder of the user
	Exe    string   // absolute path of the macharbor binary
	Args   []string // flags for `macharbor serve`
	UID    int
	Runner execx.Runner

	wait func(time.Duration) // time.Sleep; replaced in tests
}

func (a Agent) plistPath() string {
	return filepath.Join(a.Home, "Library", "LaunchAgents", Label+".plist")
}

// LogPath is the file that receives the output of the agent.
func (a Agent) LogPath() string { return filepath.Join(filepath.Dir(a.Exe), "macharbor.log") }

var xmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func (a Agent) plist() string {
	var args strings.Builder
	for i, s := range append([]string{a.Exe, "serve"}, a.Args...) {
		if i > 0 {
			args.WriteByte('\n')
		}
		args.WriteString("\t\t<string>" + xmlEscaper.Replace(s) + "</string>")
	}
	// launchd starts agents with a minimal PATH; MacHarbor needs the orb and
	// docker CLIs.
	path := "/opt/homebrew/bin:/usr/local/bin:" + a.Home + "/.orbstack/bin:/usr/bin:/bin:/usr/sbin:/sbin"
	return strings.NewReplacer(
		"@LABEL@", Label,
		"@ARGS@", args.String(),
		"@DIR@", xmlEscaper.Replace(filepath.Dir(a.Exe)),
		"@PATH@", xmlEscaper.Replace(path),
		"@LOG@", xmlEscaper.Replace(a.LogPath()),
	).Replace(plistTemplate)
}

// Write creates the agent file and its private log. It does not start the
// agent; launchd reads the file at the next login, or in Start.
func (a Agent) Write() error {
	// The log can contain client addresses; keep it private to the user.
	log, err := os.OpenFile(a.LogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if err := errors.Join(log.Chmod(0o600), log.Close()); err != nil {
		return err
	}
	dir := filepath.Dir(a.plistPath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+Label+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // fails after the rename
	_, err = tmp.WriteString(a.plist())
	if err := errors.Join(err, tmp.Chmod(0o644), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), a.plistPath())
}

// State says whether the agent file starts this copy of MacHarbor.
type State int

const (
	Off State = iota
	On
	OtherCopy // the file starts another binary
)

// ErrOtherCopy means that the agent file belongs to another copy of MacHarbor.
var ErrOtherCopy = errors.New("another copy of MacHarbor already starts at login on this Mac")

// State reads the agent file.
func (a Agent) State() (State, error) {
	raw, err := os.ReadFile(a.plistPath())
	switch {
	case errors.Is(err, os.ErrNotExist):
		return Off, nil
	case err != nil:
		return Off, err
	case strings.Contains(string(raw), "<string>"+xmlEscaper.Replace(a.Exe)+"</string>"):
		return On, nil
	}
	return OtherCopy, nil
}

// Remove deletes the agent file, so launchd does not start the server at the
// next login. A running server stays: launchd keeps the job it has loaded.
func (a Agent) Remove() error {
	switch st, err := a.State(); {
	case err != nil:
		return err
	case st == Off:
		return nil
	case st == OtherCopy:
		return ErrOtherCopy
	}
	return os.Remove(a.plistPath())
}

// Start loads the written agent, replacing a loaded one, and launchd starts
// the server. The port must be free.
func (a Agent) Start(ctx context.Context) error {
	wait := a.wait
	if wait == nil {
		wait = time.Sleep
	}
	domain := "gui/" + strconv.Itoa(a.UID)
	service := domain + "/" + Label
	run := func(args ...string) error {
		_, err := a.Runner.Run(ctx, launchctl, args...)
		return err
	}
	if run("print", domain) != nil {
		return ErrNoSession
	}
	if run("print", service) == nil {
		_ = run("bootout", service)
		// bootout returns before the old process has exited.
		for i := 0; run("print", service) == nil; i++ {
			if i >= 30 {
				return errors.New("the previous agent did not stop")
			}
			wait(500 * time.Millisecond)
		}
	}
	if err := run("enable", service); err != nil {
		return fmt.Errorf("launchctl enable: %w", err)
	}
	var err error
	for range 3 {
		if err = run("bootstrap", domain, a.plistPath()); err == nil {
			return nil
		}
		wait(time.Second)
	}
	return fmt.Errorf("launchctl bootstrap: %w", err)
}

const plistTemplate = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>@LABEL@</string>
	<key>ProgramArguments</key>
	<array>
@ARGS@
	</array>
	<key>WorkingDirectory</key>
	<string>@DIR@</string>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>@PATH@</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>ThrottleInterval</key>
	<integer>10</integer>
	<key>StandardOutPath</key>
	<string>@LOG@</string>
	<key>StandardErrorPath</key>
	<string>@LOG@</string>
</dict>
</plist>
`
