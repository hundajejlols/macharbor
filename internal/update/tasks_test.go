package update

import (
	"context"
	"testing"

	"github.com/hundajejlols/macharbor/internal/tasklog"
)

func TestUpdateAndRestartAreLogged(t *testing.T) {
	e := newRunnerEnv(t)
	e.Tasks = tasklog.Open("")
	ctx := tasklog.WithUser(context.Background(), "owner")
	if err := e.Start(ctx, newTag); err != nil {
		t.Fatal(err)
	}
	e.waitState(t, stateInstalled)
	if err := e.Restart(ctx); err != nil {
		t.Fatal(err)
	}
	e.Wait()
	all := e.Tasks.Since(0).Tasks
	if len(all) != 2 {
		t.Fatalf("%+v", all)
	}
	for i, action := range []string{"update", "restart"} {
		if x := all[i]; x.Action != action || x.Kind != "panel" || x.Name != newTag || x.User != "owner" || x.State != tasklog.StateDone {
			t.Errorf("%+v", x)
		}
	}
}

func TestUpdateStoppedByAShutdownIsCanceled(t *testing.T) {
	e := newRunnerEnv(t)
	e.Tasks = tasklog.Open("")
	r := e.Runner
	r.task = r.Tasks.Begin(context.Background(), "update", "panel", newTag)
	e.stop()
	r.mu.Lock()
	r.fail(newTag, context.Canceled)
	r.mu.Unlock()
	if x := e.Tasks.Since(0).Tasks[0]; x.State != tasklog.StateCanceled || x.Error != "" {
		t.Errorf("%+v", x)
	}
}

func TestFailedUpdateIsLogged(t *testing.T) {
	e := newRunnerEnv(t)
	e.Tasks = tasklog.Open("")
	e.in.Exe = ""
	e.start(t)
	e.waitState(t, stateFailed)
	e.Wait()
	if x := e.Tasks.Since(0).Tasks[0]; x.State != tasklog.StateFailed || x.Error != e.Status().Error || x.Error == "" {
		t.Errorf("%+v", x)
	}
}
