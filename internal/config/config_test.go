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

func TestResolveBinsTart(t *testing.T) {
	look := func(m map[string]string) func(string) (string, error) {
		return func(n string) (string, error) {
			if p, ok := m[n]; ok {
				return p, nil
			}
			return "", errors.New("not found")
		}
	}
	// explicit wins
	if got := resolveTartBin("/custom/tart", look(map[string]string{"tart": "/usr/bin/tart"}), fakeStat("/opt/homebrew/bin/tart", "/usr/local/bin/tart")); got != "/custom/tart" {
		t.Fatalf("explicit: got %q", got)
	}
	// /opt/homebrew/bin/tart wins over /usr/local/bin/tart and PATH
	if got := resolveTartBin("", look(map[string]string{"tart": "/usr/bin/tart"}), fakeStat("/opt/homebrew/bin/tart", "/usr/local/bin/tart")); got != "/opt/homebrew/bin/tart" {
		t.Fatalf("homebrew arm64: got %q", got)
	}
	// /usr/local/bin/tart wins over PATH when /opt/homebrew/bin/tart is absent
	if got := resolveTartBin("", look(map[string]string{"tart": "/usr/bin/tart"}), fakeStat("/usr/local/bin/tart")); got != "/usr/local/bin/tart" {
		t.Fatalf("homebrew intel: got %q", got)
	}
	// PATH when neither Homebrew location exists
	if got := resolveTartBin("", look(map[string]string{"tart": "/usr/bin/tart"}), fakeStat()); got != "/usr/bin/tart" {
		t.Fatalf("PATH: got %q", got)
	}
	// bare name last
	if got := resolveTartBin("", look(nil), fakeStat()); got != "tart" {
		t.Fatalf("bare: got %q", got)
	}
	// ResolveBins preserves explicit TartBin
	c := Config{TartBin: "/custom/tart"}
	c.ResolveBins()
	if c.TartBin != "/custom/tart" {
		t.Fatalf("ResolveBins TartBin = %q, want /custom/tart", c.TartBin)
	}
}

func TestResolveHomebrewBin(t *testing.T) {
	look := func(string) (string, error) { return "/usr/bin/found", nil }
	none := func(string) (string, error) { return "", errors.New("not found") }
	rel := "bin/qemu-img"
	for _, tc := range []struct {
		name, explicit, want string
		look                 func(string) (string, error)
		stat                 func(string) (os.FileInfo, error)
	}{
		{"explicit wins", "/x/qemu-img", "/x/qemu-img", look, fakeStat("/opt/homebrew/bin/qemu-img")},
		{"Homebrew beats PATH", "", "/opt/homebrew/bin/qemu-img", look, fakeStat("/opt/homebrew/bin/qemu-img", "/usr/local/bin/qemu-img")},
		{"usr local second", "", "/usr/local/bin/qemu-img", look, fakeStat("/usr/local/bin/qemu-img")},
		{"PATH third", "", "/usr/bin/found", look, fakeStat()},
		{"bare name last", "", "qemu-img", none, fakeStat()},
	} {
		if got := resolveHomebrewBin(tc.explicit, rel, tc.look, tc.stat); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestResolveBinsKeepsExplicitQEMUPaths(t *testing.T) {
	want := Config{DockerBin: "/x/docker", OrbBin: "/x/orb", TartBin: "/x/tart",
		QEMUBin: "/x/qemu", QEMUImgBin: "/x/img",
		SocketVMNetClient: "/x/client", SocketVMNetDir: "/x/run"}
	got := want
	got.ResolveBins()
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestResolveBinsFillsQEMUDefaults(t *testing.T) {
	var c Config
	c.ResolveBins()
	if c.SocketVMNetDir != "/var/run" { // where its root service can write safely
		t.Errorf("SocketVMNetDir = %q", c.SocketVMNetDir)
	}
	if c.QEMUBin == "" || c.QEMUImgBin == "" || c.SocketVMNetClient == "" || c.SocketVMNetDir == "" {
		t.Fatalf("empty QEMU path after ResolveBins: %+v", c)
	}
}
