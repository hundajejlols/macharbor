package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/hundajejlols/macharbor/internal/library"
)

// Library installs apps from the list inside MacHarbor; library.Manager is one.
type Library interface {
	List(ctx context.Context) (library.List, error)
	Suggest(ctx context.Context, id string) (library.Suggestion, error)
	Login(ctx context.Context, id string) (library.Login, error)
	Install(ctx context.Context, id string, r library.Request) error
	Cancel(id string)
	Dismiss(id string) // an install that failed
	Installing() bool
}

func (s *server) libraryRoutes(mux *http.ServeMux) {
	l := s.opts.Library
	if l == nil {
		return
	}
	// answer runs f with a time limit and sends its result.
	answer := func(w http.ResponseWriter, r *http.Request, f func(context.Context) (any, error)) {
		ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
		defer cancel()
		v, err := f(ctx)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
	mux.HandleFunc("GET /api/library", func(w http.ResponseWriter, r *http.Request) {
		answer(w, r, func(ctx context.Context) (any, error) { return l.List(ctx) })
	})
	mux.HandleFunc("GET /api/library/{id}", func(w http.ResponseWriter, r *http.Request) {
		answer(w, r, func(ctx context.Context) (any, error) { return l.Suggest(ctx, r.PathValue("id")) })
	})
	mux.HandleFunc("GET /api/library/{id}/login", func(w http.ResponseWriter, r *http.Request) {
		answer(w, r, func(ctx context.Context) (any, error) { return l.Login(ctx, r.PathValue("id")) })
	})
	mux.HandleFunc("GET /api/library-folders", func(w http.ResponseWriter, r *http.Request) {
		answer(w, r, func(ctx context.Context) (any, error) { return library.Folders(ctx, r.URL.Query().Get("path")) })
	})
	mux.HandleFunc("POST /api/library/{id}/install", func(w http.ResponseWriter, r *http.Request) {
		var req library.Request
		if !decodeBody(w, r, &req) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), s.opts.ActionTimeout)
		defer cancel()
		id := r.PathValue("id")
		if err := l.Install(ctx, id, req); err != nil {
			writeError(w, err)
			return
		}
		slog.Info("app install requested", "user", current(r).session.Username, "remote", clientIP(r), "app", id, "name", req.Name)
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("POST /api/library/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		l.Cancel(r.PathValue("id"))
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/library/{id}/dismiss", func(w http.ResponseWriter, r *http.Request) {
		l.Dismiss(r.PathValue("id"))
		w.WriteHeader(http.StatusNoContent)
	})
}
