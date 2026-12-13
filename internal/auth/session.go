package auth

import (
	"crypto/rand"
	"encoding/base64"
	"sync"
	"time"
)

const (
	// SessionTTL is the sliding session lifetime since last use.
	SessionTTL = 12 * time.Hour
	// MaxFailures is the number of failed logins per IP per window.
	MaxFailures = 5
	// LimitWindow is the failed-login counting window.
	LimitWindow = 15 * time.Minute
)

// RandomToken returns 32 random bytes, base64url-encoded without padding.
func RandomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("auth: crypto/rand failed: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Session is an authenticated browser session.
type Session struct {
	Username string
	CSRF     string
	lastUsed time.Time
}

// Sessions is an in-memory session store (restart invalidates all sessions).
type Sessions struct {
	now func() time.Time
	mu  sync.Mutex
	m   map[string]*Session
}

// NewSessions creates a store using the given clock.
func NewSessions(now func() time.Time) *Sessions {
	return &Sessions{now: now, m: map[string]*Session{}}
}

func (s *Sessions) pruneLocked(now time.Time) {
	for k, v := range s.m {
		if now.Sub(v.lastUsed) > SessionTTL {
			delete(s.m, k)
		}
	}
}

// New creates a session and returns its (independent) token and CSRF token.
func (s *Sessions) New(user string) (token, csrf string) {
	token, csrf = RandomToken(), RandomToken()
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.pruneLocked(now)
	s.m[token] = &Session{Username: user, CSRF: csrf, lastUsed: now}
	return token, csrf
}

// Get returns the session and refreshes its expiry; expired sessions are removed.
func (s *Sessions) Get(token string) (Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[token]
	if !ok {
		return Session{}, false
	}
	now := s.now()
	if now.Sub(v.lastUsed) > SessionTTL {
		delete(s.m, token)
		return Session{}, false
	}
	v.lastUsed = now
	return *v, true
}

// Valid reports whether the session exists and has not expired, without
// refreshing it. Long-lived connections use it for their periodic checks so
// that keeping a page open does not keep a session alive forever.
func (s *Sessions) Valid(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[token]
	if !ok {
		return false
	}
	if s.now().Sub(v.lastUsed) > SessionTTL {
		delete(s.m, token)
		return false
	}
	return true
}

// Delete removes a session.
func (s *Sessions) Delete(token string) {
	s.mu.Lock()
	delete(s.m, token)
	s.mu.Unlock()
}

// Len returns the number of stored sessions (including not yet pruned ones).
func (s *Sessions) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}

type failure struct {
	count    int // counted failures
	inflight int // reserved attempts not yet resolved
	start    time.Time
}

// Limiter blocks a key (client IP) once failures plus in-flight attempts reach
// MaxFailures within LimitWindow; the block lasts until the window (started by
// the first failure) ends.
type Limiter struct {
	now func() time.Time
	mu  sync.Mutex
	m   map[string]*failure
}

// NewLimiter creates a limiter using the given clock.
func NewLimiter(now func() time.Time) *Limiter {
	return &Limiter{now: now, m: map[string]*failure{}}
}

func (l *Limiter) pruneLocked(now time.Time) {
	for k, v := range l.m {
		if now.Sub(v.start) < LimitWindow {
			continue
		}
		if v.inflight == 0 {
			delete(l.m, k)
		} else {
			v.count, v.start = 0, now
		}
	}
}

// Reserve atomically counts an attempt as in flight before the (slow)
// password check. It refuses (ok=false) once failures+in-flight >= MaxFailures.
// The returned release must be called exactly once: success=false turns the
// attempt into a counted failure; success=true drops it and resets the key's
// failures.
func (l *Limiter) Reserve(key string) (release func(success bool), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.pruneLocked(now)
	f, exists := l.m[key]
	if !exists {
		f = &failure{start: now}
		l.m[key] = f
	}
	if f.count+f.inflight >= MaxFailures {
		return nil, false
	}
	f.inflight++
	var once sync.Once
	return func(success bool) {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			f.inflight--
			if success {
				f.count = 0
			} else {
				if f.count == 0 {
					f.start = l.now()
				}
				f.count++
			}
			if f.inflight == 0 && f.count == 0 && l.m[key] == f {
				delete(l.m, key)
			}
		})
	}, true
}

// Len returns the number of tracked IPs.
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.m)
}
