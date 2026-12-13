package auth

import (
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func newClock() *clock               { return &clock{time.Unix(1_700_000_000, 0)} }

func TestSessionsLifecycle(t *testing.T) {
	c := newClock()
	s := NewSessions(c.now)
	tok, csrf := s.New("admin")
	if len(tok) < 43 || len(csrf) < 43 || tok == csrf {
		t.Fatal(tok, csrf)
	}
	sess, ok := s.Get(tok)
	if !ok || sess.Username != "admin" || sess.CSRF != csrf {
		t.Fatal(sess, ok)
	}
	if _, ok := s.Get("nope"); ok {
		t.Fatal("unknown token accepted")
	}
	s.Delete(tok)
	if _, ok := s.Get(tok); ok {
		t.Fatal("deleted session accepted")
	}
}

func TestSessionsSlidingExpiry(t *testing.T) {
	c := newClock()
	s := NewSessions(c.now)
	tok, _ := s.New("admin")
	c.add(11 * time.Hour)
	if _, ok := s.Get(tok); !ok {
		t.Fatal("should be alive at 11h")
	}
	c.add(11 * time.Hour) // 22h total, 11h since use
	if _, ok := s.Get(tok); !ok {
		t.Fatal("use must refresh expiry")
	}
	c.add(13 * time.Hour)
	if _, ok := s.Get(tok); ok {
		t.Fatal("should be expired")
	}
}

func TestSessionsPruneExpired(t *testing.T) {
	c := newClock()
	s := NewSessions(c.now)
	for i := 0; i < 5; i++ {
		s.New("admin")
	}
	c.add(13 * time.Hour)
	s.New("admin")
	if n := s.Len(); n != 1 {
		t.Fatalf("len %d", n)
	}
}

func fail(l *Limiter, key string) bool {
	rel, ok := l.Reserve(key)
	if ok {
		rel(false)
	}
	return ok
}

func TestLimiter(t *testing.T) {
	c := newClock()
	l := NewLimiter(c.now)
	for i := 0; i < 5; i++ {
		if !fail(l, "1.1.1.1") {
			t.Fatalf("blocked early at %d", i)
		}
	}
	if _, ok := l.Reserve("1.1.1.1"); ok {
		t.Fatal("should be blocked")
	}
	if _, ok := l.Reserve("2.2.2.2"); !ok {
		t.Fatal("other IP must be unaffected")
	}
	c.add(14 * time.Minute)
	if _, ok := l.Reserve("1.1.1.1"); ok {
		t.Fatal("still blocked within window")
	}
	c.add(2 * time.Minute)
	rel, ok := l.Reserve("1.1.1.1")
	if !ok {
		t.Fatal("should unblock after window")
	}
	rel(true)
	if n := l.Len(); n != 1 { // only 2.2.2.2 (never released) remains
		t.Fatalf("expired entries not pruned: %d", n)
	}
}

func TestLimiterInflightCounts(t *testing.T) {
	l := NewLimiter(newClock().now)
	var rels []func(bool)
	for i := 0; i < 5; i++ {
		rel, ok := l.Reserve("a")
		if !ok {
			t.Fatal(i)
		}
		rels = append(rels, rel)
	}
	if _, ok := l.Reserve("a"); ok {
		t.Fatal("in-flight attempts must count")
	}
	for _, r := range rels {
		r(false)
		r(false) // double release is a no-op
	}
	if _, ok := l.Reserve("a"); ok {
		t.Fatal("5 failures must block")
	}
}

func TestLimiterSuccessResets(t *testing.T) {
	l := NewLimiter(newClock().now)
	fail(l, "a")
	fail(l, "b")
	rel, _ := l.Reserve("a")
	rel(true)
	if l.Len() != 1 {
		t.Fatal(l.Len())
	}
}

func TestSessionsValidDoesNotRefresh(t *testing.T) {
	c := newClock()
	s := NewSessions(c.now)
	tok, _ := s.New("admin")
	c.add(11 * time.Hour)
	if !s.Valid(tok) {
		t.Fatal("should be valid at 11h")
	}
	c.add(2 * time.Hour) // 13h since the last real use
	if s.Valid(tok) {
		t.Fatal("Valid must not extend the session")
	}
	if _, ok := s.Get(tok); ok {
		t.Fatal("expired session accepted")
	}
	if s.Valid("nope") {
		t.Fatal("unknown token valid")
	}
}
