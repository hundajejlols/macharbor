package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unicode"

	"golang.org/x/term"

	"github.com/hundajejlols/macharbor/internal/autostart"
	"github.com/hundajejlols/macharbor/internal/update"
)

// exitUpdateAvailable is the exit code of `update --check` when a newer
// release exists.
const exitUpdateAvailable = 10

const agentLabel = autostart.Label

// updateDeps is what `macharbor update` needs from the outside.
type updateDeps struct {
	version        string // running version
	exe            string // path of the running binary, may be a symlink
	stdin          io.Reader
	stdout, stderr io.Writer
	isTTY          func() bool // whether stdin can answer a question
	agentLoaded    func() bool // whether the launchd agent is installed
	endpoint, base string      // "" for GitHub
	key            ed25519.PublicKey
}

func defaultUpdateDeps(in *os.File, errw io.Writer) (updateDeps, error) {
	exe, err := os.Executable()
	if err != nil {
		return updateDeps{}, err
	}
	return updateDeps{
		version:     version,
		exe:         exe,
		stdin:       in,
		stdout:      os.Stdout,
		stderr:      errw,
		isTTY:       func() bool { return term.IsTerminal(int(in.Fd())) },
		agentLoaded: launchdAgentLoaded,
	}, nil
}

// fail prints err and returns the exit code for an error.
func (d updateDeps) fail(err error) int {
	fmt.Fprintln(d.stderr, "Error:", strings.TrimPrefix(err.Error(), "update: "))
	return 1
}

func launchdAgentLoaded() bool {
	return exec.Command("/bin/launchctl", "print", "gui/"+strconv.Itoa(os.Getuid())+"/"+agentLabel).Run() == nil
}

// updateCmd installs the latest release, or the previous binary with
// --rollback, after the user agreed. It never restarts a running server.
func updateCmd(ctx context.Context, prog string, args []string, d updateDeps) int {
	fs := flag.NewFlagSet(prog+" update", flag.ContinueOnError)
	fs.SetOutput(d.stderr)
	check := fs.Bool("check", false, "only tell whether a newer release exists (exit code 10 if so)")
	yes := fs.Bool("yes", false, "do not ask before installing")
	rollback := fs.Bool("rollback", false, "go back to the version before the last update")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 || (*check && (*yes || *rollback)) {
		fmt.Fprintf(d.stderr, "usage: %s update [--check | --rollback] [--yes]\n", prog)
		return 2
	}
	exe, err := filepath.EvalSymlinks(d.exe)
	if err != nil {
		return d.fail(err)
	}
	in := &update.Installer{
		Exe:     exe,
		Current: d.version,
		Base:    d.base,
		Key:     d.key,
		Progress: func(step string) {
			fmt.Fprintln(d.stdout, map[string]string{
				"downloading": "Downloading...",
				"verifying":   "Verifying...",
				"installing":  "Installing...",
			}[step])
		},
	}
	brew := update.InstallMethod(exe) == "brew"
	if *rollback {
		if brew {
			return d.fail(errors.New("MacHarbor was installed with Homebrew, which keeps its own versions"))
		}
		return rollbackCmd(ctx, d, in, *yes)
	}

	if !update.IsReleaseVersion(d.version) {
		return d.fail(fmt.Errorf("This is a local build (%s). Only releases can be updated.", d.version))
	}
	rel, err := update.FetchLatest(ctx, nil, d.endpoint, d.version)
	if err != nil {
		return d.fail(fmt.Errorf("cannot check for updates: %w", err))
	}
	if !update.Newer(d.version, rel.Tag) {
		fmt.Fprintf(d.stdout, "MacHarbor %s is up to date.\n", d.version)
		return 0
	}
	fmt.Fprintf(d.stdout, "MacHarbor %s -> %s\n", d.version, rel.Tag)
	if *check {
		return exitUpdateAvailable
	}
	if brew {
		fmt.Fprintf(d.stdout, "MacHarbor was installed with Homebrew. To update it, run:\n  %s\n", update.BrewCommand)
		return 1
	}
	if err := in.CheckWritable(); err != nil {
		return d.fail(err)
	}
	if notes := strings.TrimSpace(printable(rel.Notes)); notes != "" {
		fmt.Fprintf(d.stdout, "\n%s\n\n", notes)
	}
	if !*yes && !confirm(ctx, d, "Install?") {
		return 1
	}
	if err := in.Install(ctx, rel.Tag); err != nil {
		return d.fail(err)
	}
	fmt.Fprintf(d.stdout, "Updated to %s. The previous version is kept; to go back, run: %s update --rollback\n", rel.Tag, shellQuote(exe))
	printRestartHelp(d)
	return 0
}

// runUpdate runs updateCmd until it ends or the user interrupts it. A closed
// terminal window (SIGHUP) counts, so that it does not leave a partial download.
func runUpdate(prog string, args []string, d updateDeps) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	return updateCmd(ctx, prog, args, d)
}

// shellQuote quotes s for a command line the user can paste into a shell.
func shellQuote(s string) string {
	safe := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-", r)
	}
	if s != "" && strings.IndexFunc(s, func(r rune) bool { return !safe(r) }) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func rollbackCmd(ctx context.Context, d updateDeps, in *update.Installer, yes bool) int {
	prev, err := in.Previous(ctx)
	if err == nil {
		err = in.CheckWritable()
	}
	if err == nil {
		fmt.Fprintf(d.stdout, "MacHarbor %s -> %s\n", d.version, printable(prev))
		if !yes && !confirm(ctx, d, "Restore?") {
			return 1
		}
		err = in.Rollback(ctx, prev)
	}
	if err != nil {
		return d.fail(err)
	}
	fmt.Fprintf(d.stdout, "Restored %s.\n", printable(prev))
	printRestartHelp(d)
	return 0
}

// confirm asks question and reports whether the answer is yes. Without a
// terminal nobody can answer, so it refuses.
func confirm(ctx context.Context, d updateDeps, question string) bool {
	if !d.isTTY() {
		fmt.Fprintln(d.stderr, "Error: this needs your confirmation; run it in a terminal or pass --yes")
		return false
	}
	fmt.Fprint(d.stdout, question+" [y/N] ")
	answer := make(chan string, 1)
	go func() { // a read from a terminal cannot be cancelled
		line, _ := bufio.NewReader(d.stdin).ReadString('\n')
		answer <- line
	}()
	select {
	case a := <-answer:
		switch strings.ToLower(strings.TrimSpace(a)) {
		case "y", "yes":
			return true
		}
	case <-ctx.Done():
		fmt.Fprintln(d.stdout)
	}
	fmt.Fprintln(d.stdout, "Nothing was changed.")
	return false
}

func printRestartHelp(d updateDeps) {
	fmt.Fprint(d.stdout, `
Restart MacHarbor to use it (this signs out the panel and closes open consoles;
containers and machines keep running):
`)
	if d.agentLoaded() {
		fmt.Fprintln(d.stdout, "  launchctl kickstart -k gui/$(id -u)/"+agentLabel)
		return
	}
	fmt.Fprintln(d.stdout, "  Stop `macharbor serve` and start it again.")
}

// printable makes untrusted text safe for a terminal: it drops control
// characters (escape sequences could move the cursor or hide text) and
// characters that change the text direction, but keeps newlines and tabs.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == '\t':
			return r
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, s)
}
