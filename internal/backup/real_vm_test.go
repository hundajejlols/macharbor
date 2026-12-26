package backup_test

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/backup"
	"github.com/hundajejlols/macharbor/internal/config"
	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/qemu"
	"github.com/hundajejlols/macharbor/internal/tart"
)

// TestWithRealVMs backs up and restores a real VM. It runs only on request:
//
//	MACHARBOR_TEST_VMS=tart go test ./internal/backup -run RealVMs -v
//	MACHARBOR_TEST_VMS=qemu MACHARBOR_TEST_IMAGE=<Debian "nocloud" arm64 qcow2> go test ...
//
// It creates and deletes VMs named mhbtest-bak...; it sees no others.
func TestWithRealVMs(t *testing.T) {
	const name = "mhbtest-bak"
	kind := os.Getenv("MACHARBOR_TEST_VMS")
	if kind == "" {
		t.Skip("set MACHARBOR_TEST_VMS to tart or qemu")
	}
	ctx := context.Background()
	dir, err := os.MkdirTemp("/tmp", "mhbtest") // short, for the sockets of QEMU
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	spec := engine.VMSpec{Name: name, Engine: kind, CPU: 2, MemoryMB: 1024, DiskGB: 20, StartAfterCreate: true, AutoStart: true}
	var vms testVMs
	var guest func(name, script string) string
	if kind == "tart" {
		p := tart.New(execx.OSRunner{}, "tart", dir)
		vms, spec.Source = testVMs{p}, "ghcr.io/cirruslabs/debian:latest"
		guest = func(name, script string) string {
			for range 120 {
				if out, err := exec.Command("tart", "exec", name, "sudo", "sh", "-c", script).Output(); err == nil {
					return string(out)
				}
				time.Sleep(250 * time.Millisecond)
			}
			t.Fatalf("no answer from %s", name)
			return ""
		}
	} else {
		cfg := config.Config{DataDir: dir}
		cfg.ResolveBins()
		p := qemu.New(execx.OSRunner{}, cfg)
		f, err := os.Open(os.Getenv("MACHARBOR_TEST_IMAGE"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := p.SaveISO("debian.qcow2", f, -1); err != nil {
			t.Fatal(err)
		}
		vms, spec.ISO = testVMs{p}, "debian.qcow2"
		guest = func(name, script string) string {
			c, err := p.Console("qemu/vm/" + name)
			if err != nil {
				t.Fatal(err)
			}
			return serial(t, c.DialUnix, script)
		}
	}
	defer func() {
		list, _ := vms.List(ctx)
		for _, w := range list {
			if err := vms.Remove(ctx, w.ID); err != nil {
				t.Errorf("delete %s: %v", w.Name, err)
			}
		}
	}()
	id, err := vms.VMArchiver.(engine.VMCreator).CreateVM(ctx, spec, nil)
	if err != nil {
		t.Fatal(err)
	}

	folder := filepath.Join(dir, "backups")
	m, err := backup.New(backup.Options{VMs: []engine.VMArchiver{vms}, DataDir: dir, DefaultFolder: folder, Home: dir, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	job := func(what string, err error) backup.Job {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		start := time.Now()
		m.Wait()
		j := *m.Status(ctx).Job
		if j.State != backup.JobDone || len(j.Notes) > 0 {
			t.Fatalf("%s: %+v", what, j)
		}
		t.Logf("%s took %.1f s", what, time.Since(start).Seconds())
		return j
	}
	running := func() (out []string) {
		list, err := vms.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range list {
			if w.State == engine.StateRunning {
				out = append(out, w.Name)
			}
		}
		return out
	}

	guest(name, "echo old > /root/state")
	made := job("backup", m.StartBackup(ctx, id, nil))
	if r := running(); len(r) != 1 {
		t.Fatalf("running after the backup: %v", r)
	}
	if log := guest(name, "journalctl -b -1 -n 5 --no-pager"); !strings.Contains(log, "Journal stopped") {
		t.Errorf("no clean shutdown:\n%s", log)
	}
	guest(name, "echo new > /root/state; sync")

	copied := job("restore as a copy", m.StartRestore(ctx, made.Result, backup.ModeCopy))
	if copied.Result != name+"-copy" || len(running()) != 1 {
		t.Fatalf("copy = %+v, running = %v", copied, running())
	}
	if err := vms.Start(ctx, kind+"/vm/"+copied.Result); err != nil {
		t.Fatal(err)
	}
	const mac = "cat /sys/class/net/e*/address"
	if got := guest(copied.Result, "cat /root/state"); !strings.Contains(got, "old") {
		t.Errorf("state in the copy = %q", got)
	}
	if got := guest(name, "cat /root/state"); !strings.Contains(got, "new") {
		t.Errorf("state in the original = %q", got)
	}
	first, second := guest(name, mac), guest(copied.Result, mac)
	if first == second {
		t.Errorf("both have the address %s", first)
	}

	job("replace", m.StartRestore(ctx, made.Result, backup.ModeReplace))
	if got := guest(name, "cat /root/state"); !strings.Contains(got, "old") {
		t.Errorf("state after replace = %q", got)
	}
	if got := guest(name, mac); got != first {
		t.Errorf("address after replace = %q, was %q", got, first)
	}
	list, _ := vms.List(ctx)
	for _, w := range list {
		if w.AutoStart != (w.Name == name) {
			t.Errorf("%s: autostart = %v", w.Name, w.AutoStart)
		}
	}
	for _, b := range m.Status(ctx).Backups {
		t.Logf("%s (%s): %d MB", b.ID, b.Trigger, b.Bytes>>20)
	}
}

// testVMs hides the VMs of the user.
type testVMs struct{ engine.VMArchiver }

func (v testVMs) List(ctx context.Context) ([]engine.Workload, error) {
	list, err := v.VMArchiver.List(ctx)
	var out []engine.Workload
	for _, w := range list {
		if strings.HasPrefix(w.Name, "mhbtest-bak") {
			out = append(out, w)
		}
	}
	return out, err
}

// serial runs a script as root on the serial console. It answers the questions
// of the first start of a Debian "nocloud" image, and sets a root password.
func serial(t *testing.T, sock, script string) string {
	t.Helper()
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	answers := []struct{ prompt, answer string }{
		{":~#", "stty -echo; echo BE''GIN; " + script + "; echo E''ND"},
		{"assword", "mhbtest"},
		{" login:", "root"},
		{"proceed --", ""},
		{"empty to skip", ""},
	}
	var seen strings.Builder
	buf, asked := make([]byte, 64<<10), false
	for end := time.Now().Add(90 * time.Second); time.Now().Before(end); {
		c.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		if n, err := c.Read(buf); err == nil {
			seen.Write(buf[:n])
			continue
		} else if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatal(err)
		}
		text := seen.String()
		if _, rest, ok := strings.Cut(text, "BEGIN\r\n"); ok && asked {
			if out, _, ok := strings.Cut(rest, "END\r\n"); ok {
				io.WriteString(c, "stty echo\n")
				return strings.ReplaceAll(out, "\r", "")
			}
			continue
		}
		answer := "" // Enter shows the prompt again
		for i, a := range answers {
			if strings.Contains(text, a.prompt) {
				answer, asked = a.answer, i == 0
				break
			}
		}
		seen.Reset()
		io.WriteString(c, answer+"\n")
	}
	t.Fatalf("no answer on the console, last: %q", seen.String())
	return ""
}
