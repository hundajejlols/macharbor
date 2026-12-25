package consolelogin

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/hundajejlols/macharbor/internal/engine"
)

func TestKeys(t *testing.T) {
	if ContainerKey("web") != "container:web" || ComposeKey("p") != "compose:p" || MachineKey("m") != "machine:m" || VMKey("u") != "vm:u" {
		t.Fatal("unexpected keys")
	}
}

func TestStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "console-logins.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.SetCost(bcrypt.MinCost)
	if err := s.SetHashed(ContainerKey("web"), "dev", "hunter2hunter2"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLinux(MachineKey("vm"), "ubuntu"); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := s2.Get(ContainerKey("web"))
	if !ok || e.User != "dev" || e.Hash == "" || e.Mode != "" {
		t.Fatalf("container entry: %+v ok=%v", e, ok)
	}
	if strings.Contains(e.Hash, "hunter2") {
		t.Fatal("hash contains the password")
	}
	m, ok := s2.Get(MachineKey("vm"))
	if !ok || m.User != "ubuntu" || m.Mode != ModeLinux || m.Hash != "" {
		t.Fatalf("machine entry: %+v ok=%v", m, ok)
	}
	if _, ok := s2.Get("container:none"); ok {
		t.Fatal("unexpected entry")
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", fi.Mode().Perm())
	}
}

func TestStoreOverwriteAndDelete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	s, _ := Open(path)
	s.SetCost(bcrypt.MinCost)
	k := ContainerKey("web")
	if err := s.SetHashed(k, "a", "password1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHashed(k, "b", "password2"); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Get(k); e.User != "b" {
		t.Fatalf("user = %q", e.User)
	}
	if err := s.Delete(k); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(k); err != nil {
		t.Fatalf("deleting a missing key: %v", err)
	}
	s2, _ := Open(path)
	if _, ok := s2.Get(k); ok {
		t.Fatal("entry survived delete")
	}
}

func TestOpenMissingAndCorrupt(t *testing.T) {
	dir := t.TempDir()
	if s, err := Open(filepath.Join(dir, "none.json")); err != nil || s == nil {
		t.Fatalf("missing file: %v", err)
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(bad); err == nil {
		t.Fatal("corrupt file must fail")
	}
}

func TestMemoryStore(t *testing.T) {
	s := NewMemory()
	s.SetCost(bcrypt.MinCost)
	if err := s.SetHashed(ContainerKey("a"), "dev", "password1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get(ContainerKey("a")); !ok {
		t.Fatal("missing entry")
	}
	if err := s.Delete(ContainerKey("a")); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get(ContainerKey("a")); ok {
		t.Fatal("entry survived")
	}
}

func TestCheckHash(t *testing.T) {
	s := NewMemory()
	s.SetCost(bcrypt.MinCost)
	_ = s.SetHashed("k", "dev", "password1")
	e, _ := s.Get("k")
	if !CheckHash(e, "dev", "password1") {
		t.Fatal("good credentials rejected")
	}
	if CheckHash(e, "dev", "password2") {
		t.Fatal("wrong password accepted")
	}
	if CheckHash(e, "other", "password1") {
		t.Fatal("wrong user accepted")
	}
	if CheckHash(Entry{User: "dev", Mode: ModeLinux}, "dev", "password1") {
		t.Fatal("empty hash accepted")
	}
	if CheckHash(Entry{}, "", "") {
		t.Fatal("empty entry accepted")
	}
}

func TestValidateUser(t *testing.T) {
	for _, u := range []string{"a", "_x", "dev-1", strings.Repeat("a", 32)} {
		if err := ValidateUser(u); err != nil {
			t.Errorf("%q: %v", u, err)
		}
	}
	for _, u := range []string{"", "root", "Root", "1abc", strings.Repeat("a", 33), "a b", "-a", "a.b"} {
		err := ValidateUser(u)
		if err == nil {
			t.Errorf("%q accepted", u)
			continue
		}
		if !errors.Is(err, engine.ErrInvalid) {
			t.Errorf("%q: not an invalid error: %v", u, err)
		}
		if !strings.Contains(err.Error(), "console user must be 1–32 characters: lowercase letters, digits, '_' and '-', starting with a letter or '_', and not root") {
			t.Errorf("%q: message %q", u, err)
		}
	}
}

func TestValidatePassword(t *testing.T) {
	for _, p := range []string{strings.Repeat("a", 8), strings.Repeat("a", 72)} {
		if err := ValidatePassword(p); err != nil {
			t.Errorf("%d bytes: %v", len(p), err)
		}
	}
	for _, p := range []string{"", strings.Repeat("a", 7), strings.Repeat("a", 73)} {
		err := ValidatePassword(p)
		if err == nil || !errors.Is(err, engine.ErrInvalid) || !strings.Contains(err.Error(), "console password must be 8 to 72 bytes") {
			t.Errorf("%d bytes: %v", len(p), err)
		}
	}
}

func TestValidatePasswordRejectsLineBreaksAndNUL(t *testing.T) {
	for _, p := range []string{"Secret-123\nroot:xyz", "Secret-123\rx", "Secret-123\x00x"} {
		if err := ValidatePassword(p); !errors.Is(err, engine.ErrInvalid) {
			t.Errorf("%q: %v", p, err)
		}
	}
}
