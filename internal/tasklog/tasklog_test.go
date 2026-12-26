package tasklog

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

var bg = context.Background()

func names(es []Entry) string {
	var out []string
	for _, e := range es {
		out = append(out, e.Name+":"+e.State)
	}
	return strings.Join(out, " ")
}

func TestTaskFromBeginToEnd(t *testing.T) {
	l := Open(filepath.Join(t.TempDir(), "tasks.json"))
	h := l.Begin(WithUser(bg, "owner"), "backup", "container", "web")
	h.Progress("Copying", 40)
	e := l.Since(0).Tasks[0]
	if e.User != "owner" || e.State != StateRunning || e.Step != "Copying" || *e.Percent != 40 || e.End != nil || e.Start.IsZero() {
		t.Fatalf("%+v", e)
	}
	h.Progress("Copying", -1)
	if e := l.Since(0).Tasks[0]; e.Percent != nil {
		t.Fatalf("unknown progress has a percent: %+v", e)
	}
	h.End(StateDone, "", "one note")
	h.End(StateFailed, "too late")
	h.Progress("too late", 1)
	e = l.Since(0).Tasks[0]
	if e.State != StateDone || e.Error != "" || e.Step != "" || e.Percent != nil || e.End == nil || len(e.Notes) != 1 {
		t.Fatalf("%+v", e)
	}
	l.Begin(bg, "start", "vm", "box")
	if e := l.Since(0).Tasks[1]; e.User != "" {
		t.Fatalf("a task without a user has one: %+v", e)
	}
}

func TestReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.json")
	l := Open(path)
	l.Begin(bg, "stop", "container", "a").End(StateDone, "")
	l.Begin(bg, "create", "vm", "b") // MacHarbor is killed here
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatal(fi, err)
	}
	l = Open(path)
	es := l.Since(0).Tasks
	if names(es) != "a:done b:failed" || es[1].Error != interrupted || es[1].End != nil {
		t.Fatalf("%+v", es)
	}
	l.Begin(bg, "stop", "container", "c")
	if es := l.Since(0).Tasks; es[2].ID <= es[1].ID {
		t.Fatalf("an ID was used twice: %+v", es)
	}
}

func TestOldTasksAreDropped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.json")
	l := Open(path)
	for i := 0; i < 3; i++ {
		l.Begin(bg, "stop", "container", "old").End(StateDone, "")
	}
	l.max = 2
	long := l.Begin(bg, "backup", "container", "long")
	l.Begin(bg, "stop", "container", "x").End(StateDone, "")
	l.Begin(bg, "stop", "container", "y").End(StateDone, "")
	long.End(StateDone, "") // it is still running, so it stayed
	if got := names(l.Since(0).Tasks); got != "long:done y:done" {
		t.Fatal(got)
	}
	if got := names(Open(path).Since(0).Tasks); got != "long:done y:done" {
		t.Fatal(got)
	}
}

func TestDamagedAndUnwritableFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.json")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, filepath.Join(path, "no-folder", "tasks.json")} {
		l := Open(p)
		l.Begin(bg, "stop", "container", "a").End(StateDone, "")
		if got := names(l.Since(0).Tasks); got != "a:done" {
			t.Fatal(got)
		}
	}
}

func TestSince(t *testing.T) {
	l := Open("")
	a := l.Begin(bg, "stop", "container", "a")
	b := l.Begin(bg, "stop", "container", "b")
	first := l.Since(0)
	if !first.Reset || names(first.Tasks) != "a:running b:running" {
		t.Fatalf("%+v", first)
	}
	a.End(StateDone, "")
	c := l.Since(first.Rev)
	if c.Reset || names(c.Tasks) != "a:done" {
		t.Fatalf("%+v", c)
	}
	if c := l.Since(c.Rev); c.Reset || len(c.Tasks) != 0 {
		t.Fatalf("%+v", c)
	}
	b.Drop()
	b.End(StateDone, "")
	if c := l.Since(c.Rev); !c.Reset || names(c.Tasks) != "a:done" {
		t.Fatalf("%+v", c)
	}
}

func TestEmptyLogHasAList(t *testing.T) {
	if c := Open("").Since(0); !c.Reset || c.Tasks == nil {
		t.Fatalf("%+v", c)
	}
}

func TestWatch(t *testing.T) {
	l := Open("")
	ch, stop := l.Watch()
	woken := func() bool {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	}
	h := l.Begin(bg, "backup", "container", "a")
	h.Progress("Copying", 1)
	h.Progress("Copying", 2) // nobody reads: must not block
	if !woken() || woken() {
		t.Fatal("changes must be told once")
	}
	h.Progress("Copying", 2)
	if woken() {
		t.Fatal("nothing changed")
	}
	stop()
	h.End(StateDone, "")
	if woken() {
		t.Fatal("stopped watching")
	}
}

func TestLongErrorIsCut(t *testing.T) {
	l := Open("")
	l.Begin(bg, "create", "vm", "a").End(StateFailed, strings.Repeat("é", 3000))
	got := l.Since(0).Tasks[0].Error
	if n := utf8.RuneCountInString(got); n != maxText+1 || !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
		t.Fatal(n)
	}
}

func TestNilLog(t *testing.T) {
	var l *Log
	h := l.Begin(bg, "stop", "container", "a")
	h.Progress("x", 1)
	h.End(StateDone, "")
	h.Drop()
}
