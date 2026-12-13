package api

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/metrics"
)

const metricsID = "orbstack/container/abc"

func metricsServer(t *testing.T, f *fake) (*tsrv, *metrics.Store) {
	t.Helper()
	ms := metrics.NewStore()
	now := time.Now()
	ms.Add("host", now, map[string]float64{"cpu": 7})
	ms.Add(metricsID, now, map[string]float64{"cpu": 2, "mem": 512})
	return newTestServerOpts(t, engine.NewRegistry(f), func(o *Options) { o.Metrics = ms }), ms
}

func metricsPath(target, rng string) string {
	return "/api/metrics?target=" + url.QueryEscape(target) + "&range=" + rng
}

func TestMetricsRequiresLogin(t *testing.T) {
	s := newAuthServer(t, engine.NewRegistry(&fake{}))
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, httptest.NewRequest("GET", metricsPath("host", "hour"), nil))
	if rec.Code != 401 || errText(t, rec) != "Login required" {
		t.Fatal(rec.Code, rec.Body.String())
	}
}

func TestMetricsHostAndWorkload(t *testing.T) {
	s, _ := metricsServer(t, &fake{})
	want := map[string]float64{"host": 7, metricsID: 512}
	for target, field := range map[string]string{"host": "cpu", metricsID: "mem"} {
		rec := s.do("GET", metricsPath(target, "hour"), "")
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", target, rec.Code, rec.Body.String())
		}
		var res metrics.Result
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res.Step != 10 || len(res.Points) != 360 {
			t.Fatalf("%s: step %d, %d points", target, res.Step, len(res.Points))
		}
		found := false
		for _, p := range res.Points {
			if v, ok := p.Avg[field]; ok {
				found = true
				if v != want[target] {
					t.Fatalf("%s %s = %v, want %v", target, field, v, want[target])
				}
			}
		}
		if !found {
			t.Fatalf("%s: no %s value in %s", target, field, rec.Body.String())
		}
	}
}

func TestMetricsBadRange400(t *testing.T) {
	s, _ := metricsServer(t, &fake{})
	for _, p := range []string{metricsPath("host", "decade"), "/api/metrics?target=host"} {
		rec := s.do("GET", p, "")
		if rec.Code != 400 || errText(t, rec) != "Invalid range: use hour, day, week, month or year" {
			t.Fatal(p, rec.Code, rec.Body.String())
		}
	}
}

func TestMetricsUnknownTarget404(t *testing.T) {
	s, _ := metricsServer(t, &fake{})
	for _, target := range []string{"nope", "nope/container/abc", "orbstack/container", ""} {
		rec := s.do("GET", metricsPath(target, "hour"), "")
		if rec.Code != 404 || errText(t, rec) != "Metrics series not found" {
			t.Fatalf("%q: %d %s", target, rec.Code, rec.Body.String())
		}
	}
}

func TestRemoveForgetsMetrics(t *testing.T) {
	s, ms := metricsServer(t, &fake{})
	if rec := s.do("DELETE", "/api/workloads/"+metricsID, ""); rec.Code != 204 {
		t.Fatal(rec.Code)
	}
	if _, ok := ms.Query(metricsID, metrics.RangeHour, time.Now()); ok {
		t.Fatal("series survived removal")
	}
	if _, ok := ms.Query("host", metrics.RangeHour, time.Now()); !ok {
		t.Fatal("host series lost")
	}
}

func TestFailedRemoveKeepsMetrics(t *testing.T) {
	s, ms := metricsServer(t, &fake{err: errors.New("x")})
	if rec := s.do("DELETE", "/api/workloads/"+metricsID, ""); rec.Code == 204 {
		t.Fatal(rec.Code)
	}
	if _, ok := ms.Query(metricsID, metrics.RangeHour, time.Now()); !ok {
		t.Fatal("series dropped despite failed removal")
	}
}

func TestMetricsKnownTargetWithoutSamplesIsEmpty200(t *testing.T) {
	s := newTestServerOpts(t, engine.NewRegistry(&fake{}), nil)
	for _, target := range []string{"host", "orbstack/container/fresh"} {
		rec := s.do("GET", metricsPath(target, "day"), "")
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", target, rec.Code, rec.Body.String())
		}
		var res metrics.Result
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res.Step != 60 || len(res.Points) != 1440 {
			t.Fatalf("%s: step %d, %d points", target, res.Step, len(res.Points))
		}
		for _, p := range res.Points {
			if p.Avg != nil || p.Max != nil {
				t.Fatalf("%s: expected gaps", target)
			}
		}
	}
}
