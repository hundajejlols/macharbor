package qemu

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

const (
	uploadTmpPrefix = ".partial-"
	freeCheckEvery  = 64 << 20 // bytes written between two looks at the free space
)

var isoNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}\.(iso|qcow2|img|raw)$`)

// ISOStore is the library in <dataDir>/iso.
type ISOStore struct{ dir string }

// NewISOStore returns the library below dataDir. Nothing is created yet.
func NewISOStore(dataDir string) *ISOStore { return &ISOStore{dir: filepath.Join(dataDir, "iso")} }

// List returns the files by name.
func (s *ISOStore) List() ([]engine.ISOInfo, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	out := []engine.ISOInfo{}
	for _, e := range entries {
		if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() && isoNameRe.MatchString(e.Name()) {
			out = append(out, engine.ISOInfo{Name: e.Name(), Size: fi.Size(), Modified: fi.ModTime().UTC()})
		}
	}
	return out, nil
}

// Path returns the full path of an existing file.
func (s *ISOStore) Path(name string) (string, error) {
	if !isoNameRe.MatchString(name) {
		return "", engine.ErrNotFound
	}
	p := filepath.Join(s.dir, name)
	if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
		return "", engine.ErrNotFound
	}
	return p, nil
}

// Save stores an upload. size is its announced length, or -1 when unknown.
// The file appears only when it is complete.
func (s *ISOStore) Save(name string, r io.Reader, size int64) (info engine.ISOInfo, err error) {
	if !isoNameRe.MatchString(name) {
		return engine.ISOInfo{}, engine.Invalid("the file name must end in .iso, .qcow2, .img or .raw and use only letters, digits, '.', '-' and '_'")
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return engine.ISOInfo{}, err
	}
	dest := filepath.Join(s.dir, name)
	if _, err := os.Lstat(dest); err == nil {
		return engine.ISOInfo{}, engine.Conflict("a file with this name already exists")
	}
	if err := checkFree(dest, max(size, 0)); err != nil {
		return engine.ISOInfo{}, err
	}
	tmp, err := os.CreateTemp(s.dir, uploadTmpPrefix+"*") // mode 0600
	if err != nil {
		return engine.ISOInfo{}, err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	var written int64
	for {
		n, err := io.CopyN(tmp, r, freeCheckEvery)
		written += n
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return engine.ISOInfo{}, fmt.Errorf("save upload: %w", err)
		}
		if err := checkFree(dest, 0); err != nil {
			return engine.ISOInfo{}, err
		}
	}
	if size >= 0 && written != size {
		return engine.ISOInfo{}, engine.Invalid("the upload is incomplete")
	}
	if err := tmp.Close(); err != nil {
		return engine.ISOInfo{}, err
	}
	// Link instead of rename: it fails when another upload took the name.
	if err := os.Link(tmp.Name(), dest); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return engine.ISOInfo{}, engine.Conflict("a file with this name already exists")
		}
		return engine.ISOInfo{}, err
	}
	return engine.ISOInfo{Name: name, Size: written, Modified: time.Now().UTC()}, nil
}

// Delete removes a file from the library.
func (s *ISOStore) Delete(name string) error {
	p, err := s.Path(name)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

// cleanUp removes uploads cut off when the server ended.
func (s *ISOStore) cleanUp() {
	entries, _ := os.ReadDir(s.dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), uploadTmpPrefix) {
			_ = os.Remove(filepath.Join(s.dir, e.Name()))
		}
	}
}
