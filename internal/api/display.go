package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/hundajejlols/macharbor/internal/engine"
)

const (
	displayTicketTTL         = 30 * time.Second
	displayTicketBytes       = 32
	maxPendingDisplayTickets = 256
	displayReadLimit         = 4 << 20
	displayDialTimeout       = 5 * time.Second
	displayCopyBufSize       = 64 << 10
)

var errTooManyTickets = errors.New("too many pending display tickets")

type displayTicket struct {
	sessionToken string
	workloadID   string
	addr         string
	expires      time.Time
}

type displayTicketStore struct {
	mu      sync.Mutex
	tickets map[string]displayTicket
	ttl     time.Duration
	now     func() time.Time
}

func newDisplayTicketStore(ttl time.Duration, now func() time.Time) *displayTicketStore {
	if now == nil {
		now = time.Now
	}
	return &displayTicketStore{
		tickets: make(map[string]displayTicket),
		ttl:     ttl,
		now:     now,
	}
}

func (s *displayTicketStore) issue(sessionToken, workloadID, addr string) (string, error) {
	var raw [displayTicketBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for k, v := range s.tickets {
		if !now.Before(v.expires) {
			delete(s.tickets, k)
		}
	}
	if len(s.tickets) >= maxPendingDisplayTickets {
		return "", errTooManyTickets
	}
	s.tickets[token] = displayTicket{
		sessionToken: sessionToken,
		workloadID:   workloadID,
		addr:         addr,
		expires:      now.Add(s.ttl),
	}
	return token, nil
}

func (s *displayTicketStore) consume(ticketID, sessionToken, workloadID string) (string, bool) {
	if ticketID == "" {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.tickets[ticketID]
	if !ok {
		return "", false
	}
	if !s.now().Before(entry.expires) {
		delete(s.tickets, ticketID)
		return "", false
	}
	if subtle.ConstantTimeCompare([]byte(entry.sessionToken), []byte(sessionToken)) != 1 {
		return "", false
	}
	if entry.workloadID != workloadID {
		return "", false
	}
	delete(s.tickets, ticketID)
	return entry.addr, true
}

// isLoopbackTCPAddr reports whether addr is a numeric loopback IPv4/IPv6 host
// (no DNS names, no zone identifiers) with a valid non-zero TCP port.
func isLoopbackTCPAddr(addr string) bool {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil || host == "" || portStr == "" {
		return false
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" {
		return false
	}
	return ip.IsLoopback()
}

type displayTicketResponse struct {
	Ticket   string `json:"ticket"`
	Password string `json:"password"`
}

// handleDisplayTicket serves POST /api/workloads/<id>/display-ticket:
// verifies the workload is running and exposes a loopback VNC target, then
// returns a single-use session-bound ticket and the VNC password.
func (s *server) handleDisplayTicket(w http.ResponseWriter, r *http.Request, id string) {
	w.Header().Set("Cache-Control", "no-store")
	p, ok := s.provider(w, id)
	if !ok {
		return
	}
	d, ok := p.(engine.Displayer)
	if !ok {
		writeError(w, engine.ErrUnsupported)
		return
	}
	if _, ok := s.checkRunning(w, r, p, id); !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
	defer cancel()
	spec, err := d.Display(ctx, id)
	if err != nil {
		writeError(w, err)
		return
	}
	if !isLoopbackTCPAddr(spec.Addr) {
		slog.Warn("display target rejected: non-loopback address", "workload", id)
		writeErrMsg(w, http.StatusBadGateway, "Invalid display target")
		return
	}
	ticket, err := s.displayTickets.issue(current(r).token, id, spec.Addr)
	if err != nil {
		if errors.Is(err, errTooManyTickets) {
			writeErrMsg(w, http.StatusTooManyRequests, "Too many pending display tickets")
			return
		}
		slog.Error("issue display ticket", "workload", id, "err", err)
		writeErrMsg(w, http.StatusInternalServerError, "Internal error")
		return
	}
	writeJSON(w, http.StatusOK, displayTicketResponse{
		Ticket:   ticket,
		Password: spec.Password,
	})
}

// handleDisplay serves GET /api/workloads/<id>/display?ticket=<id>:
// an authenticated binary WebSocket proxy to the VM's loopback VNC server.
func (s *server) handleDisplay(w http.ResponseWriter, r *http.Request, id string) {
	if !sameOrigin(r) {
		writeErrMsg(w, http.StatusForbidden, "Invalid origin")
		return
	}
	if r.URL.Query().Has("password") {
		writeErrMsg(w, http.StatusBadRequest, "Password must not be sent in query string")
		return
	}
	p, ok := s.provider(w, id)
	if !ok {
		return
	}
	if !headerHasToken(r.Header, "Upgrade", "websocket") {
		w.Header().Set("Upgrade", "websocket")
		writeErrMsg(w, http.StatusUpgradeRequired, "WebSocket upgrade required")
		return
	}
	auth := current(r)
	addr, ok := s.displayTickets.consume(r.URL.Query().Get("ticket"), auth.token, id)
	if !ok {
		writeErrMsg(w, http.StatusForbidden, "Invalid or expired display ticket")
		return
	}
	if !isLoopbackTCPAddr(addr) {
		slog.Warn("display target rejected: non-loopback address", "workload", id)
		writeErrMsg(w, http.StatusBadGateway, "Invalid display target")
		return
	}

	// The server's ReadTimeout deadline would otherwise survive the hijack.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		Subprotocols: []string{"binary"},
	})
	if err != nil {
		return // Accept has written the response
	}
	conn.SetReadLimit(displayReadLimit)

	if !s.opts.Displays.acquire(s.opts.DisplayMax) {
		conn.Close(closeTooMany, "Too many open displays")
		return
	}

	dialCtx, cancelDial := context.WithTimeout(r.Context(), displayDialTimeout)
	tcpConn, err := (&net.Dialer{Timeout: displayDialTimeout}).DialContext(dialCtx, "tcp", addr)
	cancelDial()
	if err != nil {
		s.opts.Displays.release()
		slog.Warn("display dial failed", "workload", id, "err", err)
		conn.Close(closeStartFail, "Could not connect to display")
		return
	}

	audit := []any{"user", auth.session.Username, "workload", id, "remote", clientIP(r)}
	slog.Info("display opened", audit...)
	start := time.Now()
	onClosed := func(reason string) {
		slog.Info("display closed", append(audit, "duration", time.Since(start).Round(time.Millisecond), "reason", reason)...)
	}

	s.relayDisplay(r, auth.token, id, p, conn, tcpConn, onClosed)
}

type displayEvent struct {
	vncClosed  bool
	clientGone bool
}

func (s *server) relayDisplay(
	r *http.Request,
	token, id string,
	p engine.Provider,
	conn *websocket.Conn,
	tcpConn net.Conn,
	onClosed func(reason string),
) {
	defer s.opts.Displays.release()
	connCtx, cancelConn := context.WithCancel(context.Background())
	defer cancelConn()

	events := make(chan displayEvent, 2)
	activity := make(chan struct{}, 1)
	touch := func() {
		select {
		case activity <- struct{}{}:
		default:
		}
	}
	emit := func(ev displayEvent) {
		select {
		case events <- ev:
		default:
		}
	}

	tcpDone := make(chan struct{})
	go func() { // TCP -> WebSocket
		defer close(tcpDone)
		buf := make([]byte, displayCopyBufSize)
		for {
			n, err := tcpConn.Read(buf)
			if n > 0 {
				touch()
				if werr := conn.Write(connCtx, websocket.MessageBinary, buf[:n]); werr != nil {
					emit(displayEvent{clientGone: true})
					return
				}
			}
			if err != nil {
				emit(displayEvent{vncClosed: true})
				return
			}
		}
	}()

	wsDone := make(chan struct{})
	go func() { // WebSocket -> TCP
		defer close(wsDone)
		for {
			typ, data, err := conn.Read(connCtx)
			if err != nil {
				emit(displayEvent{clientGone: true})
				return
			}
			touch()
			if typ != websocket.MessageBinary || len(data) == 0 {
				continue
			}
			if _, err := tcpConn.Write(data); err != nil {
				emit(displayEvent{vncClosed: true})
				return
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
			running, found, err := workloadRunning(ctx, p, id)
			cancel()
			if err == nil && (!found || !running) {
				code, reason = closeStopped, "Object stopped"
			} else {
				code, reason = websocket.StatusNormalClosure, "Display disconnected"
			}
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

	_ = tcpConn.Close()
	if clientGone {
		conn.CloseNow()
	} else {
		conn.Close(code, reason)
	}
	cancelConn()
	<-tcpDone
	<-wsDone
	onClosed(reason)
}
