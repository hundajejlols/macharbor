package qemu

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

const nameRule = "lowercase letters, digits, '-' and '_', at most 63 characters, must start with a letter or digit"

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// VMConfig is what a VM is made of; it is saved as vm.json.
type VMConfig struct {
	Name      string    `json:"name"`
	Preset    string    `json:"preset,omitempty"`
	Source    string    `json:"source,omitempty"`
	OS        string    `json:"os,omitempty"`
	Network   string    `json:"network"` // "nat" or "bridged"
	BridgeIf  string    `json:"bridgeIf,omitempty"`
	ISOPath   string    `json:"isoPath,omitempty"`
	MACAddr   string    `json:"macAddr"`
	CPU       int       `json:"cpu"`
	MemoryMB  int       `json:"memoryMB"`
	DiskGB    int       `json:"diskGB"`
	AutoStart bool      `json:"autoStart,omitempty"`
	CreatedAt time.Time `json:"createdAt,omitzero"`
}

// RunState describes the running QEMU process of a VM; it is saved as run.json.
type RunState struct {
	PID         int       `json:"pid"`
	VNCAddr     string    `json:"vncAddr"`
	VNCPassword string    `json:"vncPassword"`
	StartedAt   time.Time `json:"startedAt"`
}

// VMPaths are the locations a QEMU process needs.
type VMPaths struct{ Dir, QMP, Serial string }

// Store keeps every VM in its own private folder, <dataDir>/qemu/<name>.
type Store struct{ root string }

// NewStore returns the store below dataDir. Nothing is created yet.
func NewStore(dataDir string) *Store { return &Store{root: filepath.Join(dataDir, "qemu")} }

// Dir is the folder of a VM. The name must be valid.
func (s *Store) Dir(name string) string { return filepath.Join(s.root, name) }

// Sockets returns the QMP and serial console sockets of a VM. They have short
// names in a shared folder, because macOS limits socket paths to 103 bytes.
func (s *Store) Sockets(name string) (qmp, serial string) {
	sum := sha256.Sum256([]byte(name))
	base := filepath.Join(s.root, ".s", hex.EncodeToString(sum[:6]))
	return base + ".q", base + ".c"
}

// Paths returns all locations of a VM.
func (s *Store) Paths(name string) VMPaths {
	qmp, serial := s.Sockets(name)
	return VMPaths{Dir: s.Dir(name), QMP: qmp, Serial: serial}
}

// Create makes the folder of a new VM with its own copy of the UEFI variables
// template, and gives the VM a MAC address when it has none.
func (s *Store) Create(cfg *VMConfig, varsTemplate string) (err error) {
	if !nameRe.MatchString(cfg.Name) {
		return engine.Invalid("invalid VM name (" + nameRule + ")")
	}
	if err := os.MkdirAll(filepath.Join(s.root, ".s"), 0o700); err != nil {
		return err
	}
	dir := s.Dir(cfg.Name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return engine.Conflict("a VM with this name already exists")
		}
		return err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	if cfg.MACAddr == "" {
		cfg.MACAddr = newMAC()
	}
	vars, err := os.ReadFile(varsTemplate)
	if err != nil {
		return fmt.Errorf("read UEFI variables template: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "efivars.fd"), vars, 0o600); err != nil {
		return err
	}
	return s.Save(*cfg)
}

func newMAC() string {
	var b [3]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("52:54:00:%02x:%02x:%02x", b[0], b[1], b[2])
}

// Save replaces the saved configuration of an existing VM.
func (s *Store) Save(cfg VMConfig) error { return s.writeJSON(cfg.Name, "vm.json", cfg) }

// Load reads the configuration of a VM.
func (s *Store) Load(name string) (VMConfig, error) {
	var cfg VMConfig
	if err := s.readJSON(name, "vm.json", &cfg); err != nil {
		return VMConfig{}, err
	}
	cfg.Name = name
	return cfg, nil
}

// List returns all VMs by name. Folders without a readable vm.json are left out.
func (s *Store) List() ([]VMConfig, error) {
	entries, err := os.ReadDir(s.root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []VMConfig
	for _, e := range entries {
		if cfg, err := s.Load(e.Name()); err == nil {
			out = append(out, cfg)
		}
	}
	return out, nil
}

// Delete removes a VM with its disk. The VM must be stopped.
func (s *Store) Delete(name string) error {
	if !nameRe.MatchString(name) {
		return engine.ErrNotFound
	}
	qmp, serial := s.Sockets(name)
	_ = os.Remove(qmp)
	_ = os.Remove(serial)
	return os.RemoveAll(s.Dir(name))
}

func (s *Store) saveRun(name string, st RunState) error { return s.writeJSON(name, "run.json", st) }

func (s *Store) loadRun(name string) (RunState, error) {
	var st RunState
	err := s.readJSON(name, "run.json", &st)
	return st, err
}

func (s *Store) removeRun(name string) { _ = os.Remove(filepath.Join(s.Dir(name), "run.json")) }

func (s *Store) readJSON(name, file string, v any) error {
	if !nameRe.MatchString(name) {
		return engine.ErrNotFound
	}
	b, err := os.ReadFile(filepath.Join(s.Dir(name), file))
	if errors.Is(err, fs.ErrNotExist) {
		return engine.ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("read %s of VM %s: %w", file, name, err)
	}
	return nil
}

// writeJSON replaces a file in the VM's folder in one step.
func (s *Store) writeJSON(name, file string, v any) error {
	if !nameRe.MatchString(name) {
		return engine.ErrNotFound
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir(name), ".tmp-*") // mode 0600
	if err != nil {
		return err
	}
	_, err = tmp.Write(append(b, '\n'))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(s.Dir(name), file))
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}
