package qemu

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

var _ engine.VMArchiver = (*Provider)(nil)

const configFile = "vm.json"

var archiveFiles = []string{configFile, "efivars.fd", diskName}

var (
	errBadBackup = engine.Conflict("The backup is damaged: the settings of the VM cannot be used.")
	bridgeIfRe   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,31}$`)
)

// VMFolders implements engine.VMArchiver. List leaves out names with a dot.
func (p *Provider) VMFolders(name string) (live, staging string, err error) {
	if !nameRe.MatchString(name) {
		return "", "", engine.Invalid("invalid VM name (" + nameRule + ")")
	}
	return p.store.Dir(name), filepath.Join(p.store.Dir(".restore"), name), nil
}

// Archive implements engine.VMArchiver.
func (p *Provider) Archive(ctx context.Context, id string) (engine.VMArchive, error) {
	cfg, err := p.load(id)
	if err != nil {
		return engine.VMArchive{}, err
	}
	if p.runner.Status(ctx, cfg.Name) == engine.StatePaused { // it cannot shut down
		return engine.VMArchive{}, engine.Conflict("This VM is paused. Resume it or shut it down, and try again.")
	}
	a := engine.VMArchive{Dir: p.store.Dir(cfg.Name), Files: archiveFiles}
	if cfg.ISOPath != "" {
		a.Skipped = []string{cfg.ISOPath}
	}
	return a, nil
}

// ShutDown implements engine.VMArchiver.
func (p *Provider) ShutDown(ctx context.Context, id string, limit time.Duration) error {
	cfg, err := p.load(id)
	if err != nil {
		return err
	}
	return p.runner.ShutDown(ctx, cfg.Name, limit)
}

// PrepareVM implements engine.VMArchiver. All settings are in the folder.
func (p *Provider) PrepareVM(ctx context.Context, dir, name string, _ []byte, copied bool) (func() error, []string, error) {
	env, err := p.env()
	if err != nil {
		return nil, nil, engine.Conflict(err.Error())
	}
	if err := engine.CheckVMFiles(dir, archiveFiles); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(dir, configFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var cfg VMConfig
	if json.Unmarshal(raw, &cfg) != nil {
		return nil, nil, errBadBackup
	}
	cfg.Name = name
	mac, err := net.ParseMAC(cfg.MACAddr)
	if err != nil || len(mac) != 6 || cfg.validate() != nil {
		return nil, nil, errBadBackup
	}
	switch {
	case cfg.Network == "nat":
	case cfg.Network == "bridged" && bridgeIfRe.MatchString(cfg.BridgeIf): // it may be there again later
	default:
		return nil, nil, errBadBackup
	}
	if _, err := checkImage(ctx, env, filepath.Join(dir, diskName), "qcow2"); err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		detail := err.Error()
		if ie, ok := err.(*engine.InvalidError); ok {
			detail = ie.Detail
		}
		return nil, nil, engine.Conflict("The backup is damaged: " + detail)
	}
	var notes []string
	if cfg.ISOPath != "" {
		file := filepath.Base(cfg.ISOPath)
		if cfg.ISOPath, err = p.isos.Path(file); err != nil {
			notes = append(notes, "The installer disc "+file+" is no longer on this Mac and was taken out.")
		}
	}
	if copied {
		cfg.MACAddr, cfg.AutoStart = newMAC(), false
	}
	if raw, err = json.MarshalIndent(cfg, "", "  "); err != nil {
		return nil, nil, err
	}
	return func() error { return nil }, notes, os.WriteFile(path, append(raw, '\n'), 0o600)
}
