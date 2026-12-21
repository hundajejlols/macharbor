package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsMissingFileIsDefault(t *testing.T) {
	s, err := LoadSettings(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil || s != (Settings{}) {
		t.Fatalf("got %+v, %v", s, err)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := SaveSettings(path, Settings{AllowTailscale: true}); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSettings(path)
	if err != nil || !s.AllowTailscale {
		t.Fatalf("got %+v, %v", s, err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, %v", st.Mode(), err)
	}
}

func TestSettingsCorruptFileIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSettings(path); err == nil {
		t.Fatal("want an error")
	}
}
