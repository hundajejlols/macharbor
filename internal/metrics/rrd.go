// Package metrics keeps round-robin metric history (like Proxmox RRD):
// every series has five fixed-size archives with different resolutions,
// each storing the average and the maximum per bucket.
package metrics

import (
	"math"
	"sort"
	"time"
)

// maxUnix bounds accepted sample and stored head times (year ~36812).
const maxUnix = 1 << 40

// Range selects an archive resolution.
type Range string

const (
	RangeHour  Range = "hour"
	RangeDay   Range = "day"
	RangeWeek  Range = "week"
	RangeMonth Range = "month"
	RangeYear  Range = "year"
)

// resolution describes one archive: bucket width in seconds and bucket count.
type resolution struct {
	r    Range
	step int64
	n    int
}

// resolutions is ordered; the index is the archive index inside a Series.
var resolutions = []resolution{
	{RangeHour, 10, 360},
	{RangeDay, 60, 1440},
	{RangeWeek, 600, 1008},
	{RangeMonth, 3600, 720},
	{RangeYear, 86400, 365},
}

// ParseRange converts a query string to a Range.
func ParseRange(s string) (Range, bool) {
	for _, res := range resolutions {
		if string(res.r) == s {
			return res.r, true
		}
	}
	return "", false
}

// Point is one bucket of a Result. Avg and Max are nil (JSON null) when the
// bucket holds no samples.
type Point struct {
	T   int64              `json:"t"`
	Avg map[string]float64 `json:"avg"`
	Max map[string]float64 `json:"max"`
}

// Result is the answer to a range query, ordered oldest to newest.
type Result struct {
	Step   int64   `json:"step"`
	Points []Point `json:"points"`
}

// Archive is a ring buffer of Len buckets of width Step seconds. Each bucket
// stores, per field, the sample count (saturating), the running mean and the
// maximum, in 10 bytes per field.
type Archive struct {
	Step int64
	Len  int

	nf   int       // fields per bucket (stride)
	head int64     // start of the newest bucket (unix); valid when used
	used bool      // head is set
	cnt  []uint16  // Len*nf
	avg  []float32 // Len*nf
	max  []float32 // Len*nf
}

func newArchive(step int64, n, nf int) *Archive {
	a := &Archive{Step: step, Len: n}
	a.resize(nf)
	return a
}

// resize changes the stride, preserving existing data.
func (a *Archive) resize(nf int) {
	cnt := make([]uint16, a.Len*nf)
	avg := make([]float32, a.Len*nf)
	mx := make([]float32, a.Len*nf)
	for s := 0; s < a.Len; s++ {
		for f := 0; f < a.nf; f++ {
			cnt[s*nf+f] = a.cnt[s*a.nf+f]
			avg[s*nf+f] = a.avg[s*a.nf+f]
			mx[s*nf+f] = a.max[s*a.nf+f]
		}
	}
	a.nf, a.cnt, a.avg, a.max = nf, cnt, avg, mx
}

func (a *Archive) slot(bucket int64) int { return int(mod(bucket/a.Step, int64(a.Len))) }

func (a *Archive) clearSlot(s int) {
	for f := 0; f < a.nf; f++ {
		a.cnt[s*a.nf+f], a.avg[s*a.nf+f], a.max[s*a.nf+f] = 0, 0, 0
	}
}

// add merges the values (indexed by field position) into the bucket of t.
func (a *Archive) add(t int64, vals []float64, present []bool) {
	b := t - mod(t, a.Step)
	oldest := func() int64 { return a.head - int64(a.Len-1)*a.Step }
	switch {
	case !a.used:
		a.used, a.head = true, b
	case b > a.head:
		start := a.head + a.Step
		if first := b - int64(a.Len-1)*a.Step; first > start {
			start = first
		}
		for x := start; x <= b; x += a.Step {
			a.clearSlot(a.slot(x))
		}
		a.head = b
	case b < oldest():
		return
	}
	s := a.slot(b)
	for f := 0; f < a.nf && f < len(vals); f++ {
		if !present[f] {
			continue
		}
		i := s*a.nf + f
		x := vals[f]
		c := a.cnt[i]
		if c == 0 {
			a.avg[i], a.max[i] = float32(x), float32(x)
		} else {
			if float32(x) > a.max[i] {
				a.max[i] = float32(x)
			}
			if c < math.MaxUint16 {
				a.avg[i] = float32(float64(a.avg[i]) + (x-float64(a.avg[i]))/float64(c+1))
			}
		}
		if c < math.MaxUint16 {
			a.cnt[i] = c + 1
		}
	}
}

// query returns Len points ending at the bucket containing now.
func (a *Archive) query(now int64, fields []string) Result {
	end := now - mod(now, a.Step)
	res := Result{Step: a.Step, Points: make([]Point, a.Len)}
	for i := 0; i < a.Len; i++ {
		b := end - int64(a.Len-1-i)*a.Step
		p := Point{T: b}
		if a.used && b <= a.head && b >= a.head-int64(a.Len-1)*a.Step {
			s := a.slot(b)
			for f := 0; f < a.nf && f < len(fields); f++ {
				if a.cnt[s*a.nf+f] == 0 {
					continue
				}
				if p.Avg == nil {
					p.Avg, p.Max = map[string]float64{}, map[string]float64{}
				}
				p.Avg[fields[f]] = float64(a.avg[s*a.nf+f])
				p.Max[fields[f]] = float64(a.max[s*a.nf+f])
			}
		}
		res.Points[i] = p
	}
	return res
}

func mod(a, b int64) int64 {
	m := a % b
	if m < 0 {
		m += b
	}
	return m
}

// Series is one metric history (all five archives plus the field list).
type Series struct {
	fields []string
	index  map[string]int
	arch   []*Archive
	last   int64 // unix time of the newest sample
}

// NewSeries creates an empty series.
func NewSeries() *Series {
	s := &Series{index: map[string]int{}}
	for _, r := range resolutions {
		s.arch = append(s.arch, newArchive(r.step, r.n, 0))
	}
	return s
}

// Add records a sample in all archives. Non-finite values are ignored.
func (s *Series) Add(t time.Time, v map[string]float64) {
	var fresh []string
	for k, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			continue
		}
		if _, ok := s.index[k]; !ok {
			fresh = append(fresh, k)
		}
	}
	sort.Strings(fresh)
	for _, k := range fresh {
		s.index[k] = len(s.fields)
		s.fields = append(s.fields, k)
	}
	if len(fresh) > 0 {
		for _, a := range s.arch {
			a.resize(len(s.fields))
		}
	}
	vals := make([]float64, len(s.fields))
	present := make([]bool, len(s.fields))
	for k, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			continue
		}
		i := s.index[k]
		vals[i], present[i] = x, true
	}
	ts := t.Unix()
	if ts < 0 || ts > maxUnix {
		return
	}
	for _, a := range s.arch {
		a.add(ts, vals, present)
	}
	if ts > s.last {
		s.last = ts
	}
}

// EmptyResult is the all-gaps answer for a valid range, used for targets that
// exist but have no samples yet.
func EmptyResult(r Range, now time.Time) Result { return NewSeries().Range(r, now) }

// Range returns the archive for r, ending at the bucket containing now.
func (s *Series) Range(r Range, now time.Time) Result {
	for i, res := range resolutions {
		if res.r == r {
			return s.arch[i].query(now.Unix(), s.fields)
		}
	}
	return Result{}
}
