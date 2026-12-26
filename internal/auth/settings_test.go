package auth

import (
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestSessionsTTLCanChange(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s := NewSessions(func() time.Time { return now })
	tok, _ := s.New("admin")
	s.SetTTL(time.Hour)
	now = now.Add(61 * time.Minute)
	if s.Valid(tok) {
		t.Fatal("still valid after the shorter lifetime")
	}
	tok, _ = s.New("admin")
	s.SetTTL(7 * 24 * time.Hour)
	now = now.Add(6 * 24 * time.Hour)
	if _, ok := s.Get(tok); !ok {
		t.Fatal("ended before the longer lifetime")
	}
}

func TestSessionsOthersAndKeepOnly(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s := NewSessions(func() time.Time { return now })
	old, _ := s.New("admin")
	now = now.Add(SessionTTL + time.Minute)
	mine, csrf := s.New("admin")
	other, _ := s.New("admin")
	if n := s.Others(mine); n != 1 { // the expired one does not count
		t.Fatalf("others = %d, want 1", n)
	}
	s.KeepOnly(mine, "anna")
	if s.Valid(other) || s.Valid(old) || s.Others(mine) != 0 {
		t.Fatal("another session is still there")
	}
	if got, ok := s.Get(mine); !ok || got.Username != "anna" || got.CSRF != csrf {
		t.Fatalf("own session: %+v %v", got, ok)
	}
}

func TestStoreRename(t *testing.T) {
	path := filepath.Join(t.TempDir(), "admin.json")
	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s.SetCost(bcrypt.MinCost)
	if s.Rename("anna") == nil {
		t.Fatal("renamed an account that does not exist")
	}
	if err := s.SetPassword("admin", "correct-horse-1"); err != nil {
		t.Fatal(err)
	}
	if s.Rename("") == nil {
		t.Fatal("empty name accepted")
	}
	if err := s.Rename("anna"); err != nil {
		t.Fatal(err)
	}
	again, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range []*Store{s, again} {
		if !st.Check("anna", "correct-horse-1") || st.Check("admin", "correct-horse-1") {
			t.Fatal("the new name does not count")
		}
	}
}
