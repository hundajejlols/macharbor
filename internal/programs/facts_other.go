//go:build !darwin

package programs

// macFacts: the service for Linux devices shares packages with the panel, but
// installs no programs.
func macFacts() (arm bool, version string) { return false, "" }
