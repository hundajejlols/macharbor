package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// Console limits.
const (
	markerScanBytes = 4 << 10         // the PID marker must appear within this much output
	consoleKillWait = 2 * time.Second // SIGHUP → SIGKILL grace
	consoleReapWait = 1 * time.Second // after SIGKILL, how long Close waits for the exit
	// consoleDialTimeout bounds the connection to a console socket.
	consoleDialTimeout = 5 * time.Second
	remoteDialTimeout  = 15 * time.Second
	cleanupTimeout     = 6 * time.Second // guest-side cleanup bound
	// markerGrace is how long Close waits for a marker that may already be
	// in the PTY but not yet parsed, so guest cleanup is not skipped.
	markerGrace = 200 * time.Millisecond
)

// markerWait bounds how long output is scanned for the PID marker. A variable
// so tests need not wait 5 s.
var markerWait = 5 * time.Second

// Consoles counts open consoles: enforces the cap and lets shutdown wait.
// All methods are safe for concurrent use, Wait included.
type Consoles struct {
	mu   sync.Mutex
	n    int
	idle chan struct{} // closed while n == 0
}

// NewConsoles returns an empty counter.
func NewConsoles() *Consoles {
	idle := make(chan struct{})
	close(idle)
	return &Consoles{idle: idle}
}

// acquire takes a slot; false when max consoles are already open.
func (c *Consoles) acquire(max int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n >= max {
		return false
	}
	if c.n == 0 {
		c.idle = make(chan struct{})
	}
	c.n++
	return true
}

// release frees a slot taken by acquire.
func (c *Consoles) release() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n--
	if c.n == 0 {
		close(c.idle)
	}
}

// Wait reports whether every console closed within timeout.
func (c *Consoles) Wait(timeout time.Duration) bool {
	c.mu.Lock()
	idle := c.idle
	c.mu.Unlock()
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-idle:
		return true
	case <-t.C:
		return false
	}
}

// markerFilter strips the PID marker (PIDMarkerPrefix + digits +
// PIDMarkerSuffix) from the start of console output. It holds back only bytes
// that may still turn out to be part of the marker, and gives up after
// markerScanBytes of input or once the deadline has passed, releasing what it
// holds unchanged.
type markerFilter struct {
	held     []byte
	scanned  int
	done     bool
	deadline time.Time
	now      func() time.Time
}

func newMarkerFilter() *markerFilter {
	return &markerFilter{deadline: time.Now().Add(markerWait), now: time.Now}
}

// feed takes the next chunk of output and returns what may be passed on, the
// marker's PID once seen, and whether scanning has finished.
func (f *markerFilter) feed(p []byte) (out []byte, pid string, done bool) {
	if f.done {
		return p, "", true
	}
	f.scanned += len(p)
	buf := append(f.held, p...)
	f.held = nil

	prefix := []byte(engine.PIDMarkerPrefix)
	suffix := engine.PIDMarkerSuffix[0]
	for from := 0; from < len(buf); {
		i := bytes.Index(buf[from:], prefix)
		if i < 0 {
			break
		}
		start := from + i
		j := start + len(prefix)
		for j < len(buf) && buf[j] >= '0' && buf[j] <= '9' {
			j++
		}
		switch {
		case j == len(buf): // marker may still be arriving
			out = append(out, buf[:start]...)
			f.held = append([]byte(nil), buf[start:]...)
			return f.finish(out)
		case buf[j] == suffix && j > start+len(prefix):
			pid = string(buf[start+len(prefix) : j])
			out = append(out, buf[:start]...)
			out = append(out, buf[j+1:]...)
			f.done = true
			return out, pid, true
		default: // not a marker; look further
			from = start + 1
		}
	}
	// Hold a trailing partial prefix; it may complete in the next chunk.
	keep := 0
	for k := min(len(prefix)-1, len(buf)); k > 0; k-- {
		if bytes.HasSuffix(buf, prefix[:k]) {
			keep = k
			break
		}
	}
	out = append(out, buf[:len(buf)-keep]...)
	if keep > 0 {
		f.held = append([]byte(nil), buf[len(buf)-keep:]...)
	}
	return f.finish(out)
}

// finish ends scanning when the byte or time budget is spent.
func (f *markerFilter) finish(out []byte) ([]byte, string, bool) {
	if f.scanned >= markerScanBytes || !f.now().Before(f.deadline) {
		out = append(out, f.flush()...)
	}
	return out, "", f.done
}

// flush ends scanning and returns the bytes still held.
func (f *markerFilter) flush() []byte {
	f.done = true
	h := f.held
	f.held = nil
	return h
}

type ptyChunk struct {
	data []byte
	err  error
}

// errConsoleClosed is returned by Read and Write after Close.
var errConsoleClosed = errors.New("console closed")

// consoleSession is an engine console: a command running in a PTY, or a Unix
// socket such as the serial line of a VM (then cmd and pty are nil). Read, Write,
// Resize, Wait and Close are safe for concurrent use.
type consoleSession struct {
	cmd  *exec.Cmd
	pty  *os.File
	io   io.ReadWriteCloser // the PTY or the socket
	spec engine.ConsoleSpec

	chunks   chan ptyChunk // PTY output from the pump goroutine
	closed   chan struct{} // closed by Close
	exited   chan struct{} // closed once the process has been reaped
	exitCode int           // valid after exited
	waitErr  error         // valid after exited

	readMu  sync.Mutex // serialises Read; guards the fields below
	pending []byte     // output not yet returned
	readErr error      // PTY read error, returned once pending is drained

	// The marker is parsed by the pump (not Read), so the PID is known even
	// if nobody reads. filterMu is held across feed+send so the deadline
	// flush cannot reorder output.
	filterMu   sync.Mutex
	filter     *markerFilter // nil when the spec has no marker
	timer      *time.Timer   // marker deadline (AfterFunc)
	markerOnce sync.Once
	markerDone chan struct{} // closed once marker scanning has ended

	mu        sync.Mutex // guards pid, isClosed; held across Resize/Close of the PTY
	pid       string
	isClosed  bool
	closeOnce sync.Once
	closeDone chan struct{}
}

// startConsole runs spec.Argv in a new session on an 80x24 PTY with
// TERM=xterm-256color.
func startConsole(spec engine.ConsoleSpec) (*consoleSession, error) {
	if spec.DialUnix != "" {
		return dialConsole(spec)
	}
	if spec.Dial != nil {
		ctx, cancel := context.WithTimeout(context.Background(), remoteDialTimeout)
		defer cancel()
		conn, err := spec.Dial(ctx)
		if err != nil {
			return nil, err
		}
		return connSession(conn, spec, func() {}), nil
	}
	if len(spec.Argv) == 0 {
		return nil, errors.New("empty console command")
	}
	cmd := exec.Command(spec.Argv[0], spec.Argv[1:]...)
	if spec.Dir != "" {
		cmd.Dir = spec.Dir
	}
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	cmd.Env = append(cmd.Env, spec.Env...)
	f, err := pty.StartWithAttrs(cmd, &pty.Winsize{Cols: 80, Rows: 24},
		&syscall.SysProcAttr{Setsid: true, Setctty: true})
	if err != nil {
		return nil, err
	}
	s := &consoleSession{
		cmd:        cmd,
		pty:        f,
		io:         f,
		spec:       spec,
		chunks:     make(chan ptyChunk),
		closed:     make(chan struct{}),
		exited:     make(chan struct{}),
		closeDone:  make(chan struct{}),
		markerDone: make(chan struct{}),
	}
	if spec.PIDMarker {
		s.filter = newMarkerFilter()
		s.timer = time.AfterFunc(markerWait, s.markerDeadline)
	} else {
		s.endMarker()
	}
	go s.pump()
	go s.reap()
	return s, nil
}

// openSockets holds the console sockets in use. A serial line serves one
// connection at a time.
var openSockets sync.Map

// dialConsole opens a console on a Unix socket. It ends when either side
// closes the connection; there is no process and no exit code.
func dialConsole(spec engine.ConsoleSpec) (*consoleSession, error) {
	if _, used := openSockets.LoadOrStore(spec.DialUnix, true); used {
		return nil, errors.New("this console is already open in another window")
	}
	conn, err := net.DialTimeout("unix", spec.DialUnix, consoleDialTimeout)
	if err != nil {
		openSockets.Delete(spec.DialUnix)
		return nil, err
	}
	return connSession(conn, spec, func() { openSockets.Delete(spec.DialUnix) }), nil
}

// connSession is a console on a connection; ended runs when it is over.
func connSession(conn io.ReadWriteCloser, spec engine.ConsoleSpec, ended func()) *consoleSession {
	s := &consoleSession{
		io:         conn,
		spec:       spec,
		chunks:     make(chan ptyChunk),
		closed:     make(chan struct{}),
		exited:     make(chan struct{}),
		closeDone:  make(chan struct{}),
		markerDone: make(chan struct{}),
	}
	s.endMarker()
	go func() {
		s.pump()
		_ = conn.Close()
		ended()
		close(s.exited)
	}()
	return s
}

// pump copies PTY output, with the marker stripped, to s.chunks. The PTY fd
// is in blocking mode, so Close cannot interrupt its read; it ends when the
// child side closes.
func (s *consoleSession) pump() {
	defer s.endMarker()
	for {
		buf := make([]byte, 32<<10)
		n, err := s.io.Read(buf)
		if n > 0 && !s.emit(buf[:n]) {
			return
		}
		if err != nil {
			// The master reports EIO once the child side is gone.
			if errors.Is(err, syscall.EIO) || errors.Is(err, os.ErrClosed) {
				err = io.EOF
			}
			s.filterMu.Lock()
			defer s.filterMu.Unlock()
			if held := s.flushMarker(); len(held) > 0 && !s.send(ptyChunk{data: held}) {
				return
			}
			s.send(ptyChunk{err: err})
			return
		}
	}
}

// emit filters one PTY read and sends the result; false after Close.
func (s *consoleSession) emit(data []byte) bool {
	s.filterMu.Lock()
	defer s.filterMu.Unlock()
	if s.filter != nil && !s.filter.done {
		out, pid, done := s.filter.feed(data)
		if pid != "" {
			s.mu.Lock()
			s.pid = pid
			s.mu.Unlock()
		}
		if done {
			s.timer.Stop()
			s.endMarker()
		}
		data = out
	}
	if len(data) == 0 {
		return true
	}
	return s.send(ptyChunk{data: data})
}

// markerDeadline releases held output when no marker arrived in time.
func (s *consoleSession) markerDeadline() {
	s.filterMu.Lock()
	defer s.filterMu.Unlock()
	if held := s.flushMarker(); len(held) > 0 {
		s.send(ptyChunk{data: held})
	}
}

// flushMarker ends scanning and returns held bytes. Caller holds filterMu.
func (s *consoleSession) flushMarker() []byte {
	if s.filter == nil || s.filter.done {
		return nil
	}
	s.timer.Stop()
	held := s.filter.flush()
	s.endMarker()
	return held
}

func (s *consoleSession) endMarker() {
	s.markerOnce.Do(func() { close(s.markerDone) })
}

// send hands a chunk to Read; false once the session is closed.
func (s *consoleSession) send(c ptyChunk) bool {
	select {
	case s.chunks <- c:
		return true
	case <-s.closed:
		return false
	}
}

func (s *consoleSession) reap() {
	err := s.cmd.Wait()
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		s.exitCode = ee.ExitCode() // -1 when killed by a signal
	default:
		s.exitCode = -1
		s.waitErr = err
	}
	close(s.exited)
}

// PID is the guest PID from the marker, or "" if none was seen (yet).
func (s *consoleSession) PID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pid
}

// Read returns PTY output with the PID marker stripped. It returns io.EOF
// when the process side of the PTY is gone and errConsoleClosed after Close.
func (s *consoleSession) Read(p []byte) (int, error) {
	s.readMu.Lock()
	defer s.readMu.Unlock()
	for len(s.pending) == 0 {
		if s.readErr != nil {
			return 0, s.readErr
		}
		select {
		case <-s.closed:
			return 0, errConsoleClosed
		case c := <-s.chunks:
			s.pending, s.readErr = c.data, c.err
		}
	}
	n := copy(p, s.pending)
	s.pending = s.pending[n:]
	return n, nil
}

// Write sends input to the PTY.
func (s *consoleSession) Write(p []byte) (int, error) {
	select {
	case <-s.closed:
		return 0, errConsoleClosed
	default:
	}
	return s.io.Write(p)
}

// Resize sets the PTY window size.
func (s *consoleSession) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 || cols > 0xffff || rows > 0xffff {
		return errors.New("invalid console size")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.isClosed {
		return errConsoleClosed
	}
	if r, ok := s.io.(interface{ Resize(cols, rows int) error }); ok {
		return r.Resize(cols, rows)
	}
	if s.pty == nil {
		return nil // a serial line has no window size
	}
	return pty.Setsize(s.pty, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

// Wait waits for the process and returns its exit code (-1 if it was killed
// by a signal). err is set only when waiting itself failed.
func (s *consoleSession) Wait() (exitCode int, err error) {
	<-s.exited
	return s.exitCode, s.waitErr
}

// Close ends the console: closes the PTY, sends SIGHUP to the process group
// and SIGKILL after 2 s, and concurrently runs spec.Cleanup for the marker
// PID (6 s bound). It is idempotent; every call returns once cleanup is done.
func (s *consoleSession) Close() {
	s.closeOnce.Do(func() {
		defer close(s.closeDone)
		if s.spec.Cleanup != nil {
			// The marker may be in the PTY but not parsed yet.
			select {
			case <-s.markerDone:
			case <-time.After(markerGrace):
			}
		}
		s.mu.Lock()
		s.isClosed = true
		pid := s.pid
		close(s.closed)
		_ = s.io.Close()
		s.mu.Unlock()

		var wg sync.WaitGroup
		if s.spec.Cleanup != nil {
			if pid == "" {
				slog.Warn("console cleanup skipped: no PID marker seen")
			} else {
				wg.Add(1)
				go func() {
					defer wg.Done()
					ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
					defer cancel()
					if err := s.spec.Cleanup(ctx, pid); err != nil {
						slog.Warn("console cleanup", "err", err)
					}
				}()
			}
		}
		s.killGroup()
		wg.Wait()
	})
	<-s.closeDone
}

// killGroup sends SIGHUP to the session's process group, then SIGKILL if the
// process has not exited within consoleKillWait.
func (s *consoleSession) killGroup() {
	if s.cmd == nil {
		return
	}
	pgid := s.cmd.Process.Pid // Setsid: the child leads its own group
	_ = syscall.Kill(-pgid, syscall.SIGHUP)
	t := time.NewTimer(consoleKillWait)
	defer t.Stop()
	select {
	case <-s.exited:
		return
	case <-t.C:
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	select {
	case <-s.exited:
	case <-time.After(consoleReapWait):
		slog.Warn("console process did not exit after SIGKILL", "pid", pgid)
	}
}
