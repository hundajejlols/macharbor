package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// LatestReleaseURL is the GitHub API endpoint for the latest stable release.
const LatestReleaseURL = "https://api.github.com/repos/hundajejlols/macharbor/releases/latest"

// ReleasePagePrefix is the only prefix accepted for a release page link.
const ReleasePagePrefix = "https://github.com/hundajejlols/macharbor/releases/"

const (
	defaultInterval   = 24 * time.Hour
	defaultStartDelay = 30 * time.Second
	defaultTimeout    = 15 * time.Second
	maxResponse       = 1 << 20
	maxNotes          = 20000
)

// Status is what the panel shows about updates.
type Status struct {
	Enabled   bool      `json:"enabled"`
	Current   string    `json:"current"`
	Latest    string    `json:"latest,omitempty"`
	Available bool      `json:"available"`
	Notes     string    `json:"notes,omitempty"`
	URL       string    `json:"url,omitempty"`
	Method    string    `json:"method"` // "self" or "brew"
	CheckedAt time.Time `json:"checkedAt,omitzero"`
}

// Checker asks GitHub for the latest release at most once per Interval, also
// across restarts (the last attempt is saved at Path). It only reads release
// information; it never downloads or installs anything.
type Checker struct {
	Current    string                               // running version
	Method     string                               // "self" or "brew", see InstallMethod
	Endpoint   string                               // default LatestReleaseURL
	Path       string                               // update-check.json; "" keeps nothing on disk
	Client     *http.Client                         // default: a client with a 15 s timeout
	Now        func() time.Time                     // default time.Now
	Interval   time.Duration                        // default 24h
	StartDelay time.Duration                        // default 30s
	After      func(time.Duration) <-chan time.Time // default time.After

	mu    sync.Mutex
	state savedState
}

// savedState is the content of update-check.json. CheckedAt is the time of
// the last attempt, successful or not.
type savedState struct {
	CheckedAt time.Time `json:"checkedAt"`
	Latest    string    `json:"latest,omitempty"`
	Notes     string    `json:"notes,omitempty"`
	URL       string    `json:"url,omitempty"`
}

// Status returns the current update status. It is safe for concurrent use.
func (c *Checker) Status() Status {
	c.mu.Lock()
	st := c.state
	c.mu.Unlock()
	s := Status{Enabled: true, Current: c.Current, Method: c.Method, CheckedAt: st.CheckedAt}
	if Newer(c.Current, st.Latest) {
		s.Available = true
		s.Latest = st.Latest
		s.Notes = st.Notes
		s.URL = st.URL
	}
	return s
}

func (c *Checker) defaults() {
	if c.Endpoint == "" {
		c.Endpoint = LatestReleaseURL
	}
	if c.Client == nil {
		c.Client = &http.Client{Timeout: defaultTimeout}
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Interval <= 0 {
		c.Interval = defaultInterval
	}
	if c.StartDelay <= 0 {
		c.StartDelay = defaultStartDelay
	}
	if c.After == nil {
		c.After = time.After
	}
}

// Run checks shortly after start (or when the saved check is due) and then
// every Interval, until ctx is done. A build that is not a release ("dev",
// git describe versions) can never be offered an update, so Run returns at
// once without asking GitHub.
func (c *Checker) Run(ctx context.Context) {
	if !isReleaseVersion(c.Current) {
		return
	}
	c.defaults()
	wait := c.StartDelay
	if st, ok := c.load(); ok {
		c.mu.Lock()
		c.state = st
		c.mu.Unlock()
		now := c.Now()
		if !st.CheckedAt.After(now) {
			if age := now.Sub(st.CheckedAt); age < c.Interval {
				wait = c.Interval - age
			}
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.After(wait):
		}
		c.checkOnce(ctx)
		wait = c.Interval
	}
}

func (c *Checker) load() (savedState, bool) {
	var st savedState
	if c.Path == "" {
		return st, false
	}
	b, err := os.ReadFile(c.Path)
	if err != nil {
		return st, false
	}
	if err := json.Unmarshal(b, &st); err != nil || st.CheckedAt.IsZero() {
		return savedState{}, false
	}
	return st, true
}

func (c *Checker) checkOnce(ctx context.Context) {
	c.mu.Lock()
	st := c.state
	c.mu.Unlock()
	st.CheckedAt = c.Now()
	if rel, err := c.fetch(ctx); err != nil {
		slog.Debug("update check failed", "err", err)
	} else {
		st.Latest, st.Notes, st.URL = rel.Latest, rel.Notes, rel.URL
	}
	c.mu.Lock()
	c.state = st
	c.mu.Unlock()
	if err := c.save(st); err != nil {
		slog.Debug("could not save the update check", "err", err)
	}
}

type githubRelease struct {
	TagName    string `json:"tag_name"`
	Body       string `json:"body"`
	HTMLURL    string `json:"html_url"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

// fetch returns the latest stable release. The endpoint never returns
// drafts or pre-releases, so a draft, a pre-release, or a missing or
// non-vX.Y.Z tag means a bad answer: it is an error and the last good result
// is kept.
func (c *Checker) fetch(ctx context.Context) (savedState, error) {
	var out savedState
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Endpoint, nil)
	if err != nil {
		return out, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "MacHarbor/"+c.Current)
	resp, err := c.Client.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponse)).Decode(&rel); err != nil {
		return out, fmt.Errorf("reading the release: %w", err)
	}
	if rel.Draft || rel.Prerelease {
		return out, fmt.Errorf("the latest release %q is a draft or a pre-release", rel.TagName)
	}
	if v, ok := parseVersion(rel.TagName); !ok || len(v.pre) != 0 {
		return out, fmt.Errorf("the latest release has no stable version tag (%q)", rel.TagName)
	}
	out.Latest = rel.TagName
	out.Notes = truncateNotes(rel.Body)
	if strings.HasPrefix(rel.HTMLURL, ReleasePagePrefix) {
		out.URL = rel.HTMLURL
	}
	return out, nil
}

// truncateNotes cuts notes longer than maxNotes bytes at a UTF-8 boundary
// and marks the cut.
func truncateNotes(s string) string {
	if len(s) <= maxNotes {
		return s
	}
	cut := maxNotes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n…"
}

// save writes st atomically with mode 0600.
func (c *Checker) save(st savedState) error {
	if c.Path == "" {
		return nil
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(c.Path), ".update-check-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), c.Path)
}
