package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/config"
	"github.com/hundajejlols/macharbor/internal/execx"
	"github.com/hundajejlols/macharbor/internal/macsetup"
)

type runLog struct {
	execx.Runner
	log  []string
	fail int // so many calls
}

func (r *runLog) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.log = append(r.log, filepath.Base(name)+" "+strings.Join(args, " "))
	if r.fail--; r.fail >= 0 {
		return nil, errors.New("busy")
	}
	return []byte("160\n"), nil
}

func TestOpenAppsOncePerLogin(t *testing.T) {
	dir := t.TempDir()
	app, marker := filepath.Join(dir, "A.app"), filepath.Join(dir, "marker")
	if err := os.Mkdir(app, 0o700); err != nil {
		t.Fatal(err)
	}
	openRetry = time.Millisecond
	r := &runLog{fail: 1}
	for _, session := range []string{"boot 1", "boot 1", "boot 2"} {
		openAppsAtLogin(context.Background(), r, session, marker, []string{app, filepath.Join(dir, "Missing.app")})
	}
	if want := "open -g -j " + app; !slices.Equal(r.log, []string{want, want, want}) {
		t.Fatal(r.log)
	}
	if s, err := loginSession(context.Background(), r); err != nil || !strings.HasSuffix(s, " 160") {
		t.Fatal(s, err)
	}
}

func TestServerCommand(t *testing.T) {
	dir := t.TempDir()
	facts := macsetup.Facts{Set: map[string]bool{"power": true}, Unavailable: map[string]string{"plug": "Needs macOS 26.5."}, Before: map[string]string{"sleep": "10", "saver": "", "apps": "off", "share": "off"}}
	var log []string
	root := false
	var out, errw bytes.Buffer
	run := func(args ...string) int {
		log = nil
		out.Reset()
		return serverCmd(context.Background(), "macharbor", args, &errw, func(cfg config.Config) serverDeps {
			change := func(list ...macsetup.Change) error {
				for _, c := range list {
					on := c == macsetup.On(c.ID)
					facts.Set[c.ID] = on
					if !on {
						c.ID += "=" + c.Value
					}
					log = append(log, c.ID)
				}
				return nil
			}
			return serverDeps{
				read:  func(context.Context) macsetup.Facts { return facts },
				saver: func(_ context.Context, v string) error { return change(macsetup.Change{ID: "saver", Value: v}) },
				apps: func(on bool) error {
					return change(macsetup.Change{ID: "apps", Value: map[bool]string{true: "on", false: "off"}[on]})
				},
				sudo: func(_ context.Context, list []macsetup.Change) error {
					log = append(log, "sudo")
					return change(list...)
				},
				out:  &out,
				root: root,
			}
		})
	}
	root = true
	if run("apply", "--data-dir", dir, "sleep") != 1 || log != nil || !strings.Contains(errw.String(), "without sudo") {
		t.Fatal(log, errw.String())
	}
	root = false
	if run("reboot") != 2 || run("apply", "x; id") != 2 || log != nil {
		t.Fatal(log)
	}
	if run() != 0 || log != nil || !strings.Contains(out.String(), "not available: Needs macOS 26.5.") {
		t.Fatal(out.String())
	}
	if run("apply", "--data-dir", dir, "sleep", "power") != 0 || !slices.Equal(log, []string{"sudo", "sleep"}) {
		t.Fatal(log)
	}
	if raw, _ := os.ReadFile(beforePath(dir)); !strings.Contains(string(raw), `"value": "10"`) {
		t.Fatal(string(raw))
	}
	if run("apply", "--data-dir", dir) != 0 || !slices.Equal(log, []string{"saver", "apps", "sudo", "updates", "ssh"}) {
		t.Fatal(log)
	}
	if run("apply", "--data-dir", dir) != 0 || log != nil {
		t.Fatal(log)
	}

	facts.Set["share"] = false
	if run("undo", "--data-dir", dir, "power") != 1 || log != nil {
		t.Fatal(log)
	}
	if run("undo", "--data-dir", dir) != 0 || !slices.Equal(log, []string{"saver=", "apps=off", "sudo", "sleep=10"}) || !strings.Contains(out.String(), "put back") {
		t.Fatal(log, out.String())
	}
	if run("undo", "--data-dir", dir) != 0 || log != nil || !strings.Contains(out.String(), "nothing to put back") {
		t.Fatal(log, out.String())
	}
}
