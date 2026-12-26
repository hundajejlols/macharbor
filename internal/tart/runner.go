package tart

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/hundajejlols/macharbor/internal/engine"
)

const (
	defaultStartupTimeout = 30 * time.Second
	startupPollInterval   = 25 * time.Millisecond
	maxLogReadBytes       = 4 << 20 // 4 MiB cap when tailing runner logs
)

// runState records the detached `tart run` process and its loopback VNC endpoint.
// Persisted as <dataDir>/tart-runs/<name>.json with mode 0600.
type runState struct {
	PID         int       `json:"pid"`
	VNCAddr     string    `json:"vncAddr"`
	VNCPassword string    `json:"vncPassword"`
	StartedAt   time.Time `json:"startedAt"`
	Network     string    `json:"network,omitempty"`
	BridgeIf    string    `json:"bridgeIf,omitempty"`
}

type runOpts struct {
	Network  string
	BridgeIf string
}

type detachedRunner struct {
	tartBin        string
	dir            string
	startupTimeout time.Duration

	mu       sync.Mutex
	starting map[string]bool
}

func newDetachedRunner(tartBin, dir string) *detachedRunner {
	if tartBin == "" {
		tartBin = "tart"
	}
	return &detachedRunner{
		tartBin:        tartBin,
		dir:            dir,
		startupTimeout: defaultStartupTimeout,
		starting:       map[string]bool{},
	}
}

func (r *detachedRunner) isRunningOrStarting(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.starting[name] {
		return true
	}
	if st, ok, err := r.loadState(name); err == nil && ok && pidAlive(st.PID) {
		return true
	}
	return false
}

// forgetDead drops the run state of a VM that does not run.
func (r *detachedRunner) forgetDead(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.starting[name] {
		_ = r.removeState(name)
	}
}

func (r *detachedRunner) statePath(name string) (string, error) {
	if err := validateName(name); err != nil {
		return "", err
	}
	if filepath.Base(name) != name {
		return "", fmt.Errorf("invalid VM name %q", name)
	}
	return filepath.Join(r.dir, name+".json"), nil
}

func (r *detachedRunner) logPath(name string) (string, error) {
	if err := validateName(name); err != nil {
		return "", err
	}
	if filepath.Base(name) != name {
		return "", fmt.Errorf("invalid VM name %q", name)
	}
	return filepath.Join(r.dir, name+".log"), nil
}

// isLoopbackHost accepts only loopback hosts: 127.0.0.1, localhost, or ::1.
func isLoopbackHost(host string) bool {
	return host == "127.0.0.1" || host == "::1" || strings.EqualFold(host, "localhost")
}

// isLoopbackAddr validates that addr is a loopback host:port with a valid TCP port.
func isLoopbackAddr(addr string) bool {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil || !isLoopbackHost(host) {
		return false
	}
	port, err := strconv.Atoi(portStr)
	return err == nil && port >= 1 && port <= 65535
}

// parseVNCURL extracts a loopback VNC host:port and passphrase from a line
// emitted by `tart run --vnc-experimental`. Non-loopback hosts are rejected.
func parseVNCURL(line string) (addr, password string, ok bool) {
	idx := strings.Index(line, "vnc://")
	if idx < 0 {
		return "", "", false
	}
	raw := line[idx:]
	if end := strings.IndexFunc(raw, unicode.IsSpace); end >= 0 {
		raw = raw[:end]
	}
	raw = strings.TrimRight(raw, ".,;)'\"")
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "vnc" || u.User == nil {
		return "", "", false
	}
	pass, hasPass := u.User.Password()
	if !hasPass || pass == "" {
		return "", "", false
	}
	host := u.Hostname()
	portStr := u.Port()
	if !isLoopbackHost(host) {
		return "", "", false
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", "", false
	}
	return net.JoinHostPort(host, portStr), pass, true
}

// scanCompleteLinesForVNC scans only newline-terminated lines in b for a
// loopback VNC URL, ignoring any incomplete trailing fragment.
func scanCompleteLinesForVNC(b []byte) (addr, password string, ok bool) {
	lastNL := bytes.LastIndexByte(b, '\n')
	if lastNL < 0 {
		return "", "", false
	}
	for _, line := range strings.Split(string(b[:lastNL]), "\n") {
		if addr, pass, ok := parseVNCURL(line); ok {
			return addr, pass, true
		}
	}
	return "", "", false
}

var vncCredRe = regexp.MustCompile(`vnc://[^@\s]+@`)

// redactVNCURLs masks credentials inside any vnc:// URL so passphrases never
// appear in logs or error messages.
func redactVNCURLs(b []byte) []byte {
	return vncCredRe.ReplaceAll(b, []byte("vnc://:***@"))
}

// scrubPassphraseInFile overwrites any occurrence of passphrase in path with
// asterisks of equal length in place so the child's append offset is preserved.
func scrubPassphraseInFile(path, passphrase string) {
	if passphrase == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	needle := []byte(passphrase)
	mask := bytes.Repeat([]byte("*"), len(needle))
	if !bytes.Contains(data, needle) {
		return
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	for off := 0; off < len(data); {
		i := bytes.Index(data[off:], needle)
		if i < 0 {
			break
		}
		_, _ = f.WriteAt(mask, int64(off+i))
		off += i + len(needle)
	}
}

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}

// Start launches `tart run --no-graphics --vnc-experimental` in a new session,
// waits for the loopback VNC URL, scrubs the passphrase from the log file, and
// persists run state under <dir>/<name>.json (mode 0600).
func (r *detachedRunner) Start(ctx context.Context, name string, opts runOpts) (runState, error) {
	if err := validateName(name); err != nil {
		return runState{}, err
	}
	if opts.Network == "bridged" && !bridgeIfRe.MatchString(opts.BridgeIf) {
		return runState{}, engine.Invalid("invalid bridge interface")
	}

	r.mu.Lock()
	if r.starting[name] {
		r.mu.Unlock()
		return runState{}, engine.Conflict("VM is already starting")
	}
	if st, ok, err := r.loadState(name); err == nil && ok && pidAlive(st.PID) {
		r.mu.Unlock()
		return runState{}, engine.Conflict("VM is already running")
	}
	r.starting[name] = true
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.starting, name)
		r.mu.Unlock()
	}()

	if err := ensurePrivateDir(r.dir); err != nil {
		return runState{}, fmt.Errorf("create tart runs dir: %w", err)
	}
	logPath, err := r.logPath(name)
	if err != nil {
		return runState{}, err
	}
	// Remove any stale run state before starting.
	_ = r.removeState(name)

	logFile, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|os.O_APPEND, 0o600)
	if err != nil {
		return runState{}, fmt.Errorf("open tart log file: %w", err)
	}
	if err := logFile.Chmod(0o600); err != nil {
		_ = logFile.Close()
		return runState{}, fmt.Errorf("chmod tart log file: %w", err)
	}

	args := []string{"run", "--no-graphics", "--vnc-experimental"}
	if opts.Network == "bridged" {
		args = append(args, "--net-bridged="+opts.BridgeIf)
	}
	args = append(args, name)

	// Deliberately use exec.Command (not CommandContext) so the detached VM
	// continues running after the caller's HTTP request context is cancelled.
	cmd := exec.Command(r.tartBin, args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return runState{}, fmt.Errorf("start tart run: %w", err)
	}
	_ = logFile.Close()

	pid := cmd.Process.Pid
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	timeout := r.startupTimeout
	if timeout <= 0 {
		timeout = defaultStartupTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(startupPollInterval)
	defer ticker.Stop()

	killStarted := func() {
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(300 * time.Millisecond):
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			select {
			case <-done:
			case <-time.After(300 * time.Millisecond):
			}
		}
	}

	scanLogForVNC := func() (string, string, bool) {
		b, err := os.ReadFile(logPath)
		if err != nil || len(b) == 0 {
			return "", "", false
		}
		return scanCompleteLinesForVNC(b)
	}

	for {
		if addr, pass, ok := scanLogForVNC(); ok {
			scrubPassphraseInFile(logPath, pass)
			st := runState{
				PID:         pid,
				VNCAddr:     addr,
				VNCPassword: pass,
				StartedAt:   time.Now().UTC(),
				Network:     opts.Network,
				BridgeIf:    opts.BridgeIf,
			}
			if err := r.saveState(name, st); err != nil {
				killStarted()
				return runState{}, fmt.Errorf("save tart run state: %w", err)
			}
			return st, nil
		}

		select {
		case waitErr := <-done:
			excerpt := lastLogLineRedacted(logPath)
			if excerpt != "" {
				return runState{}, fmt.Errorf("tart run exited during startup: %s", excerpt)
			}
			if waitErr != nil {
				return runState{}, fmt.Errorf("tart run exited during startup: %w", waitErr)
			}
			return runState{}, errors.New("tart run exited during startup before VNC became ready")
		case <-ctx.Done():
			killStarted()
			return runState{}, ctx.Err()
		case <-timer.C:
			killStarted()
			return runState{}, fmt.Errorf("timed out waiting for Tart VNC display after %s", timeout)
		case <-ticker.C:
		}
	}
}

func lastLogLineRedacted(path string) string {
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 {
		return ""
	}
	b = redactVNCURLs(b)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return ""
}

func (r *detachedRunner) loadState(name string) (runState, bool, error) {
	p, err := r.statePath(name)
	if err != nil {
		return runState{}, false, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return runState{}, false, nil
		}
		return runState{}, false, err
	}
	var st runState
	if err := json.Unmarshal(b, &st); err != nil {
		return runState{}, false, fmt.Errorf("parse tart run state %s: %w", name, err)
	}
	return st, true, nil
}

func (r *detachedRunner) saveState(name string, st runState) error {
	p, err := r.statePath(name)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return writePrivateFile(p, b)
}

func (r *detachedRunner) removeState(name string) error {
	p, err := r.statePath(name)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (r *detachedRunner) removeAll(name string) error {
	var firstErr error
	if err := r.removeState(name); err != nil {
		firstErr = err
	}
	if lp, err := r.logPath(name); err == nil {
		if err := os.Remove(lp); err != nil && !errors.Is(err, os.ErrNotExist) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// hasLiveDisplay reports whether name has a valid run state backed by a live PID.
// Stale or corrupt state files are cleaned up automatically.
func (r *detachedRunner) hasLiveDisplay(name string) bool {
	st, ok, err := r.loadState(name)
	if err != nil {
		_ = r.removeState(name)
		return false
	}
	if !ok {
		return false
	}
	if !pidAlive(st.PID) || !isLoopbackAddr(st.VNCAddr) || st.VNCPassword == "" {
		_ = r.removeState(name)
		return false
	}
	return true
}

func (r *detachedRunner) readLogsTail(name string, tail int) ([]byte, error) {
	lp, err := r.logPath(name)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(lp)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, engine.ErrUnsupported
		}
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	truncated := false
	if info.Size() > maxLogReadBytes {
		if _, err := f.Seek(info.Size()-maxLogReadBytes, io.SeekStart); err != nil {
			return nil, err
		}
		truncated = true
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	if truncated {
		if i := bytes.IndexByte(raw, '\n'); i >= 0 {
			raw = raw[i+1:]
		}
	}
	raw = redactVNCURLs(raw)
	if tail <= 0 || len(raw) == 0 {
		return raw, nil
	}
	hasTrailingNL := raw[len(raw)-1] == '\n'
	trimmed := bytes.TrimSuffix(raw, []byte("\n"))
	lines := bytes.Split(trimmed, []byte("\n"))
	if len(lines) > tail {
		lines = lines[len(lines)-tail:]
	}
	out := bytes.Join(lines, []byte("\n"))
	if hasTrailingNL {
		out = append(out, '\n')
	}
	return out, nil
}
