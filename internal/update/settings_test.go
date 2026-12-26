package update

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCheckNow(t *testing.T) {
	e := newRunnerEnv(t)
	e.checker.Endpoint = "http://127.0.0.1:1"
	if err := e.Check(context.Background()); err == nil {
		t.Fatal("no error without an answer") // the fake has no list of releases
	}
	if !strings.Contains(e.Status().Latest, newTag) {
		t.Fatal("a failed check forgot what was known")
	}
	e.checker.Current = "dev"
	if err := e.Check(context.Background()); !errors.Is(err, ErrLocalBuild) {
		t.Fatalf("local build: %v", err)
	}
}

func TestDailyCheckCanBeOff(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	asked, tick := 0, make(chan time.Time)
	c := &Checker{Current: "v0.1.0", Endpoint: "http://127.0.0.1:1", Now: time.Now, After: func(time.Duration) <-chan time.Time { return tick },
		Daily: func() bool { asked++; return false }}
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	tick <- time.Now()
	tick <- time.Now() // taken only after the first round has ended
	stop()
	<-done
	if asked == 0 || !c.Status().CheckedAt.IsZero() {
		t.Fatalf("asked %d times, checked at %v", asked, c.Status().CheckedAt)
	}
}

func TestRunnerRollback(t *testing.T) {
	e := newRunnerEnv(t)
	if v, err := e.Previous(context.Background()); err != nil || v != "" {
		t.Fatalf("previous %q, %v; want none", v, err)
	}
	if err := os.WriteFile(e.in.Exe+".old", []byte(script("v0.0.9")), 0o755); err != nil {
		t.Fatal(err)
	}
	if v, err := e.Previous(context.Background()); err != nil || v != "v0.0.9" {
		t.Fatalf("previous %q, %v", v, err)
	}
	if err := e.Rollback(context.Background(), "v0.0.8"); err == nil || e.Status().State != "" {
		t.Fatalf("another version than the user saw: %v, state %q", err, e.Status().State)
	}
	if err := e.Rollback(context.Background(), "v0.0.9"); err != nil {
		t.Fatal(err)
	}
	e.Wait()
	if e.restarts.Load() != 1 {
		t.Fatal("no restart")
	}
	if v, _ := binaryVersion(context.Background(), e.in.Exe); v != "v0.0.9" {
		t.Fatalf("the binary is %s", v)
	}
	if err := e.Rollback(context.Background(), "v0.0.9"); !errors.Is(err, ErrBusy) {
		t.Fatalf("while restarting: %v", err)
	}
}
