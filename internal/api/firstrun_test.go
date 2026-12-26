package api

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
)

type planFake struct {
	log *[]string
	err error
}

func (p *planFake) Prepare(bool) (string, error) {
	if p.err != nil {
		return "", p.err
	}
	*p.log = append(*p.log, "restart")
	return "secret", nil
}
func (p *planFake) Send()   { *p.log = append(*p.log, "send") }
func (p *planFake) Cancel() { *p.log = append(*p.log, "cancel") }

// firstRunServer logs what the end of the setup does, in order.
func firstRunServer(t *testing.T, mod func(*FirstRun)) (*tsrv, *[]string) {
	t.Helper()
	var log []string
	f := &FirstRun{
		URLs:           func() []SetupURL { return []SetupURL{{URL: "https://Mac.local:8443"}} },
		AllowTailscale: func() bool { return true },
		Autostart:      func() error { log = append(log, "agent"); return nil },
		Save: func(ts bool) error {
			log = append(log, map[bool]string{true: "save tailscale", false: "save lan"}[ts])
			return nil
		},
		HandOver: func() bool { log = append(log, "hand over"); return true },
		Restart:  &planFake{log: &log},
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
		URLs           []SetupURL `json:"urls"`
		TailscaleFlag  *bool      `json:"tailscaleFlag"`
		AllowTailscale bool       `json:"allowTailscale"`
		ViaTailscale   bool       `json:"viaTailscale"`
		Managed        bool       `json:"managed"`
	}
	rec := s.do("GET", "/api/first-run", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(rec.Code, err)
	}
	if len(got.URLs) != 1 || got.TailscaleFlag == nil || *got.TailscaleFlag ||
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
		handOver   string
	}{
		{"start at login", `{"allowTailscale":true,"autostart":true}`, false, []string{"agent", "cancel", "save tailscale", "hand over"}, "now"},
		{"terminal only", `{"allowTailscale":false,"autostart":false}`, false, []string{"cancel", "save lan"}, "none"},
		// Under launchd the agent already exists; it must not be replaced.
		{"managed", `{"allowTailscale":false,"autostart":true}`, true, []string{"cancel", "save lan"}, "none"},
		{"restart test", `{"allowTailscale":true,"autostart":true,"restart":true}`, false, []string{"agent", "restart", "save tailscale", "hand over"}, "now"},
		{"restart test, managed", `{"allowTailscale":true,"restart":true}`, true, []string{"restart", "save tailscale", "send"}, "none"},
	} {
		s, log := firstRunServer(t, func(f *FirstRun) { f.Managed = c.managed })
		if rec := s.do("POST", "/api/first-run", c.body); rec.Code != 200 || jsonField(t, rec.Body.Bytes(), "handOver") != c.handOver {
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
	if rec := s.do("POST", "/api/first-run", body); rec.Code != 200 {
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

func TestRestartTestOnlyWhenItCanWork(t *testing.T) {
	s, log := firstRunServer(t, nil)
	if rec := s.do("POST", "/api/first-run", `{"restart":true}`); rec.Code != 400 || len(*log) != 0 || !pending(t, s) {
		t.Fatal(rec.Code, *log)
	}
	s, _ = firstRunServer(t, func(f *FirstRun) {
		f.Restart = &planFake{err: engine.Conflict("Programs are still being installed.")}
	})
	if rec := s.do("POST", "/api/first-run", `{"autostart":true,"restart":true}`); rec.Code != 409 || !pending(t, s) {
		t.Fatal(rec.Code)
	}
}

func TestNoRestartWhenTheSetupWasNotSaved(t *testing.T) {
	s, log := firstRunServer(t, func(f *FirstRun) {
		f.Managed = true
		f.Save = func(bool) error { return errors.New("disk full") }
	})
	if rec := s.do("POST", "/api/first-run", `{"restart":true}`); rec.Code != 500 || !pending(t, s) {
		t.Fatal(rec.Code)
	}
	if !slices.Equal(*log, []string{"restart", "cancel"}) {
		t.Fatal(*log)
	}
}
