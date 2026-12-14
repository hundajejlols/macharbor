package vmid

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/hundajejlols/macharbor/internal/engine"
)

func TestAssignStartsAt100AndPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "vmids.json")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	ws := []engine.Workload{
		{ID: "orbstack/vm/v1", Name: "alpha", Kind: engine.KindVM, Engine: "orbstack"},
		{ID: "orbstack/machine/m1", Name: "ubuntu", Kind: engine.KindMachine, Engine: "orbstack"},
		{ID: "zeta/container/c2", Name: "web", Kind: engine.KindContainer, Engine: "zeta"},
		{ID: "orbstack/container/c1", Name: "web", Kind: engine.KindContainer, Engine: "orbstack"},
		{ID: "orbstack/container/c0", Name: "api", Kind: engine.KindContainer, Engine: "orbstack"},
	}
	if err := s.Assign(ws); err != nil {
		t.Fatalf("Assign: %v", err)
	}

	// Expected order by (Kind, Name, Engine):
	// 100: container / api / orbstack (index 4)
	// 101: container / web / orbstack (index 3)
	// 102: container / web / zeta     (index 2)
	// 103: machine   / ubuntu / orbstack (index 1)
	// 104: vm        / alpha / orbstack  (index 0)
	want := []int{104, 103, 102, 101, 100}
	for i, w := range ws {
		if w.VMID != want[i] {
			t.Errorf("ws[%d] (%s/%s/%s) VMID = %d, want %d", i, w.Engine, w.Kind, w.Name, w.VMID, want[i])
		}
	}

	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat(%s): %v", path, err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v, want 0600", fi.Mode().Perm())
	}

	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	for i, w := range ws {
		id, ok := s2.Lookup(Key(w.Engine, w.Kind, w.Name))
		if !ok || id != want[i] {
			t.Errorf("reopened Lookup(%s) = (%d, %v), want (%d, true)", Key(w.Engine, w.Kind, w.Name), id, ok, want[i])
		}
	}

	more := []engine.Workload{
		{ID: "orbstack/container/c1", Name: "web", Kind: engine.KindContainer, Engine: "orbstack"},
		{ID: "orbstack/container/c3", Name: "db", Kind: engine.KindContainer, Engine: "orbstack"},
	}
	if err := s2.Assign(more); err != nil {
		t.Fatalf("Assign on reopened store: %v", err)
	}
	if more[0].VMID != 101 {
		t.Errorf("existing workload VMID = %d, want 101", more[0].VMID)
	}
	if more[1].VMID != 105 {
		t.Errorf("new workload VMID = %d, want 105", more[1].VMID)
	}
}

func TestAssignPreservesIDAcrossContainerRecreate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vmids.json")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	first := []engine.Workload{
		{ID: "orbstack/container/hash-old", Name: "nginx", Kind: engine.KindContainer, Engine: "orbstack"},
	}
	if err := s.Assign(first); err != nil {
		t.Fatalf("Assign first: %v", err)
	}
	if first[0].VMID != 100 {
		t.Fatalf("first VMID = %d, want 100", first[0].VMID)
	}

	recreated := []engine.Workload{
		{ID: "orbstack/container/hash-new", Name: "nginx", Kind: engine.KindContainer, Engine: "orbstack"},
	}
	if err := s.Assign(recreated); err != nil {
		t.Fatalf("Assign recreated: %v", err)
	}
	if recreated[0].VMID != 100 {
		t.Fatalf("recreated VMID = %d, want 100", recreated[0].VMID)
	}

	next := []engine.Workload{
		{ID: "orbstack/container/hash-next", Name: "redis", Kind: engine.KindContainer, Engine: "orbstack"},
	}
	if err := s.Assign(next); err != nil {
		t.Fatalf("Assign next: %v", err)
	}
	if next[0].VMID != 101 {
		t.Fatalf("next VMID = %d, want 101 (next must not have advanced on recreate)", next[0].VMID)
	}
}

func TestDeleteDoesNotReuseID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vmids.json")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	ws := []engine.Workload{
		{ID: "orbstack/container/1", Name: "a", Kind: engine.KindContainer, Engine: "orbstack"},
		{ID: "orbstack/container/2", Name: "b", Kind: engine.KindContainer, Engine: "orbstack"},
	}
	if err := s.Assign(ws); err != nil {
		t.Fatalf("Assign: %v", err)
	}
	if ws[0].VMID != 100 || ws[1].VMID != 101 {
		t.Fatalf("unexpected initial VMIDs: %+v", ws)
	}

	keyA := Key("orbstack", engine.KindContainer, "a")
	if err := s.Delete(keyA); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := s.Delete(keyA); err != nil {
		t.Fatalf("Delete missing key: %v", err)
	}
	if id, ok := s.Lookup(keyA); ok {
		t.Fatalf("Lookup after Delete = (%d, true), want (_, false)", id)
	}

	next := []engine.Workload{
		{ID: "orbstack/container/3", Name: "c", Kind: engine.KindContainer, Engine: "orbstack"},
	}
	if err := s.Assign(next); err != nil {
		t.Fatalf("Assign c: %v", err)
	}
	if next[0].VMID != 102 {
		t.Fatalf("c VMID = %d, want 102", next[0].VMID)
	}
}

func TestOpenClampsNextAndRejectsCorruptJSON(t *testing.T) {
	dir := t.TempDir()
	clampPath := filepath.Join(dir, "clamp.json")
	if err := os.WriteFile(clampPath, []byte(`{"next":50,"items":{"orbstack/container/web":105}}`), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	s, err := Open(clampPath)
	if err != nil {
		t.Fatalf("Open clamp: %v", err)
	}
	ws := []engine.Workload{
		{ID: "orbstack/container/db", Name: "db", Kind: engine.KindContainer, Engine: "orbstack"},
	}
	if err := s.Assign(ws); err != nil {
		t.Fatalf("Assign: %v", err)
	}
	if ws[0].VMID != 106 {
		t.Fatalf("clamped next VMID = %d, want 106", ws[0].VMID)
	}

	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte("{"), 0o600); err != nil {
		t.Fatalf("WriteFile bad: %v", err)
	}
	if _, err := Open(badPath); err == nil {
		t.Fatal("Open on corrupt JSON must fail")
	}
}

func TestConcurrentCrossStoreAssign(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vmids.json")
	const workers = 8

	type result struct {
		ids map[string]int
		err error
	}
	results := make([]result, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for g := range workers {
		go func(idx int) {
			defer wg.Done()
			st, err := Open(path)
			if err != nil {
				results[idx] = result{err: err}
				return
			}
			ws := []engine.Workload{
				{ID: "orbstack/container/shared1", Name: "shared-a", Kind: engine.KindContainer, Engine: "orbstack"},
				{ID: "orbstack/container/shared2", Name: "shared-b", Kind: engine.KindContainer, Engine: "orbstack"},
				{
					ID:     fmt.Sprintf("orbstack/container/uniq-%d", idx),
					Name:   fmt.Sprintf("svc-%d", idx),
					Kind:   engine.KindContainer,
					Engine: "orbstack",
				},
			}
			if err := st.Assign(ws); err != nil {
				results[idx] = result{err: err}
				return
			}
			m := make(map[string]int, len(ws))
			for _, w := range ws {
				m[Key(w.Engine, w.Kind, w.Name)] = w.VMID
			}
			results[idx] = result{ids: m}
		}(g)
	}
	wg.Wait()

	observed := map[string]int{}
	for idx, res := range results {
		if res.err != nil {
			t.Fatalf("worker %d error: %v", idx, res.err)
		}
		for k, id := range res.ids {
			if id < MinID {
				t.Fatalf("worker %d key %s got ID %d < %d", idx, k, id, MinID)
			}
			if prev, ok := observed[k]; ok && prev != id {
				t.Fatalf("key %s got inconsistent IDs: %d vs %d", k, prev, id)
			}
			observed[k] = id
		}
	}

	// Reload and verify consistent JSON with every distinct key and unique IDs.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !json.Valid(raw) {
		t.Fatalf("invalid JSON on disk: %s", raw)
	}
	reloaded, err := Open(path)
	if err != nil {
		t.Fatalf("final Open: %v", err)
	}

	expectedKeys := 2 + workers // shared-a, shared-b, plus svc-0..svc-7
	if len(observed) != expectedKeys {
		t.Fatalf("observed %d keys, want %d", len(observed), expectedKeys)
	}
	seenIDs := map[int]string{}
	for k, wantID := range observed {
		if prevKey, dup := seenIDs[wantID]; dup {
			t.Fatalf("duplicate ID %d for %s and %s", wantID, prevKey, k)
		}
		seenIDs[wantID] = k
		gotID, ok := reloaded.Lookup(k)
		if !ok || gotID != wantID {
			t.Fatalf("reloaded Lookup(%s) = (%d, %v), want (%d, true)", k, gotID, ok, wantID)
		}
	}
}

func TestMemoryStore(t *testing.T) {
	s := NewMemory()
	ws := []engine.Workload{
		{ID: "orbstack/container/1", Name: "alpha", Kind: engine.KindContainer, Engine: "orbstack"},
		{ID: "orbstack/machine/1", Name: "beta", Kind: engine.KindMachine, Engine: "orbstack"},
	}
	if err := s.Assign(ws); err != nil {
		t.Fatalf("Assign: %v", err)
	}
	if ws[0].VMID != 100 || ws[1].VMID != 101 {
		t.Fatalf("unexpected VMIDs: %+v", ws)
	}
	if id, ok := s.Lookup(Key("orbstack", engine.KindContainer, "alpha")); !ok || id != 100 {
		t.Fatalf("Lookup = (%d, %v), want (100, true)", id, ok)
	}
	if err := s.Delete(Key("orbstack", engine.KindContainer, "alpha")); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok := s.Lookup(Key("orbstack", engine.KindContainer, "alpha")); ok {
		t.Fatal("entry survived Delete")
	}
}
