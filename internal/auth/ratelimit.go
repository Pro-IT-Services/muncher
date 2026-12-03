package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"sync"
	"time"
)

// Limiter locks out repeated failed attempts. It tracks failures per
// (ip, account) and per ip, each in a sliding window, and counts attempts
// still in flight, so a burst of concurrent attempts cannot get past it.
type Limiter struct {
	mu        sync.Mutex
	entries   map[string]*limitEntry
	pending   map[string]int
	lastPrune time.Time
	now       func() time.Time

	Window       time.Duration
	Lockout      time.Duration
	PerAccountIP int // failures allowed per (ip, account) per window
	PerIP        int // failures allowed per ip per window
	MaxEntries   int // the most keys kept; the oldest unlocked go first
}

type limitEntry struct {
	failures    int
	windowStart time.Time
	lockedUntil time.Time
}

// maxAccountKey is longer than any username; a longer one is counted per
// address only, so its bytes are never kept.
const maxAccountKey = 128

// NewLimiter returns a limiter with the default policy: 5 failures for one
// account from one address, or 30 from one address, within 15 minutes lock
// that key for 15 minutes.
func NewLimiter() *Limiter {
	return &Limiter{
		entries:      map[string]*limitEntry{},
		pending:      map[string]int{},
		now:          time.Now,
		Window:       15 * time.Minute,
		Lockout:      15 * time.Minute,
		PerAccountIP: 5,
		PerIP:        30,
		MaxEntries:   50000,
	}
}

// keys returns the per-ip key and the per-(ip, account) key. Accounts are
// kept as a short digest, whatever their length.
func keys(ip, account string) (string, string) {
	if len(account) > maxAccountKey {
		account = ""
	}
	sum := sha256.Sum256([]byte(account))
	return "ip|" + ip, "acct|" + ip + "|" + hex.EncodeToString(sum[:12])
}

// Allow reports whether an attempt may proceed, and if not, how long to wait.
func (l *Limiter) Allow(ip, account string) (bool, time.Duration) {
	ok, wait, release := l.Begin(ip, account)
	release()
	return ok, wait
}

// Begin reserves an attempt. It refuses one while a key is locked, or while
// failures plus attempts in flight reach the limit. Call release when the
// attempt has ended (after Fail or Succeed); it is safe to call when refused.
func (l *Limiter) Begin(ip, account string) (ok bool, wait time.Duration, release func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	kIP, kAcct := keys(ip, account)
	for _, k := range []string{kIP, kAcct} {
		if e := l.entries[k]; e != nil && now.Before(e.lockedUntil) {
			return false, e.lockedUntil.Sub(now), func() {}
		}
	}
	for k, limit := range map[string]int{kIP: l.PerIP, kAcct: l.PerAccountIP} {
		used := l.pending[k]
		if e := l.entries[k]; e != nil && now.Sub(e.windowStart) <= l.Window {
			used += e.failures
		}
		if used >= limit {
			return false, 5 * time.Second, func() {}
		}
	}
	l.pending[kIP]++
	l.pending[kAcct]++
	var once sync.Once
	return true, 0, func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			for _, k := range []string{kIP, kAcct} {
				if l.pending[k]--; l.pending[k] <= 0 {
					delete(l.pending, k)
				}
			}
		})
	}
}

// Fail records a failed attempt.
func (l *Limiter) Fail(ip, account string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	kIP, kAcct := keys(ip, account)
	l.bump(kIP, l.PerIP, now)
	l.bump(kAcct, l.PerAccountIP, now)
	if len(l.entries) > l.MaxEntries || now.Sub(l.lastPrune) > l.Window {
		l.prune(now)
	}
}

// Succeed clears the account counter after a successful attempt.
func (l *Limiter) Succeed(ip, account string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, kAcct := keys(ip, account)
	delete(l.entries, kAcct)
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
	l.lastPrune = now
	for k, e := range l.entries {
		if now.Sub(e.windowStart) > l.Window && now.After(e.lockedUntil) {
			delete(l.entries, k)
		}
	}
	if len(l.entries) <= l.MaxEntries {
		return
	}
	// Still too many: drop the oldest unlocked entries.
	type kv struct {
		k string
		t time.Time
	}
	var old []kv
	for k, e := range l.entries {
		if !now.Before(e.lockedUntil) {
			old = append(old, kv{k, e.windowStart})
		}
	}
	sort.Slice(old, func(i, j int) bool { return old[i].t.Before(old[j].t) })
	for _, o := range old {
		if len(l.entries) <= l.MaxEntries*9/10 {
			break
		}
		delete(l.entries, o.k)
	}
}
