// Package engine defines engine-agnostic workload types.
package engine

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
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
	App            string   `json:"app,omitempty"` // entry of the app library it came from
	CPUPercent     float64  `json:"cpuPercent"`
	MemBytes       uint64   `json:"memBytes"`
	CreatedByTool  bool     `json:"createdByTool"`
	// HasStats reports that CPUPercent and MemBytes were really measured
	// (as opposed to being zero because no stats are available).
	HasStats   bool   `json:"hasStats"`
	IP         string `json:"ip,omitempty"`
	OS         string `json:"os,omitempty"`
	HasDisplay bool   `json:"hasDisplay,omitempty"`
	ISO        string `json:"iso,omitempty"`       // installer disc of a VM
	AutoStart  bool   `json:"autoStart,omitempty"` // a VM that starts with the Mac
	LoginUser  string `json:"loginUser,omitempty"` // user chosen when the VM was created
}

var (
	ErrUnsupported = errors.New("operation not supported")
	ErrNotFound    = errors.New("workload not found")
	// ErrStillOn: a VM was asked to shut down but did not do so in time.
	ErrStillOn = errors.New("the VM is still on")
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
	Argv     []string // Argv[0] is the binary; run with TERM=xterm-256color
	DialUnix string   // when set, the console is this Unix socket and Argv is unused
	// Dial, when set, opens the console as a connection and Argv is unused. The
	// connection may have a method Resize(cols, rows int) error.
	Dial      func(ctx context.Context) (io.ReadWriteCloser, error)
	Dir       string // optional working directory for the console process
	PIDMarker bool   // output starts with PIDMarkerPrefix+pid+PIDMarkerSuffix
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

// VMSpec describes a virtual machine to create.
type VMSpec struct {
	Engine           string `json:"engine"`
	Name             string `json:"name"`
	Source           string `json:"source"`
	Preset           string `json:"preset,omitempty"`
	CPU              int    `json:"cpu"`
	MemoryMB         int    `json:"memoryMB"`
	DiskGB           int    `json:"diskGB"`
	Network          string `json:"network,omitempty"`
	BridgeIf         string `json:"bridgeIf,omitempty"`
	ISO              string `json:"iso,omitempty"`
	AutoStart        bool   `json:"autoStart,omitempty"`
	StartAfterCreate bool   `json:"startAfterCreate,omitempty"`
	// Login is set in the guest before the VM is ready. Presets with
	// NeedsLogin require it, everything else refuses it.
	Login *VMLogin `json:"login,omitempty"`
}

// VMLogin is the user and password of a new VM. The password goes only to the
// guest: never log it or save it.
type VMLogin struct {
	User     string `json:"user"`
	Password string `json:"password"`
}

// VMPreset describes a curated starting point for creating a VM.
type VMPreset struct {
	ID              string `json:"id"`
	Label           string `json:"label"`
	OS              string `json:"os"`
	Source          string `json:"source"`
	DefaultCPU      int    `json:"defaultCPU"`
	DefaultMemoryMB int    `json:"defaultMemoryMB"`
	DefaultDiskGB   int    `json:"defaultDiskGB"`
	NeedsLogin      bool   `json:"needsLogin,omitempty"` // VMSpec.Login is required
}

// VMEngineInfo describes a VM engine's availability, presets, and capabilities.
type VMEngineInfo struct {
	Engine           string     `json:"engine"`
	Label            string     `json:"label"`
	Available        bool       `json:"available"`
	Reason           string     `json:"reason,omitempty"`
	Presets          []VMPreset `json:"presets"`
	AllowCustom      bool       `json:"allowCustom"`
	SupportsBridge   bool       `json:"supportsBridge"`
	BridgeReason     string     `json:"bridgeReason,omitempty"`
	BridgeInterfaces []string   `json:"bridgeInterfaces,omitempty"`
}

// DisplaySpec describes a local VNC endpoint for a running VM.
type DisplaySpec struct {
	Addr     string // loopback TCP address, e.g. "127.0.0.1:5900"
	Password string // VNC password; must never appear in URLs, argv, or logs
}

// VMCreator is implemented by providers that can create full VMs.
type VMCreator interface {
	VMInfo(ctx context.Context) VMEngineInfo
	CreateVM(ctx context.Context, spec VMSpec, onProgress func(stage string, pct int)) (string, error)
}

// Displayer is implemented by providers that expose a graphical VNC display.
type Displayer interface {
	Display(ctx context.Context, id string) (DisplaySpec, error)
}

// ISOInfo is a file in the library of installer discs and disk images.
type ISOInfo struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// ISOLibrary is implemented by providers that create VMs from uploaded files.
type ISOLibrary interface {
	ISOs() ([]ISOInfo, error)
	SaveISO(name string, r io.Reader, size int64) (ISOInfo, error) // size is -1 when unknown
	DeleteISO(name string) error
}

// ISOEjector is implemented by providers whose VMs can have an installer disc.
type ISOEjector interface {
	EjectISO(ctx context.Context, id string) error
}

// StartRecorder runs start, which starts the VM name, and records how it went.
type StartRecorder func(name string, start func() error) error

// AutoStarter is implemented by providers whose VMs can start with the Mac.
type AutoStarter interface {
	SetAutoStart(ctx context.Context, id string, on bool) error
	// AutoStart starts the chosen VMs; one that fails is logged and skipped.
	AutoStart(ctx context.Context, record StartRecorder)
}

// VMArchive is what makes up a virtual machine on disk.
type VMArchive struct {
	Dir      string   // its folder
	Files    []string // names in Dir, all of them needed
	Settings []byte   // MacHarbor's own settings kept elsewhere, as JSON; may be nil
	Skipped  []string // paths the VM uses that are not part of it
}

// VMArchiver is implemented by engines whose virtual machines can be backed up.
type VMArchiver interface {
	Provider
	// Archive describes a VM; a conflict says why it cannot be backed up now.
	Archive(ctx context.Context, id string) (VMArchive, error)
	// ShutDown asks the guest to shut down and waits until the VM is off. It
	// never forces: after limit it returns ErrStillOn. A conflict means that the
	// guest was not asked.
	ShutDown(ctx context.Context, id string, limit time.Duration) error
	// VMFolders returns where a VM lives and where one is prepared: on the same
	// volume, and listed by nothing. It refuses names that are not valid.
	VMFolders(name string) (live, staging string, err error)
	// PrepareVM checks the files in dir and turns them into the VM name. A copy
	// gets an identity of its own. commit must run once dir is in its place.
	PrepareVM(ctx context.Context, dir, name string, settings []byte, copied bool) (commit func() error, notes []string, err error)
}

// CheckVMFiles refuses a folder from a backup that does not hold exactly the
// files want.
func CheckVMFiles(dir string, want []string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	ok := len(entries) == len(want)
	for _, e := range entries {
		ok = ok && e.Type().IsRegular() && slices.Contains(want, e.Name())
	}
	if !ok {
		return Conflict("The backup is damaged: it does not have the files of a VM.")
	}
	return nil
}
