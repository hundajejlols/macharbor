package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/metrics"
	"github.com/hundajejlols/macharbor/internal/orbstack"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

// DeviceProtocol grows when a panel can no longer use an older service.
const DeviceProtocol = 1

// DeviceInfo is what the service on a Linux device tells about it.
type DeviceInfo struct {
	Protocol int    `json:"protocol"`
	Version  string `json:"version"`
	Name     string `json:"name"`
	System   string `json:"system"` // e.g. "Debian GNU/Linux 13 (trixie)"
	Arch     string `json:"arch"`   // as Docker names it: arm64, amd64
	// MemoryMeasured is false when the system does not count the memory of
	// containers; Docker then reports none.
	MemoryMeasured bool                `json:"memoryMeasured"`
	Docker         engine.EngineStatus `json:"docker"`
	Compose        bool                `json:"compose"` // a separate package on some systems
}

// DeviceOptions configures NewDevice. Info, Caller and Valid are mandatory.
type DeviceOptions struct {
	Info func(ctx context.Context) DeviceInfo
	// Caller names who sent a request that was already let in, and Valid
	// reports whether that caller may still go on. Open consoles and event
	// streams ask again and again.
	Caller func(r *http.Request) string
	Valid  func(caller string) bool

	Host         HostSampler
	Metrics      *metrics.Store
	Tasks        *tasklog.Log
	Consoles     *Consoles
	SessionCheck time.Duration
}

// NewDevice is the part of the API that the service on a Linux device offers to
// its panel. It knows no login: whoever calls it must have proven itself before
// (see package devlink). The list of routes is on purpose explicit and short.
func NewDevice(reg *engine.Registry, opts DeviceOptions) http.Handler {
	if opts.Info == nil || opts.Caller == nil || opts.Valid == nil {
		panic("api: DeviceOptions.Info, Caller and Valid are required")
	}
	s := newServer(reg, Options{
		Host: opts.Host, Metrics: opts.Metrics, Tasks: opts.Tasks, Consoles: opts.Consoles, SessionCheck: opts.SessionCheck,
	})
	s.device, s.valid = true, opts.Valid

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/device", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, opts.Info(r.Context()))
	})
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("GET /api/metrics", s.handleMetrics)
	mux.HandleFunc("GET /api/workloads", func(w http.ResponseWriter, r *http.Request) {
		// Docker can hang, and the panel must learn that the device is there.
		ctx, cancel := context.WithTimeout(r.Context(), s.opts.WorkloadsTimeout)
		defer cancel()
		s.handleList(w, r.WithContext(ctx))
	})
	mux.HandleFunc("POST /api/containers", s.handleCreateContainer)
	mux.HandleFunc("POST /api/compose", s.handleCreateCompose)
	mux.HandleFunc("GET /api/projects/{name}", s.handleProjectGet)
	mux.HandleFunc("DELETE /api/projects/{name}", s.handleProjectRemove)
	mux.HandleFunc("POST /api/projects/{name}/{action}", s.handleProjectAction)

	// The handlers of the panel find the ID and the action in one value.
	const prefix = orbstack.DockerName + "/" + string(engine.KindContainer) + "/"
	container := func(method, action string, h http.HandlerFunc) {
		mux.HandleFunc(method+" /api/workloads/"+prefix+"{container}"+action, func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.PathValue("container"), "/") { // sent as %2F
				apiNotFound(w, r)
				return
			}
			r.SetPathValue("id", prefix+r.PathValue("container")+action)
			h(w, r)
		})
	}
	for _, action := range []string{"/start", "/stop", "/restart"} {
		container("POST", action, s.handleAction)
	}
	for _, action := range []string{"/logs", "/details", "/console"} {
		container("GET", action, s.handleGet)
	}
	container("DELETE", "", s.handleRemove)
	mux.HandleFunc("/", apiNotFound)

	return securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx := context.WithValue(r.Context(), ctxKey{}, authCtx{token: opts.Caller(r), session: auth.Session{Username: "panel"}})
		mux.ServeHTTP(w, r.WithContext(tasklog.WithUser(ctx, "panel")))
	}))
}
