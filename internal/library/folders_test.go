package library

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestFolders(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"b", "A", ".hidden"} {
		_ = os.Mkdir(filepath.Join(root, d), 0o700)
	}
	_ = os.WriteFile(filepath.Join(root, "file"), nil, 0o600)
	_ = os.Symlink("/", filepath.Join(root, "link"))
	got, err := Folders(context.Background(), root+"/b/..")
	want := FolderList{Path: root, Parent: filepath.Dir(root), Folders: []Folder{{"A", root + "/A"}, {"b", root + "/b"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v %v", got, err)
	}
	for _, bad := range []string{"relative", root + "/gone", root + "/file"} {
		if _, err := Folders(context.Background(), bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
	home, _ := os.UserHomeDir()
	if got, err = Folders(context.Background(), ""); err != nil || got.Path != "" || len(got.Folders) == 0 || got.Folders[0].Path != home {
		t.Fatalf("%+v %v", got, err)
	}
	if got, _ = Folders(context.Background(), home); got.Parent != "" {
		t.Errorf("above the home folder comes the start, not %q", got.Parent)
	}
}
