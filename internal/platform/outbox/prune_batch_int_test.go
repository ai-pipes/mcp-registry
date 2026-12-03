//go:build integration

package outbox

import (
	"context"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

func TestPruneDeletesInBatches(t *testing.T) {
	if pruneBatch != kernel.RetentionBatch {
		t.Fatalf("pruneBatch = %d, want %d", pruneBatch, kernel.RetentionBatch)
	}
	ctx := context.Background()
	pool := fresh(t)
	now := time.Now()
	old, young := now.Add(-8*24*time.Hour), now.Add(-6*24*time.Hour)
	if _, err := pool.Exec(ctx, `insert into platform.outbox (type, payload, created_at, processed_at)
		select 'old', '{}'::jsonb, $1::timestamptz, $1::timestamptz from generate_series(1, 8)
		union all select 'young', '{}'::jsonb, $2::timestamptz, $2::timestamptz from generate_series(1, 2)
		union all select 'pending', '{}'::jsonb, $1::timestamptz, null::timestamptz from generate_series(1, 2)`, old, young); err != nil {
		t.Fatal(err)
	}
	bound := now.Add(-7 * 24 * time.Hour)

	// One statement removes at most its limit, the oldest ids first.
	n, err := pruneStep(ctx, pool, bound, 3)
	if err != nil || n != 3 {
		t.Fatalf("one batch removed %d, err %v", n, err)
	}
	pruneBatch = 2
	t.Cleanup(func() { pruneBatch = kernel.RetentionBatch })
	n, err = Prune(ctx, pool, bound)
	if err != nil || n != 5 {
		t.Fatalf("pruned %d rows over batches of 2, want 5 (err %v)", n, err)
	}
	var left string
	if err := pool.QueryRow(ctx, `select string_agg(type, ',' order by type) from platform.outbox`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != "pending,pending,young,young" {
		t.Fatalf("left %s", left)
	}

	// A cancelled context removes nothing more.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Prune(cctx, pool, now); err == nil {
		t.Fatal("a cancelled prune reported success")
	}
}
