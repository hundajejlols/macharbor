package api

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/netip"

	"github.com/hundajejlols/macharbor/internal/macsetup"
	"github.com/hundajejlols/macharbor/internal/restart"
)

// ServerSetup turns the Mac into a server; macsetup.Manager is one.
type ServerSetup interface {
	View() macsetup.View
	Apply(ctx context.Context, ids []string) error
	Undo(ctx context.Context, ids []string) error
	Skip(id string)
}

// RestartTest restarts the Mac and tells what came back; restart.Tester is one.
type RestartTest interface {
	Available() bool
	Ask(local bool) (token string, err error)
	View(token string) (restart.View, bool)
}

// restartPath is open without a login: the restart ends all sessions, and the
// token in the path is a secret that only the one who asked has.
const restartPath = "/api/restart/"

func (s *server) restartRoutes(mux *http.ServeMux) {
	t := s.opts.Restart
	if t == nil {
		return
	}
	mux.HandleFunc("GET "+restartPath+"{token}", func(w http.ResponseWriter, r *http.Request) {
		v, ok := t.View(r.PathValue("token"))
		if !ok {
			writeErrMsg(w, http.StatusNotFound, "There is no such restart test")
			return
		}
		writeJSON(w, http.StatusOK, v)
	})
	mux.HandleFunc("POST /api/server/restart", func(w http.ResponseWriter, r *http.Request) {
		token, err := t.Ask(isLocal(r))
		if err != nil {
			writeError(w, err)
			return
		}
		slog.Info("restart of the Mac requested", "user", current(r).session.Username, "remote", clientIP(r))
		writeJSON(w, http.StatusAccepted, map[string]string{"token": token})
	})
}

// isLocal tells whether the browser runs on this Mac.
func isLocal(r *http.Request) bool {
	remote, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	if remote.Addr().Unmap().IsLoopback() {
		return true
	}
	// Opened by its name, the Mac talks to its own address in the network.
	a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return false
	}
	own, err := netip.ParseAddrPort(a.String())
	return err == nil && own.Addr().Unmap().WithZone("") == remote.Addr().Unmap().WithZone("")
}

func (s *server) serverSetupRoutes(mux *http.ServeMux) {
	m := s.opts.Server
	if m == nil {
		return
	}
	mux.HandleFunc("GET /api/server", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, struct {
			macsetup.View
			Restart bool `json:"restart"` // the Mac can be restarted from here
		}{m.View(), s.opts.Restart != nil && s.opts.Restart.Available()})
	})
	for verb, change := range map[string]func(context.Context, []string) error{"apply": m.Apply, "undo": m.Undo} {
		mux.HandleFunc("POST /api/server/"+verb, func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Items []string `json:"items"`
			}
			if !decodeBody(w, r, &req) {
				return
			}
			if err := change(r.Context(), req.Items); err != nil {
				writeError(w, err)
				return
			}
			slog.Info("server setup requested", "what", verb, "user", current(r).session.Username, "remote", clientIP(r), "items", req.Items)
			w.WriteHeader(http.StatusAccepted)
		})
	}
	mux.HandleFunc("POST /api/server/{id}/skip", func(w http.ResponseWriter, r *http.Request) {
		m.Skip(r.PathValue("id"))
		w.WriteHeader(http.StatusNoContent)
	})
}
