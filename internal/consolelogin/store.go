// Package consolelogin stores per-workload console credentials and provides
// the line editor behind the console login prompt.
package consolelogin

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"

	"golang.org/x/crypto/bcrypt"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/engine"
)

// ModeLinux marks a machine entry whose login is checked by the machine's
// own Linux login.
const ModeLinux = "linux"

// Entry is one stored console login. Containers, compose projects, and VMs
// carry a bcrypt Hash; machines carry Mode "linux" and no hash.
type Entry struct {
	User string `json:"user"`
	Hash string `json:"hash,omitempty"`
	Mode string `json:"mode,omitempty"`
}

// ContainerKey is the store key for a container.
func ContainerKey(name string) string { return "container:" + name }

// ComposeKey is the store key for a compose project.
func ComposeKey(project string) string { return "compose:" + project }

// MachineKey is the store key for a machine.
func MachineKey(name string) string { return "machine:" + name }

// VMKey is the store key for a virtual machine.
func VMKey(name string) string { return "vm:" + name }

var userRE = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// ValidateUser checks a console user name.
func ValidateUser(u string) error {
	if !userRE.MatchString(u) || u == "root" {
		return engine.Invalid("console user must be 1–32 characters: lowercase letters, digits, '_' and '-', starting with a letter or '_', and not root")
	}
	return nil
}

// ValidatePassword checks a console password (bcrypt accepts at most 72 bytes).
func ValidatePassword(p string) error {
	if len(p) < 8 || len(p) > 72 {
		return engine.Invalid("console password must be 8 to 72 bytes")
	}
	if strings.ContainsAny(p, "\r\n\x00") {
		return engine.Invalid("console password must not contain line breaks or NUL bytes")
	}
	return nil
}

// Store keeps console logins in a 0600 JSON file (or only in memory).
type Store struct {
	mu      sync.RWMutex
	path    string // empty for an in-memory store
	entries map[string]Entry
	cost    int
}

// NewMemory returns an in-memory store that never touches disk.
func NewMemory() *Store {
	return &Store{entries: map[string]Entry{}, cost: bcrypt.DefaultCost}
}

// Open loads the store at path. A missing file yields an empty store; a
// corrupt one is an error.
func Open(path string) (*Store, error) {
	s := &Store{path: path, entries: map[string]Entry{}, cost: bcrypt.DefaultCost}
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return s, nil
	case err != nil:
		return nil, fmt.Errorf("consolelogin: read %s: %w", path, err)
	}
	if err := json.Unmarshal(raw, &s.entries); err != nil {
		return nil, fmt.Errorf("consolelogin: parse %s: %w", path, err)
	}
	if s.entries == nil {
		s.entries = map[string]Entry{}
	}
	return s, nil
}

// SetCost overrides the bcrypt cost (tests use bcrypt.MinCost).
func (s *Store) SetCost(cost int) {
	s.mu.Lock()
	s.cost = cost
	s.mu.Unlock()
}

// Get returns the entry stored under key.
func (s *Store) Get(key string) (Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.entries[key]
	return e, ok
}

// All returns a copy of the entries by key.
func (s *Store) All() map[string]Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cloneLocked()
}

// SetHashed stores user with a bcrypt hash of password under key.
func (s *Store) SetHashed(key, user, password string) error {
	s.mu.RLock()
	cost := s.cost
	s.mu.RUnlock()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), cost)
	if err != nil {
		return fmt.Errorf("consolelogin: hash password: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.putLocked(key, Entry{User: user, Hash: string(hash)})
}

// SetLinux stores a Linux-mode (machine) login for user under key.
func (s *Store) SetLinux(key, user string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.putLocked(key, Entry{User: user, Mode: ModeLinux})
}

// Delete removes key; a missing key is not an error.
func (s *Store) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.entries[key]; !ok {
		return nil
	}
	next := s.cloneLocked()
	delete(next, key)
	return s.commitLocked(next)
}

func (s *Store) putLocked(key string, e Entry) error {
	next := s.cloneLocked()
	next[key] = e
	return s.commitLocked(next)
}

func (s *Store) cloneLocked() map[string]Entry {
	next := make(map[string]Entry, len(s.entries)+1)
	for k, v := range s.entries {
		next[k] = v
	}
	return next
}

// commitLocked persists next and, only on success, makes it current.
func (s *Store) commitLocked(next map[string]Entry) error {
	if s.path != "" {
		data, err := json.Marshal(next)
		if err != nil {
			return err
		}
		if err := auth.WriteFileAtomic(s.path, data); err != nil {
			return err
		}
	}
	s.entries = next
	return nil
}

// CheckHash reports whether user and password match a hashed entry. The user
// comparison is constant-time and the password is always compared when a hash
// exists; entries without a hash never match.
func CheckHash(e Entry, user, password string) bool {
	if e.Hash == "" {
		return false
	}
	userOK := subtle.ConstantTimeCompare([]byte(user), []byte(e.User)) == 1
	passOK := bcrypt.CompareHashAndPassword([]byte(e.Hash), []byte(password)) == nil
	return userOK && passOK
}
