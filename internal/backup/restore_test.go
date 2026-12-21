package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/dockerapi"
	"github.com/hundajejlols/macharbor/internal/engine"
)

// app is a container with one of everything; then its data changes.
func (e *env) app() (id, cfg string, m Manifest) {
	e.t.Helper()
	cfg = e.folderWith("config", files{"a.conf": "v1"})
	e.d.volumes["db"] = files{"rows": "v1"}
	e.d.volumeMeta["db"] = dockerapi.Volume{Name: "db", Driver: "local", Labels: map[string]string{"keep": "me"}}
	id = e.d.add(spec{name: "app", image: "web:1", running: true, binds: []string{cfg + ":/config", "db:/db:ro"},
		changed: files{"/srv/x": "v1"}, host: map[string]any{"PortBindings": map[string]any{"80/tcp": []any{map[string]any{"HostPort": "8080"}}}}})
	m = e.mustBackup(cid(id), cfg)
	writeFolder(cfg, files{"a.conf": "v2", "new": "v2"})
	e.d.volumes["db"] = files{"rows": "v2", "extra": "v2"}
	e.d.find(id).changed = files{"/srv/x": "v2"}
	e.d.log = nil
	return id, cfg, m
}

func TestRestoreAsACopyLeavesTheOriginalAlone(t *testing.T) {
	e := newEnv(t)
	id, cfg, m := e.app()
	j := e.restore(m.ID, "copy")
	if j.State != "done" || j.Result != "app-copy" {
		t.Fatalf("%+v", j)
	}
	if !e.d.find(id).running || e.d.volumes["db"]["rows"] != "v2" || !reflect.DeepEqual(readFolder(cfg), files{"a.conf": "v2", "new": "v2"}) {
		t.Error("the original changed")
	}
	c := e.d.find("app-copy")
	if c == nil || c.running {
		t.Fatalf("copy: %+v", c)
	}
	if e.d.volumes["db-copy"]["rows"] != "v1" || readFolder(cfg + "-copy")["a.conf"] != "v1" || c.changed["/srv/x"] != "v1" {
		t.Errorf("copy data: %v %v %v", e.d.volumes["db-copy"], readFolder(cfg+"-copy"), c.changed)
	}
	if _, src := c.mounted("/db"); src != "db-copy" {
		t.Errorf("volume %q", src)
	}
	if _, src := c.mounted("/config"); src != cfg+"-copy" {
		t.Errorf("folder %q", src)
	}
	host := c.insp["HostConfig"].(map[string]any)
	if host["RestartPolicy"].(map[string]any)["Name"] != "no" || host["PortBindings"] == nil {
		t.Errorf("%v", host)
	}
	if h := c.insp["Config"].(map[string]any)["Hostname"]; h != c.id[:12] {
		t.Errorf("the copy kept the hostname %v", h)
	}
	if e.restore(m.ID, "copy").Result != "app-copy2" {
		t.Error("the second copy needs its own name")
	}
}

func TestReplaceBringsEverythingBack(t *testing.T) {
	e := newEnv(t)
	id, cfg, m := e.app()
	if j := e.restore(m.ID, "replace"); j.State != "done" {
		t.Fatalf("%+v", j)
	}
	c := e.d.find("app")
	if c == nil || c.id == id || !c.running || c.changed["/srv/x"] != "v1" {
		t.Fatalf("%+v", c)
	}
	if !reflect.DeepEqual(e.d.volumes["db"], files{"rows": "v1"}) || !reflect.DeepEqual(readFolder(cfg), files{"a.conf": "v1"}) {
		t.Errorf("data: %v %v", e.d.volumes["db"], readFolder(cfg))
	}
	if e.d.volumeMeta["db"].Labels["keep"] != "me" {
		t.Error("the volume lost its labels")
	}
	host := c.insp["HostConfig"].(map[string]any)
	if host["RestartPolicy"].(map[string]any)["Name"] != "unless-stopped" {
		t.Errorf("%v", host["RestartPolicy"])
	}
	if l, _ := filepath.Glob(cfg + ".*"); len(l) != 0 {
		t.Errorf("left behind: %q", l)
	}
	// The state from before the restore can be brought back.
	before := e.newest()
	if before.Trigger != "before-restore" || before.ID == m.ID {
		t.Fatalf("%+v", before)
	}
	if j := e.restore(before.ID, "replace"); j.State != "done" {
		t.Fatalf("%+v", j)
	}
	if e.d.volumes["db"]["extra"] != "v2" || readFolder(cfg)["new"] != "v2" || e.d.find("app").changed["/srv/x"] != "v2" {
		t.Error("undo did not work")
	}
}

func TestReplaceOfADeletedObject(t *testing.T) {
	e := newEnv(t)
	id, cfg, m := e.app()
	e.d.Remove(context.Background(), id)
	delete(e.d.volumes, "db")
	os.RemoveAll(cfg)
	if j := e.restore(m.ID, "replace"); j.State != "done" {
		t.Fatalf("%+v", j)
	}
	if !e.d.find("app").running || e.d.volumes["db"]["rows"] != "v1" || readFolder(cfg)["a.conf"] != "v1" {
		t.Error("not restored")
	}
	if n := len(e.m.Status(context.Background()).Backups); n != 1 {
		t.Errorf("%d backups: nothing existed to back up first", n)
	}
}

func TestDamagedBackupChangesNothing(t *testing.T) {
	for _, damage := range []func(string) error{
		func(p string) error { return os.WriteFile(p, []byte("junk"), 0o600) },
		os.Remove,
	} {
		e := newEnv(t)
		id, cfg, m := e.app()
		if err := damage(filepath.Join(e.folder, m.ID, m.Data[0].File.Name)); err != nil {
			t.Fatal(err)
		}
		j := e.restore(m.ID, "replace")
		if j.State != "failed" || !strings.Contains(j.Error, "damaged") {
			t.Errorf("%+v", j)
		}
		if !e.d.find(id).running || e.d.volumes["db"]["rows"] != "v2" || readFolder(cfg)["a.conf"] != "v2" || len(e.d.log) != 0 {
			t.Errorf("something changed: %q", e.d.log)
		}
	}
}

func TestReplaceRefusesDataUsedByAnotherContainer(t *testing.T) {
	e := newEnv(t)
	id, cfg, m := e.app()
	for _, bind := range []string{"db:/x", cfg + ":/x", filepath.Dir(cfg) + ":/x", cfg + "/sub:/x"} {
		o := e.d.add(spec{name: "neighbour", image: "web:1", binds: []string{bind}})
		j := e.restore(m.ID, "replace")
		if j.State != "failed" || !strings.Contains(j.Error, "neighbour") || !e.d.find(id).running {
			t.Errorf("%s: %+v", bind, j)
		}
		e.d.Remove(context.Background(), o)
	}
}

func TestReplaceRefusesANameTakenByAnotherObject(t *testing.T) {
	e := newEnv(t)
	id, _, m := e.app()
	e.d.Remove(context.Background(), id)
	e.d.add(spec{name: "app", image: "web:1", labels: map[string]string{"com.docker.compose.project": "x"}})
	if j := e.restore(m.ID, "replace"); j.State != "failed" || !strings.Contains(j.Error, "app") {
		t.Errorf("%+v", j)
	}
}

func TestFailedReplacePutsTheFoldersBack(t *testing.T) {
	e := newEnv(t)
	_, cfg, m := e.app()
	e.d.fail["put db"] = errors.New("write error")
	j := e.restore(m.ID, "replace")
	before := e.newest()
	if j.State != "failed" || !strings.Contains(j.Error, "write error") || !strings.Contains(j.Error, before.ID) || before.Trigger != "before-restore" {
		t.Errorf("%+v %+v", j, before)
	}
	if !reflect.DeepEqual(readFolder(cfg), files{"a.conf": "v2", "new": "v2"}) {
		t.Errorf("%v", readFolder(cfg))
	}
	if l, _ := filepath.Glob(cfg + ".*"); len(l) != 0 {
		t.Errorf("left behind: %q", l)
	}
	delete(e.d.fail, "put db")
	if j := e.restore(before.ID, "replace"); j.State != "done" || e.d.volumes["db"]["rows"] != "v2" {
		t.Errorf("the way back: %+v", j)
	}
}

func TestReplaceThatCannotStartKeepsTheOldApp(t *testing.T) {
	// The backup of the current state fails, so nothing may be replaced.
	e := newEnv(t)
	id, cfg, m := e.app()
	e.d.fail["archive db"] = errors.New("read error")
	if j := e.restore(m.ID, "replace"); j.State != "failed" {
		t.Errorf("%+v", j)
	}
	if !e.d.find(id).running || e.d.volumes["db"]["rows"] != "v2" || readFolder(cfg)["a.conf"] != "v2" {
		t.Error("the current app changed")
	}
}

func TestFailedCopyLeavesNothing(t *testing.T) {
	e := newEnv(t)
	_, cfg, m := e.app()
	e.d.fail["create app-copy"] = errors.New("no")
	if j := e.restore(m.ID, "copy"); j.State != "failed" {
		t.Errorf("%+v", j)
	}
	if e.d.volumes["db-copy"] != nil || len(e.d.containers) != 1 {
		t.Error("left a volume or a container")
	}
	if _, err := os.Stat(cfg + "-copy"); !os.IsNotExist(err) {
		t.Error("left a folder")
	}
}

func TestRestoreFetchesTheRightImage(t *testing.T) {
	e := newEnv(t)
	_, _, m := e.app()
	// web:1 has moved on to a newer image since the backup.
	delete(e.d.images, "sha256:web")
	e.d.images["sha256:web2"] = dockerapi.Image{ID: "sha256:web2", RepoTags: []string{"web:1"}}
	if j := e.restore(m.ID, "copy"); j.State != "done" {
		t.Fatalf("%+v", j)
	}
	if got := e.d.find("app-copy").insp["Image"]; got != "sha256:web" || !slices.Contains(e.d.log, "pull web@sha256:web") {
		t.Errorf("image %v, log %q", got, e.d.log)
	}
}

func TestRestoreLoadsASavedImage(t *testing.T) {
	e := newEnv(t)
	e.d.images["sha256:mine"] = dockerapi.Image{ID: "sha256:mine", RepoTags: []string{"mine:latest"}}
	id := e.d.add(spec{name: "a", image: "mine:latest"})
	m := e.mustBackup(cid(id))
	e.d.Remove(context.Background(), id)
	delete(e.d.images, "sha256:mine")
	if j := e.restore(m.ID, "replace"); j.State != "done" {
		t.Fatalf("%+v", j)
	}
	if e.d.find("a").insp["Config"].(map[string]any)["Image"] != "mine:latest" {
		t.Error("the image lost its name")
	}
}

// project is a two-service Compose project created in MacHarbor.
func (e *env) project() (id string, m Manifest) {
	e.t.Helper()
	file := filepath.Join(e.dataDir, "compose", "shop", "compose.yaml")
	os.MkdirAll(filepath.Dir(file), 0o700)
	os.WriteFile(file, []byte("services: {}"), 0o600)
	l := func(svc, deps string) map[string]string {
		return map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.service": svc, "com.docker.compose.depends_on": deps,
			"com.docker.compose.project.config_files": file, "com.docker.compose.project.working_dir": filepath.Dir(file)}
	}
	e.d.networks["shop_default"] = dockerapi.Network{Name: "shop_default", Driver: "bridge", Labels: map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.network": "default"}}
	e.d.volumes["shop_db"] = files{"rows": "v1"}
	e.d.volumeMeta["shop_db"] = dockerapi.Volume{Name: "shop_db", Driver: "local", Labels: map[string]string{"com.docker.compose.project": "shop"}}
	db := e.d.add(spec{name: "shop-db-1", image: "web:1", running: true, labels: l("db", ""), binds: []string{"shop_db:/db"},
		host:     map[string]any{"NetworkMode": "shop_default"},
		networks: map[string]any{"shop_default": map[string]any{"Aliases": []any{"shop-db-1", "db"}, "IPAMConfig": map[string]any{"IPv4Address": "192.0.2.9"}}}})
	id = e.d.add(spec{name: "shop-web-1", image: "web:1", running: true, labels: l("web", "db:service_started:false"),
		host: map[string]any{"NetworkMode": "container:" + db}, networks: map[string]any{}})
	return id, e.mustBackup(cid(id))
}

func TestCopyOfAProjectIsAProjectOfItsOwn(t *testing.T) {
	e := newEnv(t)
	_, m := e.project()
	if j := e.restore(m.ID, "copy"); j.State != "done" || j.Result != "shop-copy" {
		t.Fatalf("%+v", j)
	}
	db, web := e.d.find("shop-copy-db-1"), e.d.find("shop-copy-web-1")
	if db == nil || web == nil || db.running || web.running {
		t.Fatalf("%+v %+v", db, web)
	}
	if e.d.volumes["shop-copy_db"]["rows"] != "v1" || e.d.volumeMeta["shop-copy_db"].Labels["com.docker.compose.project"] != "shop-copy" {
		t.Errorf("%+v", e.d.volumeMeta)
	}
	if n := e.d.networks["shop-copy_default"]; n.Labels["com.docker.compose.project"] != "shop-copy" {
		t.Errorf("%+v", e.d.networks)
	}
	labels := db.insp["Config"].(map[string]any)["Labels"].(map[string]any)
	file := filepath.Join(e.dataDir, "compose", "shop-copy", "compose.yaml")
	if labels["com.docker.compose.project"] != "shop-copy" || labels["com.docker.compose.project.config_files"] != file {
		t.Errorf("%v", labels)
	}
	if b, _ := os.ReadFile(file); string(b) != "services: {}" {
		t.Errorf("compose file %q", b)
	}
	if got := web.insp["HostConfig"].(map[string]any)["NetworkMode"]; got != "container:"+db.id {
		t.Errorf("web uses the network of %v", got)
	}
	ep := db.insp["NetworkSettings"].(map[string]any)["Networks"].(map[string]any)["shop-copy_default"].(map[string]any)
	if ep["IPAMConfig"] != nil || !reflect.DeepEqual(ep["Aliases"], []any{"db"}) {
		t.Errorf("%v", ep)
	}
}

func TestReplaceOfAProject(t *testing.T) {
	e := newEnv(t)
	_, m := e.project()
	e.d.volumes["shop_db"] = files{"rows": "v2"}
	os.RemoveAll(filepath.Join(e.dataDir, "compose", "shop"))
	delete(e.d.networks, "shop_default")
	e.d.log = nil
	if j := e.restore(m.ID, "replace"); j.State != "done" {
		t.Fatalf("%+v", j)
	}
	db, web := e.d.find("shop-db-1"), e.d.find("shop-web-1")
	if !db.running || !web.running || e.d.volumes["shop_db"]["rows"] != "v1" || len(e.d.containers) != 2 {
		t.Error("not restored")
	}
	if _, ok := e.d.networks["shop_default"]; !ok {
		t.Error("the network is missing")
	}
	if b, _ := os.ReadFile(filepath.Join(e.dataDir, "compose", "shop", "compose.yaml")); string(b) != "services: {}" {
		t.Errorf("compose file %q", b)
	}
	if slices.Index(e.d.log, "start shop-db-1") > slices.Index(e.d.log, "start shop-web-1") {
		t.Errorf("order: %q", e.d.log)
	}
	ep := db.insp["NetworkSettings"].(map[string]any)["Networks"].(map[string]any)["shop_default"].(map[string]any)
	if ep["IPAMConfig"] == nil {
		t.Error("the fixed address was lost")
	}
}

func TestRestoreOfUnknownBackupsAndModes(t *testing.T) {
	e := newEnv(t)
	_, _, m := e.app()
	if err := e.m.StartRestore(context.Background(), "../x", "copy"); !errors.Is(err, engine.ErrNotFound) {
		t.Error(err)
	}
	if err := e.m.StartRestore(context.Background(), m.ID, "overwrite"); !errors.Is(err, engine.ErrInvalid) {
		t.Error(err)
	}
}

func TestInterruptedReplacePutsTheFoldersBack(t *testing.T) {
	e := newEnv(t)
	cfg := e.folderWith("config", files{"half": "written"})
	old := e.folderWith("config.macharbor-old", files{"a": "v2"})
	if err := e.m.saveJournal(journal{Action: "restore", Name: "app", Aside: []aside{{From: cfg, To: old}}, Before: "app-before"}); err != nil {
		t.Fatal(err)
	}
	e.open()
	if err := e.m.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(readFolder(cfg), files{"a": "v2"}) {
		t.Errorf("%v", readFolder(cfg))
	}
	if j := e.m.Status(context.Background()).Job; !strings.Contains(j.Error, "app-before") {
		t.Errorf("%+v", j)
	}
}

func TestMachineBackupAndRestore(t *testing.T) {
	e := newEnv(t)
	e.machines.content["box"], e.machines.running["box"] = "v1", true
	m := e.mustBackup("orbstack/machine/box")
	if m.Kind != "machine" || m.Machine == nil || m.Machine.File.Bytes != 2 {
		t.Fatalf("%+v", m)
	}
	e.machines.content["box"] = "v2"
	if j := e.restore(m.ID, "copy"); j.State != "done" || j.Result != "box-copy" || e.machines.content["box-copy"] != "v1" || e.machines.content["box"] != "v2" || e.machines.running["box-copy"] {
		t.Errorf("%+v %v", j, e.machines.content)
	}
	e.machines.log = nil
	if j := e.restore(m.ID, "replace"); j.State != "done" {
		t.Fatalf("%+v", j)
	}
	if e.machines.content["box"] != "v1" || !e.machines.running["box"] || len(e.machines.content) != 2 {
		t.Errorf("%v %v", e.machines.content, e.machines.running)
	}
	want := []string{"export box", "import box-restore", "remove box", "rename box-restore box", "start box"}
	if !reflect.DeepEqual(e.machines.log, want) {
		t.Errorf("%q", e.machines.log)
	}
}

func TestMachineStaysWhenTheImportFails(t *testing.T) {
	e := newEnv(t)
	e.machines.content["box"] = "v1"
	m := e.mustBackup("orbstack/machine/box")
	e.machines.fail["import box-restore"] = errors.New("bad file")
	if j := e.restore(m.ID, "replace"); j.State != "failed" || e.machines.content["box"] != "v1" {
		t.Errorf("%+v %v", j, e.machines.content)
	}
}

func TestReplaceKeepsTheLeftoverDataOfADeletedContainer(t *testing.T) {
	// Deleting a container in the panel keeps its volumes and folders, and the
	// restore overwrites them.
	e := newEnv(t)
	id, cfg, m := e.app()
	e.d.Remove(context.Background(), id)
	if j := e.restore(m.ID, "replace"); j.State != "done" || e.d.volumes["db"]["rows"] != "v1" {
		t.Fatalf("%+v", j)
	}
	before := e.newest()
	if before.Trigger != "before-restore" {
		t.Fatalf("%+v", before)
	}
	if j := e.restore(before.ID, "replace"); j.State != "done" {
		t.Fatalf("%+v", j)
	}
	if e.d.volumes["db"]["rows"] != "v2" || readFolder(cfg)["new"] != "v2" || e.d.find("app") == nil {
		t.Error("the leftover data was lost")
	}
}

func TestMountedFilesAndNestedFolders(t *testing.T) {
	e := newEnv(t)
	all := e.folderWith("all", files{"x": "v1", "sub/y": "v1"})
	conf := filepath.Join(e.folderWith("etc", nil), "app.conf")
	os.WriteFile(conf, []byte("v1"), 0o640)
	sub := filepath.Join(all, "sub")
	id := e.d.add(spec{name: "app", image: "web:1", binds: []string{sub + ":/sub", all + ":/all", conf + ":/app.conf:ro"}})
	m := e.mustBackup(cid(id), all, sub, conf)
	change := func() {
		writeFolder(all, files{"x": "v2", "sub/y": "v2", "sub/z": "v2"})
		os.WriteFile(conf, []byte("v2"), 0o640)
	}
	change()
	if j := e.restore(m.ID, "copy"); j.State != "done" {
		t.Fatalf("%+v", j)
	}
	c := e.d.find("app-copy")
	if _, src := c.mounted("/sub"); src != all+"-copy/sub" {
		t.Errorf("the inner folder went to %s", src)
	}
	if b, _ := os.ReadFile(conf + "-copy"); string(b) != "v1" || readFolder(all + "-copy")["sub/y"] != "v1" || readFolder(all)["x"] != "v2" {
		t.Error("wrong data in the copy")
	}
	if j := e.restore(m.ID, "replace"); j.State != "done" {
		t.Fatalf("%+v", j)
	}
	if b, _ := os.ReadFile(conf); string(b) != "v1" || !reflect.DeepEqual(readFolder(all), files{"x": "v1", "sub/y": "v1"}) {
		t.Errorf("%q %v", b, readFolder(all))
	}
	if fi, _ := os.Stat(conf); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", fi.Mode())
	}
	if l, _ := filepath.Glob(filepath.Join(e.home, "*", "*.macharbor-old*")); len(l) != 0 {
		t.Errorf("left behind %q", l)
	}
}

func TestReplaceOfAFolderBehindASymlink(t *testing.T) {
	e := newEnv(t)
	real := e.folderWith("real", files{"a": "v1"})
	link := filepath.Join(e.home, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	id := e.d.add(spec{name: "app", image: "web:1", binds: []string{link + ":/data"}})
	m := e.mustBackup(cid(id), link)
	writeFolder(real, files{"a": "v2"})
	if j := e.restore(m.ID, "replace"); j.State != "done" {
		t.Fatalf("%+v", j)
	}
	if to, err := os.Readlink(link); err != nil || to != real || readFolder(real)["a"] != "v1" {
		t.Errorf("%q %v %v", to, err, readFolder(real))
	}
}

func TestReplaceWaitsUntilOrbStackSeesTheNewFolder(t *testing.T) {
	e := newEnv(t)
	_, cfg, m := e.app()
	e.d.lag = 2
	if j := e.restore(m.ID, "replace"); j.State != "done" || !reflect.DeepEqual(readFolder(cfg), files{"a.conf": "v1"}) {
		t.Errorf("%+v %v", j, readFolder(cfg))
	}
}

func TestReplaceWaitsUntilOrbStackSeesTheNewFile(t *testing.T) {
	e := newEnv(t)
	conf := filepath.Join(e.folderWith("etc", nil), "app.conf")
	os.WriteFile(conf, []byte("v1"), 0o600)
	id := e.d.add(spec{name: "app", image: "web:1", binds: []string{conf + ":/app.conf"}})
	m := e.mustBackup(cid(id), conf)
	e.d.lag = 2
	if j := e.restore(m.ID, "replace"); j.State != "done" || e.d.lag != 0 {
		t.Errorf("%+v, lag %d", j, e.d.lag)
	}
}
