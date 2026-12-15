package update

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

var baseNow = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// fakeGitHub answers the latest-release endpoint with code and body.
type fakeGitHub struct {
	srv      *httptest.Server
	requests atomic.Int32
	mu       sync.Mutex
	code     int
	body     string
	header   http.Header
}

func newFakeGitHub(t *testing.T, code int, body string) *fakeGitHub {
	t.Helper()
	g := &fakeGitHub{code: code, body: body}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.requests.Add(1)
		g.mu.Lock()
		g.header = r.Header.Clone()
		code, body := g.code, g.body
		g.mu.Unlock()
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func releaseJSON(tag, notes, url string, prerelease bool) string {
	b, _ := json.Marshal(map[string]any{
		"tag_name": tag, "body": notes, "html_url": url,
		"draft": false, "prerelease": prerelease,
	})
	return string(b)
}

const pageURL = "https://github.com/hundajejlols/macharbor/releases/tag/v0.1.5"

// clock records every wait Run asks for. The first fire waits end at once;
// later ones never end, so Run parks there until the test cancels it.
type clock struct {
	mu     sync.Mutex
	waits  []time.Duration
	fire   int
	waited chan struct{}
}

func (c *clock) after(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	c.waits = append(c.waits, d)
	n := len(c.waits)
	c.mu.Unlock()
	c.waited <- struct{}{}
	if n <= c.fire {
		ch := make(chan time.Time, 1)
		ch <- baseNow
		return ch
	}
	return nil
}

func (c *clock) recorded() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.waits...)
}

func newChecker(t *testing.T, g *fakeGitHub, current string) *Checker {
	t.Helper()
	c := &Checker{
		Current: current,
		Method:  "self",
		Path:    filepath.Join(t.TempDir(), "update-check.json"),
		Now:     func() time.Time { return baseNow },
	}
	if g != nil {
		c.Endpoint = g.srv.URL
	}
	return c
}

// runUntilParked runs c until it waits for the (fire+1)th time, then returns
// the clock and a stop function that cancels Run and waits for it to return.
func runUntilParked(t *testing.T, c *Checker, fire int) (*clock, func()) {
	t.Helper()
	clk := &clock{fire: fire, waited: make(chan struct{}, 100)}
	c.After = clk.after
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	for i := 0; i <= fire; i++ {
		select {
		case <-clk.waited:
		case <-time.After(5 * time.Second):
			t.Fatalf("Run did not reach wait %d", i+1)
		}
	}
	stop := func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Run did not return after cancel")
		}
	}
	t.Cleanup(stop)
	return clk, stop
}

func writeState(t *testing.T, path string, checkedAt time.Time, latest string) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"checkedAt": checkedAt, "latest": latest, "notes": "saved notes", "url": pageURL})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readState(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestRunChecksWhenNoFile(t *testing.T) {
	g := newFakeGitHub(t, 200, releaseJSON("v0.1.5", "Fixes.", pageURL, false))
	c := newChecker(t, g, "v0.1.4")
	clk, _ := runUntilParked(t, c, 1)
	if n := g.requests.Load(); n != 1 {
		t.Fatalf("requests = %d, want 1", n)
	}
	w := clk.recorded()
	if w[0] != 30*time.Second || w[1] != 24*time.Hour {
		t.Errorf("waits = %v, want [30s 24h]", w)
	}
	fi, err := os.Stat(c.Path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %v, want 0600", fi.Mode().Perm())
	}
	s := c.Status()
	if !s.Enabled || !s.Available || s.Latest != "v0.1.5" || s.Notes != "Fixes." || s.URL != pageURL || s.Current != "v0.1.4" || s.Method != "self" {
		t.Errorf("Status = %+v", s)
	}
	if !s.CheckedAt.Equal(baseNow) {
		t.Errorf("CheckedAt = %v, want %v", s.CheckedAt, baseNow)
	}
}

func TestRunReusesFreshFile(t *testing.T) {
	g := newFakeGitHub(t, 200, releaseJSON("v0.1.6", "", pageURL, false))
	c := newChecker(t, g, "v0.1.4")
	writeState(t, c.Path, baseNow.Add(-time.Hour), "v0.1.5")
	clk, _ := runUntilParked(t, c, 0)
	if n := g.requests.Load(); n != 0 {
		t.Fatalf("requests = %d, want 0", n)
	}
	if w := clk.recorded(); w[0] != 23*time.Hour {
		t.Errorf("first wait = %v, want 23h", w[0])
	}
	if s := c.Status(); !s.Available || s.Latest != "v0.1.5" || s.Notes != "saved notes" {
		t.Errorf("Status = %+v", s)
	}
}

func TestFutureCheckedAtIsStale(t *testing.T) {
	g := newFakeGitHub(t, 200, releaseJSON("v0.1.5", "", pageURL, false))
	c := newChecker(t, g, "v0.1.4")
	writeState(t, c.Path, baseNow.Add(48*time.Hour), "v0.1.5")
	clk, _ := runUntilParked(t, c, 1)
	if w := clk.recorded(); w[0] != 30*time.Second {
		t.Errorf("first wait = %v, want 30s", w[0])
	}
	if n := g.requests.Load(); n != 1 {
		t.Fatalf("requests = %d, want 1", n)
	}
}

func TestCorruptFileIsStale(t *testing.T) {
	g := newFakeGitHub(t, 200, releaseJSON("v0.1.5", "", pageURL, false))
	c := newChecker(t, g, "v0.1.4")
	if err := os.WriteFile(c.Path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	runUntilParked(t, c, 1)
	if n := g.requests.Load(); n != 1 {
		t.Fatalf("requests = %d, want 1", n)
	}
	if s := c.Status(); s.Latest != "v0.1.5" {
		t.Errorf("Status = %+v", s)
	}
}

func TestCheckFailureKeepsLastResult(t *testing.T) {
	g := newFakeGitHub(t, 403, `{"message":"rate limited"}`)
	c := newChecker(t, g, "v0.1.4")
	writeState(t, c.Path, baseNow.Add(-48*time.Hour), "v0.1.5")
	runUntilParked(t, c, 1)
	if n := g.requests.Load(); n != 1 {
		t.Fatalf("requests = %d, want 1", n)
	}
	if s := c.Status(); !s.Available || s.Latest != "v0.1.5" {
		t.Errorf("Status = %+v, want the saved v0.1.5", s)
	}
	st := readState(t, c.Path)
	if st["latest"] != "v0.1.5" {
		t.Errorf("saved latest = %v", st["latest"])
	}
	if got, _ := time.Parse(time.RFC3339, st["checkedAt"].(string)); !got.Equal(baseNow) {
		t.Errorf("saved checkedAt = %v, want %v", st["checkedAt"], baseNow)
	}
}

func TestFailedCheckWaitsFullInterval(t *testing.T) {
	g := newFakeGitHub(t, 500, "oops")
	c := newChecker(t, g, "v0.1.4")
	clk, _ := runUntilParked(t, c, 1)
	if w := clk.recorded(); w[1] != 24*time.Hour {
		t.Errorf("wait after a failure = %v, want 24h", w[1])
	}
}

func TestCheckIgnoresPrerelease(t *testing.T) {
	for _, body := range []string{
		releaseJSON("v0.1.5", "", pageURL, true),
		releaseJSON("v0.1.5-rc.1", "", pageURL, false),
	} {
		g := newFakeGitHub(t, 200, body)
		c := newChecker(t, g, "v0.1.4")
		_, stop := runUntilParked(t, c, 1)
		stop()
		if s := c.Status(); s.Available || s.Latest != "" {
			t.Errorf("%s: Status = %+v, want nothing available", body, s)
		}
	}
}

func TestRejectsForeignURL(t *testing.T) {
	for _, u := range []string{"https://example.com/x", "javascript:alert(1)"} {
		g := newFakeGitHub(t, 200, releaseJSON("v0.1.5", "", u, false))
		c := newChecker(t, g, "v0.1.4")
		_, stop := runUntilParked(t, c, 1)
		stop()
		if s := c.Status(); !s.Available || s.URL != "" {
			t.Errorf("%s: Status = %+v, want available with no URL", u, s)
		}
	}
}

func TestNotesTruncated(t *testing.T) {
	notes := strings.Repeat("\u00e9\u2713\U0001F680 ", 4000) // 10 bytes each: 2+3+4+1
	g := newFakeGitHub(t, 200, releaseJSON("v0.1.5", notes, pageURL, false))
	c := newChecker(t, g, "v0.1.4")
	runUntilParked(t, c, 1)
	s := c.Status()
	if len(s.Notes) > 20004 || !utf8.ValidString(s.Notes) || !strings.HasSuffix(s.Notes, "\n…") {
		t.Errorf("notes: %d bytes, valid UTF-8 %v, suffix %q", len(s.Notes), utf8.ValidString(s.Notes), s.Notes[len(s.Notes)-4:])
	}
}

func TestSendsHeaders(t *testing.T) {
	g := newFakeGitHub(t, 200, releaseJSON("v0.1.5", "", pageURL, false))
	c := newChecker(t, g, "v0.1.4")
	runUntilParked(t, c, 1)
	g.mu.Lock()
	h := g.header
	g.mu.Unlock()
	if h.Get("User-Agent") != "MacHarbor/v0.1.4" || h.Get("Accept") != "application/vnd.github+json" || h.Get("Authorization") != "" {
		t.Errorf("headers = %v", h)
	}
}

func TestStatusNotNewer(t *testing.T) {
	g := newFakeGitHub(t, 200, releaseJSON("v0.1.4", "", pageURL, false))
	c := newChecker(t, g, "v0.1.4")
	runUntilParked(t, c, 1)
	if s := c.Status(); s.Available || s.Latest != "" || s.Notes != "" {
		t.Errorf("Status = %+v", s)
	}
}

func TestRunStopsOnCancel(t *testing.T) {
	c := newChecker(t, nil, "v0.1.4")
	_, stop := runUntilParked(t, c, 0)
	stop()
}

func TestJunkAnswerKeepsLastResult(t *testing.T) {
	for _, body := range []string{
		`{}`, `null`, `{"message":"x"}`,
		releaseJSON("latest", "", pageURL, false),
		releaseJSON("v0.1.6", "", pageURL, true),
		`{"tag_name":"v0.1.6","draft":true}`,
	} {
		g := newFakeGitHub(t, 200, body)
		c := newChecker(t, g, "v0.1.4")
		writeState(t, c.Path, baseNow.Add(-48*time.Hour), "v0.1.5")
		_, stop := runUntilParked(t, c, 1)
		stop()
		if s := c.Status(); !s.Available || s.Latest != "v0.1.5" {
			t.Errorf("%s: Status = %+v, want the saved v0.1.5", body, s)
		}
		if st := readState(t, c.Path); st["latest"] != "v0.1.5" {
			t.Errorf("%s: saved latest = %v, want v0.1.5", body, st["latest"])
		}
	}
}

func TestRunSkipsNonReleaseVersion(t *testing.T) {
	for _, cur := range []string{"dev", "v0.1.3-4-g1fa1505", "v0.1.3-dirty", ""} {
		g := newFakeGitHub(t, 200, releaseJSON("v0.1.5", "", pageURL, false))
		c := newChecker(t, g, cur)
		clk := &clock{waited: make(chan struct{}, 100)}
		c.After = clk.after
		done := make(chan struct{})
		go func() { c.Run(context.Background()); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%q: Run did not return for a non-release version", cur)
		}
		if n := g.requests.Load(); n != 0 || len(clk.recorded()) != 0 {
			t.Errorf("%q: requests %d, waits %v; want none", cur, n, clk.recorded())
		}
		if s := c.Status(); !s.Enabled || s.Available {
			t.Errorf("%q: Status = %+v", cur, s)
		}
	}
}
