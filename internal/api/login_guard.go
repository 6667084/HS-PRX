package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	loginMaxFailures  = 5                // consecutive failures before a lockout
	loginBaseLock     = time.Minute      // first lockout
	loginMaxLock      = 15 * time.Minute // lockouts double up to this cap
	loginEntryIdleTTL = 30 * time.Minute // quiet period after which a source is forgotten
	loginMaxEntries   = 4096             // cap on individually tracked sources
	// loginOverflowKey is the shared bucket used only while the table is full of active
	// lockouts. It cannot collide with a real source key (those are IPs or IPv6 prefixes).
	loginOverflowKey = "overflow"
)

type loginAttempt struct {
	failures    int // failures since the last lockout or success
	lockouts    int // lockouts so far; drives the escalating duration
	lockedUntil time.Time
	lastSeen    time.Time
}

func (a *loginAttempt) expired(now time.Time) bool {
	ref := a.lastSeen
	if a.lockedUntil.After(ref) {
		ref = a.lockedUntil
	}
	return now.After(ref.Add(loginEntryIdleTTL))
}

// loginGuard throttles sign-in attempts per client source. It deliberately never locks an
// account: an attacker can only lock out the address they attack from.
type loginGuard struct {
	mu         sync.Mutex
	now        func() time.Time
	entries    map[string]*loginAttempt
	maxEntries int
}

func newLoginGuard(now func() time.Time) *loginGuard {
	if now == nil {
		now = time.Now
	}
	return &loginGuard{now: now, entries: map[string]*loginAttempt{}, maxEntries: loginMaxEntries}
}

func loginLockDuration(lockouts int) time.Duration {
	d := loginBaseLock
	for i := 0; i < lockouts && d < loginMaxLock; i++ {
		d *= 2
	}
	if d > loginMaxLock {
		d = loginMaxLock
	}
	return d
}

// begin registers an attempt from key. It returns false plus the remaining lock time in
// seconds when the source is locked out. The attempt is counted up front (and cleared again
// by succeed) so concurrent guesses cannot slip past the limit while a hash is being verified.
func (g *loginGuard) begin(key string) (bool, int) {
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()

	e := g.entries[key]
	if e != nil && e.expired(now) {
		delete(g.entries, key)
		e = nil
	}
	if e != nil && now.Before(e.lockedUntil) {
		return false, remainingSeconds(e.lockedUntil.Sub(now))
	}
	if e == nil {
		if !g.makeRoomLocked(now) {
			// Every tracked source is currently locked out (a large distributed attack):
			// never drop an active lockout; new sources share one overflow bucket instead.
			key = loginOverflowKey
			e = g.entries[key]
			if e != nil && now.Before(e.lockedUntil) {
				return false, remainingSeconds(e.lockedUntil.Sub(now))
			}
		}
		if e == nil {
			e = &loginAttempt{}
			g.entries[key] = e
		}
	}
	e.lastSeen = now
	e.failures++
	if e.failures >= loginMaxFailures {
		e.failures = 0
		e.lockedUntil = now.Add(loginLockDuration(e.lockouts))
		e.lockouts++
	}
	return true, 0
}

// succeed clears all state for key after a successful sign-in.
func (g *loginGuard) succeed(key string) {
	g.mu.Lock()
	delete(g.entries, key)
	g.mu.Unlock()
}

func remainingSeconds(d time.Duration) int {
	rem := int((d + time.Second - 1) / time.Second)
	if rem < 1 {
		rem = 1
	}
	return rem
}

// makeRoomLocked keeps the table bounded. Expired entries go first, then the least recently
// seen source that is not currently locked out. Active lockouts are never evicted: when only
// locked sources remain it returns false and the caller falls back to the overflow bucket.
func (g *loginGuard) makeRoomLocked(now time.Time) bool {
	if len(g.entries) < g.maxEntries {
		return true
	}
	for k, e := range g.entries {
		if e.expired(now) {
			delete(g.entries, k)
		}
	}
	for len(g.entries) >= g.maxEntries {
		victim := ""
		var victimSeen time.Time
		for k, e := range g.entries {
			if k == loginOverflowKey || now.Before(e.lockedUntil) {
				continue
			}
			if victim == "" || e.lastSeen.Before(victimSeen) {
				victim, victimSeen = k, e.lastSeen
			}
		}
		if victim == "" {
			return false
		}
		delete(g.entries, victim)
	}
	return true
}

func (g *loginGuard) size() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.entries)
}

func (s *Server) writeLoginLocked(w http.ResponseWriter, retrySec int) {
	w.Header().Set("Retry-After", strconv.Itoa(retrySec))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{
		"error":       fmt.Sprintf("登录失败次数过多，请在 %d 秒后重试", retrySec),
		"retry_after": retrySec,
	})
}

// secureEqual compares two secrets in constant time without leaking their lengths: both
// sides are reduced to fixed-size digests first (subtle.ConstantTimeCompare returns early on
// a length mismatch).
func secureEqual(a, b string) bool {
	ha := sha256.Sum256([]byte(a))
	hb := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}
