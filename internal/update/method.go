package update

import (
	"path/filepath"
	"slices"
	"strings"
)

// BrewCommand updates a MacHarbor that was installed with Homebrew.
const BrewCommand = "brew upgrade hundajejlols/macharbor/macharbor"

// InstallMethod tells how MacHarbor was installed, from the resolved path of
// its executable: "brew" inside a Homebrew Cellar, otherwise "self". The
// updater never replaces a binary that Homebrew manages.
func InstallMethod(exe string) string {
	parts := strings.Split(filepath.ToSlash(exe), "/")
	if slices.Contains(parts, "Cellar") {
		return "brew"
	}
	return "self"
}
