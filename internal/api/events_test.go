package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hundajejlols/macharbor/internal/engine"
	"github.com/hundajejlols/macharbor/internal/hoststats"
)

type fakeHost struct {
	err   error
	calls atomic.Int32
}

func (f *fakeHost) Sample(context.Context) (hoststats.Snapshot, error) {
	f.calls.Add(1)
	if f.err != nil {
		return hoststats.Snapshot{}, f.err
	}
	return hoststats.Snapshot{CPUPercent: 12.5, MemTotal: 100, MemUsed: 40, Hostname: "mac"}, nil
}

type countStatusProv struct {
	fake
	statusCalls atomic.Int32
}

func (c *countStatusProv) Status(ctx context.Context) engine.EngineStatus {
	c.statusCalls.Add(1)
	return c.fake.Status(ctx)
}

func TestWorkloadsPayloadStatusOncePerProvider(t *testing.T) {
	p := &countStatusProv{fake: fake{avail: true}}
	if _, err := WorkloadsPayload(context.Background(), engine.NewRegistry(p)); err != nil {
		t.Fatal(err)
	}
	if n := p.statusCalls.Load(); n != 1 {
		t.Fatalf("Status called %d times", n)
	}
}

func TestWorkloadsPayloadPortsNeverNull(t *testing.T) {
	p := &fake{avail: true, ws: []engine.Workload{{ID: "orbstack/container/a", Name: "a"}}}
	rec := newTestServer(t, engine.NewRegistry(p)).do("GET", "/api/workloads", "")
	if !strings.Contains(rec.Body.String(), `"ports":[]`) {
		t.Fatalf("body %s", rec.Body.String())
	}
}

func TestHostEndpoint(t *testing.T) {
	s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.Host = &fakeHost{} })
	rec := s.do("GET", "/api/host", "")
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["cpuPercent"] != 12.5 || m["hostname"] != "mac" || m["memTotal"] != float64(100) {
		t.Fatalf("%v", m)
	}
}

func TestHostEndpointError(t *testing.T) {
	s := newTestServerOpts(t, engine.NewRegistry(&fake{}), func(o *Options) { o.Host = &fakeHost{err: context.DeadlineExceeded} })
	if rec := s.do("GET", "/api/host", ""); rec.Code != 500 {
		t.Fatal(rec.Code)
	}
}

func TestEventsRequiresAuth(t *testing.T) {
	s := newAuthServer(t, engine.NewRegistry(&fake{}))
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/events", nil))
	if rec.Code != 401 {
		t.Fatal(rec.Code)
	}
}

func openStream(t *testing.T, s *tsrv, ctx context.Context) (*bufio.Scanner, func()) {
	t.Helper()
	ts := httptest.NewServer(s.h)
	req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/api/events", nil)
	req.AddCookie(s.cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		ts.Close()
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" ||
		resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("%d %v", resp.StatusCode, resp.Header)
	}
	return bufio.NewScanner(resp.Body), func() { resp.Body.Close(); ts.Close() }
}

func TestEventsStreamsHost(t *testing.T) {
	host := &fakeHost{}
	s := newTestServerOpts(t, engine.NewRegistry(&fake{avail: true}), func(o *Options) {
		o.Host = host
		o.HostInterval = 10 * time.Millisecond
		o.WorkloadsInterval = 10 * time.Millisecond
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc, closeFn := openStream(t, s, ctx)
	defer closeFn()

	seen := map[string]int{}
	var hostData string
	deadline := time.After(2 * time.Second)
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		for sc.Scan() {
			select {
			case lines <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	var last string
loop:
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				break loop
			}
			if strings.HasPrefix(l, "event: ") {
				last = strings.TrimPrefix(l, "event: ")
				seen[last]++
			}
			if strings.HasPrefix(l, "data: ") && last == "host" && hostData == "" {
				hostData = strings.TrimPrefix(l, "data: ")
			}
			if seen["host"] >= 2 && seen["workloads"] >= 2 {
				break loop
			}
		case <-deadline:
			t.Fatalf("timeout, seen %v", seen)
		}
	}
	if !strings.Contains(hostData, `"cpuPercent":12.5`) {
		t.Fatalf("host data %q", hostData)
	}
}

func TestEventsErrorKeepsStreamOpen(t *testing.T) {
	s := newTestServerOpts(t, engine.NewRegistry(&fake{avail: true}), func(o *Options) {
		o.Host = &fakeHost{err: context.DeadlineExceeded}
		o.HostInterval = 10 * time.Millisecond
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc, closeFn := openStream(t, s, ctx)
	defer closeFn()
	errs, deadline := 0, time.After(2*time.Second)
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		for sc.Scan() {
			select {
			case lines <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	for errs < 2 {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatal("stream closed")
			}
			if l == "event: error" {
				errs++
			}
		case <-deadline:
			t.Fatal("timeout")
		}
	}
}

func TestEventsHandlerReturnsOnDisconnect(t *testing.T) {
	s := newTestServerOpts(t, engine.NewRegistry(&fake{avail: true}), func(o *Options) {
		o.Host = &fakeHost{}
		o.HostInterval = 10 * time.Millisecond
	})
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", "/api/events", nil).WithContext(ctx)
	req.AddCookie(s.cookie)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { s.h.ServeHTTP(rec, req); close(done) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not return")
	}
	if !strings.Contains(rec.Body.String(), "event: host") {
		t.Fatal(rec.Body.String())
	}
}

// blockingProv's List blocks until its context ends.
type blockingProv struct{ fake }

func (b *blockingProv) List(ctx context.Context) ([]engine.Workload, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestEventsSlowWorkloadsDoNotBlockHost(t *testing.T) {
	s := newTestServerOpts(t, engine.NewRegistry(&blockingProv{fake{avail: true}}), func(o *Options) {
		o.Host = &fakeHost{}
		o.HostInterval = 10 * time.Millisecond
		o.WorkloadsInterval = 10 * time.Millisecond
		o.WorkloadsTimeout = 300 * time.Millisecond
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc, closeFn := openStream(t, s, ctx)
	defer closeFn()
	lines := make(chan string, 256)
	go func() {
		defer close(lines)
		for sc.Scan() {
			select {
			case lines <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	hosts, sawWorkloads := 0, false
	var last string
	deadline := time.After(3 * time.Second)
	for !sawWorkloads {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatal("closed")
			}
			if strings.HasPrefix(l, "event: ") {
				last = strings.TrimPrefix(l, "event: ")
				if last == "host" {
					hosts++
				}
			}
			if strings.HasPrefix(l, "data: ") && last == "workloads" {
				sawWorkloads = true
				if !strings.Contains(l, "Could not fetch the list") {
					t.Fatalf("payload %s", l)
				}
			}
		case <-deadline:
			t.Fatalf("timeout; hosts=%d", hosts)
		}
	}
	if hosts < 5 {
		t.Fatalf("host events blocked by slow workloads: %d", hosts)
	}
}

func TestEventsEndOnLogout(t *testing.T) {
	s := newTestServerOpts(t, engine.NewRegistry(&fake{avail: true}), func(o *Options) {
		o.Host = &fakeHost{}
		o.HostInterval = 10 * time.Millisecond
		o.SessionCheck = 20 * time.Millisecond
	})
	req := httptest.NewRequest("GET", "/api/events", nil)
	req.AddCookie(s.cookie)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { s.h.ServeHTTP(rec, req); close(done) }()
	time.Sleep(100 * time.Millisecond) // several session checks pass
	select {
	case <-done:
		t.Fatalf("stream ended before logout: %d", rec.Code)
	default:
	}
	if r := s.do("POST", "/api/logout", ""); r.Code != 204 {
		t.Fatal(r.Code)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("event stream still open after logout")
	}
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "event: host") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// slowList answers its first List only after release, with what there was when
// it was asked.
type slowList struct {
	fake
	asked, release chan struct{}
	gone           atomic.Bool
	first          atomic.Bool
}

func (p *slowList) List(context.Context) ([]engine.Workload, error) {
	w := engine.Workload{ID: "orbstack/container/a", Engine: "orbstack", Kind: engine.KindContainer, Name: "a"}
	if p.gone.Load() {
		return nil, nil
	}
	if p.first.CompareAndSwap(false, true) {
		close(p.asked)
		<-p.release
	}
	return []engine.Workload{w}, nil
}

func (p *slowList) Remove(context.Context, string) error { p.gone.Store(true); return nil }

// A list that was being read during a change is older than the change: it would
// bring a deleted app back.
func TestEventsDropAListOlderThanAChange(t *testing.T) {
	p := &slowList{fake: fake{avail: true}, asked: make(chan struct{}), release: make(chan struct{})}
	s := newTestServerOpts(t, engine.NewRegistry(p), func(o *Options) { o.Host = &fakeHost{} })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sc, closeFn := openStream(t, s, ctx)
	defer closeFn()
	<-p.asked
	if rec := s.do("DELETE", "/api/workloads/orbstack/container/a", ""); rec.Code >= 300 {
		t.Fatal(rec.Code, rec.Body)
	}
	close(p.release)
	for event := ""; sc.Scan(); {
		if name, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
			event = name
		} else if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok && event == "workloads" {
			if strings.Contains(data, `"name":"a"`) {
				t.Fatalf("the deleted app came back: %s", data)
			}
			return
		}
	}
	t.Fatal("no list")
}
