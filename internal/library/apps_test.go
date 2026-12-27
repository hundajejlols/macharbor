package library

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestEveryEntryIsSafeAndComplete(t *testing.T) {
	ids, ports := map[string]bool{}, map[int]bool{}
	for _, a := range Apps() {
		if ids[a.ID] || ports[a.port] {
			t.Errorf("%s: ID or port twice", a.ID)
		}
		ids[a.ID], ports[a.port] = true, true
		if a.Name == "" || a.What == "" || a.First == "" || a.Category == "" || len(a.Steps) == 0 || a.Size == 0 {
			t.Errorf("%s: something is missing", a.ID)
		}
		if !regexp.MustCompile(`:\d+\.\d+[\w.-]*$`).MatchString(a.image) {
			t.Errorf("%s: %s is not pinned to a version", a.ID, a.image)
		}
		raw, err := a.compose(18099, "/Volumes/Media", "Etc/UTC", "0123456789abcdef")
		if err != nil {
			t.Fatal(err)
		}
		file := string(raw)
		for _, bad := range []string{"privileged", "docker.sock", "network_mode", "cap_add", "pid:", "devices", "latest"} {
			if strings.Contains(file, bad) {
				t.Errorf("%s: contains %s", a.ID, bad)
			}
		}
		for _, need := range []string{"restart: unless-stopped", `"18099:` + a.internal + `"`, "macharbor.app: " + a.ID + "\n", `image: "` + a.image + `"`} {
			if !strings.Contains(file, need) {
				t.Errorf("%s: no %s", a.ID, need)
			}
		}
		// Whatever has no label stays after a failed install.
		vols := len(regexp.MustCompile(`(?m)^      - \w+:/`).FindAllString(file, -1))
		if got := strings.Count(file, `macharbor.install: "0123456789abcdef"`); vols == 0 || got != vols+2 {
			t.Errorf("%s: %d install labels for %d volumes, a container and a network", a.ID, got, vols)
		}
		if asks := strings.Contains(file, "type: bind"); asks != (a.Folder != "") || asks != strings.Contains(file, "read_only: true") {
			t.Errorf("%s: a folder must be asked for, and be read-only", a.ID)
		}
		if _, err := os.Stat("../../web/public/apps/" + a.ID + ".svg"); err != nil {
			t.Error(err)
		}
	}
}

func TestAFolderEndsUpAsItself(t *testing.T) {
	a, _ := find("jellyfin")
	for _, folder := range []string{`/Volumes/My "best" films: a#1`, "/x/$HOME/${A}", "/x/two\nlines", "/x/\u0142\u00f3\u017c\u0105"} {
		raw, err := a.compose(1, folder, "", "")
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(`(?m)^        source: (".*")$`).FindSubmatch(raw)
		if m == nil {
			t.Fatalf("no source in %s", raw)
		}
		var got string
		if err := json.Unmarshal(m[1], &got); err != nil {
			t.Fatal(err)
		}
		if strings.ReplaceAll(got, "$$", "$") != folder || strings.Count(got, "$") != 2*strings.Count(folder, "$") {
			t.Errorf("%q became %q", folder, got)
		}
	}
}

func TestRepository(t *testing.T) {
	for in, want := range map[string]string{"a/b:1": "a/b", "docker.io/a/b": "a/b", "host:5000/b": "host:5000/b"} {
		if got := repository(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}
