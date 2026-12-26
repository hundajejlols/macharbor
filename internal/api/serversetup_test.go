package api

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/macsetup"
	"github.com/hundajejlols/macharbor/internal/restart"
)

type serverFake struct{ log []string }

func (f *serverFake) View() macsetup.View {
	return macsetup.View{Items: []macsetup.Item{{ID: "sleep", State: macsetup.StateOff}}}
}
func (f *serverFake) Apply(_ context.Context, ids []string) error {
	f.log = append(f.log, "apply "+strings.Join(ids, " "))
	if slices.Contains(ids, "rm") {
		return fmt.Errorf("%w: unknown item", engine.ErrInvalid)
	}
	return nil
}
func (f *serverFake) Undo(_ context.Context, ids []string) error {
	f.log = append(f.log, "undo "+strings.Join(ids, " "))
	return nil
}
func (f *serverFake) Skip(id string) { f.log = append(f.log, "skip "+id) }

func TestServerSetup(t *testing.T) {
	f := &serverFake{}
	s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.Server = f })
	if rec := s.do("GET", "/api/server", ""); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"items":[{"id":"sleep","state":"off"}],"password":false,"fileVault":false,"macBook":false,"command":"","restart":false}` {
		t.Fatal(rec.Code, rec.Body)
	}
	for _, c := range []struct {
		path, body string
		want       int
	}{
		{"apply", `{"items":["sleep","ssh"]}`, 202}, {"undo", `{"items":["ssh"]}`, 202}, {"apply", `{"items":["rm"]}`, 400}, {"apply", `x`, 400}, {"password/skip", "", 204},
	} {
		if rec := s.do("POST", "/api/server/"+c.path, c.body); rec.Code != c.want {
			t.Errorf("%+v: %d %s", c, rec.Code, rec.Body)
		}
	}
	if !slices.Equal(f.log, []string{"apply sleep ssh", "undo ssh", "apply rm", "skip password"}) {
		t.Fatal(f.log)
	}
	if rec := unauthenticated(s, "/api/server"); rec.Code != 401 {
		t.Fatal(rec.Code)
	}
}

type restartFake struct{ err error }

func (f *restartFake) Available() bool { return true }
func (f *restartFake) Ask(local bool) (string, error) {
	if local {
		return "", engine.ErrInvalid // the test client is another computer
	}
	return "secret", f.err
}
func (f *restartFake) View(token string) (restart.View, bool) {
	return restart.View{State: restart.Asked}, token == "secret"
}

func TestRestartOfTheMac(t *testing.T) {
	f := &restartFake{}
	s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.Restart, o.Server = f, &serverFake{} })
	if rec := s.do("POST", "/api/server/restart", ""); rec.Code != 202 || jsonField(t, rec.Body.Bytes(), "token") != "secret" {
		t.Fatal(rec.Code, rec.Body)
	}
	f.err = engine.Conflict("A backup is running.")
	if rec := s.do("POST", "/api/server/restart", ""); rec.Code != 409 {
		t.Fatal(rec.Code)
	}
	// The result needs the token, not a login; everything else needs a login.
	if rec := unauthenticated(s, "/api/restart/secret"); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"state":"asked"`) {
		t.Fatal(rec.Code, rec.Body)
	}
	for path, want := range map[string]int{"/api/restart/other": 404, "/api/restart/": 404, "/api/restart": 401, "/api/server/restart": 401, "/api/restart/../server": 401} {
		if rec := unauthenticated(s, path); rec.Code != want && rec.Code/100 != 3 {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
}

func TestIsLocal(t *testing.T) {
	for _, c := range []struct {
		remote, own string
		want        bool
	}{
		{"127.0.0.1:5000", "127.0.0.1:8443", true},
		{"[::1]:5000", "", true},
		{"192.0.2.7:5000", "192.0.2.7:8443", true}, // the browser on the Mac opened Mac.local
		{"[2001:db8::7]:5000", "[2001:db8::7]:8443", true},
		{"192.0.2.8:5000", "192.0.2.7:8443", false},
		{"192.0.2.8:5000", "", false},
		{"", "", false},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.own != "" {
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, net.TCPAddrFromAddrPort(netip.MustParseAddrPort(c.own))))
		}
		if isLocal(r) != c.want {
			t.Errorf("%+v", c)
		}
	}
}
