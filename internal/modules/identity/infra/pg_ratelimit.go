package infra

import (
	"context"
	"errors"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The rules of the limiters whose state lives in identity.rate_limits, so that every replica
// counts against the same budget. They are the numbers the in-memory limiters had.
var (
	tokenAuthRule  = domain.LimiterRule{Limit: 30, Window: time.Minute, Lock: time.Minute}
	linkLoginRule  = domain.LimiterRule{Limit: 10, Window: time.Minute, Lock: time.Minute}
	oauthTokenRule = domain.LimiterRule{Limit: 30, Window: time.Minute, Lock: time.Minute}
	// SCIMAuthRule is the enterprise edition's limiter of failed bearer checks on /scim/v2
	// (kernel.LimiterSCIMAuth), whose rows live here too: listed so the prune waits for its window.
	SCIMAuthRule = domain.LimiterRule{Limit: 30, Window: time.Minute, Lock: time.Minute}
)

// longestRateLimitWindow is the window after which no limiter above needs a row any more; it is
// derived from the rules, so a longer window added there is pruned late rather than too early.
func longestRateLimitWindow() time.Duration {
	longest := time.Duration(0)
	for _, r := range []domain.LimiterRule{tokenAuthRule, linkLoginRule, oauthTokenRule, SCIMAuthRule} {
		longest = max(longest, r.Window, r.Lock)
	}
	return longest
}

// PgLimiter is a failure limiter whose counters are rows of identity.rate_limits, one per limiter
// name and key, so replicas share one budget and a lock survives a restart.
type PgLimiter struct {
	pool  *pgxpool.Pool
	name  string
	rule  domain.LimiterRule
	clock kernel.Clock
	// betweenInsertAndSelect is a test seam: it runs after the row was ensured and before it is read.
	betweenInsertAndSelect func()
}

// NewPgLimiter builds the limiter called name (the values of kernel.Limiter*).
func NewPgLimiter(pool *pgxpool.Pool, name string, rule domain.LimiterRule, clock kernel.Clock) *PgLimiter {
	return &PgLimiter{pool: pool, name: name, rule: rule, clock: clock}
}

// rateLimitTimeout bounds one hit's database work, which runs detached from the request.
const rateLimitTimeout = 5 * time.Second

// Hit counts one failure for key. A key that is locked is answered from an unlocked read, with no
// transaction (the attempts of a locked address must not queue on its row). Otherwise one
// transaction ensures the row, reads it under `for update` (so concurrent hits of any replica line
// up), judges it by the rule and writes it back. The work runs on a context cut loose from the
// request's cancellation, bounded by rateLimitTimeout: a client that goes away after sending a guess
// still has the guess counted.
func (l *PgLimiter) Hit(ctx context.Context, key string) (allowed bool, retryAfterSec int, lockedNow bool, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rateLimitTimeout)
	defer cancel()
	now := l.clock.Now()
	var until *time.Time
	err = l.pool.QueryRow(ctx, `select locked_until from identity.rate_limits where name = $1 and key = $2`, l.name, key).Scan(&until)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, 0, false, err
	}
	if until != nil && until.After(now) {
		_, _, retryAfterSec, _ = l.rule.Hit(domain.LimiterState{LockedUntil: *until}, now)
		return false, retryAfterSec, false, nil
	}
	err = db.InTx(ctx, l.pool, func(tx pgx.Tx) error {
		var s domain.LimiterState
		// A prune may delete the row between the insert and the read; one more round recreates it.
		for attempt := 0; ; attempt++ {
			if _, err := tx.Exec(ctx, `insert into identity.rate_limits (name, key, window_start) values ($1, $2, $3)
				on conflict (name, key) do nothing`, l.name, key, us(now)); err != nil {
				return err
			}
			if l.betweenInsertAndSelect != nil {
				l.betweenInsertAndSelect()
			}
			var locked *time.Time
			err := tx.QueryRow(ctx, `select count, window_start, locked_until from identity.rate_limits
				where name = $1 and key = $2 for update`, l.name, key).Scan(&s.Count, &s.WindowStart, &locked)
			if errors.Is(err, pgx.ErrNoRows) && attempt == 0 {
				continue
			}
			if err != nil {
				return err
			}
			if locked != nil {
				s.LockedUntil = *locked
			}
			break
		}
		var next domain.LimiterState
		next, allowed, retryAfterSec, lockedNow = l.rule.Hit(s, now)
		if !allowed && !lockedNow {
			return nil // locked: nothing to write
		}
		var lockedUntil *time.Time
		if !next.LockedUntil.IsZero() {
			lockedUntil = usPtr(&next.LockedUntil)
		}
		_, err := tx.Exec(ctx, `update identity.rate_limits set count = $3, window_start = $4, locked_until = $5
			where name = $1 and key = $2`, l.name, key, next.Count, us(next.WindowStart), lockedUntil)
		return err
	})
	if err != nil {
		return false, 0, false, err
	}
	return allowed, retryAfterSec, lockedNow, nil
}

// PruneRateLimits deletes, in batches, the rows no hit can depend on at now: no lock in force and
// a window older than the longest window of the Postgres limiters (every name uses the same 60 s
// today; deriving it from the rules means a row is never removed before its own window ended).
// It returns the number of rows removed.
func PruneRateLimits(ctx context.Context, pool *pgxpool.Pool, now time.Time) (int64, error) {
	cutoff := us(now.Add(-longestRateLimitWindow()))
	return kernel.InBatches(ctx, kernel.RetentionBatch, func(ctx context.Context, limit int) (int64, error) {
		tag, err := pool.Exec(ctx, `delete from identity.rate_limits where ctid in (
			select ctid from identity.rate_limits
			where window_start <= $1 and (locked_until is null or locked_until <= $2) limit $3)`,
			cutoff, us(now), limit)
		return tag.RowsAffected(), err
	})
}
