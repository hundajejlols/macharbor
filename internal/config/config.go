// Package config holds the MacHarbor runtime configuration.
package config

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

// Config is the runtime configuration of the MacHarbor daemon.
type Config struct {
	DataDir   string
	Listen    string
	DockerBin string
	OrbBin    string
	TartBin   string
}

// Default returns the default configuration.
// DataDir is ~/Library/Application Support/MacHarbor; DockerBin, OrbBin, and
// TartBin are left empty and detected later.
func Default() Config {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return Config{
		DataDir: filepath.Join(home, "Library", "Application Support", "MacHarbor"),
		Listen:  ":8443",
	}
}

// Validate reports an error if the configuration is unusable.
func (c Config) Validate() error {
	if c.DataDir == "" {
		return errors.New("config: data dir must not be empty")
	}
	if !filepath.IsAbs(c.DataDir) {
		return errors.New("config: data dir must be an absolute path")
	}
	if c.Listen == "" {
		return errors.New("config: listen address must not be empty")
	}
	return nil
}

// ResolveBins fills DockerBin, OrbBin, and TartBin: for Docker and OrbStack an
// explicit value wins, then ~/.orbstack/bin (so Docker Desktop's docker, often
// first on PATH, is not picked), then PATH, and finally the bare name (the
// provider then reports the engine as not installed). For Tart, an explicit
// value wins, then /opt/homebrew/bin/tart, /usr/local/bin/tart, PATH, and
// finally "tart".
func (c *Config) ResolveBins() {
	home, _ := os.UserHomeDir()
	c.DockerBin = resolveBin(c.DockerBin, "docker", exec.LookPath, os.Stat, home)
	c.OrbBin = resolveBin(c.OrbBin, "orb", exec.LookPath, os.Stat, home)
	c.TartBin = resolveTartBin(c.TartBin, exec.LookPath, os.Stat)
}

func resolveBin(explicit, name string, lookPath func(string) (string, error), stat func(string) (os.FileInfo, error), home string) string {
	if explicit != "" {
		return explicit
	}
	if home != "" {
		p := filepath.Join(home, ".orbstack", "bin", name)
		if _, err := stat(p); err == nil {
			return p
		}
	}
	if p, err := lookPath(name); err == nil && p != "" {
		return p
	}
	return name
}

func resolveTartBin(explicit string, lookPath func(string) (string, error), stat func(string) (os.FileInfo, error)) string {
	if explicit != "" {
		return explicit
	}
	for _, p := range []string{"/opt/homebrew/bin/tart", "/usr/local/bin/tart"} {
		if _, err := stat(p); err == nil {
			return p
		}
	}
	if p, err := lookPath("tart"); err == nil && p != "" {
		return p
	}
	return "tart"
}
