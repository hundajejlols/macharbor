package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/hundajejlols/macharbor/internal/auth"
)

// Settings are the choices made in the first-run setup. Command-line flags
// win over them.
type Settings struct {
	AllowTailscale bool `json:"allowTailscale"`
	// SetupPending means that the account exists but the user has not finished
	// the rest of the setup.
	SetupPending bool `json:"setupPending,omitempty"`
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

// SaveSettings writes path atomically with mode 0600.
func SaveSettings(path string, s Settings) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return auth.WriteFileAtomic(path, append(raw, '\n'))
}
