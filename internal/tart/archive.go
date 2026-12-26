package tart

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"

	"github.com/hundajejlols/macharbor/internal/engine"
)

var _ engine.VMArchiver = (*Provider)(nil)

const configFile = "config.json"

var archiveFiles = []string{configFile, "nvram.bin", "disk.img"}

var errBadBackup = engine.Conflict("The backup is damaged: the settings of the VM cannot be used.")

// VMFolders implements engine.VMArchiver.
func (p *Provider) VMFolders(name string) (live, staging string, err error) {
	if !vmRefRe.MatchString(name) {
		return "", "", engine.Invalid("invalid VM name")
	}
	home, err := tartHome()
	return filepath.Join(home, "vms", name), filepath.Join(home, "macharbor-restore", name), err
}

// Archive implements engine.VMArchiver.
func (p *Provider) Archive(ctx context.Context, id string) (engine.VMArchive, error) {
	name, err := route(id)
	if err != nil {
		return engine.VMArchive{}, err
	}
	dir, _, err := p.VMFolders(name)
	if err != nil {
		return engine.VMArchive{}, err
	}
	pid, running, err := p.ownPID(name)
	if errors.Is(err, fs.ErrNotExist) {
		return engine.VMArchive{}, engine.ErrNotFound
	}
	if err != nil {
		return engine.VMArchive{}, err
	}
	has := func(file string) bool {
		_, err := os.Lstat(filepath.Join(dir, file))
		return err == nil
	}
	meta, ok, merr := p.meta.load(name)
	switch {
	case meta.Unfinished:
		return engine.VMArchive{}, engine.Conflict("This VM is still being created.")
	case running && pid == 0: // its options are not known, so it could not be started again
		return engine.VMArchive{}, engine.Conflict("This VM was started outside MacHarbor. Shut it down, or start it here, and try again.")
	case !running && has("state.vzvmsave"):
		return engine.VMArchive{}, engine.Conflict("This VM is suspended. Start it or shut it down, and try again.")
	case has("overlay.asif"): // its base is in Tart's cache
		return engine.VMArchive{}, engine.Conflict("This VM uses a layered disk, which MacHarbor cannot back up.")
	}
	if running { // so that nothing is asked to shut down in vain
		if err := p.checkVersion(ctx); err != nil {
			return engine.VMArchive{}, err
		}
	}
	a := engine.VMArchive{Dir: dir, Files: archiveFiles}
	if merr == nil && ok {
		a.Settings, merr = json.Marshal(meta)
	}
	return a, merr
}

// PrepareVM implements engine.VMArchiver.
func (p *Provider) PrepareVM(_ context.Context, dir, name string, settings []byte, copied bool) (func() error, []string, error) {
	if _, _, err := p.VMFolders(name); err != nil {
		return nil, nil, err
	}
	if err := engine.CheckVMFiles(dir, archiveFiles); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(dir, configFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var config map[string]json.RawMessage // keeps what this version of MacHarbor does not know
	if json.Unmarshal(raw, &config) != nil || config == nil {
		return nil, nil, errBadBackup
	}
	var meta vmMeta
	if len(settings) > 0 {
		if json.Unmarshal(settings, &meta) != nil {
			return nil, nil, errBadBackup
		}
		switch {
		case meta.Network == "" || meta.Network == "nat":
		case meta.Network == "bridged" && bridgeIfRe.MatchString(meta.BridgeIf):
		default:
			return nil, nil, errBadBackup
		}
		meta.Name = name
	}
	if copied {
		meta.AutoStart = false
		newIdentity(config)
		if raw, err = json.MarshalIndent(config, "", "  "); err != nil {
			return nil, nil, err
		}
		if err := writePrivateFile(path, raw); err != nil {
			return nil, nil, err
		}
	}
	return func() error {
		p.forget(name)
		if len(settings) == 0 {
			return p.meta.delete(name)
		}
		return p.meta.save(meta)
	}, nil, nil
}

// newIdentity gives a copied VM its own network address and, for Linux, its own
// machine identifier. A copied macOS keeps the latter, as after `tart clone`.
func newIdentity(config map[string]json.RawMessage) {
	mac := make(net.HardwareAddr, 6)
	_, _ = rand.Read(mac)
	mac[0] = mac[0]&^1 | 2 // for one device, and locally administered
	config["macAddress"], _ = json.Marshal(mac.String())

	var encoded string
	if json.Unmarshal(config["machineIdentifier"], &encoded) != nil {
		return
	}
	// A property list with 16 random bytes. The marker says: data, with a length
	// of one byte, which is 16.
	marker := []byte{0x4f, 0x10, 0x10}
	id, err := base64.StdEncoding.DecodeString(encoded)
	at := bytes.Index(id, marker) + len(marker)
	if err != nil || bytes.Count(id, marker) != 1 || at+16 > len(id) {
		delete(config, "machineIdentifier") // Tart then uses a new one at every start
		return
	}
	_, _ = rand.Read(id[at : at+16])
	config["machineIdentifier"], _ = json.Marshal(base64.StdEncoding.EncodeToString(id))
}

// forget drops what is remembered about a VM that was replaced.
func (p *Provider) forget(name string) {
	p.clearCachedIP(name)
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.osCache, name)
}
