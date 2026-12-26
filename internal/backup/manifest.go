// Package backup copies containers, Compose projects, Linux machines and virtual
// machines into a folder and brings them back.
//
// A backup is a folder of ordinary files (tar.gz and JSON), so it can be read
// without MacHarbor. Data goes in and out through a "loader": a container that
// is created with every volume and folder mounted at a path of its own, and
// never started. So no helper image is needed, a folder left out of the backup
// cannot slip in through another mount, and read-only mounts can be restored.
package backup

import (
	"fmt"
	"path/filepath"
	"regexp"
	"time"

	"github.com/hundajejlols/macharbor/internal/dockerapi"
)

const (
	manifestName  = "backup.json"
	manifestV1    = 1
	partialPrefix = ".partial-"

	KindContainer = "container"
	KindCompose   = "compose"
	KindMachine   = "machine"
	// VMs are named after their engine: two engines may have a VM of one name.
	KindTart = "tart"
	KindQEMU = "qemu"

	TriggerManual        = "manual"
	TriggerAuto          = "auto"
	TriggerBeforeRestore = "before-restore"

	dataVolume = "volume"
	dataFolder = "folder"
	dataFile   = "file"
)

// File is one file of a backup.
type File struct {
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// Manifest describes a backup; it is written last, as backup.json.
type Manifest struct {
	Format  int       `json:"format"`
	ID      string    `json:"id"` // also the folder's name
	Kind    string    `json:"kind"`
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
	Trigger string    `json:"trigger"`
	Version string    `json:"version"` // of MacHarbor
	Bytes   int64     `json:"bytes"`   // on disk

	Containers []containerEntry    `json:"containers,omitempty"` // in start order
	Images     []imageEntry        `json:"images,omitempty"`
	Volumes    []dockerapi.Volume  `json:"volumes,omitempty"`
	Networks   []dockerapi.Network `json:"networks,omitempty"`
	Data       []dataEntry         `json:"data,omitempty"`
	Compose    []composeEntry      `json:"compose,omitempty"`
	Machine    *machineEntry       `json:"machine,omitempty"`
	VM         *vmEntry            `json:"vm,omitempty"`
	Skipped    []string            `json:"skipped,omitempty"` // folders left out
}

type containerEntry struct {
	Name    string `json:"name"`
	Running bool   `json:"running"`
	Image   string `json:"image"`             // ID, see Images
	Inspect File   `json:"inspect"`           // settings, as the engine reports them
	Changed *File  `json:"changed,omitempty"` // files changed inside the container
}

type imageEntry struct {
	ID     string `json:"id"`
	Ref    string `json:"ref"`              // name the container was created with
	Digest string `json:"digest,omitempty"` // to download it again
	File   *File  `json:"file,omitempty"`   // the image itself, when no registry has it
}

type dataEntry struct {
	Kind     string `json:"kind"`   // volume, folder or file
	Source   string `json:"source"` // volume name or path on the Mac
	RawBytes int64  `json:"rawBytes"`
	File     File   `json:"file"`
}

type composeEntry struct {
	Path string `json:"path"` // where the file was
	File File   `json:"file"`
}

type machineEntry struct {
	Running bool `json:"running"`
	File    File `json:"file"`
}

// files returns every file the manifest names.
func (m Manifest) files() []File {
	var out []File
	for _, c := range m.Containers {
		out = append(out, c.Inspect)
		if c.Changed != nil {
			out = append(out, *c.Changed)
		}
	}
	for _, i := range m.Images {
		if i.File != nil {
			out = append(out, *i.File)
		}
	}
	for _, d := range m.Data {
		out = append(out, d.File)
	}
	for _, c := range m.Compose {
		out = append(out, c.File)
	}
	if m.Machine != nil {
		out = append(out, m.Machine.File)
	}
	if m.VM != nil {
		for _, f := range m.VM.Files {
			out = append(out, f.File)
		}
	}
	return out
}

func (m Manifest) rawBytes() (n int64) {
	for _, d := range m.Data {
		n += d.RawBytes
	}
	return n
}

var idRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,199}$`)

// check rejects manifests this version cannot use, and those of a prepared
// folder (backups may sit on a drive that others can write to) that point
// outside of it.
func (m Manifest) check(id string) error {
	if m.Format != manifestV1 {
		return fmt.Errorf("unknown backup format %d", m.Format)
	}
	if m.ID != id || !idRe.MatchString(id) || m.Name == "" {
		return fmt.Errorf("backup.json does not belong to %q", id)
	}
	if m.Kind != KindContainer && m.Kind != KindCompose && m.Kind != KindMachine && !isVM(m.Kind) {
		return fmt.Errorf("unknown kind %q", m.Kind)
	}
	if m.Kind == KindMachine && m.Machine == nil {
		return fmt.Errorf("no machine in the backup")
	}
	if isVM(m.Kind) {
		if err := m.VM.check(); err != nil {
			return err
		}
	}
	for _, f := range m.files() {
		if !idRe.MatchString(f.Name) || filepath.Base(f.Name) != f.Name {
			return fmt.Errorf("invalid file name %q", f.Name)
		}
	}
	return nil
}
