package api

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/hundajejlols/macharbor/internal/consolelogin"
	"github.com/hundajejlols/macharbor/internal/engine"
)

const (
	machineID   = "orbstack/machine/m"
	consoleUser = "alice"
	consolePass = "s3cret-console"
	dimNoLogin  = "\x1b[2mNo console login is set for this object. Use the panel account.\x1b[0m\r\n"
)

// termReader reads console output, keeping what follows each match.
type termReader struct {
	t   *testing.T
	c   *websocket.Conn
	buf bytes.Buffer
	all bytes.Buffer // everything read so far
}

func newTermReader(t *testing.T, c *websocket.Conn) *termReader {
	return &termReader{t: t, c: c}
}

// expect reads until want appears and returns the output up to and including
// it; later output stays buffered.
func (r *termReader) expect(want string) string {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		if i := strings.Index(r.buf.String(), want); i >= 0 {
			out := string(r.buf.Next(i + len(want)))
			return out
		}
		typ, data, err := r.c.Read(ctx)
		if err != nil {
			r.t.Fatalf("waiting for %q (got %q): %v", want, r.buf.String(), err)
		}
		if typ != websocket.MessageBinary {
			r.t.Fatalf("frame type %v", typ)
		}
		r.buf.Write(data)
		r.all.Write(data)
	}
}

func (r *termReader) send(s string) {
	r.t.Helper()
	send(r.t, r.c, websocket.MessageBinary, s)
}

// login answers the MacHarbor prompt for the workload called name.
func (r *termReader) login(name, user, pass string) {
	r.t.Helper()
	r.expect(name + " login: ")
	r.send(user + "\r")
	r.expect("Password: ")
	r.send(pass + "\r")
}

// fail sends a wrong login and waits for the message and the next prompt.
func (r *termReader) fail(name, user, pass string) {
	r.t.Helper()
	r.login(name, user, pass)
	r.expect("Login incorrect\r\n\r\n")
}

// fakeLoginConsoler is a machine provider with a Linux login console.
type fakeLoginConsoler struct {
	*fakeConsoler
	loginSpec engine.ConsoleSpec
	hasUser   bool
	hasErr    error

	mu2     sync.Mutex
	asked   []string
	setPw   []string // "<id> <user> <password>"
	setErr  error
	safeErr error
}

func (f *fakeLoginConsoler) CheckLoginSafe(context.Context, string) error { return f.safeErr }

func (f *fakeLoginConsoler) SetUserPassword(_ context.Context, id, user, password string) error {
	f.mu2.Lock()
	defer f.mu2.Unlock()
	f.setPw = append(f.setPw, id+" "+user+" "+password)
	return f.setErr
}

func (f *fakeLoginConsoler) LoginConsole(id string) (engine.ConsoleSpec, error) {
	if id != machineID {
		return engine.ConsoleSpec{}, engine.ErrUnsupported
	}
	return f.loginSpec, nil
}

func (f *fakeLoginConsoler) HasUser(_ context.Context, id, user string) (bool, error) {
	f.mu2.Lock()
	f.asked = append(f.asked, id+" "+user)
	f.mu2.Unlock()
	return f.hasUser, f.hasErr
}

// newMachineEnv serves a running machine "m" whose shell console runs the
// helper with HELPER_TAG=shell and whose login console runs it with
// HELPER_TAG=login.
func newMachineEnv(t *testing.T, hasUser bool, hasErr error) (*consoleEnv, *fakeLoginConsoler) {
	t.Helper()
	shell, cleaned := helperSpec(t, false)
	shell.Env = []string{"HELPER_TAG=shell"}
	login, _ := helperSpec(t, false)
	login.Env = []string{"HELPER_TAG=login"}
	prov := &fakeLoginConsoler{
		fakeConsoler: &fakeConsoler{fake: &fake{avail: true}, state: engine.StateRunning, spec: shell,
			wl: engine.Workload{ID: machineID, Name: "m", Kind: engine.KindMachine}},
		loginSpec: login, hasUser: hasUser, hasErr: hasErr,
	}
	e := newConsoleEnvProvider(t, prov, cleaned, nil)
	if err := e.logins.SetLinux(consolelogin.MachineKey("m"), consoleUser); err != nil {
		t.Fatal(err)
	}
	return e, prov
}

func setContainerLogin(t *testing.T, e *consoleEnv, key string) {
	t.Helper()
	if err := e.logins.SetHashed(key, consoleUser, consolePass); err != nil {
		t.Fatal(err)
	}
}

func captureLogs(t *testing.T) *recordHandler {
	t.Helper()
	h := &recordHandler{}
	old := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(old) })
	return h
}

func TestLoginStoredCredentials(t *testing.T) {
	e := newConsoleEnv(t, true, nil)
	setContainerLogin(t, e, consolelogin.ContainerKey("a"))
	c := e.dialRaw(consoleID)
	r := newTermReader(t, c)
	if got := r.expect("a login: "); strings.Contains(got, "No console login") {
		t.Fatalf("dim line shown with a stored login: %q", got)
	}
	r.send(consoleUser + "\r")
	r.expect("Password: ")
	r.send(consolePass + "\r")
	r.send("hi\n")
	r.expect("ECHO hi")
}

func TestLoginComposeCredentials(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	e.prov.mu.Lock()
	e.prov.wl = engine.Workload{ID: consoleID, Name: "a", Kind: engine.KindContainer, ComposeProject: "proj"}
	e.prov.mu.Unlock()
	setContainerLogin(t, e, consolelogin.ComposeKey("proj"))
	c := e.dialRaw(consoleID)
	r := newTermReader(t, c)
	r.login("a", consoleUser, consolePass)
	r.send("hi\n")
	r.expect("ECHO hi")
	if strings.Contains(r.all.String(), "No console login") {
		t.Fatal("dim line shown with a compose login")
	}
}

func TestLoginPanelFallback(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	c := e.dialRaw(consoleID)
	r := newTermReader(t, c)
	if got := r.expect("a login: "); got != dimNoLogin+"a login: " {
		t.Fatalf("prompt = %q", got)
	}
	r.send(testUser + "\r")
	r.expect("Password: ")
	r.send(testPass + "\r")
	r.send("hi\n")
	r.expect("ECHO hi")
}

func TestLoginRejectsVariants(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	setContainerLogin(t, e, consolelogin.ContainerKey("a"))

	c := e.dialRaw(consoleID)
	r := newTermReader(t, c)
	r.fail("a", "bob", consolePass)        // wrong user, right password
	r.fail("a", consoleUser, "wrong-pass") // right user, wrong password
	r.login("a", consoleUser, consolePass) // a success resets the limiter
	r.send("hi\n")
	r.expect("ECHO hi")

	c2 := e.dialRaw(consoleID)
	r2 := newTermReader(t, c2)
	r2.fail("a", consoleUser, "")    // empty password
	r2.fail("a", testUser, testPass) // the panel account does not open a container with its own login
	r2.login("a", consoleUser, consolePass)
	r2.send("hi\n")
	r2.expect("ECHO hi")
}

func TestLoginThreeFailuresCloses4005(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	c := e.dialRaw(consoleID)
	r := newTermReader(t, c)
	r.fail("a", testUser, "nope-1")
	r.fail("a", testUser, "nope-2")
	r.fail("a", testUser, "nope-3")
	wantClose(t, c, 4005, "Login failed")
	if !e.consoles.Wait(3 * time.Second) {
		t.Fatal("console still counted")
	}
}

func TestLoginLimiterCloses4006(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	for {
		rel, ok := e.ts.limiter.Reserve("127.0.0.1")
		if !ok {
			break
		}
		rel(false)
	}
	c := e.dialRaw(consoleID)
	r := newTermReader(t, c)
	r.login("a", testUser, testPass)
	r.expect("Too many attempts, try again in a few minutes\r\n")
	wantClose(t, c, 4006, "Too many login attempts")
	if !e.consoles.Wait(3 * time.Second) {
		t.Fatal("console still counted")
	}
}

func TestLoginConsoleLimiterCloses4006(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	setContainerLogin(t, e, consolelogin.ContainerKey("a"))
	for {
		rel, ok := e.ts.limiter.Reserve("console:127.0.0.1")
		if !ok {
			break
		}
		rel(false)
	}
	c := e.dialRaw(consoleID)
	r := newTermReader(t, c)
	r.login("a", consoleUser, consolePass)
	r.expect("Too many attempts, try again in a few minutes\r\n")
	wantClose(t, c, 4006, "Too many login attempts")
	if !e.consoles.Wait(3 * time.Second) {
		t.Fatal("console still counted")
	}
}

// A console-credential success must not reset the panel password's
// failures for the client IP.
func TestLoginConsoleSuccessKeepsPanelFailures(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	c := e.dialRaw(consoleID)
	r := newTermReader(t, c)
	for i := range 3 {
		r.fail("a", testUser, fmt.Sprintf("wrong-%d", i))
	}
	wantClose(t, c, 4005, "Login failed")
	c2 := e.dialRaw(consoleID)
	r2 := newTermReader(t, c2)
	r2.fail("a", testUser, "wrong-3") // 4 panel failures
	c2.CloseNow()

	setContainerLogin(t, e, consolelogin.ContainerKey("a"))
	c3 := e.dialRaw(consoleID)
	r3 := newTermReader(t, c3)
	r3.login("a", consoleUser, consolePass)
	r3.send("hi\n")
	r3.expect("ECHO hi")

	rel, ok := e.ts.limiter.Reserve("127.0.0.1") // the 5th and last
	if !ok {
		t.Fatal("panel key refused early")
	}
	rel(false)
	if _, ok := e.ts.limiter.Reserve("127.0.0.1"); ok {
		t.Fatal("console success reset the panel failures")
	}
}

func TestLoginFailureDropsTypeahead(t *testing.T) {
	h := captureLogs(t)
	e := newConsoleEnv(t, false, nil)
	c := e.dialRaw(consoleID)
	r := newTermReader(t, c)
	r.expect("a login: ")
	r.send(testUser + "\rwrong-pass\rpasted-name\r")
	r.expect("Login incorrect\r\n\r\n")
	r.login("a", testUser, testPass)
	r.send("hi\n")
	r.expect("ECHO hi")
	if strings.Contains(r.all.String(), "pasted-name") {
		t.Fatalf("typeahead reached the next prompt: %q", r.all.String())
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, rec := range h.recs {
		if strings.Contains(fmt.Sprint(rec), "pasted-name") {
			t.Fatalf("typeahead audited: %v", rec)
		}
	}
}

// stallPrompt makes the server write far more than the socket buffers hold
// (every Ctrl-C re-prints the prompt) to a client that never reads.
func stallPrompt(t *testing.T, c *websocket.Conn) {
	t.Helper()
	frame := strings.Repeat("\x03", 32<<10)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for range 400 {
			if c.Write(ctx, websocket.MessageBinary, []byte(frame)) != nil {
				return
			}
		}
	}()
}

func TestLoginStalledClientTimesOut(t *testing.T) {
	e := newConsoleEnv(t, false, func(o *Options) { o.ConsoleLoginTimeout = 300 * time.Millisecond })
	c := e.dialRaw(consoleID)
	stallPrompt(t, c)
	time.Sleep(100 * time.Millisecond)
	if !e.consoles.Wait(5 * time.Second) {
		t.Fatal("console still counted")
	}
}

func TestLoginStalledClientShutdown(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	c := e.dialRaw(consoleID)
	stallPrompt(t, c)
	time.Sleep(300 * time.Millisecond)
	e.cancel()
	if !e.consoles.Wait(5 * time.Second) {
		t.Fatal("console still counted")
	}
}

func TestLoginTimeout(t *testing.T) {
	e := newConsoleEnv(t, false, func(o *Options) { o.ConsoleLoginTimeout = 200 * time.Millisecond })
	c := e.dialRaw(consoleID)
	wantClose(t, c, 4000, "Idle timeout")
	if !e.consoles.Wait(3 * time.Second) {
		t.Fatal("console still counted")
	}
}

func TestLoginLogoutCloses4001(t *testing.T) {
	e := newConsoleEnv(t, false, func(o *Options) { o.SessionCheck = 50 * time.Millisecond })
	c := e.dialRaw(consoleID)
	newTermReader(t, c).expect("a login: ")
	if rec := e.ts.do("POST", "/api/logout", ""); rec.Code != 204 {
		t.Fatal(rec.Code)
	}
	wantClose(t, c, 4001, "Logged out")
}

func TestLoginShutdownCloses1001(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	c := e.dialRaw(consoleID)
	newTermReader(t, c).expect("a login: ")
	e.cancel()
	wantClose(t, c, websocket.StatusGoingAway, "Server shutting down")
	if !e.consoles.Wait(3 * time.Second) {
		t.Fatal("console still counted")
	}
}

func TestLoginClientDisconnectReleasesSlot(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	c := e.dialRaw(consoleID)
	newTermReader(t, c).expect("a login: ")
	c.CloseNow()
	if !e.consoles.Wait(3 * time.Second) {
		t.Fatal("console still counted")
	}
}

func TestLoginPasswordNotEchoed(t *testing.T) {
	h := captureLogs(t)
	e := newConsoleEnv(t, false, nil)
	setContainerLogin(t, e, consolelogin.ContainerKey("a"))
	const wrong = "Wrong-Secret-42"
	c := e.dialRaw(consoleID)
	r := newTermReader(t, c)
	r.fail("a", consoleUser, wrong)
	r.login("a", consoleUser, consolePass)
	r.send("hi\n")
	r.expect("ECHO hi")
	out := r.all.String()
	if !strings.Contains(out, consoleUser) {
		t.Fatalf("user not echoed: %q", out)
	}
	for _, pw := range []string{wrong, consolePass} {
		if strings.Contains(out, pw) {
			t.Fatalf("output contains a password: %q", out)
		}
	}
	if h.find("console login failed") == nil {
		t.Fatal("no console login failed record")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, rec := range h.recs {
		s := fmt.Sprint(rec)
		if strings.Contains(s, wrong) || strings.Contains(s, consolePass) {
			t.Fatalf("record leaks a password: %v", rec)
		}
	}
}

func TestLoginLineEditing(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	setContainerLogin(t, e, consolelogin.ContainerKey("a"))
	c := e.dialRaw(consoleID)
	r := newTermReader(t, c)
	r.expect("a login: ")
	r.send("bob\x03") // Ctrl-C restarts the prompt
	r.expect("^C\r\na login: ")
	// Ctrl-C at the password prompt does not count as a failure: three of
	// them, then a correct login, must not close with 4005.
	for range 3 {
		r.send(consoleUser + "\r")
		r.expect("Password: ")
		r.send("x\x03")
		r.expect("^C\r\na login: ")
	}
	r.send("alicex\x7f\x1b[A\r") // Backspace and an arrow key
	r.expect("Password: ")
	r.send(consolePass + "\r\n") // CRLF is one Enter
	r.send("hi\n")
	r.expect("ECHO hi")
}

func TestLoginTypeaheadReachesShell(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	c := e.dialRaw(consoleID)
	r := newTermReader(t, c)
	r.expect("a login: ")
	r.send(testUser + "\r" + testPass + "\rhi\r")
	r.expect("ECHO hi")
}

func TestLoginResizeBeforeLoginApplied(t *testing.T) {
	e := newConsoleEnv(t, false, nil)
	c := e.dialRaw(consoleID)
	r := newTermReader(t, c)
	r.expect("a login: ")
	send(t, c, websocket.MessageText, `{"type":"resize","cols":90,"rows":20}`)
	send(t, c, websocket.MessageText, `{"type":"resize","cols":100,"rows":30}`)
	send(t, c, websocket.MessageText, `{"type":"resize","cols":0,"rows":30}`) // ignored
	r.send(testUser + "\r")
	r.expect("Password: ")
	r.send(testPass + "\r")
	r.send("size\n")
	r.expect("SIZE 100 30")
}

func TestLinuxLoginSpawnsLoginConsole(t *testing.T) {
	e, prov := newMachineEnv(t, true, nil)
	c := e.dialRaw(machineID)
	r := newTermReader(t, c)
	r.send("env HELPER_TAG\n")
	r.expect("ENV login")
	if out := r.all.String(); strings.Contains(out, "login: ") || strings.Contains(out, "No console login") {
		t.Fatalf("MacHarbor prompt shown: %q", out)
	}
	prov.mu2.Lock()
	defer prov.mu2.Unlock()
	if len(prov.asked) != 1 || prov.asked[0] != machineID+" "+consoleUser {
		t.Fatalf("HasUser calls %v", prov.asked)
	}
}

func TestLinuxLoginFallsBackWhenUserMissing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		hasUser bool
		err     error
	}{{"missing", false, nil}, {"error", false, fmt.Errorf("orb failed")}} {
		t.Run(tc.name, func(t *testing.T) {
			e, _ := newMachineEnv(t, tc.hasUser, tc.err)
			c := e.dialRaw(machineID)
			r := newTermReader(t, c)
			if got := r.expect("m login: "); got != dimNoLogin+"m login: " {
				t.Fatalf("prompt = %q", got)
			}
			r.send(testUser + "\r")
			r.expect("Password: ")
			r.send(testPass + "\r")
			r.send("env HELPER_TAG\n")
			r.expect("ENV shell")
		})
	}
}

func waitRecord(t *testing.T, h *recordHandler, msg string) map[string]string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if r := h.find(msg); r != nil {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %q record", msg)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestLoginAuditFields(t *testing.T) {
	t.Run("console", func(t *testing.T) {
		h := captureLogs(t)
		e := newConsoleEnv(t, false, nil)
		setContainerLogin(t, e, consolelogin.ContainerKey("a"))
		c := e.dialRaw(consoleID)
		r := newTermReader(t, c)
		r.fail("a", "mallory", "bad-password")
		r.login("a", consoleUser, consolePass)
		r.send("hi\n")
		r.expect("ECHO hi")
		failed := waitRecord(t, h, "console login failed")
		if failed["user"] != "mallory" || failed["workload"] != consoleID || failed["remote"] != "127.0.0.1" {
			t.Fatalf("failed: %v", failed)
		}
		opened := waitRecord(t, h, "console opened")
		if opened["login"] != "console" || opened["user"] != testUser {
			t.Fatalf("opened: %v", opened)
		}
	})
	t.Run("linux", func(t *testing.T) {
		h := captureLogs(t)
		e, _ := newMachineEnv(t, true, nil)
		c := e.dialRaw(machineID)
		r := newTermReader(t, c)
		r.send("hi\n")
		r.expect("ECHO hi")
		if got := waitRecord(t, h, "console opened")["login"]; got != "linux" {
			t.Fatalf("login = %q", got)
		}
	})
	t.Run("panel", func(t *testing.T) {
		h := captureLogs(t)
		e, _ := newMachineEnv(t, false, nil)
		c := e.dialRaw(machineID)
		r := newTermReader(t, c)
		r.login("m", testUser, testPass)
		r.send("hi\n")
		r.expect("ECHO hi")
		if got := waitRecord(t, h, "console opened")["login"]; got != "panel" {
			t.Fatalf("login = %q", got)
		}
	})
}

// The VM asks for its own login: the panel adds no prompt in front of it.
func TestConsoleOfVMHasNoPanelPrompt(t *testing.T) {
	p := &fakeConsoler{fake: &fake{}, state: engine.StateRunning,
		spec: engine.ConsoleSpec{Argv: []string{"/bin/sh", "-c", "printf 'debian login: '; read u; echo hello $u"}},
		wl:   engine.Workload{ID: consoleID, Name: "a", Kind: engine.KindVM}}
	e := newConsoleEnvProvider(t, p, nil, nil)
	c := e.dialRaw(consoleID)
	if out := readUntil(t, c, "debian login: "); strings.Contains(out, "panel account") {
		t.Fatalf("panel prompt in %q", out)
	}
	send(t, c, websocket.MessageBinary, "bob\r")
	readUntil(t, c, "hello bob")
}

// A serial console is silent until a key is pressed: its login was printed
// when the VM started.
func TestSerialConsoleSaysPressEnter(t *testing.T) {
	dir, err := os.MkdirTemp("", "mhb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "c")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	p := &fakeConsoler{fake: &fake{avail: true}, state: engine.StateRunning,
		spec: engine.ConsoleSpec{DialUnix: sock},
		wl:   engine.Workload{ID: consoleID, Name: "a", Kind: engine.KindVM}}
	e := newConsoleEnvProvider(t, p, nil, nil)
	readUntil(t, e.dialRaw(consoleID), "Press Enter")
}
