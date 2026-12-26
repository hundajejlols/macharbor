package vmjob

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

func TestCreationIsLogged(t *testing.T) {
	log := tasklog.Open("")
	var m *Manager
	m = New(engine.NewRegistry(&fakeVMProvider{name: "tart", createFn: func(ctx context.Context, spec engine.VMSpec, on func(string, int)) (string, error) {
		on("cloning", 40)
		if x := log.Since(0).Tasks; x[len(x)-1].Step != "cloning" || *x[len(x)-1].Percent != 40 {
			t.Errorf("%+v", x)
		}
		switch spec.Name {
		case "bad":
			return "", errors.New("no space")
		case "stopped":
			_ = m.Cancel(m.Current().ID)
			<-ctx.Done()
			return "", ctx.Err()
		}
		return "x", nil
	}}))
	m.Tasks = log
	defer m.Close(time.Second)
	for name, want := range map[string]string{"good": tasklog.StateDone, "bad": tasklog.StateFailed, "stopped": tasklog.StateCanceled} {
		if _, err := m.Start(tasklog.WithUser(context.Background(), "owner"), engine.VMSpec{Engine: "tart", Name: name}); err != nil {
			t.Fatal(err)
		}
		m.wg.Wait()
		all := log.Since(0).Tasks
		x := all[len(all)-1]
		if x.Action != "create" || x.Kind != "vm" || x.Name != name || x.User != "owner" || x.State != want || (x.Error == "no space") != (name == "bad") {
			t.Errorf("%+v", x)
		}
	}
	if _, err := m.Start(context.Background(), engine.VMSpec{Engine: "nosuch"}); err == nil || len(log.Since(0).Tasks) != 3 {
		t.Error("a refused creation is in the log")
	}
}

// The request that asked for the VM ends long before the VM is ready.
func TestCreationOutlivesTheRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	m := New(engine.NewRegistry(&fakeVMProvider{name: "tart", createFn: func(jobCtx context.Context, _ engine.VMSpec, _ func(string, int)) (string, error) {
		cancel()
		return "x", jobCtx.Err()
	}}))
	if _, err := m.Start(ctx, engine.VMSpec{Engine: "tart", Name: "a"}); err != nil {
		t.Fatal(err)
	}
	m.wg.Wait()
	if j := m.Current(); j.State != StateDone {
		t.Fatalf("%+v", j)
	}
}
