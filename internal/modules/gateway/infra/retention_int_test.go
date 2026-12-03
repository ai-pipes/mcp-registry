//go:build integration

package infra

import (
	"context"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

func TestRetentionDeletesRunInBatchesOfTheRetentionBatch(t *testing.T) {
	_, s := setup(t)
	if s.CallLog.(*pgCallLog).batch != kernel.RetentionBatch || s.Quota.(*pgQuota).batch != kernel.RetentionBatch {
		t.Fatalf("batches %d, %d", s.CallLog.(*pgCallLog).batch, s.Quota.(*pgQuota).batch)
	}
}

func TestCallLogDeleteOlderThanDeletesMoreThanOneBatch(t *testing.T) {
	pool, s := setup(t)
	small := &pgCallLog{pool: pool, batch: 2}
	for i := range 7 {
		record(t, s, entry(userA, "gitea", t0.Add(time.Duration(i)*time.Minute), domain.OutcomeOK))
	}
	cut := t0.Add(5 * time.Minute) // rows 0..4 are older
	if n, err := small.deleteOlderThanStep(ctxT(t), cut, 3); err != nil || n != 3 {
		t.Fatalf("one batch removed %d, err %v", n, err)
	}
	n, err := small.DeleteOlderThan(ctxT(t), cut)
	if err != nil || n != 2 {
		t.Fatalf("deleted %d err %v, want the remaining 2", n, err)
	}
	for i := range 4 {
		record(t, s, entry(userB, "gitea", t0.Add(-time.Duration(i+1)*time.Hour), domain.OutcomeOK))
	}
	if n, err := small.DeleteOlderThan(ctxT(t), cut); err != nil || n != 4 {
		t.Fatalf("deleted %d err %v, want 4 over batches of 2", n, err)
	}
	var left int
	if err := pool.QueryRow(ctxT(t), `select count(*) from gateway.calls`).Scan(&left); err != nil || left != 2 {
		t.Fatalf("left %d err %v", left, err)
	}
	cctx, cancel := context.WithCancel(ctxT(t))
	cancel()
	if _, err := small.DeleteOlderThan(cctx, t0.Add(time.Hour)); err == nil {
		t.Fatal("a cancelled delete reported success")
	}
}

func TestQuotaDeleteDaysBeforeDeletesMoreThanOneBatch(t *testing.T) {
	pool, _ := setup(t)
	small := &pgQuota{pool: pool, batch: 2}
	if _, err := pool.Exec(ctxT(t), `insert into gateway.quota (user_id, server, day, count)
		select $1::uuid, 's' || g, date '2026-11-20', 1 from generate_series(1, 5) g
		union all select $1::uuid, 's' || g, date '2026-11-22', 1 from generate_series(1, 2) g`, userA); err != nil {
		t.Fatal(err)
	}
	if n, err := small.deleteDaysBeforeStep(ctxT(t), "2026-11-22", 3); err != nil || n != 3 {
		t.Fatalf("one batch removed %d, err %v", n, err)
	}
	if _, err := pool.Exec(ctxT(t), `insert into gateway.quota (user_id, server, day, count)
		select $1::uuid, 't' || g, date '2026-11-21', 1 from generate_series(1, 3) g`, userB); err != nil {
		t.Fatal(err)
	}
	n, err := small.DeleteDaysBefore(ctxT(t), "2026-11-22")
	if err != nil || n != 5 {
		t.Fatalf("deleted %d err %v, want 5 over batches of 2", n, err)
	}
	var left int
	if err := pool.QueryRow(ctxT(t), `select count(*) from gateway.quota where day = date '2026-11-22'`).Scan(&left); err != nil || left != 2 {
		t.Fatalf("left %d err %v", left, err)
	}
	cctx, cancel := context.WithCancel(ctxT(t))
	cancel()
	if _, err := small.DeleteDaysBefore(cctx, "2026-11-30"); err == nil {
		t.Fatal("a cancelled delete reported success")
	}
}
