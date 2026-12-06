//go:build integration

package infra

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

func TestPgLimiterNumbers(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	clock := newStepClock()
	a := NewPg(pool, clock)
	cases := []struct {
		name  string
		l     app.RateLimiter
		limit int
	}{
		{"token checks", a.TokenLimiter, 30},
		{"link attempts", a.LinkLimiter, 10},
		{"failed OAuth token requests", a.OAuthTokenLimiter, 30},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { assertLimiterNumbers(t, clock, c.l, c.limit) })
	}
	if a.TokenLimiter == a.LinkLimiter || a.LinkLimiter == a.OAuthTokenLimiter || a.TokenLimiter == a.OAuthTokenLimiter {
		t.Fatal("two of the limiters are one instance")
	}
}

func TestTwoLimitersShareOneBudget(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	clock := newStepClock()
	l1 := NewPgLimiter(pool, kernel.LimiterTokenAuth, tokenAuthRule, clock)
	l2 := NewPgLimiter(pool, kernel.LimiterTokenAuth, tokenAuthRule, clock)
	for i := 0; i < 15; i++ {
		for _, l := range []*PgLimiter{l1, l2} {
			if ok, _, _ := hitOf(l, "ip"); !ok {
				t.Fatalf("hit %d refused", i)
			}
		}
	}
	if ok, retry, locked := hitOf(l1, "ip"); ok || retry != 60 || !locked {
		t.Fatalf("31st hit = (%v, %d, %v), want (false, 60, true)", ok, retry, locked)
	}
	if ok, retry, locked := hitOf(l2, "ip"); ok || retry != 60 || locked {
		t.Fatalf("hit on the other limiter while locked = (%v, %d, %v), want (false, 60, false)", ok, retry, locked)
	}
}

func TestConcurrentHitsLockOnce(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	clock := newStepClock()
	rule := tokenAuthRule
	var allowed, refused, locks atomic.Int32
	var wg sync.WaitGroup
	for r := 0; r < 2; r++ {
		l := NewPgLimiter(pool, kernel.LimiterTokenAuth, rule, clock)
		for i := 0; i < 20; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ok, _, lockedNow, err := l.Hit(context.Background(), "ip")
				if err != nil {
					t.Error(err)
					return
				}
				if ok {
					allowed.Add(1)
				} else {
					refused.Add(1)
				}
				if lockedNow {
					locks.Add(1)
				}
			}()
		}
	}
	wg.Wait()
	if allowed.Load() != 30 || refused.Load() != 10 || locks.Load() != 1 {
		t.Fatalf("allowed %d, refused %d, locks %d; want 30, 10, 1", allowed.Load(), refused.Load(), locks.Load())
	}
}

func TestNamesDoNotShareCounters(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	clock := newStepClock()
	tok := NewPgLimiter(pool, kernel.LimiterTokenAuth, tokenAuthRule, clock)
	link := NewPgLimiter(pool, kernel.LimiterLinkLogin, linkLoginRule, clock)
	for i := 0; i < 11; i++ {
		hitOf(link, "ip")
	}
	if ok, _, _ := hitOf(link, "ip"); ok {
		t.Fatal("the link limiter is not locked")
	}
	if ok, _, _ := hitOf(tok, "ip"); !ok {
		t.Fatal("the token limiter shares the link limiter's counter")
	}
}

func TestTheLockSurvivesANewLimiter(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	clock := newStepClock()
	l := NewPgLimiter(pool, kernel.LimiterLinkLogin, linkLoginRule, clock)
	for i := 0; i < 11; i++ {
		hitOf(l, "ip")
	}
	restarted := NewPgLimiter(pool, kernel.LimiterLinkLogin, linkLoginRule, clock)
	if ok, retry, locked := hitOf(restarted, "ip"); ok || retry <= 0 || locked {
		t.Fatalf("after a restart: (%v, %d, %v), want a refusal with a wait", ok, retry, locked)
	}
}

func TestAHitWhileLockedWritesNothing(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.StartMigrated(t)
	clock := newStepClock()
	l := NewPgLimiter(pool, kernel.LimiterLinkLogin, linkLoginRule, clock)
	for i := 0; i < 11; i++ {
		hitOf(l, "ip")
	}
	read := func() (n int, ws time.Time, until time.Time) {
		if err := pool.QueryRow(ctx, `select count, window_start, locked_until from identity.rate_limits where key = 'ip'`).Scan(&n, &ws, &until); err != nil {
			t.Fatal(err)
		}
		return
	}
	n1, w1, u1 := read()
	clock.add(10_000)
	hitOf(l, "ip")
	n2, w2, u2 := read()
	if n1 != 0 || n1 != n2 || !w1.Equal(w2) || !u1.Equal(u2) {
		t.Fatalf("row changed by a hit while locked: (%d %v %v) -> (%d %v %v)", n1, w1, u1, n2, w2, u2)
	}
}

func TestPruneRateLimitsKeepsLiveRows(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.StartMigrated(t)
	clock := newStepClock()
	link := NewPgLimiter(pool, kernel.LimiterLinkLogin, linkLoginRule, clock)
	tok := NewPgLimiter(pool, kernel.LimiterTokenAuth, tokenAuthRule, clock)
	hitOf(link, "old-window")           // window ends at 60 s
	hitOf(tok, "window-over-lock-live") // its window starts at 0 and ends at 60 s
	for i := 0; i < 11; i++ {           // locked until 60 s
		hitOf(tok, "old-lock")
	}
	clock.set(40_000)
	hitOf(link, "live-window") // window ends at 100 s
	for i := 0; i < 11; i++ {  // locked until 100 s
		hitOf(tok, "live-lock")
	}
	// A lock set at 59 s outlives the window that began at 0: only the lock keeps the row.
	clock.set(59_000)
	for i := 0; i < 30; i++ {
		hitOf(tok, "window-over-lock-live")
	}
	// At 70 s the first two are over; the last two still count.
	n, err := PruneRateLimits(ctx, pool, newStepClockAt(70_000))
	if err != nil || n != 2 {
		t.Fatalf("pruned %d, err %v, want 2", n, err)
	}
	var keys []string
	rows, err := pool.Query(ctx, `select key from identity.rate_limits order by key`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}
	if len(keys) != 3 || keys[0] != "live-lock" || keys[1] != "live-window" || keys[2] != "window-over-lock-live" {
		t.Fatalf("rows left %v, want the live lock, the live window and the row held by its lock", keys)
	}
}

func newStepClockAt(ms int64) time.Time {
	c := newStepClock()
	c.set(ms)
	return c.Now()
}

func TestACancelledRequestStillCounts(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.StartMigrated(t)
	l := NewPgLimiter(pool, kernel.LimiterTokenAuth, tokenAuthRule, newStepClock())
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if ok, _, _, err := l.Hit(cctx, "ip"); err != nil || !ok {
		t.Fatalf("Hit on a cancelled request = (%v, %v), want counted and allowed", ok, err)
	}
	var n int
	if err := pool.QueryRow(ctx, `select count from identity.rate_limits where key = 'ip'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("count %d, err %v, want 1", n, err)
	}
}

func TestALockedKeyIsAnsweredWithoutATransaction(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.StartMigrated(t)
	l := NewPgLimiter(pool, kernel.LimiterTokenAuth, tokenAuthRule, newStepClock())
	for i := 0; i < 31; i++ {
		hitOf(l, "ip")
	}
	// Another transaction holds the row lock: a hit for the locked key must not queue behind it.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `select 1 from identity.rate_limits where key = 'ip' for update`); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if ok, retry, locked, err := l.Hit(ctx, "ip"); err != nil || ok || retry != 60 || locked {
			t.Errorf("Hit = (%v, %d, %v, %v), want (false, 60, false, nil)", ok, retry, locked, err)
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("a hit for a locked key waited for the row lock")
	}
}

func TestHitSurvivesAPruneRace(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.StartMigrated(t)
	clock := newStepClock()
	l := NewPgLimiter(pool, kernel.LimiterTokenAuth, tokenAuthRule, clock)
	hitOf(l, "ip") // a row at 0 s
	clock.set(120_000)
	pruned := false
	l.betweenInsertAndSelect = func() {
		if pruned {
			return
		}
		pruned = true
		// The insert found the row; a prune removes it before it is read.
		if n, err := PruneRateLimits(ctx, pool, clock.Now()); err != nil || n != 1 {
			t.Errorf("prune removed %d, err %v", n, err)
		}
	}
	if ok, _, _, err := l.Hit(ctx, "ip"); err != nil || !ok {
		t.Fatalf("Hit = (%v, %v), want allowed", ok, err)
	}
	var n int
	if err := pool.QueryRow(ctx, `select count from identity.rate_limits where key = 'ip'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("count %d, err %v, want 1", n, err)
	}
}
