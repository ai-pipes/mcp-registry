package domain

import "time"

// SessionPolicy is how long a session lives: Idle without use, Absolute from sign-in.
type SessionPolicy struct {
	Idle     time.Duration
	Absolute time.Duration
}

// DefaultSessionPolicy is the policy of 2.0/2.1 (12 hours idle, 30 days absolute).
var DefaultSessionPolicy = SessionPolicy{Idle: 12 * time.Hour, Absolute: 30 * 24 * time.Hour}

// Expiry is the absolute end of a session created at now.
func (p SessionPolicy) Expiry(now time.Time) time.Time { return now.Add(p.Absolute) }

// Alive reports whether a session is still usable: it ends at its absolute limit (now < expiresAt)
// or after Idle without use (now <= lastSeenAt + Idle).
func (p SessionPolicy) Alive(lastSeenAt, expiresAt, now time.Time) bool {
	return now.Before(expiresAt) && !now.After(lastSeenAt.Add(p.Idle))
}

// SessionCutoffs is where Alive ends, as cutoffs a store can delete by: a session is dead
// once its expiry is at or before ExpiresAtOrBefore, or it was last seen before LastSeenBefore.
type SessionCutoffs struct {
	ExpiresAtOrBefore time.Time
	LastSeenBefore    time.Time
}

// DeadCutoffs computes the cutoffs for now.
func (p SessionPolicy) DeadCutoffs(now time.Time) SessionCutoffs {
	return SessionCutoffs{ExpiresAtOrBefore: now, LastSeenBefore: now.Add(-p.Idle)}
}
