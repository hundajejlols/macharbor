package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/autostart"
	"github.com/hundajejlols/macharbor/internal/config"
	"github.com/hundajejlols/macharbor/internal/netx"
	"github.com/hundajejlols/macharbor/internal/update"
)

// PanelSettings is what the page Settings needs from outside of this package:
// the choices about MacHarbor itself. Load, Update and Autostart are required.
type PanelSettings struct {
	Load   func() (config.Settings, error)
	Update func(change func(*config.Settings)) error
	// ConsoleIdleFlag means that --console-idle was given, so the saved choice
	// does not count.
	ConsoleIdleFlag bool
	Autostart       Autostart
	LogPath         string // the log of the server, "" when it goes to a terminal

	// Program and DataDir are what Remove leaves on the Mac.
	Program, DataDir string

	Access   func() Access
	PortFlag bool // --listen was given
	// AllowTailscale is what counts at the moment, SetTailscale changes it
	// while the server runs. TailscaleFlag: --allow-tailscale was given.
	AllowTailscale func() bool
	SetTailscale   func(bool)
	TailscaleFlag  bool
	CheckPort      func(port int) error // says why the port cannot be used
	NewCertificate func() error         // new connections get it at once

	// Versions is nil with --no-update-check.
	Versions      Versions
	DailyCheck    func() bool
	SetDailyCheck func(bool)

	Busy    func() string // why MacHarbor must not restart now, or ""
	Restart func()        // soon, after the answer
	Stop    func()        // for good, soon
}

// Access is how the panel is reached.
type Access struct {
	URLs        []SetupURL
	Port        int
	CertExpires time.Time
}

// Versions checks for releases and goes back to the one before (update.Runner).
type Versions interface {
	Check(ctx context.Context) error
	Previous(ctx context.Context) (string, error)
	Rollback(ctx context.Context, want string) error
}

// Autostart is the start of MacHarbor at login.
type Autostart interface {
	State() (autostart.State, error)
	On() error
	Off() error // a running server stays
}

const logTail = 1 << 20 // bytes of the log to download

var (
	sessionHours       = []int{1, 12, 7 * 24}
	consoleIdleMinutes = []int{5, 15, 60}
)

type savedLogin struct {
	Key  string `json:"key"`
	Kind string `json:"kind"` // container, compose or machine
	Name string `json:"name"`
	User string `json:"user"`
}

type settingsView struct {
	SessionHours       int          `json:"sessionHours"`
	OtherSessions      int          `json:"otherSessions"`
	Autostart          string       `json:"autostart"` // on, off, other (another copy) or unknown
	ConsoleIdleMinutes float64      `json:"consoleIdleMinutes"`
	ConsoleIdleFlag    bool         `json:"consoleIdleFlag"`
	ConsoleLogins      []savedLogin `json:"consoleLogins"`
	HasLog             bool         `json:"hasLog"`

	URLs           []SetupURL `json:"urls"`
	Port           int        `json:"port"`
	PortFlag       bool       `json:"portFlag"`
	CertExpires    time.Time  `json:"certExpires"`
	AllowTailscale bool       `json:"allowTailscale"`
	TailscaleFlag  bool       `json:"tailscaleFlag"`
	ViaTailscale   bool       `json:"viaTailscale"`

	UpdateCheck *bool  `json:"updateCheck"` // null: turned off by the flag
	Previous    string `json:"previous"`

	Program string `json:"program"`
	DataDir string `json:"dataDir"`
}

func (s *server) settingsRoutes(mux *http.ServeMux) {
	handle := func(pattern string, h func(p *PanelSettings, w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if s.opts.Settings == nil {
				writeErrMsg(w, http.StatusServiceUnavailable, "The settings are not available")
				return
			}
			h(s.opts.Settings, w, r)
		})
	}
	handle("GET /api/settings", s.handleSettings)
	handle("PUT /api/settings", s.handleSettingsChange)
	handle("POST /api/settings/account", s.handleSettingsAccount)
	handle("POST /api/settings/logout-others", s.handleLogoutOthers)
	handle("DELETE /api/settings/console-logins", s.handleSavedLoginRemove)
	handle("GET /api/settings/export", s.handleSettingsExport)
	handle("GET /api/settings/log", s.handleSettingsLog)
	handle("POST /api/settings/port", s.handleSettingsPort)
	handle("POST /api/settings/certificate", s.handleSettingsCertificate)
	handle("POST /api/settings/check-update", s.handleCheckUpdate)
	handle("POST /api/settings/rollback", s.handleRollback)
	handle("POST /api/settings/setup", s.handleSetupAgain)
	handle("POST /api/settings/remove", s.handleRemovePanel)
}

func (s *server) consoleIdle() time.Duration { return time.Duration(s.idle.Load()) }

func (s *server) handleSettings(p *PanelSettings, w http.ResponseWriter, r *http.Request) {
	saved, err := p.Load()
	if err != nil {
		writeError(w, err)
		return
	}
	v := settingsView{
		SessionHours:       int(saved.SessionTTL() / time.Hour),
		OtherSessions:      s.opts.Sessions.Others(current(r).token),
		Autostart:          "unknown",
		ConsoleIdleMinutes: s.consoleIdle().Minutes(),
		ConsoleIdleFlag:    p.ConsoleIdleFlag,
		ConsoleLogins:      []savedLogin{},
		HasLog:             p.LogPath != "",
	}
	if st, err := p.Autostart.State(); err != nil {
		slog.Warn("read the start at login", "err", err)
	} else {
		v.Autostart = map[autostart.State]string{autostart.Off: "off", autostart.On: "on", autostart.OtherCopy: "other"}[st]
	}
	for key, e := range s.opts.ConsoleLogins.All() {
		kind, name, _ := strings.Cut(key, ":")
		v.ConsoleLogins = append(v.ConsoleLogins, savedLogin{Key: key, Kind: kind, Name: name, User: e.User})
	}
	if p.Access != nil {
		a := p.Access()
		v.URLs, v.Port, v.PortFlag, v.CertExpires = a.URLs, a.Port, p.PortFlag, a.CertExpires
		v.AllowTailscale, v.TailscaleFlag, v.ViaTailscale = p.AllowTailscale(), p.TailscaleFlag, netx.IsTailscalePeer(r.RemoteAddr)
	}
	if p.Versions != nil {
		daily := p.DailyCheck()
		v.UpdateCheck = &daily
		if v.Previous, err = p.Versions.Previous(r.Context()); err != nil && r.Context().Err() == nil {
			slog.Warn("read the previous version", "err", err)
		}
	}
	v.Program, v.DataDir = p.Program, p.DataDir
	slices.SortFunc(v.ConsoleLogins, func(a, b savedLogin) int { return strings.Compare(a.Name+"\x00"+a.Key, b.Name+"\x00"+b.Key) })
	writeJSON(w, http.StatusOK, v)
}

// handleSettingsChange saves the choices in the body and applies them at once.
func (s *server) handleSettingsChange(p *PanelSettings, w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionHours       *int  `json:"sessionHours"`
		ConsoleIdleMinutes *int  `json:"consoleIdleMinutes"`
		Autostart          *bool `json:"autostart"`
		AllowTailscale     *bool `json:"allowTailscale"`
		UpdateCheck        *bool `json:"updateCheck"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if h := req.SessionHours; h != nil && !slices.Contains(sessionHours, *h) {
		writeErrMsg(w, http.StatusBadRequest, "Invalid data: unknown lifetime of a login")
		return
	}
	if m := req.ConsoleIdleMinutes; m != nil {
		if p.ConsoleIdleFlag {
			writeErrMsg(w, http.StatusConflict, "MacHarbor was started with --console-idle, which sets this")
			return
		}
		if !slices.Contains(consoleIdleMinutes, *m) {
			writeErrMsg(w, http.StatusBadRequest, "Invalid data: unknown idle time")
			return
		}
	}
	if req.AllowTailscale != nil && p.TailscaleFlag {
		writeErrMsg(w, http.StatusConflict, "MacHarbor was started with --allow-tailscale, which sets this")
		return
	}
	if req.UpdateCheck != nil && p.Versions == nil {
		noVersions(w)
		return
	}
	if on := req.Autostart; on != nil {
		change := p.Autostart.Off
		if *on {
			change = p.Autostart.On
		}
		if err := change(); errors.Is(err, autostart.ErrOtherCopy) {
			writeErrMsg(w, http.StatusConflict, "Not changed: "+err.Error())
			return
		} else if err != nil {
			slog.Error("change the start at login", "err", err)
			writeErrMsg(w, http.StatusInternalServerError, "Could not change the start at login: "+err.Error())
			return
		}
	}
	if req.SessionHours != nil || req.ConsoleIdleMinutes != nil || req.AllowTailscale != nil || req.UpdateCheck != nil {
		err := p.Update(func(c *config.Settings) {
			if req.SessionHours != nil {
				c.SessionHours = *req.SessionHours
			}
			if req.ConsoleIdleMinutes != nil {
				c.ConsoleIdleMinutes = *req.ConsoleIdleMinutes
			}
			if req.AllowTailscale != nil {
				c.AllowTailscale = *req.AllowTailscale
			}
			if req.UpdateCheck != nil {
				c.NoUpdateCheck = !*req.UpdateCheck
			}
		})
		if err != nil {
			writeError(w, err)
			return
		}
	}
	if req.SessionHours != nil {
		s.opts.Sessions.SetTTL(time.Duration(*req.SessionHours) * time.Hour)
	}
	if req.ConsoleIdleMinutes != nil {
		s.idle.Store(int64(time.Duration(*req.ConsoleIdleMinutes) * time.Minute))
	}
	if req.UpdateCheck != nil {
		p.SetDailyCheck(*req.UpdateCheck)
	}
	if on := req.AllowTailscale; on != nil {
		p.SetTailscale(*on)
		if !*on && netx.IsTailscalePeer(r.RemoteAddr) {
			// Ends the live data and the consoles of this page too.
			s.opts.Sessions.Delete(current(r).token)
		}
	}
	slog.Info("settings changed", "user", current(r).session.Username, "remote", clientIP(r))
	w.WriteHeader(http.StatusNoContent)
}

// handleSettingsAccount changes the username, the password or both. Every
// other device has to log in again.
func (s *server) handleSettingsAccount(_ *PanelSettings, w http.ResponseWriter, r *http.Request) {
	var req struct {
		Current  string  `json:"current"`
		Username *string `json:"username"`
		Password *string `json:"password"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Username == nil && req.Password == nil {
		writeErrMsg(w, http.StatusBadRequest, "Invalid data: nothing to change")
		return
	}
	user, pass := current(r).session.Username, req.Current
	if req.Username != nil {
		user = strings.TrimSpace(*req.Username) // the login form trims it too
	}
	if req.Password != nil {
		pass = *req.Password
		if err := auth.CheckNew(user, pass); err != nil {
			writeErrMsg(w, http.StatusBadRequest, "Invalid data: "+err.Error())
			return
		}
	}
	if user == "" {
		writeErrMsg(w, http.StatusBadRequest, "Invalid data: username must not be empty")
		return
	}
	if !s.confirmPanelPassword(w, r, req.Current) {
		return
	}
	var err error
	if req.Password != nil {
		err = s.opts.Auth.SetPassword(user, pass)
	} else {
		err = s.opts.Auth.Rename(user)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	s.opts.Sessions.KeepOnly(current(r).token, user)
	slog.Info("account changed", "user", user, "remote", clientIP(r), "password", req.Password != nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleLogoutOthers(_ *PanelSettings, w http.ResponseWriter, r *http.Request) {
	a := current(r)
	s.opts.Sessions.KeepOnly(a.token, a.session.Username)
	w.WriteHeader(http.StatusNoContent)
}

// handleSavedLoginRemove removes a console login by its key, also one of an app
// that is gone.
func (s *server) handleSavedLoginRemove(_ *PanelSettings, w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key           string `json:"key"`
		PanelPassword string `json:"panelPassword"`
	}
	if !decodeBody(w, r, &req) || !s.confirmPanelPassword(w, r, req.PanelPassword) {
		return
	}
	if _, ok := s.opts.ConsoleLogins.Get(req.Key); !ok {
		writeErrMsg(w, http.StatusNotFound, "This login is already removed")
		return
	}
	if err := s.opts.ConsoleLogins.Delete(req.Key); err != nil {
		writeError(w, err)
		return
	}
	slog.Info("console login removed", "user", current(r).session.Username, "remote", clientIP(r), "key", req.Key)
	w.WriteHeader(http.StatusNoContent)
}

func attachment(w http.ResponseWriter, contentType, name string) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
}

// handleSettingsExport gives the choices in one file. It holds no secrets.
func (s *server) handleSettingsExport(p *PanelSettings, w http.ResponseWriter, r *http.Request) {
	saved, err := p.Load()
	if err != nil {
		writeError(w, err)
		return
	}
	out := map[string]any{"version": s.opts.Version, "settings": saved}
	if s.opts.Backups != nil {
		st := s.opts.Backups.Status(r.Context())
		out["backups"] = map[string]any{"folder": st.Folder, "auto": st.Auto.Auto}
	}
	raw, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		writeError(w, err)
		return
	}
	attachment(w, "application/json", "macharbor-settings.json")
	_, _ = w.Write(append(raw, '\n'))
}

// handleSettingsLog gives the newest part of the server's log.
func (s *server) handleSettingsLog(p *PanelSettings, w http.ResponseWriter, _ *http.Request) {
	if p.LogPath == "" {
		writeErrMsg(w, http.StatusConflict, "MacHarbor runs in a terminal, so its log is there")
		return
	}
	raw, err := tailFile(p.LogPath, logTail)
	if err != nil {
		slog.Error("read the log", "err", err)
		writeErrMsg(w, http.StatusInternalServerError, "Could not read the log")
		return
	}
	attachment(w, "text/plain; charset=utf-8", "macharbor-log.txt")
	fmt.Fprintf(w, "MacHarbor %s\n", s.opts.Version)
	_, _ = w.Write(raw)
}

// tailFile returns the last whole lines of path, at most limit bytes.
func tailFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	cut := st.Size() > limit
	if cut {
		if _, err := f.Seek(-limit, io.SeekEnd); err != nil {
			return nil, err
		}
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit))
	if cut {
		_, raw, _ = bytes.Cut(raw, []byte("\n"))
	}
	return raw, err
}

func noVersions(w http.ResponseWriter) {
	writeErrMsg(w, http.StatusConflict, "MacHarbor was started with --no-update-check, so it does not look for updates")
}

// busy refuses a restart while something runs that it would break.
func busy(p *PanelSettings, w http.ResponseWriter) bool {
	why := p.Busy()
	if why != "" {
		writeErrMsg(w, http.StatusConflict, why)
	}
	return why != ""
}

// refusedPorts are ports from 1024 up that browsers do not open.
var refusedPorts = []int{1719, 1720, 1723, 2049, 3659, 4045, 4190, 5060, 5061, 6000, 6566, 6665, 6666, 6667, 6668, 6669, 6679, 6697, 10080}

func (s *server) handleSettingsPort(p *PanelSettings, w http.ResponseWriter, r *http.Request) {
	var req struct {
		Port int `json:"port"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if p.PortFlag {
		writeErrMsg(w, http.StatusConflict, "MacHarbor was started with --listen, which sets the port")
		return
	}
	bad := func(text string) { writeErrMsg(w, http.StatusBadRequest, text) }
	switch {
	case req.Port < 1024 || req.Port > 65535:
		bad("Use a number from 1024 to 65535.")
		return
	case req.Port == p.Access().Port:
		bad("The panel already uses this port.")
		return
	case slices.Contains(refusedPorts, req.Port):
		bad(fmt.Sprintf("Browsers do not open port %d. Pick another number.", req.Port))
		return
	}
	if busy(p, w) {
		return
	}
	if err := p.CheckPort(req.Port); err != nil {
		bad(err.Error())
		return
	}
	if err := p.Update(func(c *config.Settings) { c.Port = req.Port }); err != nil {
		writeError(w, err)
		return
	}
	slog.Info("port changed", "user", current(r).session.Username, "remote", clientIP(r), "port", req.Port)
	w.WriteHeader(http.StatusAccepted)
	p.Restart()
}

func (s *server) handleSettingsCertificate(p *PanelSettings, w http.ResponseWriter, r *http.Request) {
	if err := p.NewCertificate(); err != nil {
		slog.Error("make a certificate", "err", err)
		writeErrMsg(w, http.StatusInternalServerError, "Could not make a certificate: "+err.Error())
		return
	}
	slog.Info("new certificate", "user", current(r).session.Username, "remote", clientIP(r))
	w.Header().Set("Connection", "close") // the next connection shows the new one
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleCheckUpdate(p *PanelSettings, w http.ResponseWriter, r *http.Request) {
	if p.Versions == nil {
		noVersions(w)
		return
	}
	switch err := p.Versions.Check(r.Context()); {
	case errors.Is(err, update.ErrLocalBuild):
		writeErrMsg(w, http.StatusConflict, "This is a local build, not a release, so there is nothing to compare it with.")
	case err != nil:
		slog.Warn("check for updates", "err", err)
		writeErrMsg(w, http.StatusBadGateway, "Could not reach GitHub, so we do not know if there is a newer version. Check the Mac’s internet connection and try again.")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *server) handleRollback(p *PanelSettings, w http.ResponseWriter, r *http.Request) {
	var req struct {
		Version string `json:"version"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if p.Versions == nil {
		noVersions(w)
		return
	}
	if busy(p, w) {
		return
	}
	switch err := p.Versions.Rollback(r.Context(), req.Version); {
	case errors.Is(err, update.ErrExeChanged), errors.Is(err, update.ErrNoPrevious):
		writeErrMsg(w, http.StatusConflict, "The versions on this Mac have changed. Reload the page.")
		return
	case err != nil:
		writeUpdateError(w, err)
		return
	}
	slog.Info("went back a version", "user", current(r).session.Username, "remote", clientIP(r), "to", req.Version)
	w.WriteHeader(http.StatusAccepted)
}

// handleSetupAgain opens the steps after the account; the account stays.
func (s *server) handleSetupAgain(p *PanelSettings, w http.ResponseWriter, _ *http.Request) {
	if s.opts.FirstRun == nil {
		writeErrMsg(w, http.StatusServiceUnavailable, "The setup is not available")
		return
	}
	if err := p.Update(func(c *config.Settings) { c.SetupPending = true }); err != nil {
		writeError(w, err)
		return
	}
	s.opts.FirstRun.Reopen()
	w.WriteHeader(http.StatusNoContent)
}

// handleRemovePanel takes MacHarbor out of the login and ends it. The binary and the
// data stay: Compose files and disks of virtual machines are among them.
func (s *server) handleRemovePanel(p *PanelSettings, w http.ResponseWriter, r *http.Request) {
	if busy(p, w) {
		return
	}
	if err := p.Autostart.Off(); err != nil && !errors.Is(err, autostart.ErrOtherCopy) {
		slog.Error("remove the start at login", "err", err)
		writeErrMsg(w, http.StatusInternalServerError, "Could not remove the start at login: "+err.Error())
		return
	}
	slog.Info("removed from this Mac", "user", current(r).session.Username, "remote", clientIP(r))
	w.WriteHeader(http.StatusAccepted)
	p.Stop()
}
