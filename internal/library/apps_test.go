package library

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestEveryEntryIsSafeAndComplete(t *testing.T) {
	pinned := regexp.MustCompile(`:(v?\d+\.\d+[\w.-]*|19-vectorchord\d[\d.]+)$`)
	ids, ports := map[string]bool{}, map[int]bool{}
	for _, a := range Apps() {
		if ids[a.ID] || ports[a.port] {
			t.Errorf("%s: ID or port twice", a.ID)
		}
		ids[a.ID], ports[a.port] = true, true
		if a.Name == "" || a.What == "" || a.First == "" || a.Category == "" || len(a.Steps) == 0 || len(a.Parts) == 0 {
			t.Errorf("%s: something is missing", a.ID)
		}
		raw, err := a.compose(18099, "/Volumes/Media", "Etc/UTC", "0123456789abcdef")
		if err != nil {
			t.Fatal(err)
		}
		file := string(raw)
		for _, p := range a.Parts {
			if p.Name == "" || p.Size == 0 || !pinned.MatchString(p.image) {
				t.Errorf("%s: %+v has no name, size or version", a.ID, p)
			}
			if strings.Count(file, `image: "`+p.image+`"`) != 1 {
				t.Errorf("%s: %s is not used once", a.ID, p.image)
			}
		}
		for _, bad := range []string{"privileged", "docker.sock", "network_mode", "cap_add", "pid:", "devices", "latest", "<no value>"} {
			if strings.Contains(file, bad) {
				t.Errorf("%s: contains %s", a.ID, bad)
			}
		}
		if !strings.Contains(file, `"18099:`+a.internal+`"`) || strings.Count(file, "ports:") != 1 {
			t.Errorf("%s: publishes something else than its own port", a.ID)
		}
		// Whatever has no label stays after a failed install.
		n := len(a.Parts)
		vols := map[string]bool{}
		for _, v := range regexp.MustCompile(`(?m)^      - (\w+):/`).FindAllStringSubmatch(file, -1) {
			vols[v[1]] = true
		}
		if got := strings.Count(file, `macharbor.install: "0123456789abcdef"`); len(vols) == 0 || got != n+len(vols)+1 {
			t.Errorf("%s: %d install labels for %d containers, %d volumes and a network", a.ID, got, n, len(vols))
		}
		for what, want := range map[string]int{"image: ": n, "restart: unless-stopped": n, `macharbor.managed: "true"`: n, "macharbor.app: " + a.ID + "\n": 1, "macharbor.app: ": 1} {
			if got := strings.Count(file, what); got != want {
				t.Errorf("%s: %q %d times, not %d", a.ID, what, got, want)
			}
		}
		if asks := strings.Contains(file, "type: bind"); asks != (a.Folder != "") || asks != strings.Contains(file, "read_only: true") {
			t.Errorf("%s: a folder must be asked for, and be read-only", a.ID)
		}
		if a.Login != (a.password != "") || a.Login && !strings.Contains(file, a.password+`: "`) {
			t.Errorf("%s: the page cannot show the password", a.ID)
		}
		if _, err := os.Stat("../../web/public/apps/" + a.Icon); err != nil {
			t.Error(err)
		}
	}
}

func TestPasswordsAreNewEachTime(t *testing.T) {
	password := regexp.MustCompile(`(?m)^ +(\w*(?:PASSWORD|SECRET_KEY)\w*): "(.*)"$`)
	seen := map[string]string{}
	for _, id := range []string{"nextcloud", "paperless", "immich"} {
		a, _ := find(id)
		for range 2 {
			raw, err := a.compose(18099, "", "Etc/UTC", "0123456789abcdef")
			if err != nil {
				t.Fatal(err)
			}
			here := map[string]bool{}
			for _, m := range password.FindAllStringSubmatch(string(raw), -1) {
				if m[1] == a.password {
					if !regexp.MustCompile(`^([a-z2-9]{4}-){3}[a-z2-9]{4}$`).MatchString(m[2]) {
						t.Errorf("%s: %q is hard to type", id, m[2])
					}
				} else if !regexp.MustCompile(`^[A-Za-z0-9]{20,}$`).MatchString(m[2]) {
					t.Errorf("%s: %s is weak", id, m[1])
				}
				here[m[2]] = true
			}
			if len(here) == 0 {
				t.Errorf("%s: no password", id)
			}
			for p := range here {
				if seen[p] != "" {
					t.Errorf("%s: the password of %s again", id, seen[p])
				}
				seen[p] = id
			}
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
