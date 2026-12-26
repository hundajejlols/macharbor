// Package auth implements admin credentials, sessions and login rate limiting.
package auth

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

// DefaultCost is the bcrypt cost used for stored passwords.
const DefaultCost = 12

// MaxPasswordBytes is bcrypt's input limit; longer passwords are rejected
// rather than silently truncated.
const MaxPasswordBytes = 72

// MinPasswordLen is the minimum accepted password length (in characters).
const MinPasswordLen = 10

type record struct {
	Username string `json:"username"`
	Hash     string `json:"hash"`
}

// Store keeps the single admin credential in a 0600 JSON file.
type Store struct {
	path string

	mu   sync.RWMutex
	rec  record
	cost int

	dummyOnce sync.Once
	dummy     []byte
}

// OpenStore opens (or prepares) the credential file at path. The parent
// directory is created with mode 0700 if missing.
func OpenStore(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("auth: create data dir: %w", err)
	}
	s := &Store{path: path, cost: DefaultCost}
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return s, nil
	case err != nil:
		return nil, fmt.Errorf("auth: read %s: %w", path, err)
	}
	if err := json.Unmarshal(raw, &s.rec); err != nil {
		return nil, fmt.Errorf("auth: parse %s: %w", path, err)
	}
	return s, nil
}

// SetCost overrides the bcrypt cost for subsequent SetPassword calls.
// Intended for tests; call it before SetPassword/Check.
func (s *Store) SetCost(cost int) {
	s.mu.Lock()
	s.cost = cost
	s.mu.Unlock()
}

// Configured reports whether an admin password has been set.
func (s *Store) Configured() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rec.Username != "" && s.rec.Hash != ""
}

// CheckNew reports why user and pass cannot be stored as credentials.
func CheckNew(user, pass string) error {
	if user == "" {
		return errors.New("username must not be empty")
	}
	if utf8.RuneCountInString(pass) < MinPasswordLen {
		return fmt.Errorf("password must be at least %d characters", MinPasswordLen)
	}
	if len(pass) > MaxPasswordBytes {
		return fmt.Errorf("password must be at most %d bytes", MaxPasswordBytes)
	}
	return nil
}

// SetPassword stores a bcrypt hash for user, writing the file atomically
// with mode 0600.
func (s *Store) SetPassword(user, pass string) error {
	if err := CheckNew(user, pass); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), s.cost)
	if err != nil {
		return fmt.Errorf("auth: hash password: %w", err)
	}
	return s.saveLocked(record{Username: user, Hash: string(hash)})
}

// Rename changes the username and keeps the password.
func (s *Store) Rename(user string) error {
	if user == "" {
		return errors.New("username must not be empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rec.Hash == "" {
		return errors.New("auth: there is no account yet")
	}
	return s.saveLocked(record{Username: user, Hash: s.rec.Hash})
}

func (s *Store) saveLocked(rec record) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if err := WriteFileAtomic(s.path, data); err != nil {
		return err
	}
	s.rec = rec
	return nil
}

// WriteFileAtomic writes data to path with mode 0600 via a temp file and
// rename, creating the parent directory (0700) if missing.
func WriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".write-*.tmp") // created 0600
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() { _ = os.Remove(name) }
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(name, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

func (s *Store) dummyHash() []byte {
	s.dummyOnce.Do(func() {
		s.dummy, _ = bcrypt.GenerateFromPassword([]byte("macharbor-dummy-password"), s.cost)
	})
	return s.dummy
}

// Check verifies credentials. It always runs one bcrypt comparison (against a
// dummy hash when the user does not match or nothing is configured) so timing
// does not reveal whether the username exists.
func (s *Store) Check(user, pass string) bool {
	s.mu.RLock()
	rec := s.rec
	s.mu.RUnlock()

	hash := []byte(rec.Hash)
	configured := rec.Username != "" && rec.Hash != ""
	if !configured {
		hash = s.dummyHash()
	}
	userOK := subtle.ConstantTimeCompare([]byte(user), []byte(rec.Username)) == 1
	passOK := bcrypt.CompareHashAndPassword(hash, []byte(pass)) == nil
	return configured && userOK && passOK
}
