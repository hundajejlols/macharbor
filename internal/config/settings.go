package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/hundajejlols/macharbor/internal/auth"
)

// Settings are the choices made in the first-run setup. Command-line flags
// win over them.
type Settings struct {
	AllowTailscale bool `json:"allowTailscale"`
	// SetupPending means that the account exists but the user has not finished
	// the rest of the setup.
	SetupPending bool `json:"setupPending,omitempty"`
	// OpenApps means that MacHarbor opens OrbStack and Tailscale at login.
	OpenApps bool `json:"openApps,omitempty"`
	// SessionHours is how long a login lasts after the last use; 0 is the default.
	SessionHours int `json:"sessionHours,omitempty"`
	// ConsoleIdleMinutes closes an unused console; 0 is the default.
	ConsoleIdleMinutes int `json:"consoleIdleMinutes,omitempty"`
	// NoUpdateCheck turns off the daily question to GitHub.
	NoUpdateCheck bool `json:"noUpdateCheck,omitempty"`
	// Port is where the panel listens; 0 is the default.
	Port int `json:"port,omitempty"`
}

// SessionTTL is how long a login lasts after the last use.
func (s Settings) SessionTTL() time.Duration {
	if s.SessionHours <= 0 {
		return auth.SessionTTL
	}
	return time.Duration(s.SessionHours) * time.Hour
}

// LoadSettings reads path; a missing file means the defaults.
func LoadSettings(path string) (Settings, error) {
	var s Settings
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("settings: %w", err)
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return Settings{}, fmt.Errorf("settings: parse %s: %w", path, err)
	}
	return s, nil
}

var settingsMu sync.Mutex

// UpdateSettings changes the settings in path and keeps the others.
func UpdateSettings(path string, change func(*Settings)) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	s, err := LoadSettings(path)
	if err != nil {
		return err
	}
	change(&s)
	return SaveSettings(path, s)
}

// SaveSettings writes path atomically with mode 0600.
func SaveSettings(path string, s Settings) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return auth.WriteFileAtomic(path, append(raw, '\n'))
}
