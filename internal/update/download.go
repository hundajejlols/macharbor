package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// DownloadBase is where release files live: DownloadBase + tag + "/" + name.
const DownloadBase = "https://github.com/hundajejlols/macharbor/releases/download/"

const (
	sumsName      = "SHA256SUMS"
	sigName       = "SHA256SUMS.sig"
	maxSums       = 64 << 10
	maxSig        = 1 << 10
	binaryTimeout = 10 * time.Minute
)

// maxBinary limits a downloaded binary; a variable so tests can lower it.
var maxBinary int64 = 100 << 20

// ErrNotSigned means a release has no SHA256SUMS.sig. Such a release is never
// installed.
var ErrNotSigned = errors.New("update: the release is not signed")

// Installer replaces the MacHarbor binary at Exe with a verified release. It
// does nothing on its own: callers install only after the user agreed.
type Installer struct {
	Exe      string            // resolved path of the binary to replace
	Current  string            // version of that binary
	Arch     string            // default runtime.GOARCH
	Base     string            // default DownloadBase
	Key      ed25519.PublicKey // default ReleaseKey
	Client   *http.Client      // default: one without an overall timeout
	Progress func(step string) // "downloading", "verifying", "installing"; may be nil
}

func (in *Installer) defaults() {
	if in.Arch == "" {
		in.Arch = runtime.GOARCH
	}
	if in.Base == "" {
		in.Base = DownloadBase
	}
	if in.Key == nil {
		in.Key = ReleaseKey
	}
	if in.Client == nil {
		in.Client = &http.Client{}
	}
}

func (in *Installer) progress(step string) {
	if in.Progress != nil {
		in.Progress(step)
	}
}

// download fetches the binary of release tag into a temporary file next to
// Exe and returns its path. The file is complete, synced to disk, executable
// and matches the checksum list signed by Key. On error no file is left.
func (in *Installer) download(ctx context.Context, tag string) (path string, err error) {
	in.defaults()
	if !isStableTag(tag) {
		return "", fmt.Errorf("update: %q is not a release tag", tag)
	}
	in.progress("downloading")
	sums, err := in.fetchSmall(ctx, tag, sumsName, maxSums)
	if err != nil {
		return "", err
	}
	sig, err := in.fetchSmall(ctx, tag, sigName, maxSig)
	if errors.Is(err, errNotFound) {
		return "", fmt.Errorf("%w: %s", ErrNotSigned, tag)
	}
	if err != nil {
		return "", err
	}
	if err := Verify(sums, sig, in.Key); err != nil {
		return "", err
	}
	name := "macharbor-darwin-" + in.Arch
	want, err := checksumFor(sums, name)
	if err != nil {
		return "", err
	}

	f, err := in.tempFile()
	if err != nil {
		return "", err
	}
	defer func() {
		f.Close()
		if err != nil {
			os.Remove(f.Name())
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, binaryTimeout)
	defer cancel()
	h := sha256.New()
	if err := in.fetch(ctx, tag, name, maxBinary, io.MultiWriter(f, h)); err != nil {
		return "", err
	}
	in.progress("verifying")
	if !bytes.Equal(h.Sum(nil), want[:]) {
		return "", fmt.Errorf("update: the checksum of %s does not match", name)
	}
	if err := finishExecutable(f); err != nil {
		return "", err
	}
	return f.Name(), nil
}

const tempPrefix = ".macharbor-update-"

// tempFile creates a temporary file in the folder of Exe, so that a rename to
// Exe is atomic.
func (in *Installer) tempFile() (*os.File, error) {
	return os.CreateTemp(filepath.Dir(in.Exe), tempPrefix+"*")
}

// finishExecutable makes f executable, writes it through to the disk and
// closes it.
func finishExecutable(f *os.File) error {
	if err := f.Chmod(0o755); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return f.Close()
}

func (in *Installer) fetchSmall(ctx context.Context, tag, name string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, smallTimeout)
	defer cancel()
	var b bytes.Buffer
	if err := in.fetch(ctx, tag, name, limit, &b); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

var errNotFound = errors.New("not found")

// fetch copies a release file to w; a file longer than limit is an error.
func (in *Installer) fetch(ctx context.Context, tag, name string, limit int64, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, in.Base+tag+"/"+name, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "MacHarbor/"+in.Current)
	resp, err := in.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return fmt.Errorf("downloading %s: %w", name, errNotFound)
	default:
		return fmt.Errorf("downloading %s: GitHub answered %s", name, resp.Status)
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return fmt.Errorf("downloading %s: %w", name, err)
	}
	if n > limit {
		return fmt.Errorf("downloading %s: larger than %d bytes", name, limit)
	}
	return nil
}

// checksumFor returns the SHA-256 of name from the output of `shasum -a 256`.
// The name must be listed exactly once.
func checksumFor(sums []byte, name string) ([32]byte, error) {
	var sum [32]byte
	found := false
	for line := range strings.Lines(string(sums)) {
		hash, file, ok := strings.Cut(strings.TrimRight(line, "\n"), "  ")
		if !ok || file != name {
			continue
		}
		if found {
			return sum, fmt.Errorf("update: %s is listed twice in %s", name, sumsName)
		}
		raw, err := hex.DecodeString(hash)
		if err != nil || len(raw) != len(sum) {
			return sum, fmt.Errorf("update: bad checksum for %s in %s", name, sumsName)
		}
		copy(sum[:], raw)
		found = true
	}
	if !found {
		return sum, fmt.Errorf("update: %s is not listed in %s", name, sumsName)
	}
	return sum, nil
}
