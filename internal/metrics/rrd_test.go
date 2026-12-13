package metrics

import (
	"encoding/json"
	"testing"
	"time"
)

var t0 = time.Unix(1_800_000_000, 0).UTC() // divisible by 10, 60, 600 (1.8e9 = 3000*600000)

func TestParseRange(t *testing.T) {
	for _, s := range []string{"hour", "day", "week", "month", "year"} {
		if _, ok := ParseRange(s); !ok {
			t.Errorf("ParseRange(%q) not ok", s)
		}
	}
	if _, ok := ParseRange("decade"); ok {
		t.Error("unknown range accepted")
	}
}

func TestRangeResolutions(t *testing.T) {
	want := map[Range][2]int{
		RangeHour: {10, 360}, RangeDay: {60, 1440}, RangeWeek: {600, 1008},
		RangeMonth: {3600, 720}, RangeYear: {86400, 365},
	}
	s := NewSeries()
	s.Add(t0, map[string]float64{"cpu": 1})
	for r, w := range want {
		res := s.Range(r, t0)
		if res.Step != int64(w[0]) || len(res.Points) != w[1] {
			t.Errorf("%s: step=%d len=%d, want %v", r, res.Step, len(res.Points), w)
		}
	}
}

func TestAvgMaxAndAlignment(t *testing.T) {
	s := NewSeries()
	s.Add(t0.Add(1*time.Second), map[string]float64{"cpu": 10})
	s.Add(t0.Add(5*time.Second), map[string]float64{"cpu": 30})
	s.Add(t0.Add(9*time.Second), map[string]float64{"cpu": 20})
	s.Add(t0.Add(10*time.Second), map[string]float64{"cpu": 50}) // next bucket
	res := s.Range(RangeHour, t0.Add(12*time.Second))
	n := len(res.Points)
	p0, p1 := res.Points[n-2], res.Points[n-1]
	if p0.T != t0.Unix() || p1.T != t0.Unix()+10 {
		t.Fatalf("bucket starts %d %d", p0.T, p1.T)
	}
	if p0.Avg["cpu"] != 20 || p0.Max["cpu"] != 30 {
		t.Errorf("bucket0 avg=%v max=%v", p0.Avg, p0.Max)
	}
	if p1.Avg["cpu"] != 50 || p1.Max["cpu"] != 50 {
		t.Errorf("bucket1 avg=%v max=%v", p1.Avg, p1.Max)
	}
}

func TestGapIsNullNotZero(t *testing.T) {
	s := NewSeries()
	s.Add(t0, map[string]float64{"cpu": 10})
	s.Add(t0.Add(50*time.Second), map[string]float64{"cpu": 10})
	res := s.Range(RangeHour, t0.Add(50*time.Second))
	n := len(res.Points)
	for i := n - 5; i <= n-2; i++ {
		if p := res.Points[i]; p.Avg != nil || p.Max != nil {
			t.Errorf("point %d should be null: %+v", i, p)
		}
	}
	b, _ := json.Marshal(res.Points[n-3])
	if string(b) != `{"t":`+itoa(t0.Unix()+30)+`,"avg":null,"max":null}` {
		t.Errorf("json = %s", b)
	}
	if res.Points[n-6].Avg == nil || res.Points[0].Avg != nil {
		t.Error("data point missing or leading point not null")
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestWrapAround(t *testing.T) {
	s := NewSeries()
	// 400 samples at 10 s: exceeds the 360-point hour archive.
	for i := 0; i < 400; i++ {
		s.Add(t0.Add(time.Duration(i)*10*time.Second), map[string]float64{"cpu": float64(i)})
	}
	now := t0.Add(399 * 10 * time.Second)
	res := s.Range(RangeHour, now)
	if len(res.Points) != 360 {
		t.Fatalf("len %d", len(res.Points))
	}
	if got := res.Points[0].Avg["cpu"]; got != 40 {
		t.Errorf("oldest = %v, want 40", got)
	}
	if got := res.Points[359].Avg["cpu"]; got != 399 {
		t.Errorf("newest = %v, want 399", got)
	}
	// Day archive still holds everything (all in 7 buckets).
	day := s.Range(RangeDay, now)
	if day.Points[len(day.Points)-1].Avg == nil {
		t.Error("day archive lost data")
	}
}

func TestOldSampleHandling(t *testing.T) {
	s := NewSeries()
	s.Add(t0.Add(100*time.Second), map[string]float64{"cpu": 10})
	s.Add(t0.Add(50*time.Second), map[string]float64{"cpu": 30}) // older, in window: merges into its bucket
	s.Add(t0.Add(-2*time.Hour), map[string]float64{"cpu": 99})   // outside hour window: dropped there
	res := s.Range(RangeHour, t0.Add(100*time.Second))
	n := len(res.Points)
	if res.Points[n-1].Avg["cpu"] != 10 || res.Points[n-6].Avg["cpu"] != 30 {
		t.Errorf("unexpected points: %+v %+v", res.Points[n-1], res.Points[n-6])
	}
	for _, p := range res.Points {
		if p.Max != nil && p.Max["cpu"] == 99 {
			t.Error("stale sample leaked")
		}
	}
}

func TestMissingFieldInSample(t *testing.T) {
	s := NewSeries()
	s.Add(t0, map[string]float64{"cpu": 10, "mem": 100})
	s.Add(t0.Add(time.Second), map[string]float64{"cpu": 20})
	p := s.Range(RangeHour, t0).Points[359]
	if p.Avg["cpu"] != 15 || p.Avg["mem"] != 100 {
		t.Errorf("avg = %v", p.Avg)
	}
}

func TestForwardJumpBeyondLen(t *testing.T) {
	s := NewSeries()
	s.Add(t0, map[string]float64{"cpu": 10})
	later := t0.Add(2 * time.Hour) // far more than 360 buckets of 10 s
	s.Add(later, map[string]float64{"cpu": 20})
	res := s.Range(RangeHour, later)
	for i, p := range res.Points {
		if i == 359 {
			if p.Avg["cpu"] != 20 {
				t.Errorf("newest = %v", p.Avg)
			}
		} else if p.Avg != nil {
			t.Errorf("point %d not null after jump: %+v", i, p)
		}
	}
}

func TestOutOfRangeSamplesIgnored(t *testing.T) {
	s := NewSeries()
	s.Add(time.Unix(-5, 0), map[string]float64{"cpu": 1})
	s.Add(time.Unix(1<<41, 0), map[string]float64{"cpu": 1})
	if r := s.Range(RangeHour, t0); r.Points[359].Avg != nil {
		t.Error("out-of-range sample stored")
	}
}

func TestCountSaturates(t *testing.T) {
	s := NewSeries()
	for i := 0; i < 70000; i++ {
		s.Add(t0, map[string]float64{"cpu": 10})
	}
	s.Add(t0, map[string]float64{"cpu": 99})
	p := s.Range(RangeYear, t0).Points[364]
	if p.Max["cpu"] != 99 || p.Avg["cpu"] < 9.9 || p.Avg["cpu"] > 10.1 {
		t.Errorf("saturated bucket: %+v", p)
	}
}
