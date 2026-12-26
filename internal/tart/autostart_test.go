package tart

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

func TestAutoStartStartsOnlyChosenVMs(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "started")
	bin := filepath.Join(dir, "tart")
	script := "#!/bin/sh\nfor n; do :; done\necho \"$n\" >> '" + log + "'\n[ \"$n\" = a-broken ] && exit 1\necho 'vnc://:one-two@127.0.0.1:5999'\nsleep 2\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	fake := execx.NewFake()
	fake.Set(bin+" --version", []byte("2.43.0"), nil)
	fake.Set(bin+" list --format json", []byte(`[
		{"Source":"local","Name":"a-broken","State":"stopped","Running":false},
		{"Source":"local","Name":"b-good","State":"stopped","Running":false},
		{"Source":"local","Name":"c-off","State":"stopped","Running":false},
		{"Source":"local","Name":"d-running","State":"running","Running":true}]`), nil)
	p := New(fake, bin, dir)
	ctx := context.Background()
	for _, n := range []string{"a-broken", "b-good", "c-off", "d-running", "gone"} {
		if n == "gone" { // deleted with the tart command, its note stays
			if err := p.meta.save(vmMeta{Name: n, AutoStart: true}); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := p.SetAutoStart(ctx, "tart/vm/"+n, true); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
	}
	if err := p.SetAutoStart(ctx, "tart/vm/c-off", false); err != nil {
		t.Fatal(err)
	}
	if err := p.SetAutoStart(ctx, "tart/vm/unknown", true); !errors.Is(err, engine.ErrNotFound) {
		t.Fatalf("unknown VM: %v", err)
	}
	var told []string
	p.AutoStart(ctx, func(name string, start func() error) error {
		err := start()
		told = append(told, fmt.Sprintf("%s %v", name, err == nil))
		return err
	})
	if got := strings.Join(told, ", "); got != "a-broken false, b-good true" {
		t.Fatalf("recorded %q", got)
	}
	b, _ := os.ReadFile(log)
	if got := strings.Fields(string(b)); strings.Join(got, ",") != "a-broken,b-good" {
		t.Fatalf("started %q", got)
	}
	m, _, _ := p.meta.load("b-good")
	if !m.AutoStart || m.CreatedByTool {
		t.Fatalf("meta = %+v", m)
	}
}
