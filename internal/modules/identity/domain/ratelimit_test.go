package domain_test

import (
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

var (
	limiterRule = domain.LimiterRule{Limit: 30, Window: time.Minute, Lock: time.Minute}
	limiterT0   = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
)

// hits applies n hits at now, starting from s, and returns the last result.
func hits(s domain.LimiterState, now time.Time, n int) (domain.LimiterState, bool, int, bool) {
	var allowed, locked bool
	var retry int
	for range n {
		s, allowed, retry, locked = limiterRule.Hit(s, now)
	}
	return s, allowed, retry, locked
}

func TestHitCountsWithinTheWindow(t *testing.T) {
	s := domain.LimiterState{}
	for i := 1; i <= 30; i++ {
		var allowed, locked bool
		s, allowed, _, locked = limiterRule.Hit(s, limiterT0.Add(time.Duration(i)*time.Second))
		if !allowed || locked {
			t.Fatalf("hit %d: allowed %v, lockedNow %v; want allowed", i, allowed, locked)
		}
	}
	if s.Count != 30 || !s.WindowStart.Equal(limiterT0.Add(time.Second)) {
		t.Fatalf("state %+v, want count 30 from the first hit", s)
	}
}

func TestTheHitPastTheLimitLocks(t *testing.T) {
	s, _, _, _ := hits(domain.LimiterState{}, limiterT0, 30)
	next, allowed, retry, locked := limiterRule.Hit(s, limiterT0)
	if allowed || retry != 60 || !locked {
		t.Fatalf("31st hit: allowed %v, retry %d, lockedNow %v; want false, 60, true", allowed, retry, locked)
	}
	if next.Count != 0 || !next.LockedUntil.Equal(limiterT0.Add(time.Minute)) {
		t.Fatalf("state %+v, want count 0 and locked until t0+60s", next)
	}
}

func TestHitsWhileLockedDoNotCount(t *testing.T) {
	s, _, _, _ := hits(domain.LimiterState{}, limiterT0, 31)
	now := limiterT0.Add(20*time.Second + 500*time.Millisecond)
	next, allowed, retry, locked := limiterRule.Hit(s, now)
	if allowed || retry != 40 || locked {
		t.Fatalf("hit while locked: allowed %v, retry %d, lockedNow %v; want false, 40, false", allowed, retry, locked)
	}
	if next != s {
		t.Fatalf("state changed while locked: %+v -> %+v", s, next)
	}
}

func TestTheLockEndsAndCountingStartsAgain(t *testing.T) {
	s, _, _, _ := hits(domain.LimiterState{}, limiterT0, 31)
	now := limiterT0.Add(time.Minute)
	next, allowed, _, locked := limiterRule.Hit(s, now)
	if !allowed || locked || next.Count != 1 || !next.WindowStart.Equal(now) {
		t.Fatalf("hit after the lock: allowed %v, lockedNow %v, state %+v; want a new window of 1", allowed, locked, next)
	}
}

func TestANewWindowStartsAfterTheOldEnds(t *testing.T) {
	s, _, _, _ := hits(domain.LimiterState{}, limiterT0, 29)
	now := limiterT0.Add(time.Minute)
	next, allowed, _, _ := limiterRule.Hit(s, now)
	if !allowed || next.Count != 1 || !next.WindowStart.Equal(now) {
		t.Fatalf("hit in a new window: allowed %v, state %+v; want count 1 from now", allowed, next)
	}
}

func TestExpired(t *testing.T) {
	counting, _, _, _ := hits(domain.LimiterState{}, limiterT0, 5)
	locked, _, _, _ := hits(domain.LimiterState{}, limiterT0, 31)
	cases := []struct {
		name string
		s    domain.LimiterState
		now  time.Time
		want bool
	}{
		{"window open", counting, limiterT0.Add(59 * time.Second), false},
		{"window over", counting, limiterT0.Add(time.Minute), true},
		{"locked", locked, limiterT0.Add(59 * time.Second), false},
		{"lock over", locked, limiterT0.Add(time.Minute), true},
		{"empty", domain.LimiterState{}, limiterT0, true},
	}
	for _, c := range cases {
		if got := c.s.Expired(limiterRule, c.now); got != c.want {
			t.Errorf("%s: Expired = %v, want %v", c.name, got, c.want)
		}
	}
}
