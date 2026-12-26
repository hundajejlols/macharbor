package backup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

func (e *env) logged() string {
	var out []string
	for _, x := range e.tasks.Since(0).Tasks {
		out = append(out, fmt.Sprintf("%s %s %s by %q %s", x.Action, x.Kind, x.Name, x.User, x.State))
	}
	return strings.Join(out, "\n")
}

func loggedEnv(t *testing.T) *env {
	t.Helper()
	e := autoEnv(t, 7)
	e.tasks = tasklog.Open("")
	e.open()
	return e
}

func TestJobsAreLogged(t *testing.T) {
	e := loggedEnv(t)
	ctx := tasklog.WithUser(context.Background(), "owner")
	id := e.d.add(spec{name: "app", image: "web:1", running: true})
	if err := e.m.StartBackup(ctx, cid(id), nil); err != nil {
		t.Fatal(err)
	}
	e.m.Wait()
	if err := e.m.StartRestore(ctx, e.newest().ID, ModeCopy); err != nil {
		t.Fatal(err)
	}
	e.m.Wait()
	if want := "backup container app by \"owner\" done\ncopy container app by \"owner\" done"; e.logged() != want {
		t.Fatalf("got:\n%s", e.logged())
	}
	if err := e.m.StartBackup(ctx, cid("nosuch"), nil); err == nil {
		t.Fatal("backed up nothing")
	}
	if n := len(e.tasks.Since(0).Tasks); n != 2 {
		t.Fatalf("a refused backup is in the log:\n%s", e.logged())
	}
}

func TestProgressOfAJobIsLogged(t *testing.T) {
	e := loggedEnv(t)
	e.d.volumes["db"] = files{"rows": "abc"}
	id := e.d.add(spec{name: "app", image: "web:1", running: true, binds: []string{"db:/db"}})
	e.d.onArchive = func(ctx context.Context) error {
		if x := e.tasks.Since(0).Tasks[0]; x.State != tasklog.StateRunning || x.Step == "" {
			t.Errorf("%+v", x)
		}
		_ = e.m.Cancel()
		<-ctx.Done()
		return ctx.Err()
	}
	e.backup(cid(id))
	if want := `backup container app by "" canceled`; e.logged() != want {
		t.Fatal(e.logged())
	}
}

func TestDailyRunIsLoggedWithoutAUser(t *testing.T) {
	e := loggedEnv(t)
	e.d.add(spec{name: "bad", image: "web:1", running: true})
	e.d.add(spec{name: "good", image: "web:1", running: true})
	e.d.fail["stop bad"] = errors.New("no way")
	e.at(2, 3)
	e.m.tick(context.Background())
	got := e.logged()
	if !strings.Contains(got, `backup container bad by "" failed`) || !strings.Contains(got, `backup container good by "" done`) {
		t.Fatal(got)
	}
	for _, x := range e.tasks.Since(0).Tasks {
		if x.Name == "bad" && !strings.Contains(x.Error, "no way") {
			t.Errorf("%+v", x)
		}
	}
}

// The daily run also tells about an object it could not even begin with.
func TestDailyBackupRefusedBeforeItBeganIsLogged(t *testing.T) {
	e := loggedEnv(t)
	e.d.add(spec{name: "app", image: "web:1", running: true})
	e.at(2, 3)
	old := autoReserve
	autoReserve = 1 << 62 // no disk has that much
	defer func() { autoReserve = old }()
	e.m.tick(context.Background())
	if want := `backup container app by "" failed`; e.logged() != want {
		t.Fatal(e.logged())
	}
	if e.tasks.Since(0).Tasks[0].Error == "" {
		t.Error("no reason")
	}
}

func TestVMBackupIsLoggedAsAVM(t *testing.T) {
	if got := logKind(KindTart) + logKind(KindQEMU) + logKind(KindCompose); got != "vmvmcompose" {
		t.Fatal(got)
	}
	_ = engine.KindVM
}

// Nobody asked to cancel it, and the user must learn how to go back.
func TestRestoreCutOffByAShutdownIsLoggedAsFailed(t *testing.T) {
	e := newEnv(t)
	_, _, m := e.app()
	e.tasks = tasklog.Open("")
	e.open()
	closed := false
	e.m.failSave = func(j journal) error {
		if j.Before == "" || len(j.Stopped) > 0 || closed { // the old app is still there
			return nil
		}
		closed = true
		e.m.Close(0)
		return nil
	}
	if err := e.m.StartRestore(context.Background(), m.ID, ModeReplace); err != nil {
		t.Fatal(err)
	}
	e.m.Wait()
	x := e.tasks.Since(0).Tasks[0]
	if x.State != tasklog.StateFailed || !strings.Contains(x.Error, "restore it with Replace to go back") {
		t.Fatalf("%+v", x)
	}
}

func TestDailyRunStoppedByAShutdownIsNotAFailure(t *testing.T) {
	e := loggedEnv(t)
	id := e.d.add(spec{name: "app", image: "web:1", running: true})
	e.m.Close(0)
	e.m.autoBackup(context.Background(), cid(id), 7)
	if got := e.logged(); got != "" {
		t.Fatal(got)
	}
}
