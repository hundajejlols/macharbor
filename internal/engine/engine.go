// Package engine defines engine-agnostic workload types.
package engine

import (
	"context"
	"errors"
	"time"
)

type Kind string

const (
	KindContainer Kind = "container"
	KindMachine   Kind = "machine"
	KindVM        Kind = "vm"
)

type State string

const (
	StateRunning  State = "running"
	StateStopped  State = "stopped"
	StateStarting State = "starting"
	StatePaused   State = "paused"
	StateUnknown  State = "unknown"
)

// Workload is a container, machine or VM. ID is "<engine>/<kind>/<nativeID>".
type Workload struct {
	ID             string   `json:"id"`
	VMID           int      `json:"vmid,omitempty"`
	Name           string   `json:"name"`
	Kind           Kind     `json:"kind"`
	Engine         string   `json:"engine"`
	State          State    `json:"state"`
	Image          string   `json:"image"`
	ComposeProject string   `json:"composeProject"`
	Ports          []string `json:"ports"`
	CPUPercent     float64  `json:"cpuPercent"`
	MemBytes       uint64   `json:"memBytes"`
	CreatedByTool  bool     `json:"createdByTool"`
	// HasStats reports that CPUPercent and MemBytes were really measured
	// (as opposed to being zero because no stats are available).
	HasStats bool `json:"hasStats"`
}

var (
	ErrUnsupported = errors.New("operation not supported")
	ErrNotFound    = errors.New("workload not found")
)

// ErrInvalid marks caller input that failed validation (HTTP 400).
var ErrInvalid = errors.New("invalid input")

// InvalidError is an ErrInvalid carrying a user-facing detail.
type InvalidError struct {
	Detail string
}

// Invalid returns an error that matches ErrInvalid and carries detail, which
// the API shows to the user.
func Invalid(detail string) error { return &InvalidError{Detail: detail} }

func (e *InvalidError) Error() string { return ErrInvalid.Error() + ": " + e.Detail }

func (e *InvalidError) Unwrap() error { return ErrInvalid }

// ConflictError is an error with a user-facing detail for a state that blocks
// the request (HTTP 409).
type ConflictError struct {
	Detail string
	Field  string // the part of the request to change, e.g. "ports"; may be empty
}

// Conflict returns a ConflictError carrying detail, which the API shows.
func Conflict(detail string) error { return &ConflictError{Detail: detail} }

func (e *ConflictError) Error() string { return e.Detail }

// EngineStatus reports whether an engine is usable.
type EngineStatus struct {
	Engine    string `json:"engine"`
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
}

// Provider lists and controls workloads. IDs are full Workload.ID values.
type Provider interface {
	Name() string
	Status(ctx context.Context) EngineStatus
	List(ctx context.Context) ([]Workload, error)
	Start(ctx context.Context, id string) error
	Stop(ctx context.Context, id string) error
	Restart(ctx context.Context, id string) error
	Remove(ctx context.Context, id string) error
	Logs(ctx context.Context, id string, tail int) ([]byte, error)
}

// ContainerSpec describes a container to create.
type ContainerSpec struct {
	Name    string            `json:"name"`
	Image   string            `json:"image"`
	Ports   []string          `json:"ports"` // "8096:8096"
	Env     map[string]string `json:"env"`
	Volumes []string          `json:"volumes"` // "/host:/ctr"
	Restart string            `json:"restart"` // default "unless-stopped"
}

// Creator creates new workloads.
type Creator interface {
	CreateContainer(ctx context.Context, spec ContainerSpec) (string, error)
	CreateCompose(ctx context.Context, project string, yaml []byte) error
	CreateMachine(ctx context.Context, distro, name, user, password string) error
	Distros() []string
}

// Projects is implemented by providers that control Compose projects as one.
type Projects interface {
	// ProjectContainers returns the workload IDs of a project's containers;
	// ErrNotFound when there is no such project.
	ProjectContainers(ctx context.Context, project string) ([]string, error)
	StartProject(ctx context.Context, project string) error
	StopProject(ctx context.Context, project string) error
	RestartProject(ctx context.Context, project string) error
	// RemoveProject deletes the containers and networks of a project. Named
	// volumes and folders stay.
	RemoveProject(ctx context.Context, project string) error
}

// Details are facts about one or more containers of an app that the list of
// workloads leaves out.
type Details struct {
	Created   time.Time `json:"created,omitzero"`   // the oldest container
	StartedAt time.Time `json:"startedAt,omitzero"` // the last start of a running one; zero when none runs
	Folders   []string  `json:"folders"`            // folders and files of the host inside them, sorted
}

// Detailer is implemented by providers that know the Details of containers.
type Detailer interface {
	Details(ctx context.Context, ids []string) (Details, error)
}

// PIDMarkerPrefix / PIDMarkerSuffix frame the guest PID a console command
// prints before anything else (see ConsoleSpec.PIDMarker).
const PIDMarkerPrefix = "\x1b]7777;"
const PIDMarkerSuffix = "\a"

// ConsoleSpec describes the command that gives an interactive console.
type ConsoleSpec struct {
	Argv      []string // Argv[0] is the binary; run with TERM=xterm-256color
	Dir       string   // optional working directory for the console process
	PIDMarker bool     // output starts with PIDMarkerPrefix+pid+PIDMarkerSuffix
	// Env holds extra environment variables for the console process, appended
	// to the server's environment after TERM.
	Env []string
	// Cleanup ends what the console left in the guest; nil: nothing to do.
	Cleanup func(ctx context.Context, pid string) error
}

// Consoler is implemented by providers that offer an interactive console.
type Consoler interface {
	Console(id string) (ConsoleSpec, error) // ErrNotFound for malformed IDs, ErrUnsupported for kinds without one
}

// LoginConsoler offers a console that starts the guest's own login program.
type LoginConsoler interface {
	LoginConsole(id string) (ConsoleSpec, error) // ErrUnsupported for kinds without one
	HasUser(ctx context.Context, id, user string) (bool, error)
	// SetUserPassword sets the Linux password of an existing user; the
	// secret must not appear in argv, logs or errors. ErrUnsupported for
	// kinds without one.
	SetUserPassword(ctx context.Context, id, user, password string) error
	// CheckLoginSafe fails with a ConflictError naming the accounts when any
	// account in the guest has an empty password, because the guest's login
	// would let anyone in as that account.
	CheckLoginSafe(ctx context.Context, id string) error
}
