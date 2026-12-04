package domain_test

import (
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

const hour = time.Hour

func TestSessionLifetime(t *testing.T) {
	if got := domain.DefaultSessionPolicy.Expiry(t0).Sub(t0); got != 30*24*hour {
		t.Fatalf("absolute limit = %v", got)
	}
	exp := domain.DefaultSessionPolicy.Expiry(t0)
	cases := []struct {
		name     string
		lastSeen time.Time
		expires  time.Time
		now      time.Time
		alive    bool
	}{
		{"exactly 12h idle is alive (<=)", t0, exp, t0.Add(12 * hour), true},
		{"12h idle plus 1ns is dead", t0, exp, t0.Add(12*hour + 1), false},
		{"at the absolute limit is dead (<)", exp.Add(-time.Second), exp, exp, false},
		{"1ns before the absolute limit is alive", exp.Add(-time.Second), exp, exp.Add(-1), true},
		{"fresh", t0, exp, t0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := domain.DefaultSessionPolicy.Alive(c.lastSeen, c.expires, c.now); got != c.alive {
				t.Fatalf("alive = %v, want %v", got, c.alive)
			}
		})
	}
}

func TestDeadSessionCutoffsAgreeWithAlive(t *testing.T) {
	now := t0.Add(40 * 24 * hour)
	c := domain.DefaultSessionPolicy.DeadCutoffs(now)
	if !c.ExpiresAtOrBefore.Equal(now) || !c.LastSeenBefore.Equal(now.Add(-12*hour)) {
		t.Fatalf("cutoffs = %+v", c)
	}
	dead := func(lastSeen, expires time.Time) bool {
		return !expires.After(c.ExpiresAtOrBefore) || lastSeen.Before(c.LastSeenBefore)
	}
	cases := [][2]time.Time{
		{now.Add(-12 * hour), now.Add(1)},
		{now.Add(-12*hour - 1), now.Add(hour)},
		{now.Add(-1), now},
		{now.Add(-1), now.Add(1)},
	}
	for i, s := range cases {
		if dead(s[0], s[1]) == domain.DefaultSessionPolicy.Alive(s[0], s[1], now) {
			t.Errorf("case %d: SQL-side dead=%v but alive=%v", i, dead(s[0], s[1]), domain.DefaultSessionPolicy.Alive(s[0], s[1], now))
		}
	}
}

func TestSessionPolicyFromSettings(t *testing.T) {
	p := domain.SessionPolicy{Idle: time.Hour, Absolute: 48 * hour}
	if got := p.Expiry(t0); !got.Equal(t0.Add(48 * hour)) {
		t.Fatalf("expiry = %v", got)
	}
	exp := p.Expiry(t0)
	if !p.Alive(t0, exp, t0.Add(time.Hour)) {
		t.Error("idle 1h: alive at last+1h")
	}
	if p.Alive(t0, exp, t0.Add(time.Hour+1)) {
		t.Error("idle 1h: dead at last+1h+1ns")
	}
	if c := p.DeadCutoffs(t0.Add(5 * hour)); !c.LastSeenBefore.Equal(t0.Add(4 * hour)) {
		t.Errorf("cutoffs = %+v", c)
	}
	if domain.DefaultSessionPolicy.Idle != 12*hour || domain.DefaultSessionPolicy.Absolute != 30*24*hour {
		t.Error("defaults changed")
	}
}
