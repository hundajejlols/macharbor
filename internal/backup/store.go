package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// readManifest reads the manifest of backup id in folder.
func readManifest(folder, id string) (Manifest, error) {
	var m Manifest
	if !idRe.MatchString(id) {
		return m, fmt.Errorf("invalid backup name %q", id)
	}
	raw, err := os.ReadFile(filepath.Join(folder, id, manifestName))
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, err
	}
	return m, m.check(id)
}

// listBackups returns the backups in folder, newest first. Anything else in
// there is ignored.
func listBackups(folder string) []Manifest {
	out := []Manifest{}
	entries, _ := os.ReadDir(folder)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if m, err := readManifest(folder, e.Name()); err == nil {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Created.Equal(out[j].Created) {
			return out[i].Created.After(out[j].Created)
		}
		return out[i].ID > out[j].ID
	})
	return out
}

// freeBytes is the space a user can still fill on the disk that holds dir.
func freeBytes(dir string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

func sameDisk(a, b string) bool {
	var x, y syscall.Stat_t
	return syscall.Stat(a, &x) == nil && syscall.Stat(b, &y) == nil && x.Dev == y.Dev
}

// countReader reports progress and ends when the job is canceled.
type countReader struct {
	ctx context.Context
	r   io.Reader
	add func(int64)
	n   int64
}

func (c *countReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.add != nil {
		c.add(int64(n))
	}
	return n, err
}

// sumWriter writes a file of a backup and computes its checksum.
type sumWriter struct {
	f *os.File
	h hash.Hash
	n int64
}

func createFile(dir, name string) (*sumWriter, error) {
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	return &sumWriter{f: f, h: sha256.New()}, nil
}

func (w *sumWriter) Write(p []byte) (int, error) {
	n, err := w.f.Write(p)
	w.h.Write(p[:n])
	w.n += int64(n)
	return n, err
}

// close finishes the file; a failed sync is an error, because a drive may
// report a write problem only then.
func (w *sumWriter) close(name string) (File, error) {
	serr := w.f.Sync()
	cerr := w.f.Close()
	return File{Name: name, Bytes: w.n, SHA256: hex.EncodeToString(w.h.Sum(nil))}, errors.Join(serr, cerr)
}

func writeFile(dir, name string, data []byte) (File, error) {
	w, err := createFile(dir, name)
	if err != nil {
		return File{}, err
	}
	if _, err := w.Write(data); err != nil {
		w.f.Close()
		return File{}, err
	}
	return w.close(name)
}

// writeGzip compresses r into a file and returns also the size before that.
func writeGzip(dir, name string, r *countReader) (File, int64, error) {
	w, err := createFile(dir, name)
	if err != nil {
		return File{}, 0, err
	}
	// The app stands still meanwhile, so speed matters more than size.
	gz, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
	if _, err = io.Copy(gz, r); err == nil {
		err = gz.Close()
	}
	if err != nil {
		w.f.Close()
		return File{}, 0, err
	}
	f, err := w.close(name)
	return f, r.n, err
}

// hashFile describes a file that another program wrote into dir.
func hashFile(ctx context.Context, dir, name string, add func(int64)) (File, error) {
	path := filepath.Join(dir, name)
	if err := os.Chmod(path, 0o600); err != nil {
		return File{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return File{}, err
	}
	defer f.Close()
	h := sha256.New()
	r := &countReader{ctx: ctx, r: f, add: add}
	if _, err := io.Copy(h, r); err != nil {
		return File{}, err
	}
	return File{Name: name, Bytes: r.n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// verify checks every file of a backup against its manifest.
func verify(ctx context.Context, dir string, m Manifest, add func(int64)) error {
	for _, want := range m.files() {
		f, err := os.Open(filepath.Join(dir, want.Name))
		if err != nil {
			return engine.Conflict("The backup is damaged: " + want.Name + " cannot be read. Nothing was changed.")
		}
		h := sha256.New()
		r := &countReader{ctx: ctx, r: f, add: add}
		_, err = io.Copy(h, r)
		f.Close()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || r.n != want.Bytes || hex.EncodeToString(h.Sum(nil)) != want.SHA256 {
			return engine.Conflict("The backup is damaged: " + want.Name + " has changed since it was written. Nothing was changed.")
		}
	}
	return nil
}

// openGzip opens a compressed file of a backup.
func openGzip(dir, name string) (io.Reader, func(), error) {
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return nil, nil, err
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return gz, func() { f.Close() }, nil
}

// notCopied are paths inside a container that the engine writes itself.
var notCopied = []string{"dev", "proc", "sys", ".dockerenv", "etc/hosts", "etc/hostname", "etc/resolv.conf", "etc/mtab"}

// filterTar copies the entries of src whose path is in keep.
func filterTar(src io.Reader, dst io.Writer, keep map[string]bool) error {
	in, out := tar.NewReader(src), tar.NewWriter(dst)
	written := map[string]bool{}
	for {
		h, err := in.Next()
		if errors.Is(err, io.EOF) {
			return out.Close()
		}
		if err != nil {
			return err
		}
		p := strings.Trim(h.Name, "/")
		if !keep[p] || underAny(p, notCopied) {
			continue
		}
		if h.Typeflag == tar.TypeLink && !written[strings.Trim(h.Linkname, "/")] {
			continue // its target comes from the image and is still there
		}
		written[p] = true
		if err := out.WriteHeader(h); err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			return err
		}
	}
}

func underAny(p string, roots []string) bool {
	for _, r := range roots {
		if p == r || strings.HasPrefix(p, r+"/") {
			return true
		}
	}
	return false
}

// within reports whether p is dir or lies inside it.
func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

// realPath follows symlinks, also when the end of the path does not exist.
func realPath(p string) string { return resolvePath(filepath.Clean(p), 0) }

func resolvePath(p string, depth int) string {
	const maxLinks = 40
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	dir := filepath.Dir(p)
	if dir == p || depth > maxLinks {
		return p
	}
	if to, err := os.Readlink(p); err == nil { // it points to something missing
		if !filepath.IsAbs(to) {
			to = filepath.Join(dir, to)
		}
		return resolvePath(filepath.Clean(to), depth+1)
	}
	return filepath.Join(resolvePath(dir, depth+1), filepath.Base(p))
}

func formatBytes(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	v, i := float64(n), 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i > 0 && v < 10 {
		return fmt.Sprintf("%.1f %s", v, units[i])
	}
	return fmt.Sprintf("%.0f %s", v, units[i])
}
