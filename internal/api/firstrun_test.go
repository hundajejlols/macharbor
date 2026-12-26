package api

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// firstRunServer logs what the end of the setup does, in order.
func firstRunServer(t *testing.T, mod func(*FirstRun)) (*tsrv, *[]string) {
	t.Helper()
	var log []string
	f := &FirstRun{
		Engine:         func(context.Context) engine.EngineStatus { return engine.EngineStatus{Available: true} },
		URLs:           func() []SetupURL { return []SetupURL{{URL: "https://Mac.local:8443"}} },
		AllowTailscale: func() bool { return true },
		Autostart:      func() error { log = append(log, "agent"); return nil },
		Save: func(ts bool) error {
			log = append(log, map[bool]string{true: "save tailscale", false: "save lan"}[ts])
			return nil
		},
		HandOver: func() { log = append(log, "hand over") },
	}
	if mod != nil {
		mod(f)
	}
	return newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.FirstRun = f }), &log
}

func pending(t *testing.T, s *tsrv) bool {
	t.Helper()
	var me struct {
		SetupPending bool `json:"setupPending"`
	}
	if err := json.Unmarshal(s.do("GET", "/api/me", "").Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	return me.SetupPending
}

func TestFirstRunState(t *testing.T) {
	flag := false
	s, _ := firstRunServer(t, func(f *FirstRun) { f.TailscaleFlag = &flag; f.Managed = true })
	var got struct {
		Engine         engine.EngineStatus `json:"engine"`
		URLs           []SetupURL          `json:"urls"`
		TailscaleFlag  *bool               `json:"tailscaleFlag"`
		AllowTailscale bool                `json:"allowTailscale"`
		ViaTailscale   bool                `json:"viaTailscale"`
		Managed        bool                `json:"managed"`
	}
	rec := s.do("GET", "/api/first-run", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(rec.Code, err)
	}
	if !got.Engine.Available || len(got.URLs) != 1 || got.TailscaleFlag == nil || *got.TailscaleFlag ||
		!got.AllowTailscale || got.ViaTailscale || !got.Managed {
		t.Fatalf("%+v", got)
	}
	if !pending(t, s) {
		t.Fatal("me does not say that the setup is pending")
	}
}

func TestFirstRunFinish(t *testing.T) {
	for _, c := range []struct {
		name, body string
		managed    bool
		want       []string
	}{
		{"start at login", `{"allowTailscale":true,"autostart":true}`, false, []string{"agent", "save tailscale", "hand over"}},
		{"terminal only", `{"allowTailscale":false,"autostart":false}`, false, []string{"save lan"}},
		// Under launchd the agent already exists; it must not be replaced.
		{"managed", `{"allowTailscale":false,"autostart":true}`, true, []string{"save lan"}},
	} {
		s, log := firstRunServer(t, func(f *FirstRun) { f.Managed = c.managed })
		if rec := s.do("POST", "/api/first-run", c.body); rec.Code != 204 {
			t.Fatal(c.name, rec.Code, rec.Body)
		}
		if !slices.Equal(*log, c.want) {
			t.Errorf("%s: %v", c.name, *log)
		}
		if pending(t, s) {
			t.Errorf("%s: still pending", c.name)
		}
		if rec := s.do("POST", "/api/first-run", c.body); rec.Code != 409 || len(*log) != len(c.want) {
			t.Errorf("%s: finished twice: %d %v", c.name, rec.Code, *log)
		}
	}
}

func TestFirstRunErrorCanBeRetried(t *testing.T) {
	err := errors.New("read-only folder")
	s, log := firstRunServer(t, func(f *FirstRun) { f.Autostart = func() error { return err } })
	body := `{"allowTailscale":true,"autostart":true}`
	if rec := s.do("POST", "/api/first-run", body); rec.Code != 500 || !strings.Contains(rec.Body.String(), "read-only folder") {
		t.Fatal(rec.Code, rec.Body)
	}
	if len(*log) != 0 || !pending(t, s) {
		t.Fatal(*log)
	}
	err = nil
	if rec := s.do("POST", "/api/first-run", body); rec.Code != 204 {
		t.Fatal(rec.Code, rec.Body)
	}
}

func TestFirstRunOnlyWhenPendingAndLoggedIn(t *testing.T) {
	s := newTestServer(t, engine.NewRegistry(&fake{}))
	if pending(t, s) {
		t.Fatal("a server that is set up says pending")
	}
	for _, m := range []string{"GET", "POST"} {
		if rec := s.do(m, "/api/first-run", `{"allowTailscale":true,"autostart":true}`); rec.Code != 409 {
			t.Fatal(m, rec.Code)
		}
	}
	p, log := firstRunServer(t, nil)
	if rec := unauthenticated(p, "/api/first-run"); rec.Code != 401 || len(*log) != 0 {
		t.Fatal(rec.Code, *log)
	}
}
