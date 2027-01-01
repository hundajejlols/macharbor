// Package api exposes the REST API.
package api

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/consolelogin"
	"github.com/hundajejlols/macharbor/internal/devices"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/hoststats"
	"github.com/hundajejlols/macharbor/internal/metrics"
	"github.com/hundajejlols/macharbor/internal/tasklog"
	"github.com/hundajejlols/macharbor/internal/vmid"
	"github.com/hundajejlols/macharbor/internal/vmjob"
	"github.com/hundajejlols/macharbor/web"
)

// Options configures the server.
// Auth, Sessions and Limiter are mandatory.
type Options struct {
	// Version is shown in the panel's user menu (default "dev").
	Version string

	Auth     *auth.Store
	Sessions *auth.Sessions
	Limiter  *auth.Limiter

	// CreateTimeout bounds create operations (default 15 min);
	// ActionTimeout bounds start/stop/restart/remove/logs (default 2 min).
	CreateTimeout time.Duration
	ActionTimeout time.Duration

	// Host samples host statistics; nil means the real sampler.
	Host HostSampler
	// HostInterval and WorkloadsInterval set the SSE tick periods
	// (defaults 2 s and 5 s).
	HostInterval      time.Duration
	WorkloadsInterval time.Duration
	// WorkloadsTimeout bounds one SSE workloads fetch (default 20 s).
	WorkloadsTimeout time.Duration

	// Metrics is the history served at /api/metrics; nil means an empty store.
	Metrics *metrics.Store

	// Static is the web panel served at "/"; nil means the embedded web.Dist.
	Static fs.FS

	// ConsoleIdle closes a console or display after this long without input
	// or output (default 15 min); ConsoleMax caps open consoles (default 8);
	// DisplayMax caps open VNC displays (default 4);
	// SessionCheck is how often an open console, display, or event stream
	// re-checks that its login session is still valid (default 30 s).
	ConsoleIdle  time.Duration
	ConsoleMax   int
	DisplayMax   int
	SessionCheck time.Duration
	// Consoles counts open consoles so shutdown can wait for their cleanup;
	// nil means a fresh counter.
	Consoles *Consoles
	// Displays counts open VNC displays so shutdown can wait for their
	// cleanup; nil means a fresh counter.
	Displays *Consoles
	// ConsoleLogins holds per-workload console credentials; nil means an
	// in-memory store.
	ConsoleLogins *consolelogin.Store
	// ConsoleLoginTimeout bounds the MacHarbor login prompt (default 60 s).
	ConsoleLoginTimeout time.Duration
	// ConsoleLoginFailDelay is the pause before "Login incorrect"
	// (default 1 s).
	ConsoleLoginFailDelay time.Duration
	// HostShell builds the ConsoleSpec for GET /api/host/console;
	// nil uses defaultHostShellWith(DataDir, HostBinDir).
	HostShell func() (engine.ConsoleSpec, error)
	// HostName overrides the hostname shown in the host shell login
	// prompt; empty falls back to os.Hostname and then "host".
	HostName string
	// DataDir is the MacHarbor data directory passed to the host shell via
	// MACHARBOR_DATA_DIR when non-empty.
	DataDir string
	// HostBinDir is appended to PATH in the host shell when non-empty so
	// mhb resolves automatically.
	HostBinDir string
	// VMIDs maps workloads to persistent numeric IDs; nil disables VMID
	// deletion on remove.
	VMIDs *vmid.Store
	// VMJobs manages asynchronous VM creation jobs; nil means a fresh manager
	// backed by reg.
	VMJobs *vmjob.Manager
	// Update reports and installs newer releases for /api/update; nil means
	// the check is off (serve --no-update-check).
	Update UpdateSource
	// Tasks is the task log that the panel shows; nil means an empty one.
	Tasks *tasklog.Log
	// Backups serves /api/backups; nil means they are not available.
	Backups Backups
	// Server serves /api/server; nil means that it is not available.
	Server ServerSetup
	// Restart is the restart test; nil means that it is not available.
	Restart RestartTest
	// Programs serves /api/programs; nil means that it is not available.
	Programs Programs
	// Library serves /api/library; nil means that it is not available.
	Library Library
	// Settings serves /api/settings; nil means that it is not available.
	Settings *PanelSettings
	// Devices are the paired Linux devices; nil means that there are none.
	Devices *devices.Manager
	// FirstRun is the unfinished setup; nil means that there is none.
	FirstRun *FirstRun
}

const (
	defaultCreateTimeout = 15 * time.Minute
	defaultActionTimeout = 2 * time.Minute

	defaultHostInterval      = 2 * time.Second
	defaultWorkloadsInterval = 5 * time.Second
	defaultWorkloadsTimeout  = 20 * time.Second

	defaultConsoleIdle  = 15 * time.Minute
	defaultConsoleMax   = 8
	defaultDisplayMax   = 4
	defaultSessionCheck = 30 * time.Second

	defaultConsoleLoginTimeout   = 60 * time.Second
	defaultConsoleLoginFailDelay = time.Second
)

const maxBody = 1 << 20

// NewServer builds the HTTP handler. It panics when the auth dependencies are
// missing: the panel must never run unauthenticated.
func NewServer(reg *engine.Registry, opts Options) http.Handler {
	if opts.Auth == nil || opts.Sessions == nil || opts.Limiter == nil {
		panic("api: Options.Auth, Sessions and Limiter are required")
	}
	s := newServer(reg, opts)
	mux := http.NewServeMux()
	s.authRoutes(mux)
	s.routes(mux)
	s.vmRoutes(mux)
	s.backupRoutes(mux)
	s.firstRunRoutes(mux)
	s.programRoutes(mux)
	s.libraryRoutes(mux)
	s.serverSetupRoutes(mux)
	s.restartRoutes(mux)
	s.settingsRoutes(mux)
	s.deviceRoutes(mux)
	mux.HandleFunc("/api/", apiNotFound)
	mux.HandleFunc("/", staticHandler(s.opts.Static))
	return securityHeaders(s.requireAuth(mux))
}

// newServer fills in the defaults.
func newServer(reg *engine.Registry, opts Options) *server {
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.CreateTimeout <= 0 {
		opts.CreateTimeout = defaultCreateTimeout
	}
	if opts.ActionTimeout <= 0 {
		opts.ActionTimeout = defaultActionTimeout
	}
	if opts.Host == nil {
		opts.Host = hoststats.NewSampler()
	}
	if opts.HostInterval <= 0 {
		opts.HostInterval = defaultHostInterval
	}
	if opts.WorkloadsInterval <= 0 {
		opts.WorkloadsInterval = defaultWorkloadsInterval
	}
	if opts.WorkloadsTimeout <= 0 {
		opts.WorkloadsTimeout = defaultWorkloadsTimeout
	}
	if opts.Tasks == nil {
		opts.Tasks = tasklog.Open("")
	}
	if opts.Metrics == nil {
		opts.Metrics = metrics.NewStore()
	}
	if opts.Static == nil {
		opts.Static = web.Dist
	}
	if opts.ConsoleIdle <= 0 {
		opts.ConsoleIdle = defaultConsoleIdle
	}
	if opts.ConsoleMax <= 0 {
		opts.ConsoleMax = defaultConsoleMax
	}
	if opts.DisplayMax <= 0 {
		opts.DisplayMax = defaultDisplayMax
	}
	if opts.SessionCheck <= 0 {
		opts.SessionCheck = defaultSessionCheck
	}
	if opts.Consoles == nil {
		opts.Consoles = NewConsoles()
	}
	if opts.Displays == nil {
		opts.Displays = NewConsoles()
	}
	if opts.ConsoleLoginTimeout <= 0 {
		opts.ConsoleLoginTimeout = defaultConsoleLoginTimeout
	}
	if opts.ConsoleLoginFailDelay <= 0 {
		opts.ConsoleLoginFailDelay = defaultConsoleLoginFailDelay
	}
	if opts.ConsoleLogins == nil {
		opts.ConsoleLogins = consolelogin.NewMemory()
	}
	if opts.VMJobs == nil {
		opts.VMJobs = vmjob.New(reg)
	}
	if opts.HostShell == nil {
		opts.HostShell = func() (engine.ConsoleSpec, error) {
			return defaultHostShellWith(opts.DataDir, opts.HostBinDir)
		}
	}
	s := &server{
		valid:          func(token string) bool { return opts.Sessions.Valid(token) },
		reg:            reg,
		opts:           opts,
		bcryptSem:      make(chan struct{}, maxConcurrentLogins),
		displayTickets: newDisplayTicketStore(displayTicketTTL, time.Now),
	}
	s.idle.Store(int64(opts.ConsoleIdle))
	return s
}

const maxConcurrentLogins = 4

type server struct {
	valid          func(token string) bool // is a login still good
	device         bool                    // see NewDevice
	reg            *engine.Registry
	opts           Options
	bcryptSem      chan struct{}
	displayTickets *displayTicketStore
	idle           atomic.Int64                      // time.Duration, see Options.ConsoleIdle
	names          atomic.Pointer[map[string]string] // workload ID -> name
	changes        atomic.Int64                      // finished requests that may have changed something
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("encode response", "err", err)
	}
}

func writeErrMsg(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// writeError maps an error to an HTTP status and JSON body.
func writeError(w http.ResponseWriter, err error) {
	code, body := errorAnswer(err)
	if code == http.StatusInternalServerError {
		slog.Error("internal error", "err", err)
	}
	writeJSON(w, code, body)
}

// answer is an error with a ready answer for the user.
type answer struct {
	code  int
	msg   string
	field string // the part of the request that it is about; may be empty
}

func (a answer) Error() string { return a.msg }

// errorAnswer is the HTTP status and the JSON body for an error; body["error"]
// is safe to show.
func errorAnswer(err error) (code int, body map[string]string) {
	var an answer
	var ee *execx.ExitError
	var ie *engine.InvalidError
	var ce *engine.ConflictError
	msg := func(code int, s string) (int, map[string]string) { return code, map[string]string{"error": s} }
	switch {
	case errors.As(err, &an):
		code, body = msg(an.code, an.msg)
		if an.field != "" {
			body["field"] = an.field
		}
		return code, body
	case errors.As(err, &ie):
		return msg(http.StatusBadRequest, "Invalid data: "+ie.Detail)
	case errors.As(err, &ce):
		code, body = msg(http.StatusConflict, ce.Detail)
		if ce.Field != "" {
			body["field"] = ce.Field
		}
		return code, body
	case errors.Is(err, engine.ErrInvalid):
		return msg(http.StatusBadRequest, "Invalid data")
	case errors.Is(err, engine.ErrNotFound):
		// The wrapped ID is not echoed back.
		return msg(http.StatusNotFound, "Object not found")
	case errors.Is(err, engine.ErrUnsupported):
		return msg(http.StatusNotImplemented, "Operation not supported")
	case errors.As(err, &ee):
		return msg(http.StatusBadGateway, ee.Error())
	}
	return msg(http.StatusInternalServerError, "Internal error")
}

// decodeBody reads a JSON body (<=1 MiB, unknown fields rejected).
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeErrMsg(w, http.StatusBadRequest, "Invalid data: "+err.Error())
		return false
	}
	return true
}
