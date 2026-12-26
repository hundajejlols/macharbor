package backup

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
)

// autoEnv has the daily run at 03:00 turned on the evening before.
func autoEnv(t *testing.T, keep int) *env {
	t.Helper()
	e := newEnv(t)
	e.now = time.Date(2026, 1, 1, 20, 0, 0, 0, time.UTC)
	if err := e.m.SetAuto(Auto{Enabled: true, Time: "03:00", Keep: keep}); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) at(day, hour int) { e.now = time.Date(2026, 1, day, hour, 0, 0, 0, time.UTC) }

func (e *env) auto() AutoStatus { return e.m.Status(context.Background()).Auto }

func (e *env) names(trigger string) []string {
	var out []string
	for _, b := range e.m.Status(context.Background()).Backups {
		if b.Trigger == trigger {
			out = append(out, b.Name)
		}
	}
	slices.Sort(out)
	return out
}

func TestAutoIsOffAtFirst(t *testing.T) {
	e := newEnv(t)
	e.d.add(spec{name: "app", image: "web:1", running: true})
	e.m.tick(context.Background())
	a := e.auto()
	if a.Enabled || a.Time != "03:00" || a.Keep != 7 || a.Next != nil || a.Last != nil || len(e.names(TriggerAuto)) != 0 {
		t.Errorf("%+v", a)
	}
}

func TestAutoBacksUpEverythingThatRuns(t *testing.T) {
	e := autoEnv(t, 7)
	e.d.add(spec{name: "app", image: "web:1", running: true})
	e.d.add(spec{name: "off", image: "web:1"})
	shop := map[string]string{composeProject: "shop"}
	e.d.add(spec{name: "shop-web-1", image: "web:1", running: true, labels: shop})
	e.d.add(spec{name: "shop-db-1", image: "web:1", labels: shop})
	e.d.add(spec{name: "shop-run", image: "web:1", running: true, labels: map[string]string{composeProject: "shop", composeOneoff: "True"}})
	e.d.add(spec{name: "loader", image: "web:1", running: true, labels: map[string]string{InternalLabel: "true"}})
	e.machines.content["box"], e.machines.running["box"] = "disk", true
	e.machines.content["idle"] = "disk"

	e.at(1, 23)
	e.m.tick(context.Background())
	if got := e.names(TriggerAuto); len(got) != 0 {
		t.Fatalf("ran before its time: %q", got)
	}
	if n := e.auto().Next; n == nil || !n.Equal(time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)) {
		t.Errorf("next = %v", n)
	}
	e.at(2, 3)
	e.m.tick(context.Background())
	if got := e.names(TriggerAuto); !slices.Equal(got, []string{"app", "box", "shop"}) {
		t.Fatalf("backed up %q", got)
	}
	if a := e.auto(); a.Last == nil || a.Last.Done != 3 || len(a.Last.Problems) != 0 || a.Last.Finished == nil || a.Running {
		t.Errorf("%+v", a.Last)
	}
	e.at(2, 12)
	e.m.tick(context.Background())
	if n := len(e.names(TriggerAuto)); n != 3 {
		t.Errorf("ran twice in a day: %d backups", n)
	}
}

func TestAutoMakesUpAMissedRunAfterARestart(t *testing.T) {
	e := autoEnv(t, 7)
	e.d.add(spec{name: "app", image: "web:1", running: true})
	e.at(4, 15)
	e.open()
	e.m.tick(context.Background())
	e.m.tick(context.Background())
	if n := len(e.names(TriggerAuto)); n != 1 {
		t.Errorf("%d backups", n)
	}
}

func TestChangingTheTimeDoesNotStartARun(t *testing.T) {
	e := autoEnv(t, 7)
	e.d.add(spec{name: "app", image: "web:1", running: true})
	e.at(2, 1)
	if err := e.m.SetAuto(Auto{Enabled: true, Time: "00:30", Keep: 3}); err != nil {
		t.Fatal(err)
	}
	e.m.tick(context.Background())
	if n := len(e.names(TriggerAuto)); n != 0 {
		t.Errorf("%d backups", n)
	}
	if a := e.auto(); !a.Next.Equal(time.Date(2026, 1, 3, 0, 30, 0, 0, time.UTC)) || a.Keep != 3 {
		t.Errorf("%+v", a)
	}
}

func TestChangingTheNumberKeepsAMissedRun(t *testing.T) {
	e := autoEnv(t, 7)
	e.d.add(spec{name: "app", image: "web:1", running: true})
	e.at(2, 5)
	if err := e.m.SetAuto(Auto{Enabled: true, Time: "03:00", Keep: 3}); err != nil {
		t.Fatal(err)
	}
	e.m.tick(context.Background())
	if n := len(e.names(TriggerAuto)); n != 1 {
		t.Errorf("%d backups", n)
	}
}

func TestAutoDeletesOnlyItsOwnOldBackups(t *testing.T) {
	e := autoEnv(t, 2)
	id := e.d.add(spec{name: "app", image: "web:1", running: true})
	other := e.d.add(spec{name: "other", image: "web:1", running: true})
	manual := e.mustBackup(cid(id)).ID
	e.at(2, 3)
	e.m.tick(context.Background())
	e.d.find(other).running = false // its only backup stays
	for day := 3; day <= 6; day++ {
		e.at(day, 3)
		e.m.tick(context.Background())
	}
	if got := e.names(TriggerAuto); !slices.Equal(got, []string{"app", "app", "other"}) {
		t.Errorf("kept %q", got)
	}
	var days []int
	for _, b := range e.m.Status(context.Background()).Backups {
		if b.Trigger == TriggerAuto && b.Name == "app" {
			days = append(days, b.Created.Day())
		}
		if b.ID == manual {
			manual = ""
		}
	}
	if !slices.Equal(days, []int{6, 5}) || manual != "" {
		t.Errorf("days %v, manual gone: %q", days, manual)
	}
}

func TestAutoGoesOnAfterAFailure(t *testing.T) {
	e := autoEnv(t, 1)
	bad := e.d.add(spec{name: "bad", image: "web:1", running: true})
	e.d.add(spec{name: "good", image: "web:1", running: true})
	e.at(2, 3)
	e.m.tick(context.Background())
	e.d.fail["stop bad"] = errors.New("no way")
	e.at(3, 3)
	e.m.tick(context.Background())
	l := e.auto().Last
	if l.Done != 1 || len(l.Problems) != 1 || l.Problems[0].Name != "bad" || !strings.Contains(l.Problems[0].Error, "no way") {
		t.Errorf("%+v", l)
	}
	if got := e.names(TriggerAuto); !slices.Equal(got, []string{"bad", "good"}) {
		t.Errorf("the last good backup must stay: %q", got)
	}
	if p := l.Problems[0]; p.Outcome != OutcomeMissed || p.Kind != "container" {
		t.Errorf("%+v, want a missed container", p)
	}
	if !e.d.find(bad).running {
		t.Error("the app was left stopped")
	}
}

func TestAutoWaitsForTheEngineAndTheDrive(t *testing.T) {
	e := autoEnv(t, 7)
	e.d.add(spec{name: "app", image: "web:1", running: true})
	e.machines.listErr = engine.Conflict("OrbStack is not running")
	e.at(2, 3)
	e.m.tick(context.Background())
	if a := e.auto(); a.Problem != "OrbStack is not running" || a.Last != nil {
		t.Errorf("%+v", a)
	}
	e.machines.listErr = nil
	e.m.tick(context.Background())
	if a := e.auto(); a.Problem != "" || a.Last == nil || a.Last.Done != 1 {
		t.Errorf("%+v", a)
	}
}

func TestAutoLeavesOutWhatCannotBeBackedUp(t *testing.T) {
	e := autoEnv(t, 7)
	e.d.add(spec{name: "tool", image: "web:1", running: true, host: map[string]any{"AutoRemove": true}})
	e.at(2, 3)
	e.m.tick(context.Background())
	if l := e.auto().Last; l.Done != 0 || len(l.Problems) != 0 {
		t.Errorf("%+v", l)
	}
}

func TestAutoDoesNotRememberFoldersForTheUser(t *testing.T) {
	e := autoEnv(t, 7)
	cfg := e.folderWith("config", files{"a.conf": "v1"})
	movies := e.folderWith("movies", files{"film": "x"})
	id := e.d.add(spec{name: "app", image: "web:1", running: true, binds: []string{cfg + ":/config", movies + ":/media"}})
	e.mustBackup(cid(id), cfg) // the user left the movies out
	e.at(2, 3)
	e.m.tick(context.Background())
	for _, b := range e.m.Status(context.Background()).Backups {
		if !slices.Equal(b.Skipped, []string{movies}) {
			t.Errorf("%s skipped %q", b.Trigger, b.Skipped)
		}
	}
	if a := e.auto(); !a.Enabled {
		t.Error("remembering the folders turned the daily run off")
	}

	e.d.add(spec{name: "fresh", image: "web:1", running: true, binds: []string{cfg + ":/config"}})
	e.at(3, 3)
	e.m.tick(context.Background())
	if c := e.m.choice("container/fresh"); c != nil {
		t.Errorf("saved as the user's choice: %v", c)
	}
}

func TestCancelEndsTheWholeRun(t *testing.T) {
	e := autoEnv(t, 7)
	e.d.volumes["a"], e.d.volumes["b"] = files{"x": "1"}, files{"x": "1"}
	e.d.add(spec{name: "a", image: "web:1", running: true, binds: []string{"a:/data"}})
	e.d.add(spec{name: "b", image: "web:1", running: true, binds: []string{"b:/data"}})
	reached := make(chan struct{}, 2)
	e.d.onArchive = func(ctx context.Context) error { reached <- struct{}{}; <-ctx.Done(); return ctx.Err() }
	e.at(2, 3)
	done := make(chan struct{})
	go func() { defer close(done); e.m.tick(context.Background()) }()
	<-reached
	if !e.m.Running() || !e.auto().Running {
		t.Error("the run is not shown as running")
	}
	if err := e.m.Cancel(); err != nil {
		t.Fatal(err)
	}
	<-done
	if l := e.auto().Last; !l.Canceled || l.Done != 0 || len(l.Problems) != 0 || e.m.Running() {
		t.Errorf("%+v", l)
	}
	if len(reached) != 0 {
		t.Error("the next object was started")
	}
}

func TestStoppingTheServerEndsTheRun(t *testing.T) {
	e := autoEnv(t, 7)
	e.d.volumes["a"] = files{"x": "1"}
	id := e.d.add(spec{name: "a", image: "web:1", running: true, binds: []string{"a:/data"}})
	reached := make(chan struct{})
	e.d.onArchive = func(ctx context.Context) error { close(reached); <-ctx.Done(); return ctx.Err() }
	e.at(2, 3)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); e.m.RunAuto(ctx, time.Millisecond) }()
	<-reached
	cancel()
	<-done
	if !e.d.find(id).running {
		t.Error("the app was left stopped")
	}
	if l := e.auto().Last; l == nil || l.Finished != nil || l.Canceled {
		t.Errorf("%+v, want an interrupted run", l)
	}
}

func TestAutoLeavesSomeSpaceFree(t *testing.T) {
	defer func(n int64) { autoReserve = n }(autoReserve)
	autoReserve = 1 << 62
	e := autoEnv(t, 7)
	id := e.d.add(spec{name: "app", image: "web:1", running: true})
	e.at(2, 3)
	e.m.tick(context.Background())
	if l := e.auto().Last; len(l.Problems) != 1 || !strings.Contains(l.Problems[0].Error, "must stay free") {
		t.Errorf("%+v", l)
	}
	e.mustBackup(cid(id)) // the user may still use the rest
}

func TestSetAutoRefusesNonsense(t *testing.T) {
	e := newEnv(t)
	for _, a := range []Auto{{true, "25:00", 7}, {true, "3", 7}, {true, "", 7}, {true, "03:00", 0}, {true, "03:00", 366}} {
		var bad *engine.InvalidError
		if err := e.m.SetAuto(a); !errors.As(err, &bad) {
			t.Errorf("%+v: %v", a, err)
		}
	}
}

// A remark about a good backup must not look like a missing one.
func TestAutoTellsARemarkFromAMissedBackup(t *testing.T) {
	e := autoEnv(t, 7)
	e.d.add(spec{name: "shop-web-1", image: "web:1", running: true, labels: map[string]string{
		composeProject: "shop", composeFiles: filepath.Join(t.TempDir(), "gone.yaml"),
	}})
	e.at(2, 3)
	e.m.tick(context.Background())
	l := e.auto().Last
	if l.Done != 1 || len(l.Problems) != 1 {
		t.Fatalf("%+v", l)
	}
	if p := l.Problems[0]; p.Outcome != OutcomeBackedUp || p.Kind != "compose" || p.Name != "shop" {
		t.Errorf("%+v", p)
	}
}

func TestAutoBacksUpRunningVMs(t *testing.T) {
	e := autoEnv(t, 1)
	e.d.add(spec{name: "app", image: "web:1", running: true})
	e.tart.add("x", "t", true)
	e.qemu.add("x", "q", true)
	e.qemu.add("off", "q", false)
	for day := 2; day < 4; day++ {
		e.at(day, 3)
		e.m.tick(context.Background())
	}
	if a := e.auto(); a.Last == nil || a.Last.Done != 3 || len(a.Last.Problems) != 0 {
		t.Fatalf("%+v", a.Last)
	}
	var kinds []string
	for _, b := range e.m.Status(context.Background()).Backups {
		kinds = append(kinds, b.Kind)
	}
	if !slices.Equal(kinds, []string{KindQEMU, KindTart, KindContainer}) { // newest first
		t.Errorf("kinds = %v", kinds)
	}
}

func TestAutoWaitsForOrbStackThenBacksUpVMs(t *testing.T) {
	e := autoEnv(t, 7)
	e.tart.add("web", "t", true)
	e.d.fail["containers"] = engine.Conflict("OrbStack is not running")
	for _, minute := range []int{0, 20} {
		e.at(2, 3)
		e.now = e.now.Add(time.Duration(minute) * time.Minute)
		e.m.tick(context.Background())
		if a := e.auto(); a.Problem != "OrbStack is not running" || a.Last != nil {
			t.Fatalf("after %d minutes: %+v", minute, a)
		}
	}
	e.now = e.now.Add(11 * time.Minute)
	e.m.tick(context.Background())
	a := e.auto()
	want := []AutoProblem{{Name: "OrbStack", Error: "OrbStack is not running", Outcome: OutcomeMissed}}
	if a.Problem != "" || a.Last == nil || a.Last.Done != 1 || !slices.Equal(a.Last.Problems, want) {
		t.Errorf("%+v, last = %+v", a, a.Last)
	}
	// The next day it waits again.
	e.at(3, 3)
	e.m.tick(context.Background())
	if a := e.auto(); a.Problem == "" {
		t.Errorf("%+v", a)
	}
}

func TestAutoWithoutVMsStillWaitsForOrbStack(t *testing.T) {
	e := autoEnv(t, 7)
	e.tart.add("web", "t", false)
	e.d.fail["containers"] = engine.Conflict("OrbStack is not running")
	for hour := 3; hour < 6; hour++ {
		e.at(2, hour)
		e.m.tick(context.Background())
	}
	if a := e.auto(); a.Problem != "OrbStack is not running" || a.Last != nil {
		t.Errorf("%+v", a)
	}
}

func TestAutoSkipsAnEngineThatIsNotInstalled(t *testing.T) {
	e := autoEnv(t, 7)
	e.tart.fail["list"] = errors.New("not installed")
	e.qemu.add("web", "q", true)
	e.at(2, 3)
	e.m.tick(context.Background())
	if a := e.auto(); a.Last == nil || a.Last.Done != 1 || len(a.Last.Problems) != 0 {
		t.Errorf("%+v", a.Last)
	}
}

func TestAutoReportsAVMThatCannotBeBackedUp(t *testing.T) {
	e := autoEnv(t, 7)
	e.tart.add("web", "t", true)
	e.tart.fail["archive"] = engine.Conflict("started outside MacHarbor")
	e.at(2, 3)
	e.m.tick(context.Background())
	want := []AutoProblem{{Kind: KindTart, Name: "web", Error: "started outside MacHarbor", Outcome: OutcomeMissed}}
	if a := e.auto(); a.Last == nil || !slices.Equal(a.Last.Problems, want) {
		t.Errorf("%+v", a.Last)
	}
}

func TestAutoWithoutOrbStackInstalled(t *testing.T) {
	e := autoEnv(t, 7)
	e.m.o.HasOrbStack = func() bool { return false }
	e.d.fail["containers"] = errors.New("no socket")
	e.tart.add("web", "t", true)
	e.at(2, 3)
	e.m.tick(context.Background())
	if a := e.auto(); a.Last == nil || a.Last.Done != 1 || len(a.Last.Problems) != 0 {
		t.Errorf("%+v", a)
	}
}
