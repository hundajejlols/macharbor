package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/auth"
)

func stdin(t *testing.T, content string) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.WriteString(w, content); w.Close() }()
	t.Cleanup(func() { r.Close() })
	return r
}

func TestSetPasswordFromPipe(t *testing.T) {
	dir := t.TempDir()
	var out strings.Builder
	code := adminCmd([]string{"set-password", "--user", "admin", "--data-dir", dir}, stdin(t, "correct-horse-1\ncorrect-horse-1\n"), &out)
	if code != 0 {
		t.Fatal(code)
	}
	for _, want := range []string{"Administrator password has been set.", "Restart MacHarbor for the new password to take effect."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output %q lacks %q", out.String(), want)
		}
	}
	s, err := auth.OpenStore(filepath.Join(dir, "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !s.Check("admin", "correct-horse-1") {
		t.Fatal("password not stored")
	}
}

func TestSetPasswordMismatchAndShort(t *testing.T) {
	dir := t.TempDir()
	var out strings.Builder
	if code := adminCmd([]string{"set-password", "--user", "admin", "--data-dir", dir}, stdin(t, "correct-horse-1\ncorrect-horse-2\n"), &out); code != 1 || !strings.Contains(out.String(), "do not match") {
		t.Fatal(code, out.String())
	}
	if code := adminCmd([]string{"set-password", "--user", "admin", "--data-dir", dir}, stdin(t, "short\nshort\n"), io.Discard); code != 1 {
		t.Fatal(code)
	}
	if _, err := os.Stat(filepath.Join(dir, "admin.json")); err == nil {
		t.Fatal("file written on failure")
	}
}

func TestSetPasswordRequiresUser(t *testing.T) {
	if code := adminCmd([]string{"set-password"}, stdin(t, ""), io.Discard); code != 2 {
		t.Fatal(code)
	}
	if code := adminCmd([]string{"bogus"}, stdin(t, ""), io.Discard); code != 2 {
		t.Fatal(code)
	}
}
