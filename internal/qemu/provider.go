package qemu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hundajejlols/macharbor/internal/config"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

// EngineName is the prefix of this provider's workload IDs.
const EngineName = "qemu"

const (
	diskName    = "disk.qcow2"
	arpTTL      = 5 * time.Second
	maxLogBytes = 4 << 20
	bridgeHint  = "Bridged needs socket_vmnet running in bridged mode, see the FAQ"
)

var (
	_ engine.Provider    = (*Provider)(nil)
	_ engine.VMCreator   = (*Provider)(nil)
	_ engine.ISOLibrary  = (*Provider)(nil)
	_ engine.ISOEjector  = (*Provider)(nil)
	_ engine.AutoStarter = (*Provider)(nil)
	_ engine.Detailer    = (*Provider)(nil)
	_ engine.Consoler    = (*Provider)(nil)
	_ engine.Displayer   = (*Provider)(nil)
)

// Provider runs full VMs with QEMU.
type Provider struct {
	exec   execx.Runner
	env    func() (Env, error)
	store  *Store
	runner *Runner
	isos   *ISOStore

	mu    sync.Mutex // guards the ARP cache
	arp   []byte
	arpAt time.Time
	// probe makes the Mac learn the addresses on the network of an interface.
	probe    func(iface string)
	probedAt map[string]time.Time

	isoMu sync.Mutex // an ISO cannot be deleted while a VM is being created from it
}

// New returns a provider that keeps its VMs below cfg.DataDir.
func New(r execx.Runner, cfg config.Config) *Provider {
	env := func() (Env, error) { return DetectEnv(cfg) }
	store := NewStore(cfg.DataDir)
	return &Provider{
		exec:     r,
		env:      env,
		store:    store,
		runner:   NewRunner(store, env),
		isos:     NewISOStore(cfg.DataDir),
		probe:    probeNetwork,
		probedAt: map[string]time.Time{},
	}
}

func (p *Provider) Name() string { return EngineName }

// Status reports whether QEMU is installed.
func (p *Provider) Status(context.Context) engine.EngineStatus {
	if _, err := p.env(); err != nil {
		return engine.EngineStatus{Engine: EngineName, Reason: err.Error()}
	}
	return engine.EngineStatus{Engine: EngineName, Available: true}
}

func workloadID(name string) string {
	return EngineName + "/" + string(engine.KindVM) + "/" + name
}

// load returns the VM behind a workload ID.
func (p *Provider) load(id string) (VMConfig, error) {
	name, ok := strings.CutPrefix(id, workloadID(""))
	if !ok || !p.finished(name) {
		return VMConfig{}, fmt.Errorf("%w: %q", engine.ErrNotFound, id)
	}
	return p.store.Load(name)
}

// finished tells a VM from one that is still being created: the disk comes last.
func (p *Provider) finished(name string) bool {
	return nameRe.MatchString(name) && isFile(filepath.Join(p.store.Dir(name), diskName))
}

// List returns all VMs.
func (p *Provider) List(ctx context.Context) ([]engine.Workload, error) {
	vms, err := p.store.List()
	if err != nil {
		return nil, err
	}
	out := []engine.Workload{}
	for _, c := range vms {
		if !p.finished(c.Name) {
			continue
		}
		w := engine.Workload{
			ID:            workloadID(c.Name),
			Name:          c.Name,
			Kind:          engine.KindVM,
			Engine:        EngineName,
			State:         p.runner.Status(ctx, c.Name),
			Image:         c.Source,
			Ports:         []string{},
			CreatedByTool: true,
			OS:            c.OS,
			AutoStart:     c.AutoStart,
		}
		if c.ISOPath != "" {
			w.ISO = filepath.Base(c.ISOPath)
		}
		if w.State == engine.StateRunning || w.State == engine.StatePaused {
			w.HasDisplay = true
			if c.Network == "bridged" {
				if w.IP = parseARP(p.arpTable(ctx), c.MACAddr); w.IP == "" {
					p.findAddresses(c.BridgeIf)
				}
			}
		}
		out = append(out, w)
	}
	return out, nil
}

// arpTable returns the Mac's table of LAN neighbours, a few seconds old at most.
func (p *Provider) arpTable(ctx context.Context) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Since(p.arpAt) > arpTTL {
		out, err := p.exec.Run(ctx, "/usr/sbin/arp", "-an")
		if err != nil {
			return nil
		}
		p.arp, p.arpAt = out, time.Now()
	}
	return p.arp
}

// findAddresses probes a network in the background, now and then.
func (p *Provider) findAddresses(iface string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Since(p.probedAt[iface]) < probeEvery {
		return
	}
	p.probedAt[iface] = time.Now()
	go p.probe(iface)
}

var arpRe = regexp.MustCompile(`\(([0-9.]+)\) at ([0-9a-fA-F:]+) `)

// parseARP finds the address of a MAC in `arp -an` output, which leaves out
// leading zeros.
func parseARP(out []byte, mac string) string {
	want, err := net.ParseMAC(mac)
	if err != nil {
		return ""
	}
	for _, m := range arpRe.FindAllSubmatch(append(out[:len(out):len(out)], ' '), -1) {
		parts := strings.Split(string(m[2]), ":")
		for i, s := range parts {
			if len(s) == 1 {
				parts[i] = "0" + s
			}
		}
		if got, err := net.ParseMAC(strings.Join(parts, ":")); err == nil && bytes.Equal(got, want) {
			return string(m[1])
		}
	}
	return ""
}

// Start boots a VM.
func (p *Provider) Start(ctx context.Context, id string) error {
	cfg, err := p.load(id)
	if err != nil {
		return err
	}
	_, err = p.runner.Start(ctx, cfg)
	return err
}

// Stop shuts a VM down.
func (p *Provider) Stop(ctx context.Context, id string) error {
	cfg, err := p.load(id)
	if err != nil {
		return err
	}
	return p.runner.Stop(ctx, cfg.Name)
}

// Restart shuts a VM down and boots it again.
func (p *Provider) Restart(ctx context.Context, id string) error {
	cfg, err := p.load(id)
	if err != nil {
		return err
	}
	return p.runner.Restart(ctx, cfg)
}

// Remove deletes a VM with its disk; a running one is switched off first.
func (p *Provider) Remove(ctx context.Context, id string) error {
	cfg, err := p.load(id)
	if err != nil {
		return err
	}
	if err := p.runner.Kill(ctx, cfg.Name); err != nil {
		return err
	}
	return p.store.Delete(cfg.Name)
}

// Logs returns the end of QEMU's own output.
func (p *Provider) Logs(_ context.Context, id string, tail int) ([]byte, error) {
	cfg, err := p.load(id)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(filepath.Join(p.store.Dir(cfg.Name), "qemu.log"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > maxLogBytes {
		_, _ = f.Seek(-maxLogBytes, io.SeekEnd)
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	lines := bytes.SplitAfter(b, []byte("\n"))
	if n := len(lines); len(lines[n-1]) == 0 {
		lines = lines[:n-1]
	}
	if tail > 0 && len(lines) > tail {
		lines = lines[len(lines)-tail:]
	}
	return bytes.Join(lines, nil), nil
}

// Details implements engine.Detailer.
func (p *Provider) Details(_ context.Context, ids []string) (engine.Details, error) {
	if len(ids) == 0 {
		return engine.Details{}, engine.ErrNotFound
	}
	d := engine.Details{Folders: []string{}}
	for _, id := range ids {
		cfg, err := p.load(id)
		if err != nil {
			return engine.Details{}, err
		}
		if !cfg.CreatedAt.IsZero() && (d.Created.IsZero() || cfg.CreatedAt.Before(d.Created)) {
			d.Created = cfg.CreatedAt
		}
		if st, err := p.store.loadRun(cfg.Name); err == nil && p.runner.alive(cfg.Name) && st.StartedAt.After(d.StartedAt) {
			d.StartedAt = st.StartedAt
		}
	}
	return d, nil
}

// Console returns the serial console of a VM.
func (p *Provider) Console(id string) (engine.ConsoleSpec, error) {
	cfg, err := p.load(id)
	if err != nil {
		return engine.ConsoleSpec{}, err
	}
	_, serial := p.store.Sockets(cfg.Name)
	return engine.ConsoleSpec{DialUnix: serial}, nil
}

// Display returns the VNC endpoint of a running VM.
func (p *Provider) Display(ctx context.Context, id string) (engine.DisplaySpec, error) {
	cfg, err := p.load(id)
	if err != nil {
		return engine.DisplaySpec{}, err
	}
	return p.runner.Display(ctx, cfg.Name)
}

// EjectISO removes the installer disc from a VM for good.
func (p *Provider) EjectISO(ctx context.Context, id string) error {
	cfg, err := p.load(id)
	if err != nil {
		return err
	}
	return p.runner.Eject(ctx, cfg.Name)
}

// ISOs lists the library of installers and disk images.
func (p *Provider) ISOs() ([]engine.ISOInfo, error) { return p.isos.List() }

// SaveISO adds an upload to the library; size is -1 when unknown.
func (p *Provider) SaveISO(name string, r io.Reader, size int64) (engine.ISOInfo, error) {
	return p.isos.Save(name, r, size)
}

// DeleteISO removes a file that no VM uses from the library.
func (p *Provider) DeleteISO(name string) error {
	if !p.isoMu.TryLock() {
		return engine.Conflict("a VM is being created, try again when it is ready")
	}
	defer p.isoMu.Unlock()
	path, err := p.isos.Path(name)
	if err != nil {
		return err
	}
	vms, err := p.store.List()
	if err != nil {
		return err
	}
	for _, c := range vms {
		if c.ISOPath == path {
			return engine.Conflict("the file is attached to the VM " + c.Name + ", eject it first")
		}
	}
	return p.isos.Delete(name)
}

// CleanUp removes what was left when the server ended during an upload or the
// creation of a VM. Call it once, before the server takes requests.
func (p *Provider) CleanUp() {
	p.isos.cleanUp()
	vms, err := p.store.List()
	if err != nil {
		slog.Warn("list QEMU VMs", "err", err)
		return
	}
	for _, c := range vms {
		if !p.finished(c.Name) {
			slog.Info("removing an unfinished VM", "vm", c.Name)
			_ = p.store.Delete(c.Name)
		}
	}
}

// AutoStart boots the VMs that start with the Mac.
func (p *Provider) AutoStart(ctx context.Context, record engine.StartRecorder) {
	vms, err := p.store.List()
	if err != nil {
		slog.Warn("list QEMU VMs", "err", err)
		return
	}
	for _, c := range vms {
		if ctx.Err() != nil {
			return
		}
		if !c.AutoStart || !p.finished(c.Name) || p.runner.alive(c.Name) {
			continue
		}
		start := func() error { _, err := p.runner.Start(ctx, c); return err }
		if err := record(c.Name, start); err != nil {
			slog.Error("start VM automatically", "vm", c.Name, "err", err)
			continue
		}
		slog.Info("VM started automatically", "vm", c.Name)
	}
}

// SetAutoStart chooses whether a VM starts with the Mac.
func (p *Provider) SetAutoStart(_ context.Context, id string, on bool) error {
	cfg, err := p.load(id)
	if err != nil {
		return err
	}
	return p.runner.update(cfg.Name, func(c *VMConfig) { c.AutoStart = on })
}

// VMInfo implements engine.VMCreator.
func (p *Provider) VMInfo(context.Context) engine.VMEngineInfo {
	info := engine.VMEngineInfo{
		Engine:      EngineName,
		Label:       "QEMU",
		Presets:     []engine.VMPreset{},
		AllowCustom: true,
	}
	env, err := p.env()
	if err != nil {
		info.Reason = err.Error()
		return info
	}
	info.Available = true
	info.BridgeInterfaces = env.BridgeInterfaces()
	info.SupportsBridge = len(info.BridgeInterfaces) > 0
	if !info.SupportsBridge {
		info.BridgeReason = bridgeHint
	}
	return info
}

// CreateVM implements engine.VMCreator. A failed or canceled creation leaves
// nothing behind.
func (p *Provider) CreateVM(ctx context.Context, spec engine.VMSpec, onProgress func(stage string, pct int)) (id string, err error) {
	report := func(stage string, pct int) {
		if onProgress != nil {
			onProgress(stage, pct)
		}
	}
	env, err := p.env()
	if err != nil {
		return "", engine.Conflict(err.Error())
	}
	p.isoMu.Lock()
	defer p.isoMu.Unlock()

	cfg := VMConfig{
		Name: spec.Name, Source: spec.ISO, Network: spec.Network,
		CPU: spec.CPU, MemoryMB: spec.MemoryMB, DiskGB: spec.DiskGB,
		AutoStart: spec.AutoStart, CreatedAt: time.Now().UTC(),
	}
	if spec.Login != nil {
		return "", engine.Invalid("the system in the file asks for its own user and password")
	}
	if spec.Preset != "" || spec.Source != "" {
		return "", engine.Invalid("QEMU creates VMs only from uploaded files")
	}
	image, err := p.isos.Path(spec.ISO)
	if err != nil {
		return "", engine.Invalid("choose an uploaded file")
	}
	if err := cfg.validate(); err != nil {
		return "", err
	}
	switch cfg.Network {
	case "":
		cfg.Network = "nat"
	case "nat":
	case "bridged":
		if !slices.Contains(env.BridgeInterfaces(), spec.BridgeIf) {
			return "", engine.Invalid("bridged networking is not available on this interface")
		}
		cfg.BridgeIf = spec.BridgeIf
	default:
		return "", engine.Invalid("network must be 'nat' or 'bridged'")
	}
	installer := strings.HasSuffix(image, ".iso")
	if installer {
		cfg.ISOPath = image
	}

	if err := p.store.Create(&cfg, env.FirmwareVars); err != nil {
		return "", err // the name may belong to another VM: nothing to roll back
	}
	defer func() {
		if err != nil {
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			if kerr := p.runner.Kill(rctx, cfg.Name); kerr != nil {
				slog.Warn("undo VM creation", "vm", cfg.Name, "err", kerr)
				return
			}
			_ = p.store.Delete(cfg.Name)
		}
	}()

	disk := filepath.Join(p.store.Dir(cfg.Name), diskName)
	report("configuring", 20)
	if installer {
		if err := runTool(ctx, nil, env.QEMUImgBin, "create", "-q", "-f", "qcow2", disk, strconv.Itoa(cfg.DiskGB)+"G"); err != nil {
			return "", fmt.Errorf("create the disk: %w", err)
		}
	} else if err := importImage(ctx, env, image, disk, cfg.DiskGB); err != nil {
		return "", err
	}
	id = workloadID(cfg.Name)
	if spec.StartAfterCreate {
		report("starting", 95)
		if _, err := p.runner.Start(ctx, cfg); err != nil {
			return "", err
		}
	}
	report("ready", 100)
	return id, nil
}

// validate checks the name and the sizes.
func (c VMConfig) validate() error {
	switch {
	case !nameRe.MatchString(c.Name):
		return engine.Invalid("invalid VM name (" + nameRule + ")")
	case c.CPU < 1 || c.CPU > 64:
		return engine.Invalid("CPU must be between 1 and 64")
	case c.MemoryMB < 512 || c.MemoryMB > 524288:
		return engine.Invalid("memory must be between 512 MB and 524288 MB")
	case c.DiskGB < 1 || c.DiskGB > 4096:
		return engine.Invalid("disk size must be between 1 GB and 4096 GB")
	}
	return nil
}

// importImage copies a disk image from the library into a new disk.
func importImage(ctx context.Context, env Env, image, disk string, diskGB int) error {
	format := "raw"
	if strings.HasSuffix(image, ".qcow2") {
		format = "qcow2"
	}
	virtual, err := checkImage(ctx, env, image, format)
	if err != nil {
		return err
	}
	size := int64(diskGB) << 30
	if virtual > size {
		return engine.Invalid(fmt.Sprintf("the disk must have at least %d GB for this image", (virtual+1<<30-1)>>30))
	}
	fi, err := os.Stat(image)
	if err != nil {
		return err
	}
	if err := checkFree(disk, fi.Size()); err != nil {
		return err
	}
	tmp := disk + ".partial"
	if err := runTool(ctx, nil, env.QEMUImgBin, "convert", "-f", format, "-O", "qcow2", image, tmp); err != nil {
		return fmt.Errorf("copy the disk image: %w", err)
	}
	if err := runTool(ctx, nil, env.QEMUImgBin, "resize", "-f", "qcow2", tmp, strconv.Itoa(diskGB)+"G"); err != nil {
		return fmt.Errorf("resize the disk: %w", err)
	}
	return os.Rename(tmp, disk)
}

// checkImage returns the size of the disk in an image, and refuses an image
// that uses other files.
func checkImage(ctx context.Context, env Env, image, format string) (int64, error) {
	var out bytes.Buffer
	if err := runTool(ctx, &out, env.QEMUImgBin, "info", "--output=json", "-f", format, image); err != nil {
		return 0, engine.Invalid("the disk image is not readable: " + err.Error())
	}
	var info struct {
		VirtualSize int64  `json:"virtual-size"`
		Backing     string `json:"backing-filename"`
		Specific    struct {
			Data struct {
				File string `json:"data-file"`
			} `json:"data"`
		} `json:"format-specific"`
	}
	if err := json.Unmarshal(out.Bytes(), &info); err != nil {
		return 0, fmt.Errorf("read the disk image: %w", err)
	}
	// Such an image could pull any file of the Mac into the VM.
	if info.Backing != "" || info.Specific.Data.File != "" {
		return 0, engine.Invalid("the disk image depends on another file")
	}
	return info.VirtualSize, nil
}
