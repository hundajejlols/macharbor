// Package tart wraps the Cirrus Labs Tart CLI for managing Apple Silicon VMs.
package tart

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

// EngineName is the engine identifier used in workload IDs and API responses.
const EngineName = "tart"

// VMRecord is a parsed local VM entry from `tart list` or `tart get`.
type VMRecord struct {
	Source   string
	Name     string
	State    string
	OS       string
	Disk     float64
	SizeGB   float64
	Running  bool
	CPU      int
	MemoryMB int
}

// CLI runs tart subcommands behind an execx.Runner.
type CLI struct {
	R   execx.Runner
	Bin string // tart binary, default "tart"
}

func (c *CLI) bin() string {
	if c.Bin == "" {
		return "tart"
	}
	return c.Bin
}

func (c *CLI) run(ctx context.Context, args ...string) ([]byte, error) {
	out, err := c.R.Run(ctx, c.bin(), args...)
	if err != nil {
		return out, fmt.Errorf("tart %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

// flexFloat unmarshals a JSON number or a quoted decimal string (e.g. "82.611").
// Tart emits Size as a number in `tart list` and as a decimal string in `tart get`.
type flexFloat float64

func (f *flexFloat) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		str = strings.TrimSpace(str)
		if str == "" {
			*f = 0
			return nil
		}
		v, err := strconv.ParseFloat(str, 64)
		if err != nil {
			return fmt.Errorf("parse float %q: %w", str, err)
		}
		*f = flexFloat(v)
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fmt.Errorf("parse float %s: %w", s, err)
	}
	*f = flexFloat(v)
	return nil
}

type tartVMJSON struct {
	Source  string    `json:"Source"`
	Name    string    `json:"Name"`
	State   string    `json:"State"`
	OS      string    `json:"OS"`
	Disk    flexFloat `json:"Disk"`
	Size    flexFloat `json:"Size"`
	Running bool      `json:"Running"`
	CPU     int       `json:"CPU"`
	Memory  int       `json:"Memory"`
}

func (j tartVMJSON) toRecord() VMRecord {
	return VMRecord{
		Source:   j.Source,
		Name:     j.Name,
		State:    j.State,
		OS:       j.OS,
		Disk:     float64(j.Disk),
		SizeGB:   float64(j.Size),
		Running:  j.Running,
		CPU:      j.CPU,
		MemoryMB: j.Memory,
	}
}

func validateName(name string) error {
	if name == "" {
		return engine.Invalid("VM name is required")
	}
	if strings.HasPrefix(name, "-") {
		return engine.Invalid("VM name must not start with '-'")
	}
	if name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00 \t\r\n") {
		return engine.Invalid("VM name contains invalid characters")
	}
	return nil
}

func validateSource(source string) error {
	if source == "" {
		return engine.Invalid("VM source is required")
	}
	if strings.HasPrefix(source, "-") {
		return engine.Invalid("VM source must not start with '-'")
	}
	if strings.ContainsAny(source, "\x00 \t\r\n") {
		return engine.Invalid("VM source contains invalid characters")
	}
	return nil
}

// Version returns the installed Tart version string.
func (c *CLI) Version(ctx context.Context) (string, error) {
	out, err := c.run(ctx, "--version")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// List returns all local Tart VMs. Cached OCI images (Source != "local") are excluded.
func (c *CLI) List(ctx context.Context) ([]VMRecord, error) {
	out, err := c.run(ctx, "list", "--format", "json")
	if err != nil {
		return nil, err
	}
	var rows []tartVMJSON
	if len(strings.TrimSpace(string(out))) > 0 {
		if err := json.Unmarshal(out, &rows); err != nil {
			return nil, fmt.Errorf("parse tart list: %w", err)
		}
	}
	recs := make([]VMRecord, 0, len(rows))
	for _, r := range rows {
		if r.Source != "local" {
			continue
		}
		recs = append(recs, r.toRecord())
	}
	return recs, nil
}

// Get returns detailed metadata for a single local Tart VM.
func (c *CLI) Get(ctx context.Context, name string) (VMRecord, error) {
	if err := validateName(name); err != nil {
		return VMRecord{}, err
	}
	out, err := c.run(ctx, "get", "--format", "json", "--", name)
	if err != nil {
		return VMRecord{}, err
	}
	var raw tartVMJSON
	if err := json.Unmarshal(out, &raw); err != nil {
		return VMRecord{}, fmt.Errorf("parse tart get: %w", err)
	}
	rec := raw.toRecord()
	if rec.Name == "" {
		rec.Name = name
	}
	if rec.Source == "" {
		rec.Source = "local"
	}
	return rec, nil
}

// Clone clones a remote OCI image or local VM into a new local VM named name.
func (c *CLI) Clone(ctx context.Context, source, name string) error {
	if err := validateSource(source); err != nil {
		return err
	}
	if err := validateName(name); err != nil {
		return err
	}
	_, err := c.run(ctx, "clone", "--", source, name)
	return err
}

// Set updates CPU, memory (MB), and/or disk size (GB) of a local VM.
// Zero values leave the corresponding setting unchanged.
func (c *CLI) Set(ctx context.Context, name string, cpu, memMB, diskGB int) error {
	if err := validateName(name); err != nil {
		return err
	}
	if cpu < 0 || memMB < 0 || diskGB < 0 {
		return engine.Invalid("CPU, memory, and disk size must be non-negative")
	}
	args := []string{"set"}
	if cpu > 0 {
		args = append(args, "--cpu", strconv.Itoa(cpu))
	}
	if memMB > 0 {
		args = append(args, "--memory", strconv.Itoa(memMB))
	}
	if diskGB > 0 {
		args = append(args, "--disk-size", strconv.Itoa(diskGB))
	}
	if len(args) == 1 {
		return nil
	}
	args = append(args, "--", name)
	_, err := c.run(ctx, args...)
	return err
}

// Stop ends a running Tart VM at once: the guest does not shut down.
func (c *CLI) Stop(ctx context.Context, name string) error {
	if err := validateName(name); err != nil {
		return err
	}
	_, err := c.run(ctx, "stop", "--", name)
	return err
}

// Exec runs a command in a VM that has the Tart Guest Agent.
func (c *CLI) Exec(ctx context.Context, name string, cmd ...string) error {
	if err := validateName(name); err != nil {
		return err
	}
	_, err := c.run(ctx, append([]string{"exec", name}, cmd...)...)
	return err
}

// ExecInput is Exec with stdin, for what must not be in the arguments.
func (c *CLI) ExecInput(ctx context.Context, name string, stdin []byte, cmd ...string) error {
	if err := validateName(name); err != nil {
		return err
	}
	_, err := c.R.RunInput(ctx, stdin, c.bin(), append([]string{"exec", "-i", name}, cmd...)...)
	return err
}

// Delete removes a local Tart VM and its disk image.
func (c *CLI) Delete(ctx context.Context, name string) error {
	if err := validateName(name); err != nil {
		return err
	}
	_, err := c.run(ctx, "delete", "--", name)
	return err
}

// IP returns the IPv4 address of a running Tart VM, using the ARP resolver
// when arp is true (for bridged networking). Returns ("", nil) when Tart exits
// non-zero because no lease or ARP entry is available yet.
func (c *CLI) IP(ctx context.Context, name string, arp bool) (string, error) {
	if err := validateName(name); err != nil {
		return "", err
	}
	args := []string{"ip"}
	if arp {
		args = append(args, "--resolver=arp")
	}
	args = append(args, "--", name)
	out, err := c.run(ctx, args...)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var ee *execx.ExitError
		if errors.As(err, &ee) {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}
