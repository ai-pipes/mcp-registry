//go:build integration

package audit

import (
	"context"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

func TestAuditPruneDeletesInBatches(t *testing.T) {
	if pruneBatch != kernel.RetentionBatch {
		t.Fatalf("pruneBatch = %d, want %d", pruneBatch, kernel.RetentionBatch)
	}
	ctx := context.Background()
	pool := pgtest.StartMigrated(t)
	now := time.Now()
	if _, err := pool.Exec(ctx, `insert into platform.audit_log (at, action)
		select $1::timestamptz, 'old' from generate_series(1, 8)
		union all select $2::timestamptz, 'recent' from generate_series(1, 2)`, now.Add(-10*24*time.Hour), now.Add(-5*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	bound := now.Add(-7 * 24 * time.Hour)

	n, err := pruneStep(ctx, pool, bound, 3)
	if err != nil || n != 3 {
		t.Fatalf("one batch removed %d, err %v", n, err)
	}
	pruneBatch = 2
	t.Cleanup(func() { pruneBatch = kernel.RetentionBatch })
	if n, err = Prune(ctx, pool, bound); err != nil || n != 5 {
		t.Fatalf("pruned %d records over batches of 2, want 5 (err %v)", n, err)
	}
	var left string
	if err := pool.QueryRow(ctx, `select string_agg(action, ',') from platform.audit_log`).Scan(&left); err != nil || left != "recent,recent" {
		t.Fatalf("left %q, err %v", left, err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Prune(cctx, pool, now); err == nil {
		t.Fatal("a cancelled prune reported success")
	}
}
