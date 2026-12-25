package engine

import (
	"context"
	"path/filepath"
	"testing"
)

type fakeAutoStarter struct {
	Provider
	runs int
}

func (f *fakeAutoStarter) SetAutoStart(context.Context, string, bool) error { return nil }
func (f *fakeAutoStarter) AutoStart(context.Context)                        { f.runs++ }

// A VM that the user stopped must stay off when only MacHarbor restarts.
func TestAutoStartRunsOncePerBoot(t *testing.T) {
	a, b := &fakeAutoStarter{}, &fakeAutoStarter{}
	r := NewRegistry(a, b)
	path := filepath.Join(t.TempDir(), "autostart-boot")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r.AutoStart(ctx, path, "boot-1") // cut off: must run again
	a.runs, b.runs = 0, 0
	for _, boot := range []string{"boot-1", "boot-1", "boot-2", "boot-2"} {
		r.AutoStart(context.Background(), path, boot)
	}
	if a.runs != 2 || b.runs != 2 {
		t.Fatalf("runs = %d, %d; want 2 each", a.runs, b.runs)
	}
}
