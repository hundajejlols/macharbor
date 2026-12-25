package tart

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

func TestCLIVersion(t *testing.T) {
	f := execx.NewFake()
	f.Set("tart --version", []byte("2.24.0\n"), nil)
	c := &CLI{R: f}

	ver, err := c.Version(context.Background())
	if err != nil {
		t.Fatalf("Version: %v", err)
	}
	if ver != "2.24.0" {
		t.Errorf("got %q, want %q", ver, "2.24.0")
	}
}

func TestCLIListFiltersOCIAndParsesNumericAndStringSizes(t *testing.T) {
	f := execx.NewFake()
	f.Set("tart list --format json", fixture(t, "list.json"), nil)
	c := &CLI{R: f, Bin: "tart"}

	recs, err := c.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(recs) != 2 {
		t.Fatalf("got %d records, want 2 (OCI cache must be filtered out): %+v", len(recs), recs)
	}

	got0 := recs[0]
	if got0.Source != "local" || got0.Name != "mhbtest-ubuntu" || got0.State != "running" || !got0.Running || got0.Disk != 20 || got0.SizeGB != 12 {
		t.Errorf("record[0] = %+v, unexpected fields", got0)
	}

	got1 := recs[1]
	if got1.Source != "local" || got1.Name != "mhbtest-macos" || got1.State != "stopped" || got1.Running || got1.Disk != 50 || got1.SizeGB != 82.611 {
		t.Errorf("record[1] = %+v, unexpected fields", got1)
	}
}

func TestCLIGetParsesCPUAndMemory(t *testing.T) {
	f := execx.NewFake()
	f.Set("tart get --format json -- mhbtest-macos", fixture(t, "get.json"), nil)
	c := &CLI{R: f}

	rec, err := c.Get(context.Background(), "mhbtest-macos")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if rec.Name != "mhbtest-macos" || rec.Source != "local" {
		t.Errorf("Name/Source = %q/%q, want mhbtest-macos/local", rec.Name, rec.Source)
	}
	if rec.OS != "darwin" || rec.CPU != 4 || rec.MemoryMB != 8192 || rec.Disk != 50 || rec.SizeGB != 82.611 || !rec.Running || rec.State != "running" {
		t.Errorf("Get record = %+v", rec)
	}

	if _, err := c.Get(context.Background(), "-bad"); !errors.Is(err, engine.ErrInvalid) {
		t.Errorf("Get(-bad) err = %v, want ErrInvalid", err)
	}
}

func TestCLIIPBridgedUsesARPResolver(t *testing.T) {
	f := execx.NewFake()
	f.Set("tart ip --resolver=arp -- mhbtest-ubuntu", []byte("192.0.2.42\n"), nil)
	f.Set("tart ip -- mhbtest-ubuntu", []byte("192.0.2.10\n"), nil)
	f.Set("tart ip --resolver=arp -- mhbtest-booting", nil, &execx.ExitError{Code: 1, Stderr: "Failed to resolve IP address: timed out"})
	c := &CLI{R: f}
	ctx := context.Background()

	ip, err := c.IP(ctx, "mhbtest-ubuntu", true)
	if err != nil {
		t.Fatalf("IP(arp=true): %v", err)
	}
	if ip != "192.0.2.42" {
		t.Errorf("IP(arp=true) = %q, want %q", ip, "192.0.2.42")
	}

	ip, err = c.IP(ctx, "mhbtest-ubuntu", false)
	if err != nil {
		t.Fatalf("IP(arp=false): %v", err)
	}
	if ip != "192.0.2.10" {
		t.Errorf("IP(arp=false) = %q, want %q", ip, "192.0.2.10")
	}

	ip, err = c.IP(ctx, "mhbtest-booting", true)
	if err != nil {
		t.Fatalf("IP(timeout) should return nil error, got: %v", err)
	}
	if ip != "" {
		t.Errorf("IP(timeout) = %q, want empty string", ip)
	}

	if _, err := c.IP(ctx, "--help", true); !errors.Is(err, engine.ErrInvalid) {
		t.Errorf("IP(--help) err = %v, want ErrInvalid", err)
	}
}

func TestCLICloneSetStopDeleteArgs(t *testing.T) {
	f := execx.NewFake()
	f.Set("tart clone -- ghcr.io/cirruslabs/ubuntu:latest mhbtest-ubuntu", nil, nil)
	f.Set("tart set --cpu 4 --memory 4096 --disk-size 50 -- mhbtest-ubuntu", nil, nil)
	f.Set("tart set --cpu 2 -- mhbtest-ubuntu", nil, nil)
	f.Set("tart stop -- mhbtest-ubuntu", nil, nil)
	f.Set("tart delete -- mhbtest-ubuntu", nil, nil)
	c := &CLI{R: f}
	ctx := context.Background()

	if err := c.Clone(ctx, "ghcr.io/cirruslabs/ubuntu:latest", "mhbtest-ubuntu"); err != nil {
		t.Fatalf("Clone: %v", err)
	}
	if err := c.Set(ctx, "mhbtest-ubuntu", 4, 4096, 50); err != nil {
		t.Fatalf("Set(all): %v", err)
	}
	if err := c.Set(ctx, "mhbtest-ubuntu", 2, 0, 0); err != nil {
		t.Fatalf("Set(cpu only): %v", err)
	}
	// All zero is a no-op and must not exec tart.
	if err := c.Set(ctx, "mhbtest-ubuntu", 0, 0, 0); err != nil {
		t.Fatalf("Set(noop): %v", err)
	}
	if err := c.Stop(ctx, "mhbtest-ubuntu"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := c.Delete(ctx, "mhbtest-ubuntu"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	wantCalls := []string{
		"tart clone -- ghcr.io/cirruslabs/ubuntu:latest mhbtest-ubuntu",
		"tart set --cpu 4 --memory 4096 --disk-size 50 -- mhbtest-ubuntu",
		"tart set --cpu 2 -- mhbtest-ubuntu",
		"tart stop -- mhbtest-ubuntu",
		"tart delete -- mhbtest-ubuntu",
	}
	if !reflect.DeepEqual(f.Calls, wantCalls) {
		t.Errorf("Calls =\n%v\nwant:\n%v", f.Calls, wantCalls)
	}

	// Reject names and sources starting with '-'.
	for _, tc := range []struct {
		label string
		err   error
	}{
		{"Clone bad name", c.Clone(ctx, "ghcr.io/cirruslabs/ubuntu:latest", "-bad")},
		{"Clone bad source", c.Clone(ctx, "-bad", "mhbtest-ubuntu")},
		{"Set bad name", c.Set(ctx, "-bad", 2, 2048, 20)},
		{"Set negative cpu", c.Set(ctx, "mhbtest-ubuntu", -1, 0, 0)},
		{"Stop bad name", c.Stop(ctx, "-bad")},
		{"Delete bad name", c.Delete(ctx, "-bad")},
	} {
		if !errors.Is(tc.err, engine.ErrInvalid) {
			t.Errorf("%s: got %v, want ErrInvalid", tc.label, tc.err)
		}
	}
}
