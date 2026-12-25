package engine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/hundajejlols/macharbor/internal/execx"
)

type fakeProv struct {
	name   string
	avail  bool
	ws     []Workload
	listEr error
}

func (f *fakeProv) Name() string { return f.name }
func (f *fakeProv) Status(context.Context) EngineStatus {
	return EngineStatus{Engine: f.name, Available: f.avail}
}
func (f *fakeProv) List(context.Context) ([]Workload, error) { return f.ws, f.listEr }
func (f *fakeProv) Start(context.Context, string) error      { return nil }
func (f *fakeProv) Stop(context.Context, string) error       { return nil }
func (f *fakeProv) Restart(context.Context, string) error    { return nil }
func (f *fakeProv) Remove(context.Context, string) error     { return nil }
func (f *fakeProv) Logs(context.Context, string, int) ([]byte, error) {
	return nil, nil
}

type fakeCreatorProv struct{ fakeProv }

func (*fakeCreatorProv) CreateContainer(context.Context, ContainerSpec) (string, error) {
	return "", nil
}
func (*fakeCreatorProv) CreateCompose(context.Context, string, []byte) error { return nil }
func (*fakeCreatorProv) CreateMachine(context.Context, string, string, string, string) error {
	return nil
}
func (*fakeCreatorProv) Distros() []string { return nil }

func TestRegistryListSortsAndSkipsUnavailable(t *testing.T) {
	a := &fakeProv{name: "a", avail: true, ws: []Workload{{Name: "z"}, {Name: "b"}}}
	b := &fakeProv{name: "b", avail: false, ws: []Workload{{Name: "hidden"}}}
	r := NewRegistry(a, b)
	got, err := r.List(context.Background())
	if err != nil || len(got) != 2 || got[0].Name != "b" || got[1].Name != "z" {
		t.Fatalf("got %v %v", got, err)
	}
	if len(r.Statuses(context.Background())) != 2 {
		t.Fatal("statuses")
	}
}

func TestRegistryListEmptyNonNil(t *testing.T) {
	got, err := NewRegistry().List(context.Background())
	if err != nil || got == nil {
		t.Fatalf("got %#v %v", got, err)
	}
}

func TestRegistryListErrorMarksEngineUnavailable(t *testing.T) {
	bad := &fakeProv{name: "a", avail: true, listEr: &execx.ExitError{Code: 1, Stderr: "boom\n"}}
	bad2 := &fakeProv{name: "c", avail: true, listEr: errors.New("secret internals")}
	good := &fakeProv{name: "b", avail: true, ws: []Workload{{Name: "x"}}}
	sts, ws, err := NewRegistry(bad, good, bad2).Snapshot(context.Background())
	if err != nil || len(ws) != 1 || ws[0].Name != "x" || len(sts) != 3 {
		t.Fatalf("%v %v %v", sts, ws, err)
	}
	if sts[0].Available || sts[0].Reason != "Could not fetch the list: boom" {
		t.Fatalf("%+v", sts[0])
	}
	if !sts[1].Available || sts[2].Available || sts[2].Reason != "Could not fetch the list" {
		t.Fatalf("%+v", sts)
	}
}

func TestRegistryProviderRouting(t *testing.T) {
	a := &fakeProv{name: "orbstack"}
	r := NewRegistry(a)
	p, err := r.Provider("orbstack/container/x")
	if err != nil || p != Provider(a) {
		t.Fatal(p, err)
	}
	for _, id := range []string{"nope/container/x", "", "orbstack"} {
		if _, err := r.Provider(id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%q: %v", id, err)
		}
	}
}

func TestRegistryCreator(t *testing.T) {
	if _, ok := NewRegistry(&fakeProv{name: "a"}).Creator(); ok {
		t.Fatal("unexpected creator")
	}
	c := &fakeCreatorProv{fakeProv{name: "c"}}
	got, ok := NewRegistry(&fakeProv{name: "a"}, c).Creator()
	if !ok || got != Creator(c) {
		t.Fatal("expected creator")
	}
}

type countingProv struct {
	fakeProv
	statusCalls int
}

func (c *countingProv) Status(ctx context.Context) EngineStatus {
	c.statusCalls++
	return c.fakeProv.Status(ctx)
}

func TestRegistrySnapshotCallsStatusOnce(t *testing.T) {
	a := &countingProv{fakeProv: fakeProv{name: "a", avail: true, ws: []Workload{{Name: "x"}}}}
	b := &countingProv{fakeProv: fakeProv{name: "b", avail: false, ws: []Workload{{Name: "hidden"}}}}
	sts, ws, err := NewRegistry(a, b).Snapshot(context.Background())
	if err != nil || len(sts) != 2 || len(ws) != 1 || ws[0].Name != "x" {
		t.Fatalf("%v %v %v", sts, ws, err)
	}
	if a.statusCalls != 1 || b.statusCalls != 1 {
		t.Fatalf("status calls %d %d", a.statusCalls, b.statusCalls)
	}
}

func TestRegistryListErrorReasonTruncated(t *testing.T) {
	long := strings.Repeat("é", 250)
	cases := map[string]string{
		"\n\n  first line  \nsecond line\n": "Could not fetch the list: first line",
		long + "\nrest":                     "Could not fetch the list: " + strings.Repeat("é", 200) + "…",
		strings.Repeat("x", 200):            "Could not fetch the list: " + strings.Repeat("x", 200),
		"   \n  ":                           "Could not fetch the list",
	}
	for stderr, want := range cases {
		p := &fakeProv{name: "e", avail: true, listEr: &execx.ExitError{Code: 1, Stderr: stderr}}
		sts, _, err := NewRegistry(p).Snapshot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if sts[0].Reason != want {
			t.Errorf("stderr %q: reason %q, want %q", stderr, sts[0].Reason, want)
		}
	}
}

type stubVMIDAssigner struct {
	err error
}

func (s *stubVMIDAssigner) Assign(ws []Workload) error {
	if s.err != nil {
		return s.err
	}
	for i := range ws {
		ws[i].VMID = 100 + i
	}
	return nil
}

func TestSnapshotAssignsVMIDs(t *testing.T) {
	a := &fakeProv{name: "orbstack", avail: true, ws: []Workload{
		{ID: "orbstack/container/2", Name: "zebra", Kind: KindContainer, Engine: "orbstack"},
		{ID: "orbstack/container/1", Name: "alpha", Kind: KindContainer, Engine: "orbstack"},
	}}
	reg := NewRegistry(a)
	reg.SetVMIDs(&stubVMIDAssigner{})

	_, ws, err := reg.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(ws) != 2 || ws[0].Name != "alpha" || ws[0].VMID != 100 || ws[1].Name != "zebra" || ws[1].VMID != 101 {
		t.Fatalf("ws = %+v", ws)
	}
}

func TestSnapshotDegradesWhenVMIDAssignFails(t *testing.T) {
	a := &fakeProv{name: "orbstack", avail: true, ws: []Workload{
		{ID: "orbstack/container/1", Name: "alpha", Kind: KindContainer, Engine: "orbstack"},
	}}
	reg := NewRegistry(a)
	reg.SetVMIDs(&stubVMIDAssigner{err: errors.New("disk full")})

	sts, ws, err := reg.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	if len(sts) != 1 || !sts[0].Available {
		t.Fatalf("sts = %+v", sts)
	}
	if len(ws) != 1 || ws[0].Name != "alpha" || ws[0].VMID != 0 {
		t.Fatalf("ws = %+v", ws)
	}
}

type fakeVMProv struct {
	fakeProv
	info    VMEngineInfo
	display DisplaySpec
}

func (f *fakeVMProv) VMInfo(context.Context) VMEngineInfo { return f.info }
func (f *fakeVMProv) CreateVM(context.Context, VMSpec, func(stage string, pct int)) (string, error) {
	return f.name + "/vm/created", nil
}
func (f *fakeVMProv) Display(context.Context, string) (DisplaySpec, error) {
	return f.display, nil
}

var (
	_ VMCreator = (*fakeVMProv)(nil)
	_ Displayer = (*fakeVMProv)(nil)
)

func TestRegistryVMCreators(t *testing.T) {
	orb := &fakeCreatorProv{fakeProv: fakeProv{
		name:  "orbstack",
		avail: true,
		ws: []Workload{{
			ID:         "orbstack/container/1",
			Name:       "app",
			Kind:       KindContainer,
			Engine:     "orbstack",
			IP:         "192.0.2.10",
			OS:         "linux",
			HasDisplay: false,
		}},
	}}
	tart := &fakeVMProv{
		fakeProv: fakeProv{
			name:  "tart",
			avail: false,
			ws: []Workload{{
				ID:         "tart/vm/mhbtest-vm",
				Name:       "mhbtest-vm",
				Kind:       KindVM,
				Engine:     "tart",
				IP:         "192.0.2.20",
				OS:         "macos",
				HasDisplay: true,
			}},
		},
		info: VMEngineInfo{
			Engine:           "tart",
			Label:            "Tart",
			Available:        false,
			Reason:           "tart not installed",
			Presets:          []VMPreset{{ID: "macos", Label: "macOS", OS: "macos", Source: "ghcr.io/example/macos", DefaultCPU: 4, DefaultMemoryMB: 4096, DefaultDiskGB: 50}},
			AllowCustom:      true,
			SupportsBridge:   true,
			BridgeInterfaces: []string{"en0"},
		},
		display: DisplaySpec{Addr: "127.0.0.1:5900", Password: "secret"},
	}

	reg := NewRegistry(orb, tart)

	creators := reg.VMCreators()
	if len(creators) != 1 || creators[0] != VMCreator(tart) {
		t.Fatalf("VMCreators() = %v, want only tart", creators)
	}

	got, ok := reg.VMCreator("tart")
	if !ok || got != VMCreator(tart) {
		t.Fatalf("VMCreator(tart) = %v, %v; want tart, true", got, ok)
	}
	if _, ok := reg.VMCreator("orbstack"); ok {
		t.Fatal("VMCreator(orbstack) = true, want false")
	}
	if _, ok := reg.VMCreator("missing"); ok {
		t.Fatal("VMCreator(missing) = true, want false")
	}

	// Empty registry returns non-nil empty slice.
	if empty := NewRegistry().VMCreators(); empty == nil || len(empty) != 0 {
		t.Fatalf("NewRegistry().VMCreators() = %#v, want empty non-nil slice", empty)
	}

	// Snapshot keeps workloads from available orbstack when tart is unavailable.
	sts, ws, err := reg.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(sts) != 2 || !sts[0].Available || sts[1].Available {
		t.Fatalf("sts = %+v", sts)
	}
	if len(ws) != 1 || ws[0].ID != "orbstack/container/1" {
		t.Fatalf("ws = %+v, want only orbstack workload", ws)
	}
}
