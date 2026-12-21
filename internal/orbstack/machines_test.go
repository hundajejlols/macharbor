package orbstack

import (
	"context"
	"errors"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/execx"
)

func TestMachinesList(t *testing.T) {
	f := execx.NewFake()
	f.Set("orb list --format json", fixture(t, "orb_list.json"), nil)
	m := &Machines{R: f, Bin: "orb"}
	ws, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 3 {
		t.Fatalf("got %d", len(ws))
	}
	for _, w := range ws {
		if w.Kind != engine.KindMachine || w.Engine != "orbstack" {
			t.Errorf("bad workload %+v", w)
		}
	}
	dev := find(ws, "dev")
	if dev.ID != "orbstack/machine/dev" || dev.State != engine.StateRunning || dev.Image != "ubuntu:24.04" {
		t.Errorf("dev: %+v", dev)
	}
	if o := find(ws, "old"); o.State != engine.StateStopped || o.Image != "alpine" {
		t.Errorf("old: %+v", o)
	}
	if w := find(ws, "weird"); w.State != engine.StateUnknown {
		t.Errorf("weird: %+v", w)
	}
}

func TestMachineExportImportRename(t *testing.T) {
	f := execx.NewFake()
	f.Set("orb export box /b/m.tar.zst", nil, nil)
	f.Set("orb import -n box-copy /b/m.tar.zst", nil, nil)
	f.Set("orb rename a b", nil, nil)
	m := &Machines{R: f}
	ctx := context.Background()
	if err := errors.Join(m.Export(ctx, "box", "/b/m.tar.zst"), m.Import(ctx, "/b/m.tar.zst", "box-copy"), m.Rename(ctx, "a", "b")); err != nil {
		t.Error(err)
	}
}

func TestMachineSize(t *testing.T) {
	f := execx.NewFake()
	f.Set("orb info box --format json", []byte(`{"record":{"name":"box"},"disk_size":123}`), nil)
	m := &Machines{R: f}
	if n := m.Size(context.Background(), "box"); n != 123 {
		t.Errorf("%d", n)
	}
	if n := m.Size(context.Background(), "gone"); n != 0 {
		t.Errorf("unknown size = %d", n)
	}
}
