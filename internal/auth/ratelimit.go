package auth

import (
	"sync"
	"time"
)

// Limiter locks out repeated failed attempts. It tracks failures per
// (ip, account) and per ip, each in a sliding window.
type Limiter struct {
	mu      sync.Mutex
	entries map[string]*limitEntry
	now     func() time.Time

	Window       time.Duration
	Lockout      time.Duration
	PerAccountIP int // failures allowed per (ip, account) per window
	PerIP        int // failures allowed per ip per window
}

type limitEntry struct {
	failures    int
	windowStart time.Time
	lockedUntil time.Time
}

// NewLimiter returns a limiter with the default policy: 5 failures for one
// account from one address, or 30 from one address, within 15 minutes lock
// that key for 15 minutes.
func NewLimiter() *Limiter {
	return &Limiter{
		entries:      map[string]*limitEntry{},
		now:          time.Now,
		Window:       15 * time.Minute,
		Lockout:      15 * time.Minute,
		PerAccountIP: 5,
		PerIP:        30,
	}
}

// Allow reports whether an attempt may proceed, and if not, how long to wait.
func (l *Limiter) Allow(ip, account string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for _, k := range []string{"ip|" + ip, "acct|" + ip + "|" + account} {
		if e := l.entries[k]; e != nil && now.Before(e.lockedUntil) {
			return false, e.lockedUntil.Sub(now)
		}
	}
	return true, 0
}

// Fail records a failed attempt.
func (l *Limiter) Fail(ip, account string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.bump("ip|"+ip, l.PerIP, now)
	l.bump("acct|"+ip+"|"+account, l.PerAccountIP, now)
	if len(l.entries) > 50000 {
		l.prune(now)
	}
}

// Succeed clears the account counter after a successful attempt.
func (l *Limiter) Succeed(ip, account string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, "acct|"+ip+"|"+account)
}

func (l *Limiter) bump(key string, limit int, now time.Time) {
	e := l.entries[key]
	if e == nil || now.Sub(e.windowStart) > l.Window {
		e = &limitEntry{windowStart: now}
		l.entries[key] = e
	}
	e.failures++
	if e.failures >= limit {
		e.lockedUntil = now.Add(l.Lockout)
	}
}

func (l *Limiter) prune(now time.Time) {
	for k, e := range l.entries {
		if now.Sub(e.windowStart) > l.Window && now.After(e.lockedUntil) {
			delete(l.entries, k)
		}
	}
}
