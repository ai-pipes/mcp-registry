//go:build integration

package infra

import (
	"context"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestRetentionDeletesRunInBatchesOfTheRetentionBatch(t *testing.T) {
	_, a := setup(t)
	if a.Sessions.(*pgSessionRepository).batch != kernel.RetentionBatch || a.LoginLinks.(*pgLoginLinkRepository).batch != kernel.RetentionBatch {
		t.Fatal("the retention batch is not kernel.RetentionBatch")
	}
}

func TestSessionsDeleteDeadDeletesMoreThanOneBatch(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	u := newUser(t, a, "sub-batch")
	now := t0.Add(100 * time.Hour)
	cut := domain.DefaultSessionPolicy.DeadCutoffs(now)
	// 7 dead (expired), 2 alive.
	if _, err := pool.Exec(ctx, `insert into identity.sessions (id_hash, user_id, created_at, last_seen_at, expires_at)
		select lpad(g::text, 64, 'd'), $1::uuid, $2::timestamptz, $3::timestamptz, $2::timestamptz from generate_series(1, 7) g
		union all select lpad(g::text, 64, 'a'), $1::uuid, $3::timestamptz, $3::timestamptz, $4::timestamptz from generate_series(1, 2) g`,
		u.ID, t0, now.Add(-time.Minute), now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	small := &pgSessionRepository{pool: pool, batch: 2}
	if n, err := small.deleteDeadStep(ctx, cut, 3); err != nil || n != 3 {
		t.Fatalf("one batch removed %d, err %v", n, err)
	}
	if n, err := small.DeleteDead(ctx, cut); err != nil || n != 4 {
		t.Fatalf("deleted %d, err %v, want the remaining 4 over batches of 2", n, err)
	}
	var left int
	if err := pool.QueryRow(ctx, `select count(*) from identity.sessions where id_hash like 'a%'`).Scan(&left); err != nil || left != 2 {
		t.Fatalf("alive sessions left %d, err %v", left, err)
	}
	if err := pool.QueryRow(ctx, `select count(*) from identity.sessions`).Scan(&left); err != nil || left != 2 {
		t.Fatalf("sessions left %d, err %v", left, err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := small.DeleteDead(cctx, domain.DefaultSessionPolicy.DeadCutoffs(now.Add(1000*time.Hour))); err == nil {
		t.Fatal("a cancelled delete reported success")
	}
}

func TestLoginLinksDeleteExpiredDeletesMoreThanOneBatch(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	u := newUser(t, a, "sub-links")
	now := t0.Add(time.Hour)
	if _, err := pool.Exec(ctx, `insert into identity.login_links (code_hash, user_id, created_at, expires_at)
		select 'old' || g, $1::uuid, $2::timestamptz, $3::timestamptz from generate_series(1, 5) g
		union all select 'live' || g, $1::uuid, $2::timestamptz, $4::timestamptz from generate_series(1, 2) g`,
		u.ID, t0, now, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	small := &pgLoginLinkRepository{pool: pool, batch: 2}
	if n, err := small.deleteExpiredStep(ctx, now, 1); err != nil || n != 1 {
		t.Fatalf("one batch removed %d, err %v", n, err)
	}
	if n, err := small.DeleteExpired(ctx, now); err != nil || n != 4 {
		t.Fatalf("deleted %d, err %v, want the remaining 4 over batches of 2", n, err)
	}
	var left int
	if err := pool.QueryRow(ctx, `select count(*) from identity.login_links where code_hash like 'live%'`).Scan(&left); err != nil || left != 2 {
		t.Fatalf("live links left %d, err %v", left, err)
	}
	if err := pool.QueryRow(ctx, `select count(*) from identity.login_links`).Scan(&left); err != nil || left != 2 {
		t.Fatalf("links left %d, err %v", left, err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := small.DeleteExpired(cctx, now.Add(time.Hour)); err == nil {
		t.Fatal("a cancelled delete reported success")
	}
}
