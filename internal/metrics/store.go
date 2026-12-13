package metrics

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

const fileVersion = 2

// Store holds series by key ("host", object id) and is safe for concurrent use.
type Store struct {
	saveMu sync.Mutex
	mu     sync.Mutex
	series map[string]*Series
	// forgotten holds when a key was forgotten, so that samples from a
	// snapshot started earlier cannot resurrect it.
	forgotten map[string]time.Time
}

// NewStore creates an empty store.
func NewStore() *Store {
	return &Store{series: map[string]*Series{}, forgotten: map[string]time.Time{}}
}

// Add records a sample for key, creating the series if needed.
func (st *Store) Add(key string, t time.Time, v map[string]float64) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.addLocked(key, t, v)
}

// addLocked is Add for a caller that holds st.mu.
func (st *Store) addLocked(key string, t time.Time, v map[string]float64) {
	s := st.series[key]
	if s == nil {
		s = NewSeries()
		st.series[key] = s
	}
	s.Add(t, v)
}

// AddSnapshot is Add for samples taken from a snapshot that started at
// started: it is dropped if the key was forgotten after that moment.
func (st *Store) AddSnapshot(key string, started, t time.Time, v map[string]float64) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if f, ok := st.forgotten[key]; ok && started.Before(f) {
		return
	}
	st.addLocked(key, t, v)
}

// Query returns the history for key; ok is false for an unknown key.
// The result is a copy and does not alias the store.
func (st *Store) Query(key string, r Range, now time.Time) (Result, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	s := st.series[key]
	if s == nil {
		return Result{}, false
	}
	return s.Range(r, now), true
}

// Forget removes the series of key.
func (st *Store) Forget(key string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	delete(st.series, key)
	if st.forgotten == nil {
		st.forgotten = map[string]time.Time{}
	}
	st.forgotten[key] = time.Now()
}

// Prune removes series whose newest sample is older than maxIdle and returns
// how many were removed.
func (st *Store) Prune(now time.Time, maxIdle time.Duration) int {
	st.mu.Lock()
	defer st.mu.Unlock()
	n := 0
	for k, f := range st.forgotten {
		if now.Sub(f) > maxIdle {
			delete(st.forgotten, k)
		}
	}
	for k, s := range st.series {
		if now.Sub(time.Unix(s.last, 0)) > maxIdle {
			delete(st.series, k)
			n++
		}
	}
	return n
}

type diskArchive struct {
	Step int64     `json:"step"`
	Len  int       `json:"len"`
	Head int64     `json:"head"`
	N    []uint16  `json:"n"`   // Len*len(fields), bucket head first, going back
	Avg  []float32 `json:"avg"` // same layout
	Max  []float32 `json:"max"` // same layout
}

type diskSeries struct {
	Fields   []string      `json:"fields"`
	Last     int64         `json:"last"`
	Archives []diskArchive `json:"archives"`
}

type diskFile struct {
	Version int                   `json:"version"`
	Series  map[string]diskSeries `json:"series"`
}

const maxFields = 64

// maxFileBytes bounds the decompressed size accepted by Load.
const maxFileBytes = 256 << 20

func (s *Series) toDisk() diskSeries {
	d := diskSeries{Fields: s.fields, Last: s.last}
	for _, a := range s.arch {
		da := diskArchive{Step: a.Step, Len: a.Len, Head: a.head}
		if a.used {
			da.N = make([]uint16, 0, a.Len*a.nf)
			da.Avg = make([]float32, 0, a.Len*a.nf)
			da.Max = make([]float32, 0, a.Len*a.nf)
			for i := 0; i < a.Len; i++ {
				sl := a.slot(a.head - int64(i)*a.Step)
				da.N = append(da.N, a.cnt[sl*a.nf:(sl+1)*a.nf]...)
				da.Avg = append(da.Avg, a.avg[sl*a.nf:(sl+1)*a.nf]...)
				da.Max = append(da.Max, a.max[sl*a.nf:(sl+1)*a.nf]...)
			}
		}
		d.Archives = append(d.Archives, da)
	}
	return d
}

func seriesFromDisk(d diskSeries) (*Series, error) {
	if len(d.Archives) != len(resolutions) {
		return nil, fmt.Errorf("unexpected archive count %d", len(d.Archives))
	}
	if len(d.Fields) > maxFields || d.Last < 0 || d.Last > maxUnix {
		return nil, fmt.Errorf("invalid series header")
	}
	s := NewSeries()
	s.fields, s.last = d.Fields, d.Last
	for i, f := range d.Fields {
		if _, dup := s.index[f]; dup {
			return nil, fmt.Errorf("duplicate field %q", f)
		}
		s.index[f] = i
	}
	nf := len(d.Fields)
	for i, da := range d.Archives {
		res := resolutions[i]
		if da.Step != res.step || da.Len != res.n {
			return nil, fmt.Errorf("archive %d has step=%d len=%d", i, da.Step, da.Len)
		}
		if da.Head < 0 || da.Head > maxUnix || da.Head%res.step != 0 {
			return nil, fmt.Errorf("archive %d: invalid head %d", i, da.Head)
		}
		a := newArchive(res.step, res.n, nf)
		s.arch[i] = a
		if len(da.N) == 0 && len(da.Avg) == 0 && len(da.Max) == 0 {
			continue
		}
		if want := res.n * nf; len(da.N) != want || len(da.Avg) != want || len(da.Max) != want {
			return nil, fmt.Errorf("archive %d: bad array lengths", i)
		}
		a.used, a.head = true, da.Head
		for k := 0; k < res.n; k++ {
			sl := a.slot(da.Head - int64(k)*res.step)
			copy(a.cnt[sl*nf:(sl+1)*nf], da.N[k*nf:(k+1)*nf])
			copy(a.avg[sl*nf:(sl+1)*nf], da.Avg[k*nf:(k+1)*nf])
			copy(a.max[sl*nf:(sl+1)*nf], da.Max[k*nf:(k+1)*nf])
		}
	}
	return s, nil
}

// Save writes the store atomically (temp file, fsync, rename), gzip-compressed,
// mode 0600. Concurrent Saves are serialised.
func (st *Store) Save(path string) error {
	st.saveMu.Lock()
	defer st.saveMu.Unlock()
	st.mu.Lock()
	f := diskFile{Version: fileVersion, Series: make(map[string]diskSeries, len(st.series))}
	for k, s := range st.series {
		f.Series[k] = s.toDisk()
	}
	st.mu.Unlock()
	tmp := path + ".tmp"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		out.Close()
		os.Remove(tmp)
		return err
	}
	zw := gzip.NewWriter(out)
	if err := json.NewEncoder(zw).Encode(f); err != nil {
		return fail(err)
	}
	if err := zw.Close(); err != nil {
		return fail(err)
	}
	if err := out.Chmod(0o600); err != nil {
		return fail(err)
	}
	if err := out.Sync(); err != nil {
		return fail(err)
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// Load replaces the store contents with the file. On any error (missing,
// corrupt, unknown version) the store is left empty and the error returned;
// the caller should log it and carry on.
func (st *Store) Load(path string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.series = map[string]*Series{}
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	zr, err := gzip.NewReader(in)
	if err != nil {
		return fmt.Errorf("metrics file %s is corrupt: %w", path, err)
	}
	var f diskFile
	if err := json.NewDecoder(io.LimitReader(zr, maxFileBytes)).Decode(&f); err != nil {
		return fmt.Errorf("metrics file %s is corrupt: %w", path, err)
	}
	if f.Version != fileVersion {
		return fmt.Errorf("metrics file %s has unsupported version %d", path, f.Version)
	}
	loaded := make(map[string]*Series, len(f.Series))
	for k, d := range f.Series {
		s, err := seriesFromDisk(d)
		if err != nil {
			return fmt.Errorf("metrics file %s, series %q: %w", path, k, err)
		}
		loaded[k] = s
	}
	st.series = loaded
	return nil
}
