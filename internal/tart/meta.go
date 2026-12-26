package tart

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// vmMeta holds MacHarbor-managed per-VM metadata persisted under
// <dataDir>/tart-meta/<name>.json (mode 0600).
type vmMeta struct {
	Name          string    `json:"name"`
	Source        string    `json:"source,omitempty"`
	Preset        string    `json:"preset,omitempty"`
	OS            string    `json:"os,omitempty"`
	Network       string    `json:"network,omitempty"`
	BridgeIf      string    `json:"bridgeIf,omitempty"`
	AutoStart     bool      `json:"autoStart,omitempty"`
	LoginUser     string    `json:"loginUser,omitempty"`  // chosen at creation
	Unfinished    bool      `json:"unfinished,omitempty"` // still has the password of its image
	CreatedByTool bool      `json:"createdByTool,omitempty"`
	CreatedAt     time.Time `json:"createdAt,omitzero"`
}

type metaStore struct {
	dir string
}

func newMetaStore(dir string) *metaStore {
	return &metaStore{dir: dir}
}

func (s *metaStore) path(name string) (string, error) {
	if err := validateName(name); err != nil {
		return "", err
	}
	if filepath.Base(name) != name {
		return "", fmt.Errorf("invalid VM name %q", name)
	}
	return filepath.Join(s.dir, name+".json"), nil
}

func (s *metaStore) load(name string) (vmMeta, bool, error) {
	p, err := s.path(name)
	if err != nil {
		return vmMeta{}, false, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return vmMeta{}, false, nil
		}
		return vmMeta{}, false, err
	}
	var m vmMeta
	if err := json.Unmarshal(data, &m); err != nil {
		return vmMeta{}, false, fmt.Errorf("parse tart metadata %s: %w", name, err)
	}
	if m.Name == "" {
		m.Name = name
	}
	return m, true, nil
}

// names returns the VMs that have metadata.
func (s *metaStore) names() []string {
	files, _ := filepath.Glob(filepath.Join(s.dir, "*.json"))
	for i, f := range files {
		files[i] = strings.TrimSuffix(filepath.Base(f), ".json")
	}
	return files
}

func (s *metaStore) save(m vmMeta) error {
	p, err := s.path(m.Name)
	if err != nil {
		return err
	}
	if err := ensurePrivateDir(s.dir); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writePrivateFile(p, data)
}

func (s *metaStore) delete(name string) error {
	p, err := s.path(name)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ensurePrivateDir creates dir with mode 0700 and tightens permissions if needed.
func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

// writePrivateFile atomically writes data to path with mode 0600.
func writePrivateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := ensurePrivateDir(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}
