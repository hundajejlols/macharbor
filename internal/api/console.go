package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// WebSocket close codes and the reasons the browser shows for them.
const (
	closeIdle      websocket.StatusCode = 4000
	closeLoggedOut websocket.StatusCode = 4001
	closeTooMany   websocket.StatusCode = 4002
	closeStartFail websocket.StatusCode = 4003
	closeStopped   websocket.StatusCode = 4004
)

const (
	consoleReadLimit = 64 << 10
	// stateCheckTimeout bounds the List call made after the shell exits.
	stateCheckTimeout = 10 * time.Second
	// outputDrainWait is how long, after the process exits, the handler
	// waits for its remaining output before closing.
	outputDrainWait = time.Second
	maxCloseReason  = 123 // bytes allowed in a close frame's reason
)

// consoleTarget names the console shown in the login prompt and audit log.
type consoleTarget struct {
	promptName string
	auditID    string
	hintLine   string
}

// handleConsole serves GET /api/workloads/<id>/console: a WebSocket relaying
// an engine console command running in a PTY.
func (s *server) handleConsole(w http.ResponseWriter, r *http.Request, id string) {
	p, ok := s.provider(w, id)
	if !ok {
		return
	}
	c, ok := p.(engine.Consoler)
	if !ok {
		writeError(w, engine.ErrUnsupported)
		return
	}
	spec, err := c.Console(id)
	if err != nil {
		writeError(w, err)
		return
	}
	wl, ok := s.checkRunning(w, r, p, id)
	if !ok {
		return
	}
	s.serveConsole(w, r,
		func(ctx context.Context) (consoleTarget, loginPlan) {
			plan := s.planLogin(ctx, p, wl, &spec)
			var hint string
			if plan.method == loginPanel {
				hint = noConsoleLoginLine
			}
			return consoleTarget{promptName: wl.Name, auditID: id, hintLine: hint}, plan
		},
		func() (engine.ConsoleSpec, error) { return spec, nil },
		func(ctx context.Context, exitCode int) (websocket.StatusCode, string) {
			running, found, err := workloadRunning(ctx, p, id)
			// If the state cannot be read, report a plain exit.
			return closeForExit(exitCode, err != nil || (found && running))
		},
	)
}

// serveConsole runs the shared console WebSocket lifecycle: origin and upgrade
// checks, concurrency slot acquisition, optional login prompt, PTY start,
// bidirectional relay, and audit logging. prepare runs after slot acquisition
// so expensive checks (such as machine user lookups) stay bounded by ConsoleMax.
func (s *server) serveConsole(
	w http.ResponseWriter,
	r *http.Request,
	prepare func(ctx context.Context) (consoleTarget, loginPlan),
	resolveSpec func() (engine.ConsoleSpec, error),
	onExit func(ctx context.Context, exitCode int) (websocket.StatusCode, string),
) {
	if !sameOrigin(r) {
		writeErrMsg(w, http.StatusForbidden, "Invalid origin")
		return
	}
	if !headerHasToken(r.Header, "Upgrade", "websocket") {
		w.Header().Set("Upgrade", "websocket")
		writeErrMsg(w, http.StatusUpgradeRequired, "WebSocket upgrade required")
		return
	}
	// The server's ReadTimeout deadline would otherwise survive the hijack.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept has written the response
	}
	conn.SetReadLimit(consoleReadLimit)

	if !s.opts.Consoles.acquire(s.opts.ConsoleMax) {
		conn.Close(closeTooMany, "Too many open consoles")
		return
	}
	// conn operations get their own context: in coder/websocket a cancelled
	// read context closes the connection without a close frame.
	connCtx, cancelConn := context.WithCancel(context.Background())
	defer cancelConn()
	in := readFrames(connCtx, conn)
	defer in.stopReading()
	auth := current(r)

	target, plan := prepare(r.Context())
	var login loginResult
	if plan.check != nil {
		pt := promptTarget{
			name:     target.promptName,
			auditID:  target.auditID,
			hintLine: target.hintLine,
		}
		login = s.promptLogin(r, conn, connCtx, in, pt, auth.token, plan)
		if !login.ok {
			// The close handshake can take seconds with a client that
			// does not read; the slot is free as soon as the prompt ends.
			closed := make(chan struct{})
			go func() {
				defer close(closed)
				if login.clientGone {
					conn.CloseNow()
				} else {
					conn.Close(login.code, login.reason)
				}
			}()
			s.opts.Consoles.release()
			<-closed
			return
		}
	}

	spec, err := resolveSpec()
	var sess *consoleSession
	if err == nil {
		sess, err = startConsole(spec)
	}
	if err != nil {
		s.opts.Consoles.release()
		slog.Warn("console start failed", "workload", target.auditID, "err", err)
		conn.Close(closeStartFail, startFailedReason(err))
		return
	}
	if spec.DialUnix != "" {
		// The guest printed its login long before this console was opened.
		wctx, cancel := context.WithTimeout(connCtx, stateCheckTimeout)
		_ = conn.Write(wctx, websocket.MessageBinary, []byte(serialConsoleLine))
		cancel()
	}
	if login.resize != nil {
		_ = sess.Resize(login.resize[0], login.resize[1])
	}
	audit := []any{"user", auth.session.Username, "workload", target.auditID, "remote", clientIP(r)}
	slog.Info("console opened", append(audit, "login", plan.method)...)
	start := time.Now()

	onClosed := func(reason string) {
		slog.Info("console closed", append(audit, "duration", time.Since(start).Round(time.Millisecond), "reason", reason)...)
	}

	s.relayConsole(r, auth.token, conn, connCtx, in, login.typeahead, sess, onExit, onClosed)
}

// checkRunning answers 404/409 unless the workload is listed and running;
// it returns the listed workload.
func (s *server) checkRunning(w http.ResponseWriter, r *http.Request, p engine.Provider, id string) (engine.Workload, bool) {
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
	defer cancel()
	wl, found, err := findWorkload(ctx, p, id)
	running := wl.State == engine.StateRunning
	switch {
	case err != nil:
		writeError(w, err)
	case !found:
		writeErrMsg(w, http.StatusNotFound, "Object not found")
	case !running:
		writeErrMsg(w, http.StatusConflict, "Object is not running")
	}
	return wl, err == nil && found && running
}

func findWorkload(ctx context.Context, p engine.Provider, id string) (engine.Workload, bool, error) {
	ws, err := p.List(ctx)
	if err != nil {
		return engine.Workload{}, false, err
	}
	for _, wl := range ws {
		if wl.ID == id {
			return wl, true, nil
		}
	}
	return engine.Workload{}, false, nil
}

func workloadRunning(ctx context.Context, p engine.Provider, id string) (running, found bool, err error) {
	wl, found, err := findWorkload(ctx, p, id)
	return wl.State == engine.StateRunning, found, err
}

// consoleEvent ends a relay from one of its goroutines.
type consoleEvent struct {
	exited     bool // the process ended; exitCode is valid
	exitCode   int
	clientGone bool // the WebSocket failed or the client closed it
}

// relayConsole copies bytes both ways until the first end condition, then
// closes the WebSocket with the matching status, closes the session (which
// waits for guest cleanup), calls onClosed with the reason for the audit log
// and releases the console slot. Input comes from in; typeahead (input that
// followed the login) is written to the shell first. On process exit, onExit
// chooses the close code and reason.
func (s *server) relayConsole(r *http.Request, token string, conn *websocket.Conn,
	connCtx context.Context, in *wsReader, typeahead []byte, sess *consoleSession,
	onExit func(ctx context.Context, exitCode int) (websocket.StatusCode, string),
	onClosed func(reason string)) {
	events := make(chan consoleEvent, 3)
	activity := make(chan struct{}, 1)
	touch := func() {
		select {
		case activity <- struct{}{}:
		default:
		}
	}
	emit := func(ev consoleEvent) {
		select {
		case events <- ev:
		default:
		}
	}

	outDone := make(chan struct{})
	go func() { // PTY → WebSocket
		defer close(outDone)
		buf := make([]byte, 32<<10)
		for {
			n, err := sess.Read(buf)
			if n > 0 {
				touch()
				if werr := conn.Write(connCtx, websocket.MessageBinary, buf[:n]); werr != nil {
					emit(consoleEvent{clientGone: true})
					return
				}
			}
			if err != nil {
				return // io.EOF after exit, errConsoleClosed after Close
			}
		}
	}()
	go func() { // process exit
		code, _ := sess.Wait()
		select { // let the last output reach the client first
		case <-outDone:
		case <-time.After(outputDrainWait):
		}
		emit(consoleEvent{exited: true, exitCode: code})
	}()
	go func() { // WebSocket → PTY
		if len(typeahead) > 0 {
			_, _ = sess.Write(typeahead)
		}
		for {
			var f wsFrame
			select {
			case f = <-in.frames:
			case <-in.gone:
				emit(consoleEvent{clientGone: true})
				return
			}
			touch()
			switch f.typ {
			case websocket.MessageBinary:
				// A write error means the process side is gone; the
				// exit watcher ends the relay.
				_, _ = sess.Write(f.data)
			case websocket.MessageText:
				if cols, rows, ok := parseResize(f.data); ok {
					_ = sess.Resize(cols, rows)
				}
			}
		}
	}()

	idle := time.NewTimer(s.opts.ConsoleIdle)
	defer idle.Stop()
	check := time.NewTicker(s.opts.SessionCheck)
	defer check.Stop()

	var code websocket.StatusCode
	var reason string
	clientGone := false
loop:
	for {
		select {
		case <-activity:
			idle.Reset(s.opts.ConsoleIdle)
		case ev := <-events:
			if ev.clientGone {
				clientGone, reason = true, "Client disconnected"
				break loop
			}
			ctx, cancel := context.WithTimeout(r.Context(), stateCheckTimeout)
			code, reason = onExit(ctx, ev.exitCode)
			cancel()
			break loop
		case <-idle.C:
			code, reason = closeIdle, "Idle timeout"
			break loop
		case <-check.C:
			if !s.opts.Sessions.Valid(token) {
				code, reason = closeLoggedOut, "Logged out"
				break loop
			}
		case <-r.Context().Done():
			code, reason = websocket.StatusGoingAway, "Server shutting down"
			break loop
		}
	}

	connClosed := make(chan struct{})
	go func() {
		defer close(connClosed)
		if clientGone {
			conn.CloseNow()
		} else {
			conn.Close(code, reason)
		}
	}()
	sess.Close()
	onClosed(reason)
	s.opts.Consoles.release() // last, so shutdown waits for cleanup and the record
	<-connClosed
}

// closeForExit picks the close status once the shell has exited.
func closeForExit(exitCode int, running bool) (websocket.StatusCode, string) {
	if !running {
		return closeStopped, "Object stopped"
	}
	if exitCode != 0 {
		return websocket.StatusNormalClosure, "Shell exited (status " + strconv.Itoa(exitCode) + ")"
	}
	return websocket.StatusNormalClosure, "Shell exited"
}

// startFailedReason builds the 4003 reason, cut to fit a close frame.
func startFailedReason(err error) string {
	r := "Could not start the shell: " + err.Error()
	if len(r) <= maxCloseReason {
		return r
	}
	r = r[:maxCloseReason]
	for !utf8.ValidString(r) {
		r = r[:len(r)-1]
	}
	return r
}

// parseResize reads {"type":"resize","cols":N,"rows":M} with 1 ≤ N, M ≤ 1000.
func parseResize(data []byte) (cols, rows int, ok bool) {
	var m struct {
		Type string `json:"type"`
		Cols int    `json:"cols"`
		Rows int    `json:"rows"`
	}
	if json.Unmarshal(data, &m) != nil || m.Type != "resize" {
		return 0, 0, false
	}
	if m.Cols < 1 || m.Cols > 1000 || m.Rows < 1 || m.Rows > 1000 {
		return 0, 0, false
	}
	return m.Cols, m.Rows, true
}

// sameOrigin requires an Origin header whose scheme matches the connection
// (https over TLS, http otherwise) and whose host:port equals the request's
// Host (hosts compare case-insensitively).
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return false
	}
	u, err := url.Parse(o)
	if err != nil || u.Host == "" {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return strings.EqualFold(u.Scheme, scheme) && strings.EqualFold(u.Host, r.Host)
}

// headerHasToken reports whether a comma-separated header lists token.
func headerHasToken(h http.Header, key, token string) bool {
	for _, v := range h.Values(key) {
		for t := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), token) {
				return true
			}
		}
	}
	return false
}
