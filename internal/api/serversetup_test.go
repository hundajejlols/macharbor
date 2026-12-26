package api

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/macsetup"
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
func (f *serverFake) Skip(id string) { f.log = append(f.log, "skip "+id) }

func TestServerSetup(t *testing.T) {
	f := &serverFake{}
	s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.Server = f })
	if rec := s.do("GET", "/api/server", ""); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"items":[{"id":"sleep","state":"off"}],"password":false,"fileVault":false,"macBook":false,"command":""}` {
		t.Fatal(rec.Code, rec.Body)
	}
	for _, c := range []struct {
		path, body string
		want       int
	}{
		{"apply", `{"items":["sleep","ssh"]}`, 202}, {"apply", `{"items":["rm"]}`, 400}, {"apply", `x`, 400}, {"password/skip", "", 204},
	} {
		if rec := s.do("POST", "/api/server/"+c.path, c.body); rec.Code != c.want {
			t.Errorf("%+v: %d %s", c, rec.Code, rec.Body)
		}
	}
	if !slices.Equal(f.log, []string{"apply sleep ssh", "apply rm", "skip password"}) {
		t.Fatal(f.log)
	}
	if rec := unauthenticated(s, "/api/server"); rec.Code != 401 {
		t.Fatal(rec.Code)
	}
}
