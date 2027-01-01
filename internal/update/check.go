package update

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	defaultInterval   = 24 * time.Hour
	defaultStartDelay = 30 * time.Second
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

	// State and Error describe an update started in the panel, see Runner.
	State string `json:"state,omitempty"`
	Error string `json:"error,omitempty"`
}

// Checker asks GitHub for the latest release at most once per Interval, also
// across restarts (the last attempt is saved at Path). It only reads release
// information; it never downloads or installs anything.
type Checker struct {
	Current    string                               // running version
	Method     string                               // "self" or "brew", see InstallMethod
	Endpoint   string                               // default LatestReleaseURL
	Path       string                               // update-check.json; "" keeps nothing on disk
	Client     *http.Client                         // see FetchLatest
	Now        func() time.Time                     // default time.Now
	Interval   time.Duration                        // default 24h
	StartDelay time.Duration                        // default 30s
	After      func(time.Duration) <-chan time.Time // default time.After

	// Daily says whether Run may ask GitHub now; nil means yes. Check always does.
	Daily func() bool

	once  sync.Once // defaults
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

func (c *Checker) defaults() { c.once.Do(c.setDefaults) }

func (c *Checker) setDefaults() {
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
	if !IsReleaseVersion(c.Current) {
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
		if c.Daily == nil || c.Daily() {
			_ = c.checkOnce(ctx)
		}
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

// ErrLocalBuild means that this binary is not a release, so nothing can be
// newer than it.
var ErrLocalBuild = errors.New("update: this is a local build, not a release")

// Check asks GitHub now.
func (c *Checker) Check(ctx context.Context) error {
	if !IsReleaseVersion(c.Current) {
		return ErrLocalBuild
	}
	c.defaults()
	return c.checkOnce(ctx)
}

func (c *Checker) checkOnce(ctx context.Context) error {
	c.mu.Lock()
	st := c.state
	c.mu.Unlock()
	st.CheckedAt = c.Now()
	rel, err := FetchLatest(ctx, c.Client, c.Endpoint, c.Current)
	if err != nil {
		slog.Debug("update check failed", "err", err)
	} else {
		if rel.Notes == "" && rel.Tag == st.Latest {
			rel.Notes = st.Notes // known from before, see latestFromPage
		}
		st.Latest, st.Notes, st.URL = rel.Tag, rel.Notes, rel.URL
	}
	c.mu.Lock()
	c.state = st
	c.mu.Unlock()
	if err := c.save(st); err != nil {
		slog.Debug("could not save the update check", "err", err)
	}
	return err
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
