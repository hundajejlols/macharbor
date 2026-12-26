// Package restart restarts the Mac once and tells what came back by itself.
package restart

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/hundajejlols/macharbor/internal/auth"
	"github.com/hundajejlols/macharbor/internal/engine"
)

// States of a test.
const (
	Asked = "asked" // the Mac has not restarted yet
	Back  = "back"
)

// States of what is checked after the restart.
const (
	Running  = "running"
	Worked   = "worked" // it is not a program that runs
	Starting = "starting"
	Failed   = "failed" // it should run and does not
	Off      = "off"    // nobody asked for it
)

const (
	keep = time.Hour       // how long a result is shown
	late = 2 * time.Minute // a request that nobody carried out by then is dropped
	// An encrypted disk waits for its owner before MacHarbor is back.
	locked = 24 * time.Hour
)

// Item is a thing that should come back.
type Item struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Why   string `json:"why,omitempty"`
}

// View is what the page shows.
type View struct {
	State   string `json:"state"`
	Error   string `json:"error,omitempty"`
	Seconds int    `json:"seconds"` // until MacHarbor was back
	Items   []Item `json:"items"`
	Done    bool   `json:"done"` // nothing is starting any more
	// Unlock is the command that unlocks the encrypted disk after the restart.
	Unlock string `json:"unlock,omitempty"`
	Local  bool   `json:"local"` // it was asked for on the Mac itself
}

// Options configure a Tester. All functions are required.
type Options struct {
	Path    string // file that outlives the restart
	Boot    string // another text after each start of the Mac
	Managed bool   // launchd runs this server, so it comes back
	Now     func() time.Time
	Busy    func() string // why the Mac must not restart now, or ""
	Unlock  func() string // see View
	Restart func(ctx context.Context) error
	Check   func(ctx context.Context) []Item
	// OpenBrowser shows the result on the Mac itself, when it was asked there.
	OpenBrowser func(ctx context.Context, token string)
	// Stalled repairs what a restart that an open app stopped has left.
	Stalled func(ctx context.Context)

	Poll, Limit, Delay, Stall time.Duration // defaults: 2 s, 3 min, 3 s, 3 min
}

// test is the file.
type test struct {
	Token string    `json:"token"`
	Boot  string    `json:"boot"`
	Asked time.Time `json:"asked"`
	Sent  bool      `json:"sent"` // macOS was told to restart
	Back  time.Time `json:"back,omitzero"`
	View  View      `json:"view"`
}

func (t *test) expired(now time.Time) bool {
	switch {
	case !t.Back.IsZero():
		return now.Sub(t.Back) > keep
	case t.Sent && t.View.Error == "":
		return now.Sub(t.Asked) > locked
	}
	return now.Sub(t.Asked) > keep
}

// Tester runs the test.
type Tester struct {
	opts   Options
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu   sync.Mutex
	test *test
}

// New returns a Tester; Start goes on with an earlier test.
func New(opts Options) *Tester {
	for _, d := range []struct {
		value *time.Duration
		def   time.Duration
	}{{&opts.Poll, 2 * time.Second}, {&opts.Limit, 3 * time.Minute}, {&opts.Delay, 3 * time.Second}, {&opts.Stall, 3 * time.Minute}} {
		if *d.value <= 0 {
			*d.value = d.def
		}
	}
	r := &Tester{opts: opts}
	r.ctx, r.cancel = context.WithCancel(context.Background())
	return r
}

// Start reads what an earlier server has stored: it restarts the Mac when that
// is still to do, or looks at what came back.
func (r *Tester) Start() {
	raw, err := os.ReadFile(r.opts.Path)
	if err != nil {
		return
	}
	var t test
	if err := json.Unmarshal(raw, &t); err != nil {
		slog.Warn("restart test", "err", err)
		return
	}
	now := r.opts.Now()
	age := now.Sub(t.Asked)
	if t.expired(now) {
		_ = os.Remove(r.opts.Path)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.test = &t
	switch {
	case t.View.Done, t.View.Error != "" && (!t.Sent || t.Boot == r.opts.Boot):
	case t.Boot != r.opts.Boot: // also when an app has only delayed it
		if t.View.State != Back {
			t.Back = now
			t.View.State, t.View.Error, t.View.Seconds = Back, "", max(0, int(age.Seconds()))
			if err := r.saveLocked(); err != nil {
				slog.Warn("restart test", "err", err)
			}
			if t.View.Local {
				r.wg.Go(func() { r.opts.OpenBrowser(r.ctx, t.Token) })
			}
		}
		r.wg.Go(func() { r.check(&t) })
	case t.Sent:
		r.wg.Go(func() { r.watch(&t) })
	case !r.opts.Managed:
		r.failLocked("MacHarbor could not start in the background, so the Mac was not restarted.")
	case age > late, age < 0:
		r.failLocked("The Mac was not restarted in time. Try again.")
	default:
		r.sendLocked()
	}
}

// Ask restarts the Mac in a moment. The token opens the result without a login:
// the restart ends all sessions.
func (r *Tester) Ask(local bool) (token string, err error) {
	if !r.opts.Managed {
		return "", engine.Conflict("MacHarbor does not start by itself on this Mac, so it would not come back.")
	}
	return r.ask(local, true)
}

// Send restarts the Mac as prepared.
func (r *Tester) Send() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.unsentLocked() {
		r.sendLocked()
	}
}

// Cancel drops what was prepared and not sent.
func (r *Tester) Cancel() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.unsentLocked() {
		return
	}
	r.test = nil
	if err := os.Remove(r.opts.Path); err != nil {
		slog.Warn("restart test", "err", err)
	}
}

func (r *Tester) unsentLocked() bool {
	return r.test != nil && !r.test.Sent && r.test.View.State == Asked && r.test.View.Error == ""
}

// Prepare stores the restart. Send carries it out, or the server that launchd
// starts next.
func (r *Tester) Prepare(local bool) (token string, err error) { return r.ask(local, false) }

func (r *Tester) ask(local, now bool) (string, error) {
	if why := r.opts.Busy(); why != "" {
		return "", engine.Conflict(why)
	}
	unlock := r.opts.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.test != nil && r.test.Sent && r.test.View.State == Asked && r.test.View.Error == "" {
		return "", engine.Conflict("The Mac is restarting already.")
	}
	r.test = &test{Token: rand.Text(), Boot: r.opts.Boot, Asked: r.opts.Now(), View: View{State: Asked, Unlock: unlock, Local: local}}
	if err := r.saveLocked(); err != nil {
		r.test = nil
		return "", err
	}
	token := r.test.Token
	if now {
		r.sendLocked()
	}
	return token, nil
}

// sendLocked notes the restart before it happens, so it cannot happen twice.
func (r *Tester) sendLocked() {
	r.test.Sent = true
	if err := r.saveLocked(); err != nil {
		r.failLocked("Could not save the test: " + err.Error())
		return
	}
	t := r.test
	r.wg.Go(func() {
		select {
		case <-time.After(r.opts.Delay): // the browser gets its answer first
		case <-r.ctx.Done():
			return
		}
		if why := r.opts.Busy(); why != "" { // something has started since
			r.fail(t, why)
			return
		}
		slog.Info("restarting the Mac for the test")
		if err := r.opts.Restart(r.ctx); err != nil {
			if r.ctx.Err() == nil {
				slog.Error("restart the Mac", "err", err)
				r.fail(t, "macOS did not restart: "+err.Error())
			}
			return
		}
		r.watch(t)
	})
}

// watch is still here after a while only when the Mac did not restart.
func (r *Tester) watch(t *test) {
	select {
	case <-time.After(r.opts.Stall):
	case <-r.ctx.Done():
		return
	}
	r.fail(t, "An open app stopped the restart. Close it on the Mac. If the Mac does not restart then, try again.")
	r.opts.Stalled(r.ctx)
}

func (r *Tester) fail(t *test, why string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.test == t {
		r.failLocked(why)
	}
}

func (r *Tester) failLocked(why string) {
	r.test.View.Error = why
	if err := r.saveLocked(); err != nil {
		slog.Warn("restart test", "err", err)
	}
}

func (r *Tester) saveLocked() error {
	raw, err := json.Marshal(r.test)
	if err != nil {
		return err
	}
	return auth.WriteFileAtomic(r.opts.Path, append(raw, '\n'))
}

// check looks until nothing is starting any more.
func (r *Tester) check(t *test) {
	end := time.Now().Add(r.opts.Limit)
	for {
		items := r.opts.Check(r.ctx)
		if r.ctx.Err() != nil {
			return
		}
		last, done := time.Now().After(end), true
		for i := range items {
			if items[i].State == Starting {
				if last {
					items[i].State = Failed
				} else {
					done = false
				}
			}
		}
		r.mu.Lock()
		if r.test != t { // the next test has started
			r.mu.Unlock()
			return
		}
		t.View.Items, t.View.Done = items, done
		if done {
			if err := r.saveLocked(); err != nil {
				slog.Warn("restart test", "err", err)
			}
		}
		r.mu.Unlock()
		if done {
			return
		}
		select {
		case <-time.After(r.opts.Poll):
		case <-r.ctx.Done():
			return
		}
	}
}

// Available tells whether MacHarbor would come back after a restart.
func (r *Tester) Available() bool { return r.opts.Managed }

// View returns the test with this token.
func (r *Tester) View(token string) (View, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.test == nil || subtle.ConstantTimeCompare([]byte(token), []byte(r.test.Token)) != 1 || r.test.expired(r.opts.Now()) {
		return View{}, false
	}
	return r.test.View, true
}

// Close ends the work of the Tester.
func (r *Tester) Close() {
	r.cancel()
	r.wg.Wait()
}
