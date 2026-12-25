package qemu

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "mhb") // Unix sockets need a short path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return NewStore(dir)
}

func perm(t *testing.T, p string) os.FileMode {
	t.Helper()
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func TestStoreCreateLoadDelete(t *testing.T) {
	s := testStore(t)
	vars := filepath.Join(t.TempDir(), "vars.fd")
	if err := os.WriteFile(vars, []byte("template"), 0o444); err != nil {
		t.Fatal(err)
	}
	cfg := VMConfig{Name: "mhbtest-a", CPU: 2, MemoryMB: 1024, DiskGB: 8, Network: "nat", AutoStart: true}
	if err := s.Create(&cfg, vars); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^52:54:00(:[0-9a-f]{2}){3}$`).MatchString(cfg.MACAddr) {
		t.Fatalf("MAC = %q", cfg.MACAddr)
	}
	dir := s.Dir("mhbtest-a")
	if perm(t, dir) != 0o700 || perm(t, filepath.Join(dir, "vm.json")) != 0o600 || perm(t, filepath.Join(dir, "efivars.fd")) != 0o600 {
		t.Fatal("VM files are readable by other users")
	}
	if err := os.WriteFile(filepath.Join(dir, "efivars.fd"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(vars); string(b) != "template" {
		t.Fatalf("shared firmware changed to %q", b)
	}
	got, err := s.Load("mhbtest-a")
	if err != nil || !reflect.DeepEqual(got, cfg) {
		t.Fatalf("Load = %+v, %v; want %+v", got, err, cfg)
	}
	var conflict *engine.ConflictError
	if err := s.Create(&VMConfig{Name: "mhbtest-a"}, vars); !errors.As(err, &conflict) {
		t.Fatalf("second Create = %v, want a conflict", err)
	}
	if err := s.Delete("mhbtest-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load("mhbtest-a"); !errors.Is(err, engine.ErrNotFound) {
		t.Fatalf("Load after Delete = %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("VM folder still there: %v", err)
	}
}

func TestStoreRejectsUnsafeNames(t *testing.T) {
	s := testStore(t)
	for _, name := range []string{"", "..", "../x", "a/b", ".s", "-x", "A", strings.Repeat("a", 64)} {
		if err := s.Create(&VMConfig{Name: name}, "unused"); !errors.Is(err, engine.ErrInvalid) {
			t.Errorf("Create(%q) = %v", name, err)
		}
		if _, err := s.Load(name); !errors.Is(err, engine.ErrNotFound) {
			t.Errorf("Load(%q) = %v", name, err)
		}
		if err := s.Delete(name); !errors.Is(err, engine.ErrNotFound) {
			t.Errorf("Delete(%q) = %v", name, err)
		}
	}
}

func TestStoreListSkipsForeignEntries(t *testing.T) {
	s := testStore(t)
	vars := filepath.Join(t.TempDir(), "v")
	os.WriteFile(vars, nil, 0o600)
	for _, n := range []string{"b", "a"} {
		if err := s.Create(&VMConfig{Name: n}, vars); err != nil {
			t.Fatal(err)
		}
	}
	os.Mkdir(filepath.Join(filepath.Dir(s.Dir("a")), "empty"), 0o700)
	l, err := s.List()
	if err != nil || len(l) != 2 || l[0].Name != "a" || l[1].Name != "b" {
		t.Fatalf("List = %+v, %v", l, err)
	}
}

// The default data folder plus the longest VM name must fit macOS's limit.
func TestSocketPathsFitTheMacOSLimit(t *testing.T) {
	s := NewStore("/Users/a-rather-long-user-name/Library/Application Support/MacHarbor")
	qmp, serial := s.Sockets(strings.Repeat("a", 63))
	if len(qmp) > 103 || len(serial) > 103 || qmp == serial {
		t.Fatalf("%d %d: %s", len(qmp), len(serial), qmp)
	}
	if other, _ := s.Sockets("b"); other == qmp {
		t.Fatal("two VMs share a socket")
	}
}
