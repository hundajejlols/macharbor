package autostart

import (
	"os"
	"testing"
)

func TestInstalledAndRemove(t *testing.T) {
	a := Agent{Home: t.TempDir(), Exe: t.TempDir() + "/a & b/macharbor"}
	if err := os.MkdirAll(a.Exe[:len(a.Exe)-len("/macharbor")], 0o755); err != nil {
		t.Fatal(err)
	}
	check := func(want State) {
		t.Helper()
		if got, err := a.State(); err != nil || got != want {
			t.Fatalf("state %v, %v; want %v", got, err, want)
		}
	}
	check(Off)
	if err := a.Remove(); err != nil {
		t.Fatal("removing nothing:", err)
	}
	if err := a.Write(); err != nil {
		t.Fatal(err)
	}
	check(On)

	// The file of another copy stays as it is.
	other := a
	other.Exe = "/elsewhere/macharbor"
	if got, _ := other.State(); got != OtherCopy {
		t.Fatalf("state %v, want OtherCopy", got)
	}
	if other.Remove() != ErrOtherCopy {
		t.Fatal("removed the file of another copy")
	}
	check(On)

	if err := a.Remove(); err != nil {
		t.Fatal(err)
	}
	check(Off)
}
