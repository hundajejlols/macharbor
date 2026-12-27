package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// loader is a container that only holds mounts; it never runs.
type loader struct {
	t  *task
	id string
}

// newLoader mounts every volume and folder of data at a path of its own.
func (t *task) newLoader(ctx context.Context, image string, data []source) (*loader, error) {
	return t.createLoader(ctx, "macharbor-loader", image, data)
}

func (t *task) createLoader(ctx context.Context, name, image string, data []source) (*loader, error) {
	l := &loader{t: t}
	mounts := []any{}
	for i, s := range data {
		switch s.kind {
		case dataVolume:
			mounts = append(mounts, map[string]any{"Type": "volume", "Source": s.name, "Target": l.path(i)})
		case dataFolder:
			mounts = append(mounts, map[string]any{"Type": "bind", "Source": realPath(s.name), "Target": l.path(i)})
		}
	}
	if len(mounts) == 0 {
		return l, nil
	}
	id, err := t.m.o.Docker.Create(ctx, fmt.Sprintf("%s-%d", name, t.m.o.Now().UnixNano()), map[string]any{
		"Image": image, "Entrypoint": []string{}, "Cmd": []string{"true"}, "NetworkDisabled": true,
		"Labels":     map[string]string{InternalLabel: "true"},
		"HostConfig": map[string]any{"Mounts": mounts, "NetworkMode": "none"},
	})
	l.id = id
	return l, err
}

// OrbStack does not notice at once that another folder is now at a path of the
// Mac: a mount still leads to the old one, and data restored through it would be
// deleted with it. It looks again when the folder around that path is listed.
const (
	seenPause = 250 * time.Millisecond
	seenLimit = 30 * time.Second
)

// lookAgain makes OrbStack list the folders around paths.
func (t *task) lookAgain(ctx context.Context, image string, paths []string) error {
	var parents []source
	for _, p := range paths {
		s := source{kind: dataFolder, name: filepath.Dir(realPath(p))}
		if !slices.Contains(parents, s) {
			parents = append(parents, s)
		}
	}
	l, err := t.createLoader(ctx, "macharbor-loader-parents", image, parents)
	defer l.close()
	if err != nil {
		return err
	}
	for i := range parents {
		rc, err := t.m.o.Docker.Archive(ctx, l.id, l.path(i)+"/.")
		if err != nil {
			return err
		}
		// The names are read before the first byte arrives; the content of the
		// folder is not needed.
		_, err = io.ReadFull(rc, make([]byte, 1))
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// newRestoreLoader creates the missing folders of data and returns a loader
// whose mounts are known to lead to them.
func (t *task) newRestoreLoader(ctx context.Context, image string, data []source) (*loader, error) {
	probe := fmt.Sprintf(".macharbor-probe-%d", t.m.o.Now().UnixNano())
	var probes []string
	defer func() {
		for _, p := range probes {
			_ = os.Remove(p)
		}
	}()
	for _, s := range data {
		if s.kind != dataFolder {
			continue
		}
		dir := realPath(s.name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, engine.Conflict(s.name + " cannot be created: " + pathReason(err))
		}
		p := filepath.Join(dir, probe)
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			return nil, engine.Conflict("MacHarbor cannot write to " + s.name + ": " + pathReason(err))
		}
		probes = append(probes, p)
	}
	return t.untilSeen(ctx, image, data, func(l *loader) error {
		for i, s := range data {
			if s.kind != dataFolder {
				continue
			}
			rc, err := t.m.o.Docker.Archive(ctx, l.id, l.path(i)+"/"+probe)
			if err != nil {
				return err
			}
			rc.Close()
		}
		return nil
	})
}

// waitForFiles returns when OrbStack sees the new content of single files.
func (t *task) waitForFiles(ctx context.Context, image string, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	var data []source
	for _, p := range paths {
		data = append(data, source{kind: dataFolder, name: p}) // mounted the same way
	}
	l, err := t.untilSeen(ctx, image, data, func(l *loader) error {
		for i, p := range paths {
			want, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rc, err := t.m.o.Docker.Archive(ctx, l.id, l.path(i))
			if err != nil {
				return err
			}
			tr := tar.NewReader(rc)
			_, err = tr.Next()
			var got []byte
			if err == nil {
				got, err = io.ReadAll(tr)
			}
			rc.Close()
			if err != nil {
				return err
			}
			if !bytes.Equal(got, want) {
				return errors.New("old content of " + p)
			}
		}
		return nil
	})
	if err == nil {
		l.close()
	}
	return err
}

// untilSeen creates loaders until check accepts one.
func (t *task) untilSeen(ctx context.Context, image string, data []source, check func(*loader) error) (*loader, error) {
	var paths []string
	for _, s := range data {
		if s.kind != dataVolume {
			paths = append(paths, s.name)
		}
	}
	for end := time.Now().Add(seenLimit); ; {
		err := t.lookAgain(ctx, image, paths)
		if err == nil {
			var l *loader
			if l, err = t.newLoader(ctx, image, data); err == nil {
				err = check(l)
			}
			if err == nil {
				return l, nil
			}
			l.close()
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if time.Now().After(end) {
			return nil, fmt.Errorf("OrbStack does not see the restored folders: %w", err)
		}
		time.Sleep(seenPause)
	}
}

func (l *loader) path(i int) string { return fmt.Sprintf("/mhb/%d", i) }

func (l *loader) close() {
	if l.id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTime)
	defer cancel()
	if err := l.t.m.o.Docker.RemoveWithVolumes(ctx, l.id); err != nil {
		slog.Warn("backup: remove the loader", "err", err)
	}
}

// tarFile packs a single file of the Mac, such as a mounted config file.
// Reading it needs no container.
func tarFile(path string) (io.ReadCloser, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	if err := w.WriteHeader(&tar.Header{Name: filepath.Base(path), Mode: int64(fi.Mode().Perm()), Size: int64(len(raw)), ModTime: fi.ModTime(), Typeflag: tar.TypeReg}); err != nil {
		return nil, err
	}
	if _, err := w.Write(raw); err != nil {
		return nil, err
	}
	return io.NopCloser(&buf), w.Close()
}

// untarFile writes what tarFile packed to path, which must not exist.
func untarFile(r io.Reader, path string) error {
	tr := tar.NewReader(r)
	h, err := tr.Next()
	if err != nil {
		return err
	}
	if h.Typeflag != tar.TypeReg {
		return errors.New("not a file")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, os.FileMode(h.Mode)&0o777)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, tr)
	return errors.Join(err, f.Close())
}
