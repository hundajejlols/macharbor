package config

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestDefaultConfig(t *testing.T) {
	c := Default()
	if c.Listen != ":8443" {
		t.Fatalf("Listen = %q, want %q", c.Listen, ":8443")
	}
	if !strings.HasSuffix(c.DataDir, "Library/Application Support/MacHarbor") {
		t.Fatalf("DataDir = %q, want suffix %q", c.DataDir, "Library/Application Support/MacHarbor")
	}
}

func TestValidateRejectsEmptyDataDir(t *testing.T) {
	err := Config{Listen: ":8443"}.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil for empty DataDir, want error")
	}
}

func TestValidateRejectsRelativeDataDir(t *testing.T) {
	if err := (Config{DataDir: "data", Listen: ":8443"}).Validate(); err == nil {
		t.Fatal("relative DataDir accepted")
	}
	if err := (Config{DataDir: "/var/data", Listen: ":8443"}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func fakeStat(existing ...string) func(string) (os.FileInfo, error) {
	return func(p string) (os.FileInfo, error) {
		for _, e := range existing {
			if e == p {
				return nil, nil
			}
		}
		return nil, os.ErrNotExist
	}
}

func TestResolveBin(t *testing.T) {
	look := func(m map[string]string) func(string) (string, error) {
		return func(n string) (string, error) {
			if p, ok := m[n]; ok {
				return p, nil
			}
			return "", errors.New("not found")
		}
	}
	// explicit wins
	if got := resolveBin("/x/docker", "docker", look(map[string]string{"docker": "/usr/bin/docker"}), fakeStat(), "/h"); got != "/x/docker" {
		t.Fatal(got)
	}
	// OrbStack's own bin dir beats PATH (Docker Desktop puts its docker first on PATH)
	if got := resolveBin("", "docker", look(map[string]string{"docker": "/usr/local/bin/docker"}), fakeStat("/h/.orbstack/bin/docker"), "/h"); got != "/h/.orbstack/bin/docker" {
		t.Fatal(got)
	}
	if got := resolveBin("", "orb", look(nil), fakeStat("/h/.orbstack/bin/orb"), "/h"); got != "/h/.orbstack/bin/orb" {
		t.Fatal(got)
	}
	// PATH when the OrbStack bin dir has no such binary
	if got := resolveBin("", "docker", look(map[string]string{"docker": "/usr/bin/docker"}), fakeStat(), "/h"); got != "/usr/bin/docker" {
		t.Fatal(got)
	}
	// bare name last
	if got := resolveBin("", "orb", look(nil), fakeStat(), "/h"); got != "orb" {
		t.Fatal(got)
	}
	// empty home: no orbstack lookup
	if got := resolveBin("", "orb", look(nil), fakeStat("/.orbstack/bin/orb"), ""); got != "orb" {
		t.Fatal(got)
	}
}
