package tart

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

var (
	vmRefRe      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	createNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	bridgeIfRe   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,31}$`)
)

const (
	nameRule        = "lowercase letters, digits, '-' and '_', at most 63 characters, must start with a letter or digit"
	ipLookupTimeout = 2 * time.Second
	ipCacheTTL      = 10 * time.Second
	ipMissTTL       = 3 * time.Second
	osLookupTimeout = 1500 * time.Millisecond
	osMissTTL       = 30 * time.Second
	vncDialTimeout  = 1 * time.Second
)

var (
	_ engine.Provider    = (*Provider)(nil)
	_ engine.VMCreator   = (*Provider)(nil)
	_ engine.Detailer    = (*Provider)(nil)
	_ engine.Consoler    = (*Provider)(nil)
	_ engine.Displayer   = (*Provider)(nil)
	_ engine.AutoStarter = (*Provider)(nil)
)

type ipCacheEntry struct {
	ip string
	at time.Time
}

type osCacheEntry struct {
	os string
	at time.Time
}

// Provider implements MacHarbor's engine interfaces backed by the Tart CLI
// and detached `tart run` processes.
type Provider struct {
	cli              *CLI
	runner           *detachedRunner
	meta             *metaStore
	bridgeInterfaces func() []string
	stopGrace        time.Duration // how long a guest may take to shut down

	mu      sync.Mutex
	ipCache map[string]ipCacheEntry
	osCache map[string]osCacheEntry
}

// New constructs a Tart Provider storing detached runtime state and metadata
// beneath dataDir.
func New(r execx.Runner, tartBin, dataDir string) *Provider {
	if tartBin == "" {
		tartBin = "tart"
	}
	return &Provider{
		cli:              &CLI{R: r, Bin: tartBin},
		runner:           newDetachedRunner(tartBin, filepath.Join(dataDir, "tart-runs")),
		meta:             newMetaStore(filepath.Join(dataDir, "tart-meta")),
		bridgeInterfaces: detectBridgeInterfaces,
		stopGrace:        defaultStopGrace,
		ipCache:          map[string]ipCacheEntry{},
		osCache:          map[string]osCacheEntry{},
	}
}

func (p *Provider) Name() string { return EngineName }

// Status reports whether the Tart CLI is installed and callable.
func (p *Provider) Status(ctx context.Context) engine.EngineStatus {
	st := engine.EngineStatus{Engine: EngineName}
	_, err := p.cli.Version(ctx)
	if ctx.Err() != nil {
		st.Reason = "Timed out waiting for Tart"
		return st
	}
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			st.Reason = "Tart is not installed (brew install openai/tools/tart)"
			return st
		}
		st.Reason = "Tart is unavailable"
		return st
	}
	st.Available = true
	return st
}

// route splits a full Tart workload ID ("tart/vm/<name>") into its VM name.
func route(id string) (string, error) {
	parts := strings.SplitN(id, "/", 3)
	if len(parts) != 3 || parts[0] != EngineName || engine.Kind(parts[1]) != engine.KindVM || !vmRefRe.MatchString(parts[2]) {
		return "", fmt.Errorf("%w: %q", engine.ErrNotFound, id)
	}
	return parts[2], nil
}

// List returns all local Tart VMs with bounded, cached IP lookups and display status.
func (p *Provider) List(ctx context.Context) ([]engine.Workload, error) {
	recs, err := p.cli.List(ctx)
	if err != nil {
		return nil, err
	}
	ws := make([]engine.Workload, len(recs))
	type ipJob struct {
		idx  int
		name string
		arp  bool
	}
	type osJob struct {
		idx  int
		name string
	}
	var ipJobs []ipJob
	var osJobs []osJob

	for i, rec := range recs {
		meta, _, metaErr := p.meta.load(rec.Name)
		if metaErr != nil {
			slog.Warn("load tart metadata", "vm", rec.Name, "err", metaErr)
		}
		state := mapVMState(rec)
		osName := rec.OS
		if osName == "" {
			osName = meta.OS
		}
		if osName == "" {
			if cached, ok := p.lookupCachedOS(rec.Name); ok {
				osName = cached
			} else {
				osJobs = append(osJobs, osJob{idx: i, name: rec.Name})
			}
		} else {
			p.setCachedOS(rec.Name, osName)
		}

		hasDisplay := false
		if state == engine.StateRunning {
			hasDisplay = p.runner.hasLiveDisplay(rec.Name)
			if ip, ok := p.cachedIP(rec.Name); ok {
				ws[i].IP = ip
			} else {
				arp := meta.Network == "bridged"
				if !arp {
					if st, ok, _ := p.runner.loadState(rec.Name); ok && st.Network == "bridged" {
						arp = true
					}
				}
				ipJobs = append(ipJobs, ipJob{idx: i, name: rec.Name, arp: arp})
			}
		} else {
			// Clean up dead run state for stopped VMs and drop stale IP cache.
			if st, ok, _ := p.runner.loadState(rec.Name); ok && !pidAlive(st.PID) {
				_ = p.runner.removeState(rec.Name)
			}
			p.clearCachedIP(rec.Name)
		}

		ws[i].ID = EngineName + "/" + string(engine.KindVM) + "/" + rec.Name
		ws[i].Name = rec.Name
		ws[i].Kind = engine.KindVM
		ws[i].Engine = EngineName
		ws[i].State = state
		ws[i].Image = meta.Source
		ws[i].Ports = []string{}
		ws[i].CreatedByTool = meta.CreatedByTool
		ws[i].AutoStart = meta.AutoStart
		ws[i].OS = osName
		ws[i].HasDisplay = hasDisplay
	}

	if len(ipJobs) > 0 || len(osJobs) > 0 {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 4)
		for _, job := range ipJobs {
			wg.Add(1)
			go func(j ipJob) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				ipCtx, cancel := context.WithTimeout(ctx, ipLookupTimeout)
				defer cancel()
				ip, err := p.cli.IP(ipCtx, j.name, j.arp)
				if err != nil {
					if ctx.Err() == nil {
						p.setCachedIP(j.name, "")
					}
					return
				}
				p.setCachedIP(j.name, ip)
				ws[j.idx].IP = ip
			}(job)
		}
		for _, job := range osJobs {
			wg.Add(1)
			go func(j osJob) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				osCtx, cancel := context.WithTimeout(ctx, osLookupTimeout)
				defer cancel()
				rec, err := p.cli.Get(osCtx, j.name)
				if err != nil {
					if ctx.Err() == nil {
						p.setCachedOS(j.name, "")
					}
					return
				}
				p.setCachedOS(j.name, rec.OS)
				ws[j.idx].OS = rec.OS
			}(job)
		}
		wg.Wait()
	}

	return ws, nil
}

func mapVMState(rec VMRecord) engine.State {
	if rec.Running || strings.EqualFold(rec.State, "running") {
		return engine.StateRunning
	}
	switch strings.ToLower(strings.TrimSpace(rec.State)) {
	case "stopped", "":
		return engine.StateStopped
	case "starting":
		return engine.StateStarting
	case "paused", "suspended":
		return engine.StatePaused
	default:
		return engine.StateUnknown
	}
}

func (p *Provider) cachedIP(name string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.ipCache[name]
	if !ok {
		return "", false
	}
	ttl := ipCacheTTL
	if e.ip == "" {
		ttl = ipMissTTL
	}
	if time.Since(e.at) > ttl {
		return "", false
	}
	return e.ip, true
}

func (p *Provider) setCachedIP(name, ip string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ipCache[name] = ipCacheEntry{ip: ip, at: time.Now()}
}

func (p *Provider) clearCachedIP(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.ipCache, name)
}

func (p *Provider) lookupCachedOS(name string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.osCache[name]
	if !ok {
		return "", false
	}
	if e.os == "" && time.Since(e.at) > osMissTTL {
		return "", false
	}
	return e.os, true
}

func (p *Provider) cachedOS(name string) string {
	osName, _ := p.lookupCachedOS(name)
	return osName
}

func (p *Provider) setCachedOS(name, osName string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.osCache[name] = osCacheEntry{os: osName, at: time.Now()}
}

// Start launches a Tart VM detached with headless loopback VNC enabled.
func (p *Provider) Start(ctx context.Context, id string) error {
	name, err := route(id)
	if err != nil {
		return err
	}
	// Nobody holds the VM: a saved PID belongs to another program by now.
	if _, running, err := p.ownPID(name); err == nil && !running {
		p.runner.forgetDead(name)
	}
	if p.runner.isRunningOrStarting(name) {
		return engine.Conflict("VM is already running")
	}
	if rec, err := p.cli.Get(ctx, name); err == nil && rec.Running {
		return engine.Conflict("VM is already running")
	}
	meta, _, _ := p.meta.load(name)
	_, err = p.runner.Start(ctx, name, runOpts{
		Network:  meta.Network,
		BridgeIf: meta.BridgeIf,
	})
	if err == nil {
		p.clearCachedIP(name)
	}
	return err
}

// Stop shuts a VM down, and cuts its power when the guest does not follow in
// time or cannot be asked.
func (p *Provider) Stop(ctx context.Context, id string) error {
	name, err := route(id)
	if err != nil {
		return err
	}
	if _, running, err := p.ownPID(name); err == nil && running {
		if err := p.ShutDown(ctx, id, p.stopGrace); err == nil || ctx.Err() != nil {
			return err
		}
	}
	if err := p.cli.Stop(ctx, name); err != nil {
		return err
	}
	p.markStopped(name)
	return nil
}

// Restart stops a running Tart VM (if running) and starts it detached again.
func (p *Provider) Restart(ctx context.Context, id string) error {
	name, err := route(id)
	if err != nil {
		return err
	}
	rec, err := p.cli.Get(ctx, name)
	if err != nil {
		return err
	}
	if rec.Running {
		st, hasState, _ := p.runner.loadState(name)
		if err := p.Stop(ctx, id); err != nil {
			return err
		}
		if hasState && st.PID > 0 {
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) && pidAlive(st.PID) {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(50 * time.Millisecond):
				}
			}
		}
	}
	return p.Start(ctx, id)
}

// Remove deletes a local Tart VM along with its runtime state, log, and metadata.
func (p *Provider) Remove(ctx context.Context, id string) error {
	name, err := route(id)
	if err != nil {
		return err
	}
	if st, ok, _ := p.runner.loadState(name); ok && pidAlive(st.PID) {
		_ = p.cli.Stop(ctx, name)
	}
	if err := p.cli.Delete(ctx, name); err != nil {
		return err
	}
	_ = p.runner.removeAll(name)
	_ = p.meta.delete(name)
	p.clearCachedIP(name)
	p.mu.Lock()
	delete(p.osCache, name)
	p.mu.Unlock()
	return nil
}

// Logs reads the last tail lines from <dataDir>/tart-runs/<name>.log with any
// VNC credentials redacted. Returns ErrUnsupported when no log file exists.
func (p *Provider) Logs(_ context.Context, id string, tail int) ([]byte, error) {
	name, err := route(id)
	if err != nil {
		return nil, err
	}
	return p.runner.readLogsTail(name, tail)
}

// Details implements engine.Detailer for Tart VMs.
func (p *Provider) Details(ctx context.Context, ids []string) (engine.Details, error) {
	if len(ids) == 0 {
		return engine.Details{}, engine.ErrNotFound
	}
	d := engine.Details{Folders: []string{}}
	for _, id := range ids {
		name, err := route(id)
		if err != nil {
			return engine.Details{}, err
		}
		rec, err := p.cli.Get(ctx, name)
		if err != nil {
			return engine.Details{}, err
		}
		if rec.OS != "" {
			p.setCachedOS(name, rec.OS)
		}
		if meta, ok, _ := p.meta.load(name); ok && !meta.CreatedAt.IsZero() {
			if d.Created.IsZero() || meta.CreatedAt.Before(d.Created) {
				d.Created = meta.CreatedAt
			}
		}
		if rec.Running {
			if st, ok, _ := p.runner.loadState(name); ok && !st.StartedAt.IsZero() {
				if st.StartedAt.After(d.StartedAt) {
					d.StartedAt = st.StartedAt
				}
			}
		}
	}
	return d, nil
}

// Display implements engine.Displayer. It verifies a live runner PID, active
// Tart running state, and a responding loopback TCP port before returning the
// DisplaySpec, cleaning up stale run state if any check fails.
func (p *Provider) Display(ctx context.Context, id string) (engine.DisplaySpec, error) {
	name, err := route(id)
	if err != nil {
		return engine.DisplaySpec{}, err
	}
	st, ok, err := p.runner.loadState(name)
	if err != nil {
		_ = p.runner.removeState(name)
		return engine.DisplaySpec{}, engine.ErrNotFound
	}
	if !ok {
		return engine.DisplaySpec{}, engine.ErrUnsupported
	}
	if !isLoopbackAddr(st.VNCAddr) || st.VNCPassword == "" || !pidAlive(st.PID) {
		_ = p.runner.removeState(name)
		return engine.DisplaySpec{}, engine.ErrNotFound
	}

	rec, err := p.cli.Get(ctx, name)
	if err != nil {
		if ctx.Err() != nil {
			return engine.DisplaySpec{}, ctx.Err()
		}
		_ = p.runner.removeState(name)
		return engine.DisplaySpec{}, engine.ErrNotFound
	}
	if !rec.Running {
		_ = p.runner.removeState(name)
		return engine.DisplaySpec{}, engine.ErrNotFound
	}

	dialCtx, cancel := context.WithTimeout(ctx, vncDialTimeout)
	defer cancel()
	conn, err := (&net.Dialer{Timeout: vncDialTimeout}).DialContext(dialCtx, "tcp", st.VNCAddr)
	if err != nil {
		if ctx.Err() != nil {
			return engine.DisplaySpec{}, ctx.Err()
		}
		_ = p.runner.removeState(name)
		return engine.DisplaySpec{}, engine.ErrNotFound
	}
	_ = conn.Close()

	return engine.DisplaySpec{
		Addr:     st.VNCAddr,
		Password: st.VNCPassword,
	}, nil
}

func tartPresets() []engine.VMPreset {
	return []engine.VMPreset{
		{
			ID:              "ubuntu",
			Label:           "Ubuntu",
			OS:              "linux",
			Source:          "ghcr.io/cirruslabs/ubuntu:latest",
			DefaultCPU:      2,
			DefaultMemoryMB: 4096,
			DefaultDiskGB:   20,
		},
		{
			ID:              "debian",
			Label:           "Debian",
			OS:              "linux",
			Source:          "ghcr.io/cirruslabs/debian:latest",
			DefaultCPU:      2,
			DefaultMemoryMB: 4096,
			DefaultDiskGB:   20,
		},
		{
			ID:              "fedora",
			Label:           "Fedora",
			OS:              "linux",
			Source:          "ghcr.io/cirruslabs/fedora:latest",
			DefaultCPU:      2,
			DefaultMemoryMB: 4096,
			DefaultDiskGB:   20,
		},
		{
			ID:              "macos-sequoia",
			Label:           "macOS Sequoia",
			OS:              "darwin",
			Source:          "ghcr.io/cirruslabs/macos-sequoia-base:latest",
			DefaultCPU:      4,
			DefaultMemoryMB: 8192,
			DefaultDiskGB:   50,
		},
		{
			ID:              "macos-tahoe",
			Label:           "macOS Tahoe",
			OS:              "darwin",
			Source:          "ghcr.io/cirruslabs/macos-tahoe-base:latest",
			DefaultCPU:      4,
			DefaultMemoryMB: 8192,
			DefaultDiskGB:   50,
		},
	}
}

func findPreset(id string) (engine.VMPreset, bool) {
	for _, pr := range tartPresets() {
		if pr.ID == id {
			return pr, true
		}
	}
	return engine.VMPreset{}, false
}

// VMInfo implements engine.VMCreator.
func (p *Provider) VMInfo(ctx context.Context) engine.VMEngineInfo {
	st := p.Status(ctx)
	ifaces := p.bridgeInterfaces()
	info := engine.VMEngineInfo{
		Engine:           EngineName,
		Label:            "Tart",
		Available:        st.Available,
		Reason:           st.Reason,
		Presets:          tartPresets(),
		AllowCustom:      true,
		SupportsBridge:   len(ifaces) > 0,
		BridgeInterfaces: ifaces,
	}
	if len(ifaces) == 0 {
		info.BridgeReason = "No active host network interfaces found for bridging"
	}
	return info
}

// CreateVM implements engine.VMCreator with validation, progress reporting,
// metadata persistence, optional start, and cleanup rollback on error/cancel.
func (p *Provider) CreateVM(ctx context.Context, spec engine.VMSpec, onProgress func(stage string, pct int)) (string, error) {
	if spec.Engine != "" && spec.Engine != EngineName {
		return "", engine.Invalid(fmt.Sprintf("unsupported engine %q for Tart provider", spec.Engine))
	}
	if !createNameRe.MatchString(spec.Name) {
		return "", engine.Invalid(fmt.Sprintf("invalid VM name (%s)", nameRule))
	}

	source := spec.Source
	cpu := spec.CPU
	memMB := spec.MemoryMB
	diskGB := spec.DiskGB
	osName := ""

	if spec.Preset != "" {
		pr, ok := findPreset(spec.Preset)
		if !ok {
			return "", engine.Invalid(fmt.Sprintf("unknown preset %q", spec.Preset))
		}
		if source == "" {
			source = pr.Source
		}
		if cpu == 0 {
			cpu = pr.DefaultCPU
		}
		if memMB == 0 {
			memMB = pr.DefaultMemoryMB
		}
		if diskGB == 0 {
			diskGB = pr.DefaultDiskGB
		}
		osName = pr.OS
	}

	if source == "" {
		return "", engine.Invalid("OCI image source is required")
	}
	if strings.HasPrefix(source, "-") || strings.ContainsFunc(source, unicode.IsSpace) || strings.ContainsRune(source, '\x00') {
		return "", engine.Invalid("invalid OCI image source (no whitespace, must not start with '-')")
	}
	if cpu < 1 || cpu > 64 {
		return "", engine.Invalid("CPU must be between 1 and 64")
	}
	if memMB < 512 || memMB > 524288 {
		return "", engine.Invalid("memory must be between 512 MB and 524288 MB")
	}
	if diskGB < 1 || diskGB > 4096 {
		return "", engine.Invalid("disk size must be between 1 GB and 4096 GB")
	}

	network := spec.Network
	if network == "" {
		network = "nat"
	}
	bridgeIf := ""
	switch network {
	case "nat":
	case "bridged":
		if !bridgeIfRe.MatchString(spec.BridgeIf) {
			return "", engine.Invalid("invalid bridge interface")
		}
		ifaces := p.bridgeInterfaces()
		if !slices.Contains(ifaces, spec.BridgeIf) {
			return "", engine.Invalid(fmt.Sprintf("bridge interface %q is not available", spec.BridgeIf))
		}
		bridgeIf = spec.BridgeIf
	default:
		return "", engine.Invalid("network must be 'nat' or 'bridged'")
	}

	if osName == "" && strings.Contains(strings.ToLower(source), "macos") {
		osName = "darwin"
	}

	report := func(stage string, pct int) {
		if onProgress != nil {
			onProgress(stage, pct)
		}
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}

	report("cloning", 10)
	if err := p.cli.Clone(ctx, source, spec.Name); err != nil {
		if ctx.Err() != nil {
			p.rollbackCreate(ctx, spec.Name)
		}
		return "", err
	}

	if err := ctx.Err(); err != nil {
		p.rollbackCreate(ctx, spec.Name)
		return "", err
	}

	report("configuring", 70)
	if err := p.cli.Set(ctx, spec.Name, cpu, memMB, diskGB); err != nil {
		p.rollbackCreate(ctx, spec.Name)
		return "", err
	}

	if err := ctx.Err(); err != nil {
		p.rollbackCreate(ctx, spec.Name)
		return "", err
	}

	meta := vmMeta{
		Name:          spec.Name,
		Source:        source,
		Preset:        spec.Preset,
		OS:            osName,
		Network:       network,
		BridgeIf:      bridgeIf,
		AutoStart:     spec.AutoStart,
		CreatedByTool: true,
		CreatedAt:     time.Now().UTC(),
	}
	if err := p.meta.save(meta); err != nil {
		p.rollbackCreate(ctx, spec.Name)
		return "", err
	}
	if osName != "" {
		p.setCachedOS(spec.Name, osName)
	}

	id := EngineName + "/" + string(engine.KindVM) + "/" + spec.Name
	if spec.StartAfterCreate {
		if err := ctx.Err(); err != nil {
			p.rollbackCreate(ctx, spec.Name)
			return "", err
		}
		report("starting", 85)
		if err := p.Start(ctx, id); err != nil {
			p.rollbackCreate(ctx, spec.Name)
			return "", err
		}
	}

	report("ready", 100)
	return id, nil
}

func (p *Provider) rollbackCreate(ctx context.Context, name string) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if st, ok, _ := p.runner.loadState(name); ok && pidAlive(st.PID) {
		_ = p.cli.Stop(rctx, name)
	}
	if err := p.cli.Delete(rctx, name); err != nil {
		slog.Warn("tart create rollback delete failed", "vm", name, "err", err)
	}
	_ = p.runner.removeAll(name)
	_ = p.meta.delete(name)
	p.clearCachedIP(name)
}

// detectBridgeInterfaces returns active Ethernet/Wi-Fi host interfaces (`en*`)
// suitable for Tart bridged networking.
func detectBridgeInterfaces() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var withAddr []string
	var fallback []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 ||
			iface.Flags&net.FlagLoopback != 0 ||
			iface.Flags&net.FlagPointToPoint != 0 ||
			len(iface.HardwareAddr) == 0 ||
			!strings.HasPrefix(iface.Name, "en") {
			continue
		}
		fallback = append(fallback, iface.Name)
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip != nil && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() {
				withAddr = append(withAddr, iface.Name)
				break
			}
		}
	}
	res := withAddr
	if len(res) == 0 {
		res = fallback
	}
	sort.Strings(res)
	return res
}
