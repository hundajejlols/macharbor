package auth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data", "admin.json")
	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s.SetCost(bcrypt.MinCost)
	return s, path
}

func TestStoreHashesPassword(t *testing.T) {
	s, path := newStore(t)
	if s.Configured() || s.Check("admin", "correct-horse-1") {
		t.Fatal("unconfigured store must reject everything")
	}
	if err := s.SetPassword("admin", "correct-horse-1"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "correct-horse-1") {
		t.Fatal("password stored in plain text")
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode().Perm())
	}
	dst, _ := os.Stat(filepath.Dir(path))
	if dst.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", dst.Mode().Perm())
	}
	if !s.Configured() || !s.Check("admin", "correct-horse-1") {
		t.Fatal("good credentials rejected")
	}
	if s.Check("admin", "wrong-password") || s.Check("root", "correct-horse-1") {
		t.Fatal("bad credentials accepted")
	}
	// reload from disk
	s2, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if !s2.Check("admin", "correct-horse-1") {
		t.Fatal("reload lost credentials")
	}
}

func TestStoreRejectsShortPassword(t *testing.T) {
	s, path := newStore(t)
	if err := s.SetPassword("admin", "123456789"); err == nil {
		t.Fatal("expected error for 9 chars")
	}
	if err := s.SetPassword("", "1234567890"); err == nil {
		t.Fatal("expected error for empty user")
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("file must not be written")
	}
}

func TestStoreDefaultCostIs12(t *testing.T) {
	s, _ := newStore(t)
	_ = s
	if DefaultCost != 12 {
		t.Fatal(DefaultCost)
	}
}

func TestSetPasswordRejectsOver72Bytes(t *testing.T) {
	s, path := newStore(t)
	long := strings.Repeat("é", 37) // 74 bytes, 37 characters
	err := s.SetPassword("admin", long)
	if err == nil || err.Error() != "password must be at most 72 bytes" {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file written: %v", err)
	}
	if err := s.SetPassword("admin", strings.Repeat("a", 72)); err != nil {
		t.Fatalf("72 bytes: %v", err)
	}
}
