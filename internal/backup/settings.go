package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// settings are the user's choices, in backups.json.
type settings struct {
	Folder string `json:"folder,omitempty"` // empty: the default one
	// Choices says for an object ("container/app") which of its folders the
	// user ticked the last time.
	Choices map[string]map[string]bool `json:"choices,omitempty"`
	Auto    *Auto                      `json:"auto,omitempty"` // nil: never set
	// AutoSince is when the last daily run started, or when the time was chosen:
	// a run is due when its time has passed since then.
	AutoSince time.Time `json:"autoSince,omitzero"`
	AutoRun   *AutoRun  `json:"autoRun,omitempty"` // the last one
}

// folder returns the backup folder and why it cannot be used, if so. The default
// one may still be missing: the first job creates it. A chosen one that is gone
// means an unplugged drive, and writing to its path would fill the Mac's own disk.
func (m *Manager) folder() (string, error) {
	m.mu.Lock()
	dir := m.settings.Folder
	m.mu.Unlock()
	if dir == "" {
		return m.o.DefaultFolder, nil
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return dir, engine.Conflict("The backup folder is not available. Is the drive connected?")
	}
	return dir, nil
}

// SetFolder chooses where backups are written. Existing backups stay where
// they are.
func (m *Manager) SetFolder(dir string) error {
	dir = strings.TrimSpace(dir)
	if rest, ok := strings.CutPrefix(dir, "~/"); ok {
		dir = filepath.Join(m.o.Home, rest)
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) == "/" {
		return engine.Invalid("enter the full path of a folder, for example /Volumes/Backup/MacHarbor")
	}
	dir = filepath.Clean(dir)
	if err := m.access.check(context.Background(), dir, m.folderWait); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return engine.Invalid("this folder cannot be created: " + pathReason(err))
	}
	probe, err := os.CreateTemp(dir, ".macharbor-")
	if err != nil {
		return engine.Invalid("MacHarbor cannot write to this folder: " + pathReason(err))
	}
	probe.Close()
	_ = os.Remove(probe.Name())
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runningLocked() {
		return errBusy
	}
	next := m.settings
	next.Folder = dir
	if dir == m.o.DefaultFolder {
		next.Folder = ""
	}
	if err := writeJSON(m.settingsPath(), next); err != nil {
		return err
	}
	m.settings = next
	return nil
}

// pathReason is the reason of a file error without the path.
func pathReason(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

func (m *Manager) choice(key string) map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings.Choices[key]
}

func (m *Manager) saveChoice(key string, c map[string]bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.settings
	next.Choices = map[string]map[string]bool{key: c}
	for k, v := range m.settings.Choices {
		if k != key {
			next.Choices[k] = v
		}
	}
	if err := writeJSON(m.settingsPath(), next); err != nil {
		return err
	}
	m.settings = next
	return nil
}
