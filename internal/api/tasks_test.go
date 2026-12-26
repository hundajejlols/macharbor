package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/tasklog"
)

func tasksServer(t *testing.T, p engine.Provider, mod func(*Options)) (*tsrv, *tasklog.Log) {
	t.Helper()
	log := tasklog.Open("")
	return newTestServerOpts(t, engine.NewRegistry(p), func(o *Options) {
		o.Tasks = log
		if mod != nil {
			mod(o)
		}
	}), log
}

func logged(l *tasklog.Log) string {
	var out []string
	for _, x := range l.Since(0).Tasks {
		out = append(out, strings.TrimSpace(fmt.Sprintf("%s %s %s by %s: %s %s", x.Action, x.Kind, x.Name, x.User, x.State, x.Error)))
	}
	return strings.Join(out, "\n")
}

func TestActionsAreLogged(t *testing.T) {
	f := &fake{ws: []engine.Workload{{ID: "orbstack/container/a1b2", Name: "web", Kind: engine.KindContainer}}}
	s, log := tasksServer(t, f, nil)
	for _, a := range []string{"start", "stop", "restart"} {
		s.do("POST", "/api/workloads/orbstack/container/a1b2/"+a, "")
	}
	f.err = nil
	s.do("DELETE", "/api/workloads/orbstack/container/a1b2", "")
	s.do("DELETE", "/api/workloads/orbstack/machine/dev", "")
	want := `start container web by admin: done
stop container web by admin: done
restart container web by admin: done
delete container web by admin: done
delete machine dev by admin: done`
	if got := logged(log); got != want {
		t.Fatalf("got:\n%s", got)
	}
}

func TestFailedActionIsLoggedWithItsReason(t *testing.T) {
	f := &projectFake{fake{err: &execx.ExitError{Code: 1, Stderr: "boom"}}}
	s, log := tasksServer(t, f, nil)
	rec := s.do("POST", "/api/projects/media/stop", "")
	if want := "stop compose media by admin: failed " + errText(t, rec); logged(log) != want || !strings.Contains(want, "boom") {
		t.Fatalf("got %q, want %q", logged(log), want)
	}
	f.err = nil
	s.do("DELETE", "/api/projects/media", "")
	if !strings.HasSuffix(logged(log), "\ndelete compose media by admin: done") {
		t.Fatal(logged(log))
	}
}

func TestRefusedRequestsAreNotLogged(t *testing.T) {
	f := &fake{}
	b := &fakeBackups{busy: true, blocked: "orbstack/container/a"}
	s, log := tasksServer(t, f, func(o *Options) { o.Backups = b })
	s.do("POST", "/api/workloads/orbstack/container/a/stop", "")
	s.do("DELETE", "/api/workloads/orbstack/container/a", "")
	s.do("POST", "/api/workloads/bad/stop", "")
	for _, err := range []error{engine.Invalid("bad"), engine.ErrNotFound, engine.ErrUnsupported} {
		f.err = err
		s.do("POST", "/api/workloads/orbstack/machine/b/stop", "")
	}
	if got := logged(log); got != "" {
		t.Fatal(got)
	}
	f.err = engine.Conflict("Two machines are already running")
	s.do("POST", "/api/workloads/orbstack/machine/b/start", "")
	if got := logged(log); got != "start machine b by admin: failed Two machines are already running" {
		t.Fatal(got)
	}
}

// The form shows these at once; nothing was done.
func TestRefusedCreationAndBusyBackupsAreNotLogged(t *testing.T) {
	c := &creatorFake{fake: fake{err: &engine.ConflictError{Field: "ports", Detail: "port 80 is used"}}}
	b := &fakeBackups{err: engine.Conflict("Another backup is running")}
	s, log := tasksServer(t, c, func(o *Options) { o.Backups = b })
	s.do("POST", "/api/containers", `{"name":"jf","image":"jellyfin"}`)
	s.do("DELETE", "/api/backups/web-1", "")
	if got := logged(log); got != "" {
		t.Fatal(got)
	}
}

func TestCreationsAreLoggedWithoutSecrets(t *testing.T) {
	c := &creatorFake{}
	s, log := tasksServer(t, c, nil)
	s.do("POST", "/api/containers", `{"name":"jf","image":"jellyfin","console":{"user":"bob","password":"Own-secret-9"}}`)
	s.do("POST", "/api/compose", `{"project":"p","yaml":"services: {}"}`)
	s.do("POST", "/api/machines", `{"distro":"ubuntu","name":"m"}`)
	want := "create container jf by admin: done\ncreate compose p by admin: done\ncreate machine m by admin: done"
	if got := logged(log); got != want {
		t.Fatalf("got:\n%s", got)
	}
	raw, _ := json.Marshal(log.Since(0))
	if strings.Contains(string(raw), "Own-secret-9") {
		t.Fatal("a password is in the log")
	}
}

func TestTimeoutAndClosedPageHaveAReason(t *testing.T) {
	if got := taskError(context.Background(), context.DeadlineExceeded); !strings.Contains(got, "too long") {
		t.Error(got)
	}
	late, stop := context.WithTimeout(context.Background(), 0)
	defer stop()
	if got := taskError(late, &execx.ExitError{Code: -1}); !strings.Contains(got, "too long") { // a killed command
		t.Error(got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := taskError(ctx, errors.New("signal: killed")); !strings.Contains(got, "browser") {
		t.Error(got)
	}
	if got := taskError(context.Background(), errors.New("/private/path")); got != "Internal error" {
		t.Error(got)
	}
}

func TestDeletedBackupIsLogged(t *testing.T) {
	b := &fakeBackups{}
	s, log := tasksServer(t, &fake{}, func(o *Options) { o.Backups = b })
	s.do("DELETE", "/api/backups/web-1", "")
	if got := logged(log); got != "delete backup web-1 by admin: done" {
		t.Fatal(got)
	}
}

func TestEventsSendTasksAndThenChanges(t *testing.T) {
	s, log := tasksServer(t, &fake{avail: true}, nil)
	log.Begin(context.Background(), "stop", "container", "old").End(tasklog.StateDone, "")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sc, closeFn := openStream(t, s, ctx)
	defer closeFn()
	next := func() (c tasklog.Changes) {
		t.Helper()
		for sc.Scan() {
			if sc.Text() != "event: tasks" {
				continue
			}
			sc.Scan()
			if err := json.Unmarshal([]byte(strings.TrimPrefix(sc.Text(), "data: ")), &c); err != nil {
				t.Fatal(err)
			}
			return c
		}
		t.Fatal("no tasks event")
		return c
	}
	if c := next(); !c.Reset || len(c.Tasks) != 1 || c.Tasks[0].Name != "old" {
		t.Fatalf("%+v", c)
	}
	log.Begin(context.Background(), "stop", "container", "new")
	if c := next(); c.Reset || len(c.Tasks) != 1 || c.Tasks[0].Name != "new" {
		t.Fatalf("%+v", c)
	}
}
