package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

const armBinary = "macharbor-darwin-arm64"

func releaseOf(t *testing.T, tag, binary string) *fakeRelease {
	t.Helper()
	return newFakeRelease(t, tag, map[string]string{armBinary: binary})
}

func wantMode755(t *testing.T, path string) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode() != 0o755 {
		t.Fatalf("%s: mode = %v, want 0755", filepath.Base(path), fi.Mode())
	}
}

func TestInstall(t *testing.T) {
	in := newInstaller(t, releaseOf(t, newTag, script(newTag)))
	var steps []string
	in.Progress = func(s string) { steps = append(steps, s) }
	if err := in.Install(context.Background(), newTag); err != nil {
		t.Fatal(err)
	}
	wantContent(t, in.Exe, script(newTag))
	wantContent(t, in.Exe+".old", script(oldTag))
	wantMode755(t, in.Exe)
	wantMode755(t, in.Exe+".old")
	wantFiles(t, in, "macharbor", "macharbor.old")
	if want := []string{"downloading", "verifying", "installing"}; !slices.Equal(steps, want) {
		t.Fatalf("steps = %q, want %q", steps, want)
	}
}

func TestInstallReplacesOlderBackup(t *testing.T) {
	in := newInstaller(t, releaseOf(t, newTag, script(newTag)))
	writeExe(t, in.Exe+".old", script("v0.1.0"))
	if err := in.Install(context.Background(), newTag); err != nil {
		t.Fatal(err)
	}
	wantContent(t, in.Exe+".old", script(oldTag))
}

// The signature covers the files, not the tag: an old signed release
// published again under a newer tag must not be installed.
func TestInstallRejectsReplayedRelease(t *testing.T) {
	in := newInstaller(t, releaseOf(t, "v0.9.9", script("v0.1.9")))
	err := in.Install(context.Background(), "v0.9.9")
	if err == nil || !strings.Contains(err.Error(), "v0.9.9") || !strings.Contains(err.Error(), "v0.1.9") {
		t.Fatalf("err = %v, want one naming v0.9.9 and v0.1.9", err)
	}
	wantContent(t, in.Exe, script(oldTag))
	wantFiles(t, in, "macharbor")
}

func TestInstallRejectsNotNewer(t *testing.T) {
	for _, tag := range []string{oldTag, "v0.1.9"} {
		r := releaseOf(t, tag, script(tag))
		in := newInstaller(t, r)
		if err := in.Install(context.Background(), tag); err == nil {
			t.Errorf("Install(%s) over %s succeeded", tag, oldTag)
		}
		if got := r.requests(); len(got) != 0 {
			t.Errorf("requests = %q, want none", got)
		}
	}
}

func TestFailedInstallLeavesExeUntouched(t *testing.T) {
	good := script(newTag)
	for _, tc := range []struct {
		what, binary string
		mod          func(r *fakeRelease)
	}{
		{"bad signature", good, func(r *fakeRelease) {
			r.files[newTag+"/SHA256SUMS"] = append(r.files[newTag+"/SHA256SUMS"], '\n')
		}},
		{"bad checksum", good, func(r *fakeRelease) {
			r.files[newTag+"/"+armBinary] = []byte(good + "#")
		}},
		{"new binary fails", "#!/bin/sh\nexit 1\n", nil},
		{"new binary prints junk", "#!/bin/sh\necho hello\n", nil},
		{"new binary prints more", good + "echo more\n", nil},
		{"new binary does not run", "\x00\x01\x02", nil},
	} {
		t.Run(tc.what, func(t *testing.T) {
			r := releaseOf(t, newTag, tc.binary)
			if tc.mod != nil {
				tc.mod(r)
			}
			in := newInstaller(t, r)
			writeExe(t, in.Exe+".old", script("v0.1.0"))
			if err := in.Install(context.Background(), newTag); err == nil {
				t.Fatal("Install succeeded")
			}
			wantContent(t, in.Exe, script(oldTag))
			wantContent(t, in.Exe+".old", script("v0.1.0"))
			wantFiles(t, in, "macharbor", "macharbor.old")
		})
	}
}

func TestInstallLocked(t *testing.T) {
	r := releaseOf(t, newTag, script(newTag))
	in := newInstaller(t, r)
	dir, err := os.Open(filepath.Dir(in.Exe))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if err := in.Install(context.Background(), newTag); !errors.Is(err, ErrBusy) {
		t.Fatalf("Install = %v, want ErrBusy", err)
	}
	if err := in.Rollback(context.Background(), oldTag); !errors.Is(err, ErrBusy) {
		t.Fatalf("Rollback = %v, want ErrBusy", err)
	}
	if got := r.requests(); len(got) != 0 {
		t.Fatalf("requests = %q, want none", got)
	}
	dir.Close()
	if err := in.Install(context.Background(), newTag); err != nil {
		t.Fatalf("Install after unlock = %v", err)
	}
}

// Another update finished while this one waited for the user: installing
// again would overwrite the backup with the new version.
func TestInstallRefusesChangedExe(t *testing.T) {
	r := releaseOf(t, newTag, script(newTag))
	in := newInstaller(t, r)
	writeExe(t, in.Exe, script(newTag))
	writeExe(t, in.Exe+".old", script(oldTag))
	if err := in.Install(context.Background(), newTag); !errors.Is(err, ErrExeChanged) {
		t.Fatalf("err = %v, want ErrExeChanged", err)
	}
	wantContent(t, in.Exe+".old", script(oldTag))
	if got := r.requests(); len(got) != 0 {
		t.Fatalf("requests = %q, want none", got)
	}
}

func TestRollback(t *testing.T) {
	in := newInstaller(t, releaseOf(t, newTag, script(newTag)))
	if err := in.Install(context.Background(), newTag); err != nil {
		t.Fatal(err)
	}
	for _, want := range [][2]string{{oldTag, newTag}, {newTag, oldTag}} {
		if prev, err := in.Previous(context.Background()); err != nil || prev != want[0] {
			t.Fatalf("Previous = %q, %v, want %q", prev, err, want[0])
		}
		in.Current = want[1]
		if err := in.Rollback(context.Background(), want[0]); err != nil {
			t.Fatal(err)
		}
		wantContent(t, in.Exe, script(want[0]))
		wantContent(t, in.Exe+".old", script(want[1]))
		wantMode755(t, in.Exe)
		wantFiles(t, in, "macharbor", "macharbor.old")
	}
}

func TestRollbackNothing(t *testing.T) {
	in := newInstaller(t, releaseOf(t, newTag, ""))
	if _, err := in.Previous(context.Background()); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("Previous = %v, want ErrNoPrevious", err)
	}
	if err := in.Rollback(context.Background(), "v0.1.9"); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("Rollback = %v, want ErrNoPrevious", err)
	}
	wantContent(t, in.Exe, script(oldTag))
}

func TestRollbackBrokenPrevious(t *testing.T) {
	in := newInstaller(t, releaseOf(t, newTag, ""))
	writeExe(t, in.Exe+".old", "#!/bin/sh\nexit 1\n")
	if err := in.Rollback(context.Background(), "v0.1.9"); err == nil {
		t.Fatal("Rollback succeeded")
	}
	wantContent(t, in.Exe, script(oldTag))
	wantFiles(t, in, "macharbor", "macharbor.old")
}

// Another update or rollback finished while this one waited for the user:
// swapping now would restore a version the user did not agree to.
func TestRollbackRefusesChangedFiles(t *testing.T) {
	for _, tc := range []struct{ what, exe, old string }{
		{"rolled back meanwhile", "v0.1.9", oldTag},
		{"updated meanwhile", newTag, oldTag},
		{"only the backup changed", oldTag, "v0.1.8"},
	} {
		t.Run(tc.what, func(t *testing.T) {
			in := newInstaller(t, releaseOf(t, newTag, ""))
			writeExe(t, in.Exe, script(tc.exe))
			writeExe(t, in.Exe+".old", script(tc.old))
			if err := in.Rollback(context.Background(), "v0.1.9"); !errors.Is(err, ErrExeChanged) {
				t.Fatalf("err = %v, want ErrExeChanged", err)
			}
			wantContent(t, in.Exe, script(tc.exe))
			wantContent(t, in.Exe+".old", script(tc.old))
		})
	}
}

// A killed update cannot clean up after itself; the next one does.
func TestInstallRemovesStaleDownloads(t *testing.T) {
	in := newInstaller(t, releaseOf(t, newTag, script(newTag)))
	writeExe(t, filepath.Join(filepath.Dir(in.Exe), ".macharbor-update-123"), "partial")
	if err := in.Install(context.Background(), newTag); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, in, "macharbor", "macharbor.old")
}

func TestCheckWritable(t *testing.T) {
	in := newInstaller(t, releaseOf(t, newTag, ""))
	if err := in.CheckWritable(); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, in, "macharbor")
	dir := filepath.Dir(in.Exe)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if err := in.CheckWritable(); err == nil || !strings.Contains(err.Error(), dir) {
		t.Fatalf("err = %v, want one naming the folder", err)
	}
}
