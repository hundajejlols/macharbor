// Package orbstack manages OrbStack workloads through the docker CLI.
package orbstack

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/hundajejlols/macharbor/internal/backup"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

// EngineName identifies OrbStack workloads, DockerName those of plain Docker.
const (
	EngineName = "orbstack"
	DockerName = "docker"
)

// AppLabel names the entry of the app library that a container came from.
const AppLabel = "macharbor.app"

const jsonFormat = "{{json .}}"

// Containers lists and controls containers via the docker CLI.
type Containers struct {
	R   execx.Runner
	Bin string // docker binary, default "docker"
	// Plain is set for the Docker of a Linux device instead of OrbStack.
	Plain bool

	mu        sync.Mutex
	published map[string][]string // container ID -> its port settings
}

type psRow struct {
	ID     string
	Names  string
	Image  string
	State  string
	Ports  string
	Labels string
}

type statsRow struct {
	ID       string
	CPUPerc  string
	MemUsage string
}

func (c *Containers) bin() string {
	if c.Bin == "" {
		return "docker"
	}
	return c.Bin
}

// dockerContext is the docker CLI context OrbStack registers. It is passed
// explicitly on every call: availability is checked with `orb status`, so the
// commands must reach OrbStack's engine even when another context (e.g.
// Docker Desktop's desktop-linux) is the current one.
const dockerContext = "orbstack"

// engine is the name of the engine in the IDs of its containers.
func (c *Containers) engine() string {
	if c.Plain {
		return DockerName
	}
	return EngineName
}

// dockerArgs prefixes args with the global flags selecting OrbStack's engine.
// A Linux device has only one engine.
func (c *Containers) dockerArgs(args ...string) []string {
	if c.Plain {
		return args
	}
	return append([]string{"--context", dockerContext}, args...)
}

func (c *Containers) run(ctx context.Context, args ...string) ([]byte, error) {
	out, err := c.R.Run(ctx, c.bin(), c.dockerArgs(args...)...)
	if err != nil {
		return out, fmt.Errorf("docker %s: %w", strings.Join(redactEnv(args), " "), err)
	}
	return out, nil
}

// redactEnv hides environment variable values (-e/--env KEY=VALUE) so that
// error messages and logs never carry secrets passed to a container.
func redactEnv(args []string) []string {
	out := make([]string, len(args))
	copy(out, args)
	hide := func(kv string) string {
		if k, _, ok := strings.Cut(kv, "="); ok {
			return k + "=***"
		}
		return kv
	}
	for i := 0; i < len(out); i++ {
		switch a := out[i]; {
		case (a == "-e" || a == "--env") && i+1 < len(out):
			i++
			out[i] = hide(out[i])
		case strings.HasPrefix(a, "--env="):
			out[i] = "--env=" + hide(strings.TrimPrefix(a, "--env="))
		case strings.HasPrefix(a, "-e") && len(a) > 2:
			out[i] = "-e" + hide(a[2:])
		}
	}
	return out
}

// List returns all containers, with CPU/memory merged in for running ones.
// A failing `docker stats` does not fail the listing.
func (c *Containers) List(ctx context.Context) ([]engine.Workload, error) {
	ws, err := c.list(ctx)
	if slices.ContainsFunc(ws, func(w engine.Workload) bool { return w.State == engine.StateRunning }) {
		c.mergeStats(ctx, ws)
	}
	return ws, err
}

// list is List without the stats, which take a second or more.
func (c *Containers) list(ctx context.Context) ([]engine.Workload, error) {
	rows, err := c.ps(ctx)
	if err != nil {
		return nil, err
	}
	var ws []engine.Workload
	for _, r := range rows {
		labels := parseLabels(r.Labels)
		if labels[backup.InternalLabel] == "true" {
			continue
		}
		w := engine.Workload{
			ID:             c.engine() + "/" + string(engine.KindContainer) + "/" + r.ID,
			Name:           r.Names,
			Kind:           engine.KindContainer,
			Engine:         c.engine(),
			State:          mapState(r.State),
			Image:          r.Image,
			ComposeProject: labels["com.docker.compose.project"],
			CreatedByTool:  createdByTool(labels),
			App:            labels[AppLabel],
		}
		if r.Ports != "" {
			for _, p := range strings.Split(r.Ports, ",") {
				if p = strings.TrimSpace(p); p != "" {
					w.Ports = append(w.Ports, p)
				}
			}
		}
		ws = append(ws, w)
	}
	c.addStoppedPorts(ctx, ws)
	return ws, nil
}

// addStoppedPorts fills in the published ports of containers that do not run:
// docker ps reports none for them. Like the stats, they may stay unknown.
func (c *Containers) addStoppedPorts(ctx context.Context, ws []engine.Workload) {
	native := func(w engine.Workload) string { return w.ID[strings.LastIndex(w.ID, "/")+1:] }
	c.mu.Lock()
	defer c.mu.Unlock()
	known := make(map[string][]string, len(ws))
	args := []string{"inspect", "--type", "container", "--format", "{{.Id}} {{json .HostConfig.PortBindings}}"}
	flags := len(args)
	for _, w := range ws {
		id := native(w)
		if ports, ok := c.published[id]; ok {
			known[id] = ports // they never change; containers that are gone are dropped
		} else if w.State == engine.StateStopped {
			args = append(args, id)
		}
	}
	if len(args) > flags {
		// When a container is gone since ps, docker fails but prints the others.
		out, _ := c.run(ctx, args...)
		for _, line := range splitLines(out) {
			id, bindings, _ := strings.Cut(string(line), " ")
			if ports, err := parseBindings(bindings); err == nil {
				known[id] = ports
			}
		}
	}
	c.published = known
	for i := range ws {
		if ws[i].State == engine.StateStopped {
			ws[i].Ports = known[native(ws[i])]
		}
	}
}

// parseBindings turns the port settings of a container into the form docker ps
// uses: "8080->80/tcp". Ports that docker picks at each start are left out.
func parseBindings(s string) ([]string, error) {
	var m map[string][]struct{ HostIp, HostPort string }
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return nil, err
	}
	var out []string
	for _, port := range slices.Sorted(maps.Keys(m)) {
		for _, b := range m[port] {
			if b.HostPort == "" || b.HostPort == "0" {
				continue
			}
			host := b.HostPort
			if b.HostIp != "" {
				host = net.JoinHostPort(b.HostIp, b.HostPort)
			}
			out = append(out, host+"->"+port)
		}
	}
	return out, nil
}

// ps returns every container (running or not) as reported by docker ps -a.
func (c *Containers) ps(ctx context.Context) ([]psRow, error) {
	out, err := c.run(ctx, "ps", "-a", "--no-trunc", "--format", jsonFormat)
	if err != nil {
		return nil, err
	}
	var rows []psRow
	for _, line := range splitLines(out) {
		var r psRow
		if err := json.Unmarshal(line, &r); err != nil {
			return nil, fmt.Errorf("parse docker ps line: %w", err)
		}
		rows = append(rows, r)
	}
	return rows, nil
}

// composeProjectExists reports whether any container carries the compose
// project label for project.
func (c *Containers) composeProjectExists(ctx context.Context, project string) (bool, error) {
	rows, err := c.ps(ctx)
	if err != nil {
		return false, err
	}
	for _, r := range rows {
		if parseLabels(r.Labels)["com.docker.compose.project"] == project {
			return true, nil
		}
	}
	return false, nil
}

func (c *Containers) mergeStats(ctx context.Context, ws []engine.Workload) {
	out, err := c.run(ctx, "stats", "--no-stream", "--no-trunc", "--format", jsonFormat)
	if err != nil {
		return
	}
	for _, line := range splitLines(out) {
		var s statsRow
		if json.Unmarshal(line, &s) != nil || s.ID == "" {
			continue
		}
		for i := range ws {
			native := ws[i].ID[strings.LastIndex(ws[i].ID, "/")+1:]
			if ws[i].State != engine.StateRunning || !(strings.HasPrefix(native, s.ID) || strings.HasPrefix(s.ID, native)) {
				continue
			}
			cpu, cpuErr := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(s.CPUPerc), "%"), 64)
			if cpuErr == nil {
				ws[i].CPUPercent = cpu
			}
			used, _, _ := strings.Cut(s.MemUsage, "/")
			mem, memErr := parseSize(used)
			if memErr == nil {
				ws[i].MemBytes = mem
			}
			// Stats count as measured only when both figures are known.
			ws[i].HasStats = cpuErr == nil && memErr == nil
			break
		}
	}
}

func (c *Containers) Start(ctx context.Context, id string) error {
	_, err := c.run(ctx, "start", id)
	return err
}

func (c *Containers) Stop(ctx context.Context, id string) error {
	_, err := c.run(ctx, "stop", id)
	return err
}

func (c *Containers) Restart(ctx context.Context, id string) error {
	_, err := c.run(ctx, "restart", id)
	return err
}

func (c *Containers) Remove(ctx context.Context, id string) error {
	_, err := c.run(ctx, "rm", "-f", id)
	return err
}

func (c *Containers) Logs(ctx context.Context, id string, tail int) ([]byte, error) {
	// docker logs replays the container's stderr onto its own stderr, so
	// both streams are needed.
	args := []string{"logs", "--tail", strconv.Itoa(tail), "--timestamps", id}
	out, err := c.R.RunCombined(ctx, c.bin(), c.dockerArgs(args...)...)
	if err != nil {
		return out, fmt.Errorf("docker %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

func splitLines(b []byte) [][]byte {
	var out [][]byte
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, []byte(l))
		}
	}
	return out
}

// createdByTool reports whether MacHarbor created the container.
func createdByTool(labels map[string]string) bool {
	return labels["macharbor.managed"] == "true"
}

func parseLabels(s string) map[string]string {
	m := map[string]string{}
	for _, kv := range strings.Split(s, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[strings.TrimSpace(k)] = v
		}
	}
	return m
}

func mapState(s string) engine.State {
	switch s {
	case "running":
		return engine.StateRunning
	case "restarting":
		return engine.StateStarting
	case "paused":
		return engine.StatePaused
	case "exited", "created", "dead":
		return engine.StateStopped
	}
	return engine.StateUnknown
}

var units = map[string]float64{
	"B": 1, "kB": 1e3, "MB": 1e6, "GB": 1e9,
	"KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30,
}

// parseSize parses docker sizes like "12.5MiB" or "3.2MB".
func parseSize(s string) (uint64, error) {
	s = strings.TrimSpace(s)
	i := strings.IndexFunc(s, func(r rune) bool { return (r < '0' || r > '9') && r != '.' })
	if i <= 0 {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	n, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	mult, ok := units[s[i:]]
	if !ok {
		return 0, fmt.Errorf("unknown unit in %q", s)
	}
	return uint64(n*mult + 0.5), nil
}
