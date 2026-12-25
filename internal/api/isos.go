package api

import (
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// uploadIdle ends an upload that sends nothing for this long.
const uploadIdle = 60 * time.Second

// uploadReader moves the read deadline while data arrives: the server's
// ReadTimeout covers a whole request, too short for an installer disc.
type uploadReader struct {
	r  io.Reader
	rc *http.ResponseController
}

func (u uploadReader) Read(p []byte) (int, error) {
	_ = u.rc.SetReadDeadline(time.Now().Add(uploadIdle))
	return u.r.Read(p)
}

func (s *server) handleISOList(w http.ResponseWriter, _ *http.Request) {
	out := []engine.ISOInfo{}
	if lib, ok := s.reg.ISOLibrary(); ok {
		l, err := lib.ISOs()
		if err != nil {
			writeError(w, err)
			return
		}
		out = append(out, l...)
	}
	writeJSON(w, http.StatusOK, out)
}

// handleISOUpload stores the request body as the file ?name=.
func (s *server) handleISOUpload(w http.ResponseWriter, r *http.Request) {
	lib, ok := s.reg.ISOLibrary()
	if !ok {
		writeError(w, engine.ErrUnsupported)
		return
	}
	body := uploadReader{r: r.Body, rc: http.NewResponseController(w)}
	info, err := lib.SaveISO(r.URL.Query().Get("name"), body, r.ContentLength)
	if err != nil {
		writeError(w, err)
		return
	}
	slog.Info("iso uploaded", "user", current(r).session.Username, "remote", clientIP(r), "name", info.Name, "size", info.Size)
	writeJSON(w, http.StatusCreated, info)
}

func (s *server) handleISODelete(w http.ResponseWriter, r *http.Request) {
	lib, ok := s.reg.ISOLibrary()
	if !ok {
		writeError(w, engine.ErrUnsupported)
		return
	}
	name := r.PathValue("name")
	if err := lib.DeleteISO(name); err != nil {
		writeError(w, err)
		return
	}
	slog.Info("iso deleted", "user", current(r).session.Username, "remote", clientIP(r), "name", name)
	w.WriteHeader(http.StatusNoContent)
}
