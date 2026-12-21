package backup_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/backup"
	"github.com/hundajejlols/macharbor/internal/dockerapi"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/orbstack"
)

// TestWithOrbStack runs against the real engine, only on request:
// MACHARBOR_TEST_ORBSTACK=1 go test -run TestWithOrbStack ./internal/backup
// It creates and removes only objects whose names start with mhbtest.
func TestWithOrbStack(t *testing.T) {
	if os.Getenv("MACHARBOR_TEST_ORBSTACK") == "" {
		t.Skip("MACHARBOR_TEST_ORBSTACK is not set")
	}
	home, _ := os.UserHomeDir()
	root := t.TempDir()
	run := func(name string, args ...string) string {
		t.Helper()
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	docker := func(args ...string) string {
		t.Helper()
		return run("docker", append([]string{"--context", "orbstack"}, args...)...)
	}
	clean := func() {
		quiet := func(name string, args ...string) string {
			out, _ := exec.Command(name, args...).Output()
			return string(out)
		}
		for _, id := range strings.Fields(quiet("docker", "ps", "-aq", "--filter", "name=mhbtest")) {
			quiet("docker", "rm", "-f", id)
		}
		for _, v := range strings.Fields(quiet("docker", "volume", "ls", "-q", "--filter", "name=mhbtest")) {
			quiet("docker", "volume", "rm", v)
		}
		for _, n := range strings.Fields(quiet("docker", "network", "ls", "-q", "--filter", "name=mhbtest")) {
			quiet("docker", "network", "rm", n)
		}
		quiet("docker", "rmi", "mhbtest-local:1")
		for _, m := range []string{"mhbtest-m", "mhbtest-m-copy", "mhbtest-m-restore"} {
			quiet("orb", "delete", "-f", m)
		}
	}
	clean()
	t.Cleanup(clean)

	composeDir := filepath.Join(root, "data", "compose")
	mustDir := func(p string) {
		t.Helper()
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustDir(composeDir)
	prov := orbstack.New(execx.OSRunner{}, "docker", "orb", composeDir)
	m, err := backup.New(backup.Options{Docker: dockerapi.New(filepath.Join(home, ".orbstack/run/docker.sock")), Machines: prov.Machines(),
		DataDir: filepath.Join(root, "data"), DefaultFolder: filepath.Join(root, "backups"), ComposeDir: composeDir, Home: home, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id := func(name string) string {
		t.Helper()
		return "orbstack/container/" + docker("inspect", "-f", "{{.Id}}", name)
	}
	finish := func(err error) backup.Job {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		m.Wait()
		j := *m.Status(ctx).Job
		if j.State != backup.JobDone || len(j.Notes) != 0 {
			t.Fatalf("job: %+v", j)
		}
		return j
	}

	t.Run("container", func(t *testing.T) {
		cfg := filepath.Join(root, "cfg dir")
		mustDir(cfg)
		os.WriteFile(filepath.Join(cfg, "a.conf"), []byte("v1"), 0o644)
		os.WriteFile(filepath.Join(root, "one.conf"), []byte("v1"), 0o600)
		// An image that exists only here.
		docker("run", "--name", "mhbtest-build", "alpine:latest", "sh", "-c", "echo local > /local")
		docker("commit", "mhbtest-build", "mhbtest-local:1")
		docker("rm", "mhbtest-build")
		docker("run", "-d", "--init", "--name", "mhbtest-app", "--restart", "unless-stopped", "-m", "64m", "-e", "A=1", "-p", "18999:80", "--user", "1000:1000", "-w", "/srv",
			"-v", "mhbtest-db:/db", "-v", "/anon", "-v", cfg+":/cfg:ro", "--mount", "type=bind,source="+filepath.Join(root, "one.conf")+",target=/one.conf",
			"mhbtest-local:1", "sleep", "600")
		docker("exec", "-u", "0", "mhbtest-app", "sh", "-c", "echo v1 > /db/rows && chown 1000:1000 /db/rows && chmod 640 /db/rows && ln -s rows /db/link && echo v1 > /srv/inner && echo v1 > /anon/x")
		j := finish(m.StartBackup(ctx, id("mhbtest-app"), []string{cfg, filepath.Join(root, "one.conf")}))
		if docker("inspect", "-f", "{{.State.Running}}", "mhbtest-app") != "true" {
			t.Fatal("not running after the backup")
		}
		before := docker("inspect", "-f", "{{json .Config}} {{json .HostConfig}}", "mhbtest-app")
		docker("exec", "-u", "0", "mhbtest-app", "sh", "-c", "echo v2 > /db/rows; echo new > /db/new; echo v2 > /srv/inner; echo v2 > /anon/x")
		os.WriteFile(filepath.Join(cfg, "a.conf"), []byte("v2"), 0o644)
		os.WriteFile(filepath.Join(root, "one.conf"), []byte("v2"), 0o600)

		if c := finish(m.StartRestore(ctx, j.Result, "copy")); c.Result != "mhbtest-app-copy" {
			t.Errorf("%+v", c)
		}
		show := "cat /db/rows /srv/inner /anon/x /cfg/a.conf /one.conf /local; ls /db; stat -c '%u:%g %a' /db/rows; readlink /db/link; echo $A; id -u"
		const v1 = "v1\nv1\nv1\nv1v1local\nlink\nrows\n1000:1000 640\nrows\n1\n1000"
		docker("rm", "-f", "mhbtest-app") // frees the port for the copy
		docker("rmi", "-f", "mhbtest-local:1")
		docker("start", "mhbtest-app-copy")
		if got := docker("exec", "mhbtest-app-copy", "sh", "-c", show); got != v1 {
			t.Errorf("copy:\n%s", got)
		}
		docker("rm", "-f", "mhbtest-app-copy")

		finish(m.StartRestore(ctx, j.Result, "replace"))
		if got := docker("exec", "mhbtest-app", "sh", "-c", show); got != v1 {
			t.Errorf("replaced:\n%s", got)
		}
		after := docker("inspect", "-f", "{{json .Config}} {{json .HostConfig}}", "mhbtest-app")
		if a, b := normal(before), normal(after); a != b {
			t.Errorf("settings changed\nbefore %s\nafter  %s", a, b)
		}
		undo := m.Status(ctx).Backups[0]
		if undo.Trigger != backup.TriggerBeforeRestore {
			t.Fatalf("%+v", undo)
		}
		finish(m.StartRestore(ctx, undo.ID, "replace"))
		docker("start", "mhbtest-app")
		if got := docker("exec", "mhbtest-app", "sh", "-c", "cat /db/rows /db/new /cfg/a.conf /one.conf"); got != "v2\nnew\nv2v2" {
			t.Errorf("undo:\n%s", got)
		}
	})

	t.Run("project", func(t *testing.T) {
		yaml := "services:\n  web:\n    image: alpine:latest\n    init: true\n    command: sleep 600\n    depends_on: [db]\n  db:\n    image: alpine:latest\n    init: true\n    command: sleep 600\n    volumes: [data:/data]\nvolumes:\n  data:\n"
		if err := prov.CreateCompose(ctx, "mhbtest-shop", []byte(yaml)); err != nil {
			t.Fatal(err)
		}
		docker("exec", "mhbtest-shop-db-1", "sh", "-c", "echo v1 > /data/x")
		j := finish(m.StartBackup(ctx, id("mhbtest-shop-web-1"), nil))
		docker("exec", "mhbtest-shop-db-1", "sh", "-c", "echo v2 > /data/x")
		if c := finish(m.StartRestore(ctx, j.Result, "copy")); c.Result != "mhbtest-shop-copy" {
			t.Errorf("%+v", c)
		}
		docker("compose", "-p", "mhbtest-shop-copy", "start")
		if got := docker("exec", "mhbtest-shop-copy-web-1", "sh", "-c", "getent hosts db >/dev/null && echo found"); got != "found" {
			t.Errorf("the services of the copy do not see each other: %q", got)
		}
		if a, b := docker("exec", "mhbtest-shop-copy-db-1", "cat", "/data/x"), docker("exec", "mhbtest-shop-db-1", "cat", "/data/x"); a != "v1" || b != "v2" {
			t.Errorf("copy %q, original %q", a, b)
		}
		finish(m.StartRestore(ctx, j.Result, "replace"))
		if got := docker("exec", "mhbtest-shop-db-1", "cat", "/data/x"); got != "v1" {
			t.Errorf("replaced: %q", got)
		}
		// Compose must still see the project as its own and unchanged.
		file := filepath.Join(composeDir, "mhbtest-shop", "compose.yaml")
		out := docker("compose", "-p", "mhbtest-shop", "-f", file, "up", "-d")
		if strings.Contains(out, "Recreate") || strings.Contains(out, "Created") {
			t.Errorf("Compose wants to change the restored project:\n%s", out)
		}
	})

	t.Run("machine", func(t *testing.T) {
		run("orb", "create", "alpine", "mhbtest-m")
		run("orb", "-m", "mhbtest-m", "-u", "root", "sh", "-c", "echo v1 > /root/x")
		j := finish(m.StartBackup(ctx, "orbstack/machine/mhbtest-m", nil))
		run("orb", "-m", "mhbtest-m", "-u", "root", "sh", "-c", "echo v2 > /root/x")
		finish(m.StartRestore(ctx, j.Result, "copy"))
		finish(m.StartRestore(ctx, j.Result, "replace"))
		for _, name := range []string{"mhbtest-m", "mhbtest-m-copy"} {
			if got := run("orb", "-m", name, "-u", "root", "cat", "/root/x"); got != "v1" {
				t.Errorf("%s: %q", name, got)
			}
			if got := run("orb", "-m", name, "hostname"); got != name {
				t.Errorf("%s calls itself %q", name, got)
			}
		}
	})
	t.Run("daily", func(t *testing.T) {
		var ahead atomic.Int64
		daily, err := backup.New(backup.Options{Docker: onlyTestContainers{dockerapi.New(filepath.Join(home, ".orbstack/run/docker.sock"))},
			Machines: onlyTestMachines{prov.Machines()}, DataDir: filepath.Join(root, "daily"), DefaultFolder: filepath.Join(root, "daily backups"),
			ComposeDir: composeDir, Home: home, Version: "test", Now: func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }})
		if err != nil {
			t.Fatal(err)
		}
		mustDir(filepath.Join(root, "daily"))
		if err := daily.SetAuto(backup.Auto{Enabled: true, Time: "03:00", Keep: 1}); err != nil {
			t.Fatal(err)
		}
		runs, stop := context.WithCancel(ctx)
		ended := make(chan struct{})
		go func() { defer close(ended); daily.RunAuto(runs, 100*time.Millisecond) }()
		defer func() { stop(); <-ended }()
		for day := int64(1); day <= 2; day++ {
			from := time.Now().Add(time.Duration(day) * 24 * time.Hour)
			ahead.Store(day * int64(24*time.Hour))
			var a backup.AutoStatus
			for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
				if a = daily.Status(ctx).Auto; a.Last != nil && a.Last.Finished != nil && a.Last.Finished.After(from) {
					break
				}
			}
			var names []string
			for _, b := range daily.Status(ctx).Backups {
				names = append(names, b.Name+" "+b.Trigger)
			}
			slices.Sort(names)
			want := []string{"mhbtest-app auto", "mhbtest-m auto", "mhbtest-m-copy auto", "mhbtest-shop auto", "mhbtest-shop-copy auto"}
			if !slices.Equal(names, want) || a.Last.Done != len(want) || len(a.Last.Problems) != 0 {
				t.Fatalf("day %d: %q, %+v", day, names, a.Last)
			}
		}
		for _, name := range []string{"mhbtest-app", "mhbtest-shop-web-1", "mhbtest-shop-db-1"} {
			if docker("inspect", "-f", "{{.State.Running}}", name) != "true" {
				t.Errorf("%s does not run after the daily backup", name)
			}
		}
	})
	if left := docker("ps", "-aq", "--filter", "label="+backup.InternalLabel); left != "" {
		t.Errorf("loaders left: %s", left)
	}
}

// The daily run covers everything that runs, so the test hides all but its own
// objects: nobody else's containers may be stopped.
type onlyTestContainers struct{ backup.Docker }

func (d onlyTestContainers) Containers(ctx context.Context) ([]dockerapi.Container, error) {
	rows, err := d.Docker.Containers(ctx)
	return slices.DeleteFunc(rows, func(c dockerapi.Container) bool { return !strings.HasPrefix(c.Name, "mhbtest") }), err
}

type onlyTestMachines struct{ backup.Machines }

func (m onlyTestMachines) List(ctx context.Context) ([]engine.Workload, error) {
	rows, err := m.Machines.List(ctx)
	return slices.DeleteFunc(rows, func(w engine.Workload) bool { return !strings.HasPrefix(w.Name, "mhbtest") }), err
}

// normal drops what differs between two containers with the same settings:
// the hostname, and how a volume without a name is written down.
func normal(s string) string {
	var out []string
	s = strings.ReplaceAll(s, "]", ",]")
	for _, f := range strings.Split(s, ",") {
		if !strings.Contains(f, `"Hostname"`) && !strings.Contains(f, ":/anon") {
			out = append(out, f)
		}
	}
	return strings.Join(out, ",")
}
