package metrics

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStoreQueryUnknown(t *testing.T) {
	st := NewStore()
	if _, ok := st.Query("nope", RangeHour, t0); ok {
		t.Error("unknown key should not be ok")
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	st := NewStore()
	for i := 0; i < 50; i++ {
		ts := t0.Add(time.Duration(i) * 10 * time.Second)
		st.Add("host", ts, map[string]float64{"cpu": float64(i), "rx": 1.5})
		st.Add("abc", ts, map[string]float64{"cpu": 2, "mem": 1e9})
	}
	path := filepath.Join(t.TempDir(), "metrics.json")
	if err := st.Save(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Error("tmp file left behind")
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	st2 := NewStore()
	if err := st2.Load(path); err != nil {
		t.Fatal(err)
	}
	now := t0.Add(500 * time.Second)
	for _, key := range []string{"host", "abc"} {
		for _, r := range []Range{RangeHour, RangeDay, RangeWeek, RangeMonth, RangeYear} {
			a, _ := st.Query(key, r, now)
			b, ok := st2.Query(key, r, now)
			if !ok || !reflect.DeepEqual(a, b) {
				t.Errorf("%s/%s differs after load", key, r)
			}
		}
	}
}

func TestLoadCorruptGivesErrorAndEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics.json")
	os.WriteFile(path, []byte("{not json"), 0o600)
	st := NewStore()
	st.Add("old", t0, map[string]float64{"cpu": 1})
	if err := st.Load(path); err == nil {
		t.Fatal("expected error")
	}
	if _, ok := st.Query("old", RangeHour, t0); ok {
		t.Error("store should be empty after failed load")
	}
	st.Add("old", t0, map[string]float64{"cpu": 1})
	writeGz(t, path, `{"version":99,"series":{}}`)
	if err := st.Load(path); err == nil {
		t.Fatal("expected error for unknown version")
	}
	if _, ok := st.Query("old", RangeHour, t0); ok {
		t.Error("store should be empty after unknown version")
	}
	if err := st.Load(filepath.Join(t.TempDir(), "missing.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: err = %v", err)
	}
}

func TestPruneAndForget(t *testing.T) {
	st := NewStore()
	st.Add("fresh", t0, map[string]float64{"cpu": 1})
	st.Add("stale", t0.Add(-40*24*time.Hour), map[string]float64{"cpu": 1})
	st.Add("gone", t0, map[string]float64{"cpu": 1})
	st.Forget("gone")
	n := st.Prune(t0, 30*24*time.Hour)
	if n != 1 {
		t.Errorf("pruned %d", n)
	}
	if _, ok := st.Query("stale", RangeHour, t0); ok {
		t.Error("stale kept")
	}
	if _, ok := st.Query("fresh", RangeHour, t0); !ok {
		t.Error("fresh removed")
	}
	if _, ok := st.Query("gone", RangeHour, t0); ok {
		t.Error("forgotten kept")
	}
}

func TestConcurrentAddQuery(t *testing.T) {
	st := NewStore()
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				st.Add("host", t0.Add(time.Duration(i)*time.Second), map[string]float64{"cpu": float64(i)})
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				st.Query("host", RangeDay, t0.Add(time.Duration(i)*time.Second))
				st.Prune(t0, time.Hour)
			}
		}()
	}
	wg.Wait()
}

func writeGz(t *testing.T, path, content string) {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write([]byte(content))
	zw.Close()
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRejectsCraftedFiles(t *testing.T) {
	zeros := func(n int) string { return "[" + strings.TrimSuffix(strings.Repeat("0,", n), ",") + "]" }
	arch := func(step int64, n int, head int64, nf int) string {
		return fmt.Sprintf(`{"step":%d,"len":%d,"head":%d,"n":%s,"avg":%s,"max":%s}`,
			step, n, head, zeros(n*nf), zeros(n*nf), zeros(n*nf))
	}
	build := func(head int64) string {
		return fmt.Sprintf(`{"version":2,"series":{"x":{"fields":["cpu"],"last":0,"archives":[%s,%s,%s,%s,%s]}}}`,
			arch(10, 360, head, 1), arch(60, 1440, 0, 1), arch(600, 1008, 0, 1), arch(3600, 720, 0, 1), arch(86400, 365, 0, 1))
	}
	for name, head := range map[string]int64{"negative": -123450, "huge": 1 << 62, "unaligned": 15} {
		path := filepath.Join(t.TempDir(), "m.json")
		writeGz(t, path, build(head))
		st := NewStore()
		if err := st.Load(path); err == nil {
			t.Errorf("%s head accepted", name)
		}
	}
	path := filepath.Join(t.TempDir(), "m.json")
	writeGz(t, path, build(1_800_000_000))
	if err := NewStore().Load(path); err != nil {
		t.Errorf("valid crafted file rejected: %v", err)
	}
}

func TestRoundTripAfterWrap(t *testing.T) {
	st := NewStore()
	for i := 0; i < 1000; i++ {
		st.Add("host", t0.Add(time.Duration(i)*10*time.Second), map[string]float64{"cpu": float64(i % 97)})
	}
	path := filepath.Join(t.TempDir(), "m.json")
	if err := st.Save(path); err != nil {
		t.Fatal(err)
	}
	st2 := NewStore()
	if err := st2.Load(path); err != nil {
		t.Fatal(err)
	}
	now := t0.Add(10000 * time.Second)
	for _, r := range []Range{RangeHour, RangeDay} {
		a, _ := st.Query("host", r, now)
		b, _ := st2.Query("host", r, now)
		if !reflect.DeepEqual(a, b) {
			t.Errorf("%s differs after wrap round trip", r)
		}
	}
	// New samples after load continue seamlessly.
	st2.Add("host", now.Add(10*time.Second), map[string]float64{"cpu": 5})
}

func TestConcurrentSave(t *testing.T) {
	st := NewStore()
	for i := 0; i < 100; i++ {
		st.Add("host", t0.Add(time.Duration(i)*10*time.Second), map[string]float64{"cpu": float64(i)})
	}
	path := filepath.Join(t.TempDir(), "m.json")
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				if err := st.Save(path); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	if err := NewStore().Load(path); err != nil {
		t.Fatalf("load after concurrent saves: %v", err)
	}
}

// fillFull feeds a series so that all five archives are completely filled.
func fillFull(st *Store, key string, now time.Time, fields []string, rnd *rand.Rand) {
	var times []int64
	for _, r := range resolutions {
		for k := 0; k < r.n; k++ {
			times = append(times, now.Unix()-int64(k)*r.step)
		}
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	for _, ts := range times {
		v := map[string]float64{}
		for _, f := range fields {
			v[f] = rnd.Float64() * 100
		}
		st.Add(key, time.Unix(ts, 0), v)
	}
}

func heap() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func TestSizeLimits(t *testing.T) {
	const limit = 2 << 20
	rnd := rand.New(rand.NewSource(1))
	before := heap()
	st := NewStore()
	now := time.Unix(1_800_000_000, 0)
	fillFull(st, "host", now, []string{"cpu", "memUsed", "memTotal", "diskUsed", "diskTotal", "rx", "tx"}, rnd)
	for i := 0; i < 20; i++ {
		fillFull(st, fmt.Sprintf("obj%d", i), now, []string{"cpu", "mem"}, rnd)
	}
	after := heap()
	runtime.KeepAlive(st)
	path := filepath.Join(t.TempDir(), "m.json")
	if err := st.Save(path); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(path)
	t.Logf("heap delta %d B, file %d B (random worst-case values)", int64(after)-int64(before), fi.Size())
	if int64(after)-int64(before) > limit {
		t.Errorf("heap delta %d exceeds 2 MB", int64(after)-int64(before))
	}
	if fi.Size() > limit {
		t.Errorf("file %d exceeds 2 MB", fi.Size())
	}
}
