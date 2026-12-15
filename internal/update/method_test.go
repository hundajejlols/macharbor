package update

import "testing"

func TestInstallMethod(t *testing.T) {
	tests := map[string]string{
		"/opt/homebrew/Cellar/macharbor/0.2.1/bin/macharbor": "brew",
		"/usr/local/Cellar/macharbor/0.2.1/bin/macharbor":    "brew",
		"/Users/Mac/macharbor/macharbor":                     "self",
		"/opt/CellarDoor/macharbor":                          "self",
	}
	for exe, want := range tests {
		if got := InstallMethod(exe); got != want {
			t.Errorf("InstallMethod(%q) = %q, want %q", exe, got, want)
		}
	}
}
