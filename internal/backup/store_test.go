package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
)

func putManifest(t *testing.T, folder, id, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(folder, id), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, id, "backup.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestListIgnoresWhatIsNotABackup(t *testing.T) {
	e := newEnv(t)
	os.MkdirAll(filepath.Join(e.folder, "holiday photos"), 0o755)
	putManifest(t, e.folder, ".partial-x", `{"format":1,"id":".partial-x","kind":"container","name":"x"}`)
	putManifest(t, e.folder, "broken", `{`)
	putManifest(t, e.folder, "newer", `{"format":99,"id":"newer","kind":"container","name":"x"}`)
	putManifest(t, e.folder, "ok", `{"format":1,"id":"ok","kind":"container","name":"x"}`)
	l := e.m.Status(context.Background()).Backups
	if len(l) != 1 || l[0].ID != "ok" {
		t.Errorf("%+v", l)
	}
}

func TestManifestWithPathsOutsideItsFolderIsRejected(t *testing.T) {
	e := newEnv(t)
	putManifest(t, e.folder, "evil", `{"format":1,"id":"evil","kind":"machine","name":"x","machine":{"file":{"name":"../../secret"}}}`)
	if l := e.m.Status(context.Background()).Backups; len(l) != 0 {
		t.Errorf("%+v", l)
	}
}

func TestDeleteRemovesOnlyBackups(t *testing.T) {
	e := newEnv(t)
	photos := filepath.Join(e.folder, "photos")
	os.MkdirAll(photos, 0o755)
	outside := e.folderWith("outside", files{"backup.json": `{"format":1,"id":"outside","kind":"container","name":"x"}`})
	putManifest(t, e.folder, "ok", `{"format":1,"id":"ok","kind":"container","name":"x"}`)
	for _, id := range []string{"photos", "../outside", "..", ".", "", "missing"} {
		if err := e.m.Delete(id); !errors.Is(err, engine.ErrNotFound) {
			t.Errorf("Delete(%q) = %v", id, err)
		}
	}
	for _, p := range []string{photos, outside} {
		if _, err := os.Stat(p); err != nil {
			t.Error(err)
		}
	}
	if err := e.m.Delete("ok"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.folder, "ok")); !os.IsNotExist(err) {
		t.Errorf("still there: %v", err)
	}
}

func TestChangingTheFolder(t *testing.T) {
	e := newEnv(t)
	for _, bad := range []string{"", "relative/x", "/"} {
		if err := e.m.SetFolder(bad); !errors.Is(err, engine.ErrInvalid) {
			t.Errorf("SetFolder(%q) = %v", bad, err)
		}
	}
	if err := e.m.SetFolder("~/usb/backups"); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(e.home, "usb", "backups")
	e.open() // the choice survives a restart
	st := e.m.Status(context.Background())
	if st.Folder != want || !st.Available || st.FreeBytes == 0 || !st.SameDisk {
		t.Errorf("%+v", st)
	}
	if fi, err := os.Stat(want); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("%v %v", fi, err)
	}
}

func TestMissingChosenFolderIsReportedAndNotCreated(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Join(e.home, "usb")
	if err := e.m.SetFolder(dir); err != nil {
		t.Fatal(err)
	}
	os.Remove(dir) // the drive was unplugged
	id := e.d.add(spec{name: "app", image: "web:1", running: true})
	st := e.m.Status(context.Background())
	if st.Available || st.Error == "" {
		t.Errorf("%+v", st)
	}
	err := e.m.StartBackup(context.Background(), cid(id), nil)
	if err == nil || !strings.Contains(err.Error(), "not available") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("the folder was created on the Mac's own disk")
	}
}
