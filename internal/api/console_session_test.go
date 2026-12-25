package api

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// outputCollector drains a session in the background so tests can wait for
// text to appear.
type outputCollector struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func collect(s *consoleSession) *outputCollector {
	c := &outputCollector{}
	go func() {
		p := make([]byte, 1024)
		for {
			n, err := s.Read(p)
			c.mu.Lock()
			c.buf.Write(p[:n])
			c.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return c
}

func (c *outputCollector) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

func (c *outputCollector) waitFor(t *testing.T, want string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if out := c.String(); strings.Contains(out, want) {
			return out
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("output never contained %q; got %q", want, c.String())
	return ""
}

func startHelper(t *testing.T, marker bool) (*consoleSession, <-chan string) {
	t.Helper()
	spec, cleaned := helperSpec(t, marker)
	s, err := startConsole(spec)
	if err != nil {
		t.Fatalf("startConsole: %v", err)
	}
	t.Cleanup(s.Close)
	return s, cleaned
}

func writeLine(t *testing.T, s *consoleSession, line string) {
	t.Helper()
	if _, err := s.Write([]byte(line + "\n")); err != nil {
		t.Fatalf("write %q: %v", line, err)
	}
}

func waitPIDFile(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
			pid, err := strconv.Atoi(string(b))
			if err != nil {
				t.Fatalf("pidfile: %v", err)
			}
			return pid
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("pidfile never written")
	return 0
}

func TestMarkerStripped(t *testing.T) {
	s, _ := startHelper(t, true)
	out := collect(s)
	writeLine(t, s, "hi")
	got := out.waitFor(t, "ECHO hi")
	if strings.Contains(got, "\x1b]7777;") {
		t.Fatalf("marker leaked: %q", got)
	}
	path := filepath.Join(t.TempDir(), "pid")
	writeLine(t, s, "pidfile "+path)
	pid := waitPIDFile(t, path)
	if s.PID() != strconv.Itoa(pid) {
		t.Fatalf("session pid %q, helper pid %d", s.PID(), pid)
	}
}

func TestMarkerSplitAcrossReads(t *testing.T) {
	f := newMarkerFilter()
	var out []byte
	var pid string
	var done bool
	for _, chunk := range []string{"\x1b]77", "77;42", "\aok"} {
		var o []byte
		o, pid, done = f.feed([]byte(chunk))
		out = append(out, o...)
	}
	if pid != "42" || string(out) != "ok" || !done {
		t.Fatalf("pid %q out %q done %v", pid, out, done)
	}
}

func TestMarkerAbsentPassesThrough(t *testing.T) {
	f := newMarkerFilter()
	in := append([]byte("hello"), bytes.Repeat([]byte("x"), 4096)...)
	var out []byte
	var pid string
	var done bool
	for _, chunk := range [][]byte{in[:5], in[5:]} {
		var o []byte
		o, pid, done = f.feed(chunk)
		out = append(out, o...)
	}
	if !bytes.Equal(out, in) || pid != "" || !done {
		t.Fatalf("out len %d (equal %v) pid %q done %v", len(out), bytes.Equal(out, in), pid, done)
	}

	// A held partial prefix is released unchanged once the deadline passes.
	now := time.Now()
	f = newMarkerFilter()
	f.now = func() time.Time { return now }
	f.deadline = now.Add(markerWait)
	o, pid, done := f.feed([]byte("\x1b]77"))
	if len(o) != 0 || done {
		t.Fatalf("partial prefix not held: %q done %v", o, done)
	}
	now = now.Add(markerWait + time.Millisecond)
	o, pid, done = f.feed([]byte("x"))
	if string(o) != "\x1b]77x" || pid != "" || !done {
		t.Fatalf("after deadline: out %q pid %q done %v", o, pid, done)
	}
	// flush (used by the session's timer) returns what is held and finishes.
	f = newMarkerFilter()
	f.feed([]byte("\x1b]7777;1"))
	if got := string(f.flush()); got != "\x1b]7777;1" {
		t.Fatalf("flush %q", got)
	}
	if o, _, done := f.feed([]byte("y")); string(o) != "y" || !done {
		t.Fatalf("after flush: %q %v", o, done)
	}
}

func TestMarkerDeadlineReleasesHeldOutput(t *testing.T) {
	old := markerWait
	markerWait = 100 * time.Millisecond
	t.Cleanup(func() { markerWait = old })
	// The spec expects a marker but the helper prints only its first bytes;
	// they stay held until the deadline releases them.
	spec, _ := helperSpec(t, false)
	spec.PIDMarker = true
	s, err := startConsole(spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	out := collect(s)
	writeLine(t, s, "partial")
	out.waitFor(t, "\x1b]77")
	if s.PID() != "" {
		t.Fatalf("pid %q without marker", s.PID())
	}
}

func TestResizeReachesPTY(t *testing.T) {
	s, _ := startHelper(t, false)
	out := collect(s)
	if err := s.Resize(132, 40); err != nil {
		t.Fatal(err)
	}
	writeLine(t, s, "size")
	out.waitFor(t, "SIZE 132 40")
}

func TestCloseKillsProcessAndCleansUp(t *testing.T) {
	s, cleaned := startHelper(t, true)
	out := collect(s)
	path := filepath.Join(t.TempDir(), "pid")
	writeLine(t, s, "pidfile "+path)
	out.waitFor(t, "PIDFILE ok")
	pid := waitPIDFile(t, path)

	start := time.Now()
	s.Close()
	s.Close()
	for {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			break
		}
		if time.Since(start) > 3*time.Second {
			t.Fatal("process still alive 3 s after Close")
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case got := <-cleaned:
		if got != strconv.Itoa(pid) {
			t.Fatalf("cleanup pid %q, want %d", got, pid)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cleanup not called")
	}
	// Read unblocks after Close.
	if _, err := s.Read(make([]byte, 16)); err == nil {
		t.Fatal("read after close succeeded")
	}
}

func TestCloseWithoutMarkerSkipsCleanup(t *testing.T) {
	spec, cleaned := helperSpec(t, false)
	s, err := startConsole(spec)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	select {
	case pid := <-cleaned:
		t.Fatalf("cleanup called with %q", pid)
	default:
	}
}

func TestReadUnblocksOnClose(t *testing.T) {
	s, _ := startHelper(t, false)
	done := make(chan error, 1)
	go func() {
		p := make([]byte, 64)
		for {
			if _, err := s.Read(p); err != nil {
				done <- err
				return
			}
		}
	}()
	time.Sleep(50 * time.Millisecond)
	go s.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Read still blocked after Close")
	}
}

func TestExitCode(t *testing.T) {
	s, _ := startHelper(t, false)
	readErr := make(chan error, 1)
	go func() {
		p := make([]byte, 1024)
		for {
			if _, err := s.Read(p); err != nil {
				readErr <- err
				return
			}
		}
	}()
	writeLine(t, s, "exit 3")
	code, err := s.Wait()
	if err != nil || code != 3 {
		t.Fatalf("code %d err %v", code, err)
	}
	select {
	case err := <-readErr:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("read after exit: %v, want io.EOF", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Read did not end after the child exited")
	}
}

func TestCloseWithoutReadCleansUp(t *testing.T) {
	s, cleaned := startHelper(t, true)
	// Never call Read: the marker must still be parsed.
	deadline := time.Now().Add(5 * time.Second)
	for s.PID() == "" {
		if time.Now().After(deadline) {
			t.Fatal("marker PID never seen without Read")
		}
		time.Sleep(5 * time.Millisecond)
	}
	pid := s.PID()
	s.Close()
	select {
	case got := <-cleaned:
		if got != pid {
			t.Fatalf("cleanup pid %q, want %q", got, pid)
		}
	default:
		t.Fatal("cleanup not called")
	}
}

func TestConsolesCapAndWait(t *testing.T) {
	c := NewConsoles()
	if !c.acquire(2) || !c.acquire(2) || c.acquire(2) {
		t.Fatal("cap not enforced")
	}
	c.release()
	if !c.acquire(2) {
		t.Fatal("release did not free a slot")
	}
	if c.Wait(50 * time.Millisecond) {
		t.Fatal("Wait true while consoles held")
	}
	c.release()
	c.release()
	if !c.Wait(50 * time.Millisecond) {
		t.Fatal("Wait false after all released")
	}

	// Wait is reusable after a timeout and alongside acquire/release.
	if !c.acquire(2) {
		t.Fatal("acquire after drain")
	}
	if c.Wait(10 * time.Millisecond) {
		t.Fatal("Wait true while a console is held")
	}
	c.release()
	if !c.acquire(2) {
		t.Fatal("re-acquire")
	}
	c.release()
	if !c.Wait(50 * time.Millisecond) {
		t.Fatal("Wait false after release")
	}
}

func TestSpecEnvReachesProcess(t *testing.T) {
	spec, _ := helperSpec(t, false)
	spec.Env = []string{"MACHARBOR_TEST_ENV=from-spec"}
	s, err := startConsole(spec)
	if err != nil {
		t.Fatalf("startConsole: %v", err)
	}
	t.Cleanup(s.Close)
	out := collect(s)
	writeLine(t, s, "env MACHARBOR_TEST_ENV")
	out.waitFor(t, "ENV from-spec")
}

func TestStartConsoleDir(t *testing.T) {
	dir := t.TempDir()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	spec := engine.ConsoleSpec{
		Argv: []string{"/bin/sh", "-c", "pwd"},
		Dir:  dir,
	}
	s, err := startConsole(spec)
	if err != nil {
		t.Fatalf("startConsole: %v", err)
	}
	t.Cleanup(s.Close)
	out := collect(s)
	out.waitFor(t, resolved)
	code, _ := s.Wait()
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestConsoleSessionDialUnix(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "mhb") // Unix sockets need a short path
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "c")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conns := make(chan net.Conn, 2)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns <- c
		}
	}()
	open := func() (*consoleSession, net.Conn) {
		t.Helper()
		s, err := startConsole(engine.ConsoleSpec{DialUnix: sock})
		if err != nil {
			t.Fatal(err)
		}
		return s, <-conns
	}
	wait := func(s *consoleSession) {
		t.Helper()
		done := make(chan struct{})
		go func() { s.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Wait never returned")
		}
	}

	s, guest := open()
	out := collect(s)
	io.WriteString(guest, "login: ")
	out.waitFor(t, "login: ")
	if err := s.Resize(100, 30); err != nil {
		t.Fatalf("Resize = %v", err)
	}
	if _, err := s.Write([]byte("root\r")); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 5)
	if _, err := io.ReadFull(guest, b); err != nil || string(b) != "root\r" {
		t.Fatalf("guest got %q, %v", b, err)
	}
	guest.Close() // the VM stopped
	wait(s)
	s.Close()

	s, guest = open()
	defer guest.Close()
	// A serial line serves one console: a second one would stay silent.
	if _, err := startConsole(engine.ConsoleSpec{DialUnix: sock}); err == nil || !strings.Contains(err.Error(), "already open") {
		t.Fatalf("second console = %v", err)
	}
	s.Close()
	wait(s)
	if _, err := s.Write([]byte("x")); !errors.Is(err, errConsoleClosed) {
		t.Fatalf("Write after Close = %v", err)
	}

	if _, err := startConsole(engine.ConsoleSpec{DialUnix: sock + "none"}); err == nil {
		t.Fatal("no error for a missing socket")
	}
}
