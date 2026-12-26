package api

import (
	"bytes"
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
	slices.SortFunc(v.ConsoleLogins, func(a, b savedLogin) int { return strings.Compare(a.Name+"\x00"+a.Key, b.Name+"\x00"+b.Key) })
	writeJSON(w, http.StatusOK, v)
}

// handleSettingsChange saves the choices in the body and applies them at once.
func (s *server) handleSettingsChange(p *PanelSettings, w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionHours       *int  `json:"sessionHours"`
		ConsoleIdleMinutes *int  `json:"consoleIdleMinutes"`
		Autostart          *bool `json:"autostart"`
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
	if req.SessionHours != nil || req.ConsoleIdleMinutes != nil {
		err := p.Update(func(c *config.Settings) {
			if req.SessionHours != nil {
				c.SessionHours = *req.SessionHours
			}
			if req.ConsoleIdleMinutes != nil {
				c.ConsoleIdleMinutes = *req.ConsoleIdleMinutes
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
