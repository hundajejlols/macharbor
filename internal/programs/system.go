package programs

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Mac is the System of this Mac. The caller adds OrbStackReady and
// TailscaleReady.
func Mac() System {
	home, _ := os.UserHomeDir()
	arch := "amd64"
	if v, err := syscall.SysctlUint32("hw.optional.arm64"); err == nil && v == 1 { // also when Rosetta runs us
		arch = "arm64"
	}
	version, _ := syscall.Sysctl("kern.osproductversion")
	major, _, _ := strings.Cut(version, ".")
	macOS, _ := strconv.Atoi(major)
	return System{
		Arch: arch, MacOS: macOS, Home: home,
		Exists:         func(p string) bool { _, err := os.Stat(p); return err == nil },
		Download:       download,
		CheckPackage:   checkPackage,
		InstallPackage: installPackage,
		UnpackApp:      unpackApp,
		Brew:           brew,
		CaskDownload:   caskDownload,
		Open:           func(ctx context.Context, app string) error { return run(ctx, nil, "/usr/bin/open", "-a", app) },
	}
}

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

// run runs a command in its own process group. Canceling ends the whole group:
// Homebrew downloads with curl, which would go on alone.
func run(ctx context.Context, setup func(*exec.Cmd), name string, args ...string) error {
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

func download(ctx context.Context, url, file string, progress func(done, total int64)) error {
	// A connection that went silent must not hold the queue for ever.
	ctx, giveUp := context.WithCancelCause(ctx)
	defer giveUp(nil)
	silent := errors.New("the server stopped answering")
	stalled := time.AfterFunc(stallTimeout, func() { giveUp(silent) })
	defer stalled.Stop()
	why := func(err error) error {
		if context.Cause(ctx) == silent {
			return silent
		}
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return why(fmt.Errorf("the download did not start: %w", err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the download did not start: %s", resp.Status)
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	total := max(resp.ContentLength, 0)
	var done int64
	buf := make([]byte, 256<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			stalled.Reset(stallTimeout)
			if _, err := f.Write(buf[:n]); err != nil {
				return err
			}
			done += int64(n)
			progress(done, total)
		}
		if err == io.EOF {
			return f.Close()
		}
		if err != nil {
			return why(fmt.Errorf("the download was interrupted: %w", err))
		}
	}
}

var stallTimeout = time.Minute // shorter in tests

const notarized = "Notarization: trusted by the Apple notary service"

func signedBy(team string) string { return `^ *1\. Developer ID Installer: .*\(` + team + `\)$` }

func checkPackage(ctx context.Context, file, team string) error {
	out, err := exec.CommandContext(ctx, "/usr/sbin/pkgutil", "--check-signature", file).Output()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || !signatureOK(string(out), team) {
		return errors.New("the signature of the downloaded file is not right, so it was not installed")
	}
	return nil
}

func signatureOK(out, team string) bool {
	return strings.Contains(out, notarized) && regexp.MustCompile("(?m)"+signedBy(team)).MatchString(out)
}

// rootScript installs the package $1 of team $2. Other programs of the user
// can write to the file until root has its own copy, so the signature is
// checked again there.
var rootScript = `set -e
d=$(/usr/bin/mktemp -d /private/var/tmp/macharbor.XXXXXX)
trap "/bin/rm -rf $d" EXIT
/bin/cp "$1" "$d/program.pkg"
/usr/sbin/pkgutil --check-signature "$d/program.pkg" > "$d/signature"
/usr/bin/grep -q "` + notarized + `" "$d/signature"
/usr/bin/grep -qE "` + strings.NewReplacer(`$`, `\$`, `\`, `\\`).Replace(signedBy(`TEAM`)) + `" "$d/signature"
/usr/sbin/installer -pkg "$d/program.pkg" -target / >&2`

// asAdministrator makes macOS show its password window.
const asAdministrator = " with administrator privileges"

// passwordWindow is the AppleScript that runs rootScript for a package of team.
// Its arguments are the package and the text of the window.
func passwordWindow(team string) string {
	quote := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	script := strings.Replace(rootScript, "TEAM", team, 1)
	return `on run {pkgPath, msg}
with timeout of 86400 seconds
do shell script "/bin/sh -c " & quoted form of "` + quote.Replace(script) + `" & " sh " & quoted form of pkgPath with prompt msg` + asAdministrator + `
end timeout
end run`
}

// installPackage runs rootScript through the password window of macOS.
// MacHarbor never sees the password.
func installPackage(ctx context.Context, file, team, prompt string, started func()) error {
	watchCtx, stop := context.WithCancel(ctx)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		for since := time.Now(); watchCtx.Err() == nil; sleep(watchCtx, 500*time.Millisecond) {
			if installerStarted("/private/var/tmp/macharbor.*", 0, since) {
				started()
				return
			}
		}
	}()
	err := run(ctx, nil, "/usr/bin/osascript", "-e", passwordWindow(team), file, prompt)
	stop()
	<-watched
	return windowError(err, os.Getenv("SSH_CONNECTION") != "")
}

// installerStarted looks for the folder that rootScript makes first.
func installerStarted(pattern string, uid uint32, since time.Time) bool {
	dirs, _ := filepath.Glob(pattern)
	for _, dir := range dirs {
		st, err := os.Lstat(dir)
		if err != nil || st.ModTime().Before(since.Truncate(time.Second)) {
			continue
		}
		if sys, ok := st.Sys().(*syscall.Stat_t); ok && sys.Uid == uid {
			return true
		}
	}
	return false
}

// windowError explains the errors of the password window. A process that was
// started over SSH cannot show one; macOS then only says "incorrect".
func windowError(err error, ssh bool) error {
	switch {
	case err != nil && strings.Contains(err.Error(), "(-128)"):
		return errors.New("the password window on the Mac was closed")
	case err != nil && ssh && strings.Contains(err.Error(), "(-60007)"):
		return errors.New("macOS shows no password window when MacHarbor was started over SSH. Finish the setup with the start at login, then try again under Programs")
	}
	return err
}

func unpackApp(ctx context.Context, archive, app, team string) error {
	dir := filepath.Join(filepath.Dir(archive), "unpacked")
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	if err := run(ctx, nil, "/usr/bin/tar", "-xzf", archive, "-C", dir); err != nil {
		return err
	}
	fresh := filepath.Join(dir, filepath.Base(app))
	// The same rule as for packages: from this maker, and seen by Apple. The
	// archive has no ticket of Apple inside, so codesign asks Apple for it.
	rule := `=anchor apple generic and certificate leaf[subject.OU] = "` + team + `" and notarized`
	if err := run(ctx, nil, "/usr/bin/codesign", "--verify", "--strict", "--deep", "--check-notarization", "-R", rule, fresh); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("the signature of the downloaded file is not right, so it was not installed")
	}
	if err := os.RemoveAll(app); err != nil {
		return err
	}
	return os.Rename(fresh, app)
}

func brewCommand(cmd *exec.Cmd) {
	cmd.Env = append(os.Environ(), "PATH=/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin",
		"NONINTERACTIVE=1", "HOMEBREW_NO_ENV_HINTS=1", "HOMEBREW_NO_INSTALL_CLEANUP=1", "HOMEBREW_NO_COLOR=1")
}

func brew(ctx context.Context, line func(string), args ...string) error {
	r, w := io.Pipe()
	read := make(chan struct{})
	go func() {
		defer close(read)
		sc := bufio.NewScanner(r)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			line(sc.Text())
		}
		_, _ = io.Copy(io.Discard, r)
	}()
	err := run(ctx, func(cmd *exec.Cmd) { brewCommand(cmd); cmd.Stdout = w }, brewBin, args...)
	_ = w.Close()
	<-read
	return err
}

var caskURL = regexp.MustCompile(`"url": *"(https://[^"]+)"`)

func caskDownload(ctx context.Context, cask string) (func() int64, int64) {
	none := func() int64 { return 0 }
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, brewBin, "info", "--json=v2", "--cask", cask)
	brewCommand(cmd)
	out, err := cmd.Output()
	m := caskURL.FindSubmatch(out)
	if err != nil || m == nil {
		return none, 0
	}
	url := string(m[1])
	home, err := os.UserHomeDir()
	if err != nil {
		return none, 0
	}
	// Homebrew adds ".incomplete" until the file is complete.
	pattern := filepath.Join(home, "Library", "Caches", "Homebrew", "downloads", "*--"+strings.TrimSuffix(path.Base(url), path.Ext(url))+"*")
	have := func() int64 {
		var n int64
		files, _ := filepath.Glob(pattern)
		for _, f := range files {
			if st, err := os.Stat(f); err == nil {
				n = max(n, st.Size())
			}
		}
		return n
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return have, 0
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return have, 0
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return have, 0
	}
	return have, max(resp.ContentLength, 0)
}
