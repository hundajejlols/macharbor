package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/hundajejlols/macharbor/internal/consolelogin"
	"github.com/hundajejlols/macharbor/internal/engine"
)

// Close codes of the login prompt.
const (
	closeLoginFailed  websocket.StatusCode = 4005
	closeLoginLimited websocket.StatusCode = 4006
)

// Login methods, as logged in the "console opened" audit record.
const (
	loginLinux   = "linux"   // the machine's own Linux login
	loginVM      = "vm"      // the virtual machine's own login
	loginConsole = "console" // MacHarbor prompt, stored console credentials
	loginPanel   = "panel"   // MacHarbor prompt, panel account
	loginNone    = "none"
)

const (
	loginFieldMax    = 128 // bytes per prompt field
	loginMaxFailures = 3
	hasUserTimeout   = 10 * time.Second

	noConsoleLoginLine   = "\x1b[2mNo console login is set for this object. Use the panel account.\x1b[0m\r\n"
	serialConsoleLine    = "\x1b[2mThis is the console of the virtual machine. Press Enter if it stays empty.\x1b[0m\r\n"
	hostConsoleLoginLine = "\x1b[2mUse the panel account.\x1b[0m\r\n"
	loginIncorrect       = "Login incorrect\r\n\r\n"
	loginTooMany         = "Too many attempts, try again in a few minutes\r\n"
)

// wsFrame is one WebSocket message.
type wsFrame struct {
	typ  websocket.MessageType
	data []byte
}

// wsReader is the single reader of a console WebSocket, shared by the login
// prompt and the relay (a coder/websocket read cannot be interrupted without
// closing the connection, so the reader must outlive the prompt).
type wsReader struct {
	frames   chan wsFrame
	gone     chan struct{} // closed when the read loop has ended
	stop     chan struct{}
	stopOnce sync.Once
}

// readFrames starts reading conn. The loop ends when a read fails (client
// gone or connection closed) or after stopReading.
func readFrames(ctx context.Context, conn *websocket.Conn) *wsReader {
	r := &wsReader{frames: make(chan wsFrame), gone: make(chan struct{}), stop: make(chan struct{})}
	go func() {
		defer close(r.gone)
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			select {
			case r.frames <- wsFrame{typ, data}:
			case <-r.stop:
				return
			}
		}
	}()
	return r
}

// stopReading ends a read loop blocked on delivering a frame.
func (r *wsReader) stopReading() { r.stopOnce.Do(func() { close(r.stop) }) }

// loginPlan says how a console is logged in.
type loginPlan struct {
	method      string
	check       func(user, pass string) bool // nil when the guest asks for its own login
	limitPrefix string                       // prepended to the client IP as the limiter key
}

// planLogin picks the login method for wl. For a Linux login it replaces
// *spec with the provider's login console.
func (s *server) planLogin(ctx context.Context, p engine.Provider, wl engine.Workload, spec *engine.ConsoleSpec) loginPlan {
	if s.device {
		return loginPlan{method: loginNone} // the panel has asked
	}
	logins := s.opts.ConsoleLogins
	switch wl.Kind {
	case engine.KindMachine:
		e, ok := logins.Get(consolelogin.MachineKey(wl.Name))
		lc, isLC := p.(engine.LoginConsoler)
		if !ok || e.Mode != consolelogin.ModeLinux || !isLC {
			break
		}
		ls, err := linuxLoginSpec(ctx, lc, wl.ID, e.User)
		if err != nil {
			slog.Warn("console Linux login unavailable, using the panel account",
				"workload", wl.ID, "console_user", e.User, "err", err)
			break
		}
		*spec = ls
		return loginPlan{method: loginLinux}
	case engine.KindContainer:
		e, ok := logins.Get(consolelogin.ContainerKey(wl.Name))
		if !ok && wl.ComposeProject != "" {
			e, ok = logins.Get(consolelogin.ComposeKey(wl.ComposeProject))
		}
		if ok && e.Hash != "" {
			return loginPlan{method: loginConsole, limitPrefix: "console:", check: func(user, pass string) bool {
				return consolelogin.CheckHash(e, user, pass)
			}}
		}
	case engine.KindVM:
		return loginPlan{method: loginVM}
	}
	return loginPlan{method: loginPanel, check: s.opts.Auth.Check}
}

var errNoConsoleUser = errors.New("console user does not exist in the machine")

// linuxLoginSpec returns the login console once the user is known to exist.
func linuxLoginSpec(ctx context.Context, lc engine.LoginConsoler, id, user string) (engine.ConsoleSpec, error) {
	hctx, cancel := context.WithTimeout(ctx, hasUserTimeout)
	defer cancel()
	ok, err := lc.HasUser(hctx, id, user)
	if err != nil {
		return engine.ConsoleSpec{}, err
	}
	if !ok {
		return engine.ConsoleSpec{}, errNoConsoleUser
	}
	return lc.LoginConsole(id)
}

// loginResult is how the login prompt ended.
type loginResult struct {
	ok         bool
	resize     *[2]int // last valid resize received during the prompt
	typeahead  []byte  // input after the password's Enter, for the shell
	code       websocket.StatusCode
	reason     string
	clientGone bool
}

// attemptResult is the outcome of one checked login.
type attemptResult int

const (
	attemptOK attemptResult = iota
	attemptFailed
	attemptLimited
	attemptCancelled
)

// checkConsoleLogin checks one attempt through the per-IP limiter and the
// global bcrypt semaphore, exactly like the panel login. Console-credential
// attempts use their own limiter key, so their successes never reset the
// panel password's failure count.
func (s *server) checkConsoleLogin(ctx context.Context, plan loginPlan, ip, user, pass string) attemptResult {
	release, ok := s.opts.Limiter.Reserve(plan.limitPrefix + ip)
	if !ok {
		return attemptLimited
	}
	defer release(false) // no-op after release(true)
	select {
	case s.bcryptSem <- struct{}{}:
	case <-ctx.Done():
		return attemptCancelled
	}
	good := plan.check(user, pass)
	<-s.bcryptSem
	if !good {
		return attemptFailed
	}
	release(true)
	return attemptOK
}

// promptWatch ends a login prompt from outside its goroutine: on the login
// timeout, a failed session re-check or server shutdown it records the close
// status and cancels ctx, which interrupts any blocking step of the prompt
// (a write to a client that does not read, the bcrypt slot wait, the delay
// after a failure).
type promptWatch struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	mu     sync.Mutex
	code   websocket.StatusCode
	reason string
}

func (s *server) watchPrompt(r *http.Request, connCtx context.Context, token string) *promptWatch {
	w := &promptWatch{done: make(chan struct{})}
	w.ctx, w.cancel = context.WithCancel(connCtx)
	go func() {
		defer close(w.done)
		timeout := time.NewTimer(s.opts.ConsoleLoginTimeout)
		defer timeout.Stop()
		check := time.NewTicker(s.opts.SessionCheck)
		defer check.Stop()
		for {
			select {
			case <-w.ctx.Done():
				return
			case <-timeout.C:
				w.end(closeIdle, "Idle timeout")
				return
			case <-check.C:
				if !s.valid(token) {
					w.end(closeLoggedOut, "Logged out")
					return
				}
			case <-r.Context().Done():
				w.end(websocket.StatusGoingAway, "Server shutting down")
				return
			}
		}
	}()
	return w
}

func (w *promptWatch) end(code websocket.StatusCode, reason string) {
	w.mu.Lock()
	w.code, w.reason = code, reason
	w.mu.Unlock()
	w.cancel()
}

// stop ends the watchdog and waits for it.
func (w *promptWatch) stop() {
	w.cancel()
	<-w.done
}

// result is the close status recorded by the watchdog; ok=false when the
// prompt was not ended by it.
func (w *promptWatch) result() (websocket.StatusCode, string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.code, w.reason, w.reason != ""
}

// promptTarget names the console shown in the login prompt and audit log.
type promptTarget struct {
	name     string
	auditID  string
	hintLine string
}

// promptLogin runs the MacHarbor login prompt on the WebSocket: up to three
// attempts within ConsoleLoginTimeout. Ctrl-C at either field discards the
// attempt and restarts at the login prompt without counting a failure (it
// never reached the check). After a failed attempt the rest of that input
// frame is dropped and the prompt pauses for ConsoleLoginFailDelay. The
// prompt also ends on a failed session re-check, server shutdown and client
// disconnect; every blocking step is interrupted by those (see promptWatch).
// On failure the caller closes the connection with res.code/res.reason.
func (s *server) promptLogin(r *http.Request, conn *websocket.Conn, connCtx context.Context, in *wsReader,
	target promptTarget, token string, plan loginPlan) loginResult {
	var res loginResult
	ip := clientIP(r)
	prompt := target.name + " login: "

	watch := s.watchPrompt(r, connCtx, token)
	defer watch.stop()

	var out []byte
	if target.hintLine != "" {
		out = append(out, target.hintLine...)
	}
	out = append(out, prompt...)
	ed := consolelogin.NewLineEditor(true, loginFieldMax)
	var user string
	askingPass := false
	failures := 0

	gone := func() loginResult {
		res.clientGone, res.reason = true, "Client disconnected"
		return res
	}
	// stopped is the result once watch.ctx is done.
	stopped := func() loginResult {
		code, reason, ok := watch.result()
		if !ok {
			return gone()
		}
		res.code, res.reason = code, reason
		return res
	}
	end := func(code websocket.StatusCode, reason string) loginResult {
		res.code, res.reason = code, reason
		return res
	}
	// flush writes pending output; false when the prompt must end (the
	// caller returns stopped()).
	flush := func() bool {
		if len(out) == 0 {
			return true
		}
		err := conn.Write(watch.ctx, websocket.MessageBinary, out)
		out = out[:0]
		return err == nil
	}

	for {
		if !flush() {
			return stopped()
		}
		var data []byte
		select {
		case f := <-in.frames:
			if f.typ == websocket.MessageText {
				if cols, rows, ok := parseResize(f.data); ok {
					res.resize = &[2]int{cols, rows}
				}
				continue
			}
			data = f.data
		case <-in.gone:
			return gone()
		case <-watch.ctx.Done():
			return stopped()
		}

		for len(data) > 0 {
			echo, line, done, abort, rest := ed.Feed(data)
			out = append(out, echo...)
			data = rest
			switch {
			case abort:
				askingPass = false
				ed = ed.Next(true, loginFieldMax)
				out = append(out, prompt...)
			case done && !askingPass:
				user, askingPass = line, true
				ed = ed.Next(false, loginFieldMax)
				out = append(out, "Password: "...)
			case done:
				askingPass = false
				if !flush() { // the Enter's newline before the slow check
					return stopped()
				}
				switch s.checkConsoleLogin(watch.ctx, plan, ip, user, line) {
				case attemptOK:
					res.ok, res.typeahead = true, data
					return res
				case attemptLimited:
					out = append(out, loginTooMany...)
					if !flush() {
						return stopped()
					}
					return end(closeLoginLimited, "Too many login attempts")
				case attemptCancelled:
					return stopped()
				}
				slog.Warn("console login failed", "user", user, "workload", target.auditID, "remote", ip)
				data = nil // nothing typed ahead flows into the next attempt
				failures++
				select {
				case <-time.After(s.opts.ConsoleLoginFailDelay):
				case <-watch.ctx.Done():
					return stopped()
				}
				out = append(out, loginIncorrect...)
				if failures >= loginMaxFailures {
					if !flush() {
						return stopped()
					}
					return end(closeLoginFailed, "Login failed")
				}
				ed = ed.Next(true, loginFieldMax)
				out = append(out, prompt...)
			}
		}
	}
}
