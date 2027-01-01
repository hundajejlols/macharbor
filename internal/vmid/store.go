// Package vmid persists stable Proxmox-style numeric IDs for workloads.
package vmid

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/engine"
)

// MinID is the first numeric VMID assigned to a workload.
const MinID = 100

type state struct {
	Next  int            `json:"next"`
	Items map[string]int `json:"items"`
}

// Store maps "<engine>/<kind>/<name>" keys to monotonic integer VMIDs.
// File-backed stores serialize cross-process updates via an advisory flock on a
// sibling vmids.lock file and atomic writes.
type Store struct {
	mu   sync.Mutex
	path string // empty for an in-memory store
	st   state
}

// Key returns the canonical VMID lookup key "<engine>/<kind>/<name>".
func Key(engineName string, kind engine.Kind, name string) string {
	return engineName + "/" + string(kind) + "/" + name
}

// NewMemory returns an in-memory store that never touches disk.
func NewMemory() *Store {
	return &Store{
		st: state{
			Next:  MinID,
			Items: map[string]int{},
		},
	}
}

// Open opens (or prepares) the persistent VMID store at path. The parent
// directory is created with mode 0700 if missing.
func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("vmid: path must not be empty")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("vmid: create data dir: %w", err)
	}
	s := &Store{
		path: path,
		st: state{
			Next:  MinID,
			Items: map[string]int{},
		},
	}
	err := s.withLock(func() error {
		st, err := s.loadLocked()
		if err != nil {
			return err
		}
		s.st = st
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Assign ensures every workload in ws has a stable VMID and populates ws[i].VMID.
// Missing keys are assigned deterministically by (Kind, Name, Engine).
func (s *Store) Assign(ws []engine.Workload) error {
	return s.withLock(func() error {
		st, err := s.currentLocked()
		if err != nil {
			return err
		}

		var missing []int
		for i, w := range ws {
			if _, ok := st.Items[Key(w.Engine, w.Kind, w.Name)]; !ok {
				missing = append(missing, i)
			}
		}

		slices.SortFunc(missing, func(a, b int) int {
			wa, wb := ws[a], ws[b]
			if c := cmp.Compare(string(wa.Kind), string(wb.Kind)); c != 0 {
				return c
			}
			if c := cmp.Compare(wa.Name, wb.Name); c != 0 {
				return c
			}
			return cmp.Compare(wa.Engine, wb.Engine)
		})

		changed := false
		for _, idx := range missing {
			w := ws[idx]
			k := Key(w.Engine, w.Kind, w.Name)
			if _, ok := st.Items[k]; ok {
				continue
			}
			st.Items[k] = st.Next
			st.Next++
			changed = true
		}

		if changed {
			if err := s.saveLocked(st); err != nil {
				return err
			}
		}
		s.st = st

		for i, w := range ws {
			ws[i].VMID = st.Items[Key(w.Engine, w.Kind, w.Name)]
		}
		return nil
	})
}

// Delete removes key from the store without reusing its assigned ID.
// Deleting a missing key is not an error.
func (s *Store) Delete(key string) error {
	return s.withLock(func() error {
		st, err := s.currentLocked()
		if err != nil {
			return err
		}
		if _, ok := st.Items[key]; !ok {
			s.st = st
			return nil
		}
		delete(st.Items, key)
		if err := s.saveLocked(st); err != nil {
			return err
		}
		s.st = st
		return nil
	})
}

// DeletePrefix removes all keys that begin with prefix.
func (s *Store) DeletePrefix(prefix string) error {
	return s.withLock(func() error {
		st, err := s.currentLocked()
		if err != nil {
			return err
		}
		maps.DeleteFunc(st.Items, func(k string, _ int) bool { return strings.HasPrefix(k, prefix) })
		if err := s.saveLocked(st); err != nil {
			return err
		}
		s.st = st
		return nil
	})
}

// Lookup returns the VMID stored for key, if any. For file-backed stores, it
// reloads from disk under lock so cross-process writes are visible.
func (s *Store) Lookup(key string) (int, bool) {
	var (
		id int
		ok bool
	)
	err := s.withLock(func() error {
		st, err := s.currentLocked()
		if err != nil {
			return err
		}
		s.st = st
		id, ok = st.Items[key]
		return nil
	})
	if err != nil {
		return 0, false
	}
	return id, ok
}

func (s *Store) withLock(fn func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return fn()
	}

	lockPath := filepath.Join(filepath.Dir(s.path), "vmids.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("vmid: open lock %s: %w", lockPath, err)
	}
	defer f.Close()

	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("vmid: lock %s: %w", lockPath, err)
	}
	defer func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	}()

	return fn()
}

func (s *Store) currentLocked() (state, error) {
	if s.path != "" {
		return s.loadLocked()
	}
	return state{
		Next:  s.st.Next,
		Items: maps.Clone(s.st.Items),
	}, nil
}

func (s *Store) loadLocked() (state, error) {
	raw, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return state{Next: MinID, Items: map[string]int{}}, nil
	case err != nil:
		return state{}, fmt.Errorf("vmid: read %s: %w", s.path, err)
	}
	var st state
	if err := json.Unmarshal(raw, &st); err != nil {
		return state{}, fmt.Errorf("vmid: parse %s: %w", s.path, err)
	}
	if st.Items == nil {
		st.Items = map[string]int{}
	}
	if st.Next < MinID {
		st.Next = MinID
	}
	for _, id := range st.Items {
		if id >= st.Next {
			st.Next = id + 1
		}
	}
	return st, nil
}

func (s *Store) saveLocked(st state) error {
	if s.path == "" {
		return nil
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return auth.WriteFileAtomic(s.path, data)
}
