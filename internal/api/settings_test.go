package api

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/autostart"
	"github.com/hundajejlols/macharbor/internal/config"
	"github.com/hundajejlols/macharbor/internal/consolelogin"
	"github.com/hundajejlols/macharbor/internal/engine"
)

type agentFake struct {
	state autostart.State
	err   error
}

func (a *agentFake) State() (autostart.State, error) { return a.state, nil }
func (a *agentFake) On() error {
	if a.err == nil {
		a.state = autostart.On
	}
	return a.err
}
func (a *agentFake) Off() error {
	if a.err == nil {
		a.state = autostart.Off
	}
	return a.err
}

type settingsEnv struct {
	*tsrv
	path   string
	agent  *agentFake
	logins *consolelogin.Store
}

func newSettingsEnv(t *testing.T, mod func(*PanelSettings)) *settingsEnv {
	t.Helper()
	e := &settingsEnv{path: filepath.Join(t.TempDir(), "settings.json"), agent: &agentFake{state: autostart.On}, logins: consolelogin.NewMemory()}
	p := &PanelSettings{
		Load:      func() (config.Settings, error) { return config.LoadSettings(e.path) },
		Update:    func(f func(*config.Settings)) error { return config.UpdateSettings(e.path, f) },
		Autostart: e.agent,
	}
	if mod != nil {
		mod(p)
	}
	e.tsrv = newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) {
		o.Version, o.Settings, o.ConsoleLogins = "v1.2.3", p, e.logins
	})
	return e
}

func (e *settingsEnv) get() settingsView {
	e.t.Helper()
	rec := e.do("GET", "/api/settings", "")
	var v settingsView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != 200 {
		e.t.Fatal(rec.Code, err, rec.Body)
	}
	return v
}

func (e *settingsEnv) want(code int, method, path, body, text string) {
	e.t.Helper()
	rec := e.do(method, path, body)
	if rec.Code != code || !strings.Contains(rec.Body.String(), text) {
		e.t.Fatalf("%s %s %s: %d %s; want %d %q", method, path, body, rec.Code, rec.Body, code, text)
	}
}

func TestSettingsDefaults(t *testing.T) {
	v := newSettingsEnv(t, nil).get()
	if v.SessionHours != 12 || v.ConsoleIdleMinutes != 15 || v.ConsoleIdleFlag || v.Autostart != "on" || v.OtherSessions != 0 || v.HasLog || len(v.ConsoleLogins) != 0 || v.ConsoleLogins == nil {
		t.Fatalf("%+v", v)
	}
}

func TestSettingsChange(t *testing.T) {
	e := newSettingsEnv(t, nil)
	e.want(204, "PUT", "/api/settings", `{"sessionHours":1}`, "")
	e.want(204, "PUT", "/api/settings", `{"consoleIdleMinutes":60}`, "")
	e.want(204, "PUT", "/api/settings", `{"autostart":false}`, "")
	if v := e.get(); v.SessionHours != 1 || v.ConsoleIdleMinutes != 60 || v.Autostart != "off" {
		t.Fatalf("%+v", v)
	}
	if s, err := config.LoadSettings(e.path); err != nil || s.SessionHours != 1 || s.ConsoleIdleMinutes != 60 {
		t.Fatalf("saved %+v, %v", s, err)
	}
	e.want(400, "PUT", "/api/settings", `{"sessionHours":9999}`, "")
	e.want(400, "PUT", "/api/settings", `{"consoleIdleMinutes":0}`, "")
	// The shorter lifetime counts at once.
	e.clock.t = e.clock.t.Add(61 * time.Minute)
	e.want(401, "GET", "/api/settings", "", "")
}

func TestSettingsFlagWins(t *testing.T) {
	e := newSettingsEnv(t, func(p *PanelSettings) { p.ConsoleIdleFlag = true })
	e.want(409, "PUT", "/api/settings", `{"consoleIdleMinutes":60}`, "--console-idle")
}

func TestSettingsAutostartOfAnotherCopy(t *testing.T) {
	e := newSettingsEnv(t, nil)
	e.agent.state, e.agent.err = autostart.OtherCopy, autostart.ErrOtherCopy
	if v := e.get(); v.Autostart != "other" {
		t.Fatalf("%+v", v)
	}
	e.want(409, "PUT", "/api/settings", `{"autostart":true}`, "another copy")
	e.agent.err = errors.New("disk full")
	e.want(500, "PUT", "/api/settings", `{"autostart":true}`, "")
}

func TestSettingsAccount(t *testing.T) {
	e := newSettingsEnv(t, nil)
	e.login(testUser, testPass, "") // another device
	if v := e.get(); v.OtherSessions != 1 {
		t.Fatalf("other sessions = %d", v.OtherSessions)
	}
	path := "/api/settings/account"
	e.want(403, "POST", path, `{"current":"wrong","username":"anna"}`, "")
	e.want(400, "POST", path, `{"current":"`+testPass+`","password":"short"}`, "at least 10")
	e.want(400, "POST", path, `{"current":"`+testPass+`"}`, "")
	e.want(400, "POST", path, `{"current":"`+testPass+`","username":"  "}`, "")
	if e.get().OtherSessions != 1 {
		t.Fatal("a refused change ended a session")
	}
	e.want(204, "POST", path, `{"current":"`+testPass+`","username":" anna "}`, "")
	if e.get().OtherSessions != 0 {
		t.Fatal("the other device is still logged in")
	}
	e.want(200, "GET", "/api/me", "", `"username":"anna"`)
	e.want(204, "POST", path, `{"current":"`+testPass+`","password":"new-password-22"}`, "")
	if !e.store.Check("anna", "new-password-22") || e.store.Check("anna", testPass) {
		t.Fatal("the new password does not count")
	}
}

func TestSettingsAccountIsLimited(t *testing.T) {
	e := newSettingsEnv(t, nil)
	for range 5 {
		e.want(403, "POST", "/api/settings/account", `{"current":"wrong","username":"anna"}`, "")
	}
	e.want(429, "POST", "/api/settings/account", `{"current":"`+testPass+`","username":"anna"}`, "")
}

func TestSettingsLogoutOthers(t *testing.T) {
	e := newSettingsEnv(t, nil)
	e.login(testUser, testPass, "")
	e.want(204, "POST", "/api/settings/logout-others", "", "")
	if e.get().OtherSessions != 0 {
		t.Fatal("still there")
	}
}

func TestSettingsConsoleLogins(t *testing.T) {
	e := newSettingsEnv(t, nil)
	_ = e.logins.SetLinux("machine:lab", "anna")
	_ = e.logins.SetLinux("compose:photos", "ola")
	v := e.get()
	if len(v.ConsoleLogins) != 2 || v.ConsoleLogins[1] != (savedLogin{Key: "compose:photos", Kind: "compose", Name: "photos", User: "ola"}) {
		t.Fatalf("%+v", v.ConsoleLogins)
	}
	path := "/api/settings/console-logins"
	e.want(403, "DELETE", path, `{"key":"machine:lab","panelPassword":"wrong"}`, "")
	e.want(404, "DELETE", path, `{"key":"machine:none","panelPassword":"`+testPass+`"}`, "")
	e.want(204, "DELETE", path, `{"key":"machine:lab","panelPassword":"`+testPass+`"}`, "")
	if len(e.logins.All()) != 1 {
		t.Fatal("not removed")
	}
}

func TestSettingsDownloads(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "macharbor.log")
	if err := os.WriteFile(logPath, []byte(strings.Repeat("old line\n", logTail/9+10)+"last line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := newSettingsEnv(t, func(p *PanelSettings) { p.LogPath = logPath })
	if !e.get().HasLog {
		t.Fatal("no log offered")
	}
	rec := e.do("GET", "/api/settings/log", "")
	lines := strings.Split(rec.Body.String(), "\n")
	if rec.Code != 200 || rec.Body.Len() > logTail+200 || !strings.Contains(lines[0], "v1.2.3") || lines[1] != "old line" || !strings.HasSuffix(rec.Body.String(), "last line\n") ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal(rec.Code, rec.Body.Len(), rec.Header(), lines[:2])
	}
	e.want(200, "GET", "/api/settings/export", "", `"version": "v1.2.3"`)
	if body := e.do("GET", "/api/settings/export", "").Body.String(); strings.Contains(body, "hash") {
		t.Fatal(body)
	}
	e = newSettingsEnv(t, nil)
	e.want(409, "GET", "/api/settings/log", "", "terminal")
}

func TestSettingsNotAvailable(t *testing.T) {
	s := newTestServer(t, engine.NewRegistry(&fake{}))
	if rec := s.do("GET", "/api/settings", ""); rec.Code != 503 {
		t.Fatal(rec.Code)
	}
}
