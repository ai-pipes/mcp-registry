package domain

import "time"

// LimiterRule is a fixed-window failure counter with a lock-out: the (Limit+1)-th hit inside a
// Window locks the key for Lock. The one rule of every failure limiter, whether its state lives in
// the process (infra.Limiter) or in identity.rate_limits (infra.PgLimiter).
type LimiterRule struct {
	Limit  int
	Window time.Duration
	Lock   time.Duration
}

// LimiterState is one key's state. The zero value is a key never hit (or forgotten).
type LimiterState struct {
	Count       int
	WindowStart time.Time
	LockedUntil time.Time
}

// Hit counts one failure at now. While the key is locked the hit does not count: the state is
// returned unchanged with the remaining seconds (rounded up). lockedNow is true only for the hit
// that locks the key; it leaves the count at zero, so the first hit after the lock opens a new window.
func (r LimiterRule) Hit(s LimiterState, now time.Time) (next LimiterState, allowed bool, retryAfterSec int, lockedNow bool) {
	if s.LockedUntil.After(now) {
		return s, false, ceilSeconds(s.LockedUntil.Sub(now)), false
	}
	if s.Count == 0 || now.Sub(s.WindowStart) >= r.Window {
		s = LimiterState{WindowStart: now}
	}
	s.Count++
	if s.Count <= r.Limit {
		return s, true, 0, false
	}
	return LimiterState{WindowStart: s.WindowStart, LockedUntil: now.Add(r.Lock)}, false, int(r.Lock / time.Second), true
}

// Expired reports whether the state no longer affects any hit at now: its window has passed and it
// holds no lock. Such a key can be forgotten.
func (s LimiterState) Expired(r LimiterRule, now time.Time) bool {
	return !s.LockedUntil.After(now) && (s.Count == 0 || now.Sub(s.WindowStart) >= r.Window)
}

func ceilSeconds(d time.Duration) int {
	return int((d + time.Second - 1) / time.Second)
}
