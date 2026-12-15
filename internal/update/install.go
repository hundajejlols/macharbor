package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// versionTimeout bounds `<binary> version`; macOS may scan a new binary
// before its first run.
const versionTimeout = 30 * time.Second

var (
	// ErrNoPrevious means there is no previous binary to roll back to.
	ErrNoPrevious = errors.New("update: there is no previous version to restore")
	// ErrBusy means another update or rollback of the same binary is running.
	ErrBusy = errors.New("update: another update is already running")
	// ErrExeChanged means the binaries on disk are no longer the versions the
	// user was asked about.
	ErrExeChanged = errors.New("update: the installed version has changed in the meantime")
)

// Install replaces Exe with release tag and keeps the previous binary as
// Exe.old. The release must be newer than Current, signed by Key and print
// its own version. A complete binary is at Exe at every moment; on error
// nothing has changed.
func (in *Installer) Install(ctx context.Context, tag string) error {
	if !Newer(in.Current, tag) {
		return fmt.Errorf("update: %s is not newer than %s", tag, in.Current)
	}
	unlock, err := in.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if err := in.checkCurrent(ctx); err != nil {
		return err
	}
	in.removeStale()

	next, err := in.download(ctx, tag)
	if err != nil {
		return err
	}
	defer os.Remove(next) // fails once next has been renamed to Exe
	// The signature covers the files, not the tag: this stops an old signed
	// release published again under a newer tag.
	if v, err := binaryVersion(ctx, next); err != nil {
		return err
	} else if v != tag {
		return fmt.Errorf("update: the binary of release %s says it is %s", tag, v)
	}

	in.progress("installing")
	backup, err := in.copyExe()
	if err != nil {
		return err
	}
	defer os.Remove(backup)
	if err := os.Rename(backup, in.old()); err != nil {
		return err
	}
	return os.Rename(next, in.Exe)
}

// Previous returns the version of the binary that Rollback would restore.
func (in *Installer) Previous(ctx context.Context) (string, error) {
	if _, err := os.Stat(in.old()); errors.Is(err, fs.ErrNotExist) {
		return "", ErrNoPrevious
	} else if err != nil {
		return "", err
	}
	return binaryVersion(ctx, in.old())
}

// Rollback swaps Exe and Exe.old, so a second rollback undoes the first. Exe
// must still be Current and Exe.old must be want, the version the user agreed
// to (see Previous).
func (in *Installer) Rollback(ctx context.Context, want string) error {
	unlock, err := in.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if prev, err := in.Previous(ctx); err != nil {
		return err
	} else if prev != want {
		return fmt.Errorf("%w: the previous version is %s, not %s", ErrExeChanged, prev, want)
	}
	if err := in.checkCurrent(ctx); err != nil {
		return err
	}
	backup, err := in.copyExe()
	if err != nil {
		return err
	}
	defer os.Remove(backup)
	if err := os.Rename(in.old(), in.Exe); err != nil {
		return err
	}
	return os.Rename(backup, in.old())
}

// CheckWritable reports whether the folder of Exe can be written to.
func (in *Installer) CheckWritable() error {
	// Not tempFile: an update that holds the lock removes those.
	f, err := os.CreateTemp(filepath.Dir(in.Exe), ".macharbor-write-test-*")
	if err != nil {
		return fmt.Errorf("cannot write to %s: %w", filepath.Dir(in.Exe), err)
	}
	f.Close()
	return os.Remove(f.Name())
}

// checkCurrent checks that Exe is still version Current. The caller holds the
// lock.
func (in *Installer) checkCurrent(ctx context.Context) error {
	v, err := binaryVersion(ctx, in.Exe)
	if err != nil {
		return err
	}
	if v != in.Current {
		return fmt.Errorf("%w: it is %s, not %s", ErrExeChanged, v, in.Current)
	}
	return nil
}

// removeStale removes temporary files of an update that was killed. The caller
// holds the lock, so no running update owns them.
func (in *Installer) removeStale() {
	dir := filepath.Dir(in.Exe)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), tempPrefix) {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func (in *Installer) old() string { return in.Exe + ".old" }

// lock takes an exclusive lock on the folder of Exe without waiting. The
// system drops it when the process ends, so it cannot go stale.
func (in *Installer) lock() (unlock func(), err error) {
	dir, err := os.Open(filepath.Dir(in.Exe))
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		dir.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, fmt.Errorf("locking %s: %w", filepath.Dir(in.Exe), err)
	}
	return func() { dir.Close() }, nil
}

// copyExe copies Exe to a temporary file next to it.
func (in *Installer) copyExe() (path string, err error) {
	src, err := os.Open(in.Exe)
	if err != nil {
		return "", err
	}
	defer src.Close()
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
	if _, err := io.Copy(f, src); err != nil {
		return "", err
	}
	if err := finishExecutable(f); err != nil {
		return "", err
	}
	return f.Name(), nil
}

// binaryVersion runs `<path> version` and returns the version it prints.
func binaryVersion(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("update: cannot run %s: %w", path, err)
	}
	v, ok := strings.CutPrefix(string(out), "macharbor ")
	v, nl := strings.CutSuffix(v, "\n")
	if !ok || !nl || v == "" || strings.ContainsAny(v, " \n") {
		return "", fmt.Errorf("update: %s does not look like MacHarbor (it printed %.100q)", path, out)
	}
	return v, nil
}
