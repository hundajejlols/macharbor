package backup

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
)

func (e *env) plan(id string) Plan {
	e.t.Helper()
	p, err := e.m.Plan(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func TestPlanOfAContainer(t *testing.T) {
	e := newEnv(t)
	small := e.folderWith("config", files{"a": "12345"})
	big := e.folderWith("movies", files{"film": "x"})
	if err := os.Truncate(filepath.Join(big, "film"), largeFolder+1); err != nil { // sparse
		t.Fatal(err)
	}
	e.d.volumes["db"] = files{"rows": "abc"}
	id := e.d.add(spec{name: "app", image: "web:1", running: true, binds: []string{small + ":/config", big + ":/media", "db:/db"}})
	p := e.plan(cid(id))
	want := Plan{Kind: "container", Name: "app", Containers: []string{"app"}, Running: true, AppBytes: 3, Folders: []PlanFolder{
		{Path: small, Bytes: 5, Known: true, Selected: true},
		{Path: big, Bytes: largeFolder + 1, Known: true},
	}}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("got  %+v\nwant %+v", p, want)
	}
}

func TestPlanCoversTheWholeComposeProject(t *testing.T) {
	e := newEnv(t)
	l := map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.oneoff": "False"}
	web := e.d.add(spec{name: "shop-web-1", image: "web:1", running: true, labels: l})
	e.d.add(spec{name: "shop-db-1", image: "web:1", labels: l})
	e.d.add(spec{name: "shop-run-1", image: "web:1", labels: map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.oneoff": "True"}})
	e.d.add(spec{name: "other", image: "web:1"})
	p := e.plan(cid(web))
	if p.Kind != "compose" || p.Name != "shop" || !reflect.DeepEqual(p.Containers, []string{"shop-db-1", "shop-web-1"}) {
		t.Errorf("%+v", p)
	}
}

func TestPlanLeavesOutSocketsAndSystemPaths(t *testing.T) {
	e := newEnv(t)
	dir, err := os.MkdirTemp("/tmp", "mhb")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	id := e.d.add(spec{name: "app", image: "web:1", binds: []string{filepath.Join(dir, "s") + ":/s", "/etc/localtime:/etc/localtime:ro", "/var/run/docker.sock:/var/run/docker.sock"}})
	if p := e.plan(cid(id)); len(p.Folders) != 0 {
		t.Errorf("%+v", p.Folders)
	}
}

func TestPlanExplainsFoldersThatCannotBeCopied(t *testing.T) {
	e := newEnv(t)
	gone := filepath.Join(e.home, "gone")
	id := e.d.add(spec{name: "app", image: "web:1", binds: []string{e.home + ":/all", gone + ":/gone"}})
	e.d.volumes["nas"] = files{}
	f := e.plan(cid(id)).Folders
	if len(f) != 2 || f[0].Selected || f[1].Selected || !strings.Contains(f[0].Reason, "backup folder") || !strings.Contains(f[1].Reason, "does not exist") {
		t.Fatalf("%+v", f)
	}
	if err := e.m.StartBackup(context.Background(), cid(id), []string{e.home}); !errors.Is(err, engine.ErrInvalid) {
		t.Errorf("a folder holding the backups was accepted: %v", err)
	}
}

func TestPlanOffersNetworkVolumesUnticked(t *testing.T) {
	e := newEnv(t)
	id := e.d.add(spec{name: "app", image: "web:1", binds: []string{"nas:/nas"}})
	v := e.d.volumeMeta["nas"]
	v.Options = map[string]string{"type": "nfs", "device": ":/films"}
	e.d.volumeMeta["nas"] = v
	f := e.plan(cid(id)).Folders
	if len(f) != 1 || f[0].Path != "nas" || !f[0].Volume || f[0].Selected {
		t.Errorf("%+v", f)
	}
}

func TestPlanRemembersTheChoice(t *testing.T) {
	e := newEnv(t)
	a, b := e.folderWith("a", files{"x": "1"}), e.folderWith("b", files{"x": "1"})
	id := e.d.add(spec{name: "app", image: "web:1", binds: []string{a + ":/a", b + ":/b"}})
	e.mustBackup(cid(id), b)
	e.open()
	f := e.plan(cid(id)).Folders
	if f[0].Selected || !f[1].Selected {
		t.Errorf("%+v", f)
	}
}

func TestPlanRefusesContainersThatDeleteThemselves(t *testing.T) {
	e := newEnv(t)
	id := e.d.add(spec{name: "app", image: "web:1", running: true, host: map[string]any{"AutoRemove": true}})
	_, err := e.m.Plan(context.Background(), cid(id))
	var ce *engine.ConflictError
	if !errors.As(err, &ce) || !strings.Contains(ce.Detail, "--rm") {
		t.Errorf("err = %v", err)
	}
}

func TestPlanOfUnknownObjects(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{"", "x", "orbstack/container/nope", "orbstack/machine/nope", "other/container/x", "orbstack/vm/x"} {
		if _, err := e.m.Plan(context.Background(), id); !errors.Is(err, engine.ErrNotFound) {
			t.Errorf("Plan(%q) = %v", id, err)
		}
	}
}

func TestPlanOfAMachine(t *testing.T) {
	e := newEnv(t)
	e.machines.content["box"], e.machines.running["box"] = "disk", true
	want := Plan{Kind: "machine", Name: "box", Running: true, AppBytes: 10, Containers: []string{}, Folders: []PlanFolder{}}
	if p := e.plan("orbstack/machine/box"); !reflect.DeepEqual(p, want) {
		t.Errorf("%+v", p)
	}
}

func TestLookingAtTheBackupsDoesNotMakeTheDefaultFolder(t *testing.T) {
	e := newEnv(t)
	if err := os.RemoveAll(e.folder); err != nil {
		t.Fatal(err)
	}
	s := e.m.Status(context.Background())
	if !s.Available || s.Error != "" || s.FreeBytes == 0 || !s.SameDisk {
		t.Errorf("status = %+v, want a folder that can be used", s)
	}
	if _, err := os.Stat(e.folder); !os.IsNotExist(err) {
		t.Errorf("the folder exists after a look at it: %v", err)
	}
}
