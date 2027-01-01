package metrics

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/hoststats"
)

type fakeHost struct {
	mu   sync.Mutex
	n    int
	snap hoststats.Snapshot
	// first, if set, is returned by the first call only (like the real
	// sampler, whose first reading is not a delta).
	first *hoststats.Snapshot
}

func (f *fakeHost) Sample(context.Context) (hoststats.Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	if f.n == 1 && f.first != nil {
		return *f.first, nil
	}
	return f.snap, nil
}

func (f *fakeHost) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

type fakeReg struct {
	mu  sync.Mutex
	n   int
	err error
	ws  []engine.Workload
}

func (f *fakeReg) Snapshot(context.Context) ([]engine.EngineStatus, []engine.Workload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	return nil, f.ws, f.err
}

func (f *fakeReg) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

type rig struct {
	c     *Collector
	host  *fakeHost
	reg   *fakeReg
	mu    sync.Mutex
	clock time.Time
	tick  map[time.Duration]chan time.Time
	path  string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	now := time.Unix(1_700_000_000, 0)
	r := &rig{
		host:  &fakeHost{snap: hoststats.Snapshot{CPUPercent: 12.5, MemUsed: 100, MemTotal: 200, DiskUsed: 300, DiskTotal: 400, NetRxBps: 5, NetTxBps: 6}},
		reg:   &fakeReg{ws: []engine.Workload{{ID: "orbstack/container/abc", State: engine.StateRunning, HasStats: true, CPUPercent: 3, MemBytes: 1024}}},
		clock: now,
		tick:  map[time.Duration]chan time.Time{},
		path:  filepath.Join(t.TempDir(), "metrics.json"),
	}
	r.c = &Collector{
		Store: NewStore(), Host: r.host, Registry: r.reg, Path: r.path,
		Now: r.now,
		NewTicker: func(d time.Duration) (<-chan time.Time, func()) {
			r.mu.Lock()
			defer r.mu.Unlock()
			ch := make(chan time.Time)
			r.tick[d] = ch
			return ch, func() {}
		},
	}
	return r
}

func (r *rig) now() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.clock
}

func (r *rig) advance(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clock = r.clock.Add(d)
}

func (r *rig) fire(t *testing.T, d time.Duration) {
	t.Helper()
	for i := 0; ; i++ {
		r.mu.Lock()
		ch := r.tick[d]
		r.mu.Unlock()
		if ch != nil {
			select {
			case ch <- r.now():
				return
			case <-time.After(2 * time.Second):
				t.Fatalf("ticker %v not consumed", d)
			}
		}
		if i > 200 {
			t.Fatalf("no ticker %v", d)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func eventually(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met")
}

func TestCollectorSamplesHostEvery10sAndWorkloadsEvery30s(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.c.Run(ctx); close(done) }()

	r.fire(t, HostInterval)
	eventually(t, func() bool { _, ok := r.c.Store.Query("host", RangeHour, r.now()); return ok })
	res, _ := r.c.Store.Query("host", RangeHour, r.now())
	last := res.Points[len(res.Points)-1]
	for k, want := range map[string]float64{"cpu": 12.5, "memUsed": 100, "memTotal": 200, "diskUsed": 300, "diskTotal": 400, "rx": 5, "tx": 6} {
		if got, ok := last.Avg[k]; !ok || got != want {
			t.Fatalf("host %s = %v, want %v", k, got, want)
		}
	}
	if r.reg.calls() != 0 {
		t.Fatal("workloads sampled before 30s tick")
	}

	r.fire(t, WorkloadsInterval)
	eventually(t, func() bool { _, ok := r.c.Store.Query("orbstack/container/abc", RangeHour, r.now()); return ok })
	wres, _ := r.c.Store.Query("orbstack/container/abc", RangeHour, r.now())
	wl := wres.Points[len(wres.Points)-1]
	if wl.Avg["cpu"] != 3 || wl.Avg["mem"] != 1024 {
		t.Fatalf("avg = %v", wl.Avg)
	}
	cancel()
	<-done
}

func TestCollectorDiscardsFirstHostReading(t *testing.T) {
	r := newRig(t)
	r.host.first = &hoststats.Snapshot{CPUPercent: 99, MemUsed: 100, MemTotal: 200, DiskUsed: 300, DiskTotal: 400}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.c.Run(ctx); close(done) }()

	eventually(t, func() bool { return r.host.calls() == 1 })
	if _, ok := r.c.Store.Query("host", RangeHour, r.now()); ok {
		t.Fatal("priming reading was recorded")
	}
	r.advance(10 * time.Second)
	r.fire(t, HostInterval)
	eventually(t, func() bool { _, ok := r.c.Store.Query("host", RangeHour, r.now()); return ok })
	res, _ := r.c.Store.Query("host", RangeHour, r.now())
	var recorded []float64
	for _, p := range res.Points {
		if p.Avg != nil {
			recorded = append(recorded, p.Avg["cpu"], p.Avg["rx"])
		}
	}
	if len(recorded) != 2 || recorded[0] != 12.5 || recorded[1] != 5 {
		t.Fatalf("recorded cpu, rx = %v, want only the second reading [12.5 5]", recorded)
	}
	cancel()
	<-done
}

func TestCollectorSnapshotErrorDoesNotStopHost(t *testing.T) {
	r := newRig(t)
	r.reg.err = errors.New("boom")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.c.Run(ctx); close(done) }()

	r.fire(t, WorkloadsInterval)
	eventually(t, func() bool { return r.reg.calls() == 1 })
	r.advance(10 * time.Second)
	r.fire(t, HostInterval)
	eventually(t, func() bool { _, ok := r.c.Store.Query("host", RangeHour, r.now()); return ok })
	cancel()
	<-done
}

func TestCollectorStopsAndSavesOnCancel(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.c.Run(ctx); close(done) }()
	r.fire(t, HostInterval)
	eventually(t, func() bool { _, ok := r.c.Store.Query("host", RangeHour, r.now()); return ok })
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("collector did not stop")
	}
	loaded := NewStore()
	if err := loaded.Load(r.path); err != nil {
		t.Fatal("final save missing:", err)
	}
	if _, ok := loaded.Query("host", RangeHour, r.now()); !ok {
		t.Fatal("saved file lacks host series")
	}
}

func TestCollectorPeriodicSave(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.c.Run(ctx); close(done) }()
	r.fire(t, HostInterval)
	eventually(t, func() bool { _, ok := r.c.Store.Query("host", RangeHour, r.now()); return ok })
	r.fire(t, SaveInterval)
	eventually(t, func() bool {
		return NewStore().Load(r.path) == nil
	})
	cancel()
	<-done
}

func TestCollectorPrunesIdleSeries(t *testing.T) {
	r := newRig(t)
	r.c.Store.Add("orbstack/container/old", r.now().Add(-31*24*time.Hour), map[string]float64{"cpu": 1})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.c.Run(ctx); close(done) }()
	r.fire(t, SaveInterval)
	eventually(t, func() bool { _, ok := r.c.Store.Query("orbstack/container/old", RangeHour, r.now()); return !ok })
	cancel()
	<-done
}

func TestLoadMissingIsNotExist(t *testing.T) {
	r := newRig(t)
	if err := r.c.Store.Load(r.path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestCollectorGapsAndZeros(t *testing.T) {
	r := newRig(t)
	r.reg.ws = []engine.Workload{
		{ID: "orbstack/container/stopped", State: engine.StateStopped},
		{ID: "orbstack/container/nostats", State: engine.StateRunning},
		{ID: "orbstack/machine/vm", Kind: engine.KindMachine, State: engine.StateRunning},
		{ID: "orbstack/machine/off", Kind: engine.KindMachine, State: engine.StateStopped},
		{ID: "orbstack/container/ok", State: engine.StateRunning, HasStats: true, CPUPercent: 1},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.c.Run(ctx); close(done) }()
	r.fire(t, WorkloadsInterval)
	eventually(t, func() bool { _, ok := r.c.Store.Query("orbstack/container/ok", RangeHour, r.now()); return ok })
	cancel()
	<-done
	res, ok := r.c.Store.Query("orbstack/container/stopped", RangeHour, r.now())
	if !ok {
		t.Fatal("stopped workload not recorded")
	}
	last := res.Points[len(res.Points)-1]
	if v, ok := last.Avg["cpu"]; !ok || v != 0 {
		t.Fatalf("stopped avg = %v", last.Avg)
	}
	for _, id := range []string{"orbstack/container/nostats", "orbstack/machine/vm", "orbstack/machine/off"} {
		if _, ok := r.c.Store.Query(id, RangeHour, r.now()); ok {
			t.Fatalf("%s must have no samples", id)
		}
	}
}

func logTo(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

func TestLoadFileCorruptWarnsAndStartsEmpty(t *testing.T) {
	r := newRig(t)
	buf := logTo(t)
	if err := os.WriteFile(r.path, []byte("not gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.c.Store.Add("host", r.now(), map[string]float64{"cpu": 1})
	r.c.LoadFile()
	if !strings.Contains(buf.String(), "level=WARN") {
		t.Fatalf("no warning: %q", buf.String())
	}
	if _, ok := r.c.Store.Query("host", RangeHour, r.now()); ok {
		t.Fatal("store not empty after corrupt load")
	}
}

func TestLoadFileMissingIsSilent(t *testing.T) {
	r := newRig(t)
	buf := logTo(t)
	r.c.LoadFile()
	if buf.Len() != 0 {
		t.Fatalf("unexpected log: %q", buf.String())
	}
}

func TestForgetBlocksEarlierSnapshot(t *testing.T) {
	st := NewStore()
	started := time.Now().Add(-time.Second)
	st.Forget("k")
	st.AddSnapshot("k", started, time.Now(), map[string]float64{"cpu": 1})
	if _, ok := st.Query("k", RangeHour, time.Now()); ok {
		t.Fatal("stale snapshot resurrected series")
	}
	st.AddSnapshot("k", time.Now().Add(time.Second), time.Now(), map[string]float64{"cpu": 1})
	if _, ok := st.Query("k", RangeHour, time.Now()); !ok {
		t.Fatal("later snapshot rejected")
	}
	st.Forget("k")
	st.Prune(time.Now().Add(48*time.Hour), time.Hour)
	st.AddSnapshot("k", started, time.Now(), map[string]float64{"cpu": 1})
	if _, ok := st.Query("k", RangeHour, time.Now()); !ok {
		t.Fatal("tombstone not pruned")
	}
}

func TestCollectorSavesAsOftenAsAsked(t *testing.T) {
	var got []time.Duration
	c := &Collector{
		Store: NewStore(), Host: newRig(t).host, Registry: newRig(t).reg, SaveEvery: 15 * time.Minute,
		NewTicker: func(d time.Duration) (<-chan time.Time, func()) { got = append(got, d); return nil, func() {} },
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.Run(ctx)
	if !slices.Equal(got, []time.Duration{HostInterval, WorkloadsInterval, 15 * time.Minute}) {
		t.Error(got)
	}
}
