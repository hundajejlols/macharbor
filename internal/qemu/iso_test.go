package qemu

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
)

type brokenReader struct{ r io.Reader }

func (b brokenReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err == io.EOF {
		err = errors.New("connection lost")
	}
	return n, err
}

func TestISOStoreSaveListDelete(t *testing.T) {
	s := NewISOStore(t.TempDir())
	if l, err := s.List(); err != nil || len(l) != 0 {
		t.Fatalf("empty List = %v, %v", l, err)
	}
	info, err := s.Save("alpine-3.iso", strings.NewReader("data"), 4)
	if err != nil || info.Name != "alpine-3.iso" || info.Size != 4 {
		t.Fatalf("Save = %+v, %v", info, err)
	}
	var conflict *engine.ConflictError
	if _, err := s.Save("alpine-3.iso", strings.NewReader("other"), 5); !errors.As(err, &conflict) {
		t.Fatalf("second Save = %v, want a conflict", err)
	}
	p, err := s.Path("alpine-3.iso")
	if err != nil || perm(t, p) != 0o600 {
		t.Fatalf("Path = %q, %v", p, err)
	}
	if l, _ := s.List(); len(l) != 1 || l[0].Name != "alpine-3.iso" {
		t.Fatalf("List = %+v", l)
	}
	if err := s.Delete("alpine-3.iso"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("alpine-3.iso"); !errors.Is(err, engine.ErrNotFound) {
		t.Fatalf("second Delete = %v", err)
	}
}

func TestISOStoreRejectsUnsafeNames(t *testing.T) {
	s := NewISOStore(t.TempDir())
	for _, n := range []string{"", "../evil.iso", "a/b.iso", ".hidden.iso", "run.sh", "a.iso.sh", "-x.iso", "a b.iso"} {
		if _, err := s.Save(n, strings.NewReader("x"), 1); !errors.Is(err, engine.ErrInvalid) {
			t.Errorf("Save(%q) = %v", n, err)
		}
		if err := s.Delete(n); !errors.Is(err, engine.ErrNotFound) {
			t.Errorf("Delete(%q) = %v", n, err)
		}
	}
}

func TestISOStoreLeavesNothingAfterAFailedUpload(t *testing.T) {
	s := NewISOStore(t.TempDir())
	if _, err := s.Save("a.iso", brokenReader{strings.NewReader("half")}, 100); err == nil {
		t.Fatal("broken upload accepted")
	}
	if _, err := s.Save("a.iso", strings.NewReader("short"), 100); err == nil {
		t.Fatal("short upload accepted")
	}
	if _, err := s.Save("a.iso", strings.NewReader("x"), 1<<60); err == nil || !strings.Contains(err.Error(), "free") {
		t.Fatalf("too large upload = %v", err)
	}
	if entries, _ := os.ReadDir(s.dir); len(entries) != 0 {
		t.Fatalf("left behind: %v", entries)
	}
}
