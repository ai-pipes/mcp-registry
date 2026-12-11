//go:build integration

package app

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/audit"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

func TestTheJobAsksHoldAndReportsApplied(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.StartMigrated(t)
	now := time.Now().UTC().Truncate(time.Second)
	var ids []int64
	for _, a := range []string{"auth.login", "token.create", "user.create"} {
		var id int64
		if err := pool.QueryRow(ctx, `insert into platform.audit_log (at, action) values ($1, $2) returning id`, now.AddDate(0, 0, -100), a).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	var logs bytes.Buffer
	rt := bareRuntime(t)
	rt.Pool = pool
	rt.Clock = kernel.FixedClock{T: now}
	rt.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	rt.Config.AuditRetentionDays = 30

	var runs []AuditPrunedRun
	var holdErr error
	policy := &AuditRetentionPolicy{
		Rules:   []AuditRetentionRule{{Prefix: "auth.", Days: 90}, {Prefix: "x.", Days: 1}},
		Hold:    func(context.Context) (int64, error) { return ids[2], holdErr },
		Applied: func(_ context.Context, r AuditPrunedRun) error { runs = append(runs, r); return nil },
	}
	job := auditRetentionJob(rt, policy)
	if err := job(ctx); err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("Applied called %d times", len(runs))
	}
	r := runs[0]
	if r.BeforeID != ids[2] || !r.RunAt.Equal(now) || len(r.Items) != 3 {
		t.Fatalf("run %+v", r)
	}
	if r.Items[0].Prefix != "auth." || r.Items[0].Deleted != 1 || !r.Items[0].Cutoff.Equal(now.AddDate(0, 0, -90)) ||
		r.Items[1].Prefix != "x." || r.Items[1].Deleted != 0 ||
		r.Items[2].Prefix != "" || r.Items[2].Deleted != 1 || !r.Items[2].Cutoff.Equal(now.AddDate(0, 0, -30)) {
		t.Fatalf("items %+v", r.Items)
	}
	// user.create sits at the hold: kept
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from platform.audit_log`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("left %d, %v", n, err)
	}
	// nothing deleted: Applied is not called
	if err := job(ctx); err != nil || len(runs) != 1 {
		t.Fatalf("second run: %v, %d calls", err, len(runs))
	}
	// Hold fails: nothing deleted, failure logged
	holdErr = errors.New("boom")
	logs.Reset()
	if err := job(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "audit retention: run failed") || len(runs) != 1 {
		t.Fatalf("logs %q", logs.String())
	}
	// Applied fails: logged as a failed run
	holdErr = nil
	policy.Hold = func(context.Context) (int64, error) { return ids[2] + 1000, nil }
	policy.Applied = func(context.Context, AuditPrunedRun) error { return errors.New("sink down") }
	logs.Reset()
	if err := job(ctx); err != nil || !strings.Contains(logs.String(), "audit retention: run failed") {
		t.Fatalf("err %v logs %q", err, logs.String())
	}
}

func TestAFailedLaterRuleStillReportsWhatEarlierOnesDeleted(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.StartMigrated(t)
	now := time.Now().UTC().Truncate(time.Second)
	for _, a := range []string{"auth.login", "token.create"} {
		if _, err := pool.Exec(ctx, `insert into platform.audit_log (at, action) values ($1, $2)`, now.AddDate(0, 0, -100), a); err != nil {
			t.Fatal(err)
		}
	}
	// the second rule's delete fails: a prefix with a NUL byte is refused by Postgres
	var runs []AuditPrunedRun
	var logs bytes.Buffer
	rt := bareRuntime(t)
	rt.Pool = pool
	rt.Clock = kernel.FixedClock{T: now}
	rt.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	policy := &AuditRetentionPolicy{
		Rules:   []AuditRetentionRule{{Prefix: "auth.", Days: 90}, {Prefix: "tok\x00en.", Days: 90}},
		Applied: func(_ context.Context, r AuditPrunedRun) error { runs = append(runs, r); return nil },
	}
	if err := auditRetentionJob(rt, policy)(ctx); err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || len(runs[0].Items) != 2 || runs[0].Items[0].Deleted != 1 || runs[0].Items[1].Deleted != 0 {
		t.Fatalf("runs %+v", runs)
	}
	if !strings.Contains(logs.String(), "audit retention: run failed") {
		t.Fatalf("logs %q", logs.String())
	}
}

// steppedClock is a clock a test moves.
type steppedClock struct{ t *time.Time }

func (c steppedClock) Now() time.Time { return *c.t }

// A record sealed while the hold is computed must have been sealed before the run's time: the run
// reads its clock only once Hold returned, and its cutoffs follow that time.
func TestTheRunTimeIsReadAfterTheHold(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.StartMigrated(t)
	start := time.Now().UTC().Truncate(time.Second)
	if _, err := pool.Exec(ctx, `insert into platform.audit_log (at, action) values ($1, 'auth.login')`, start.AddDate(0, 0, -100)); err != nil {
		t.Fatal(err)
	}
	clock := start
	rt := bareRuntime(t)
	rt.Pool = pool
	rt.Clock = steppedClock{t: &clock}
	var sealedAt time.Time
	var runs []AuditPrunedRun
	policy := &AuditRetentionPolicy{
		Rules: []AuditRetentionRule{{Prefix: "auth.", Days: 90}},
		Hold: func(context.Context) (int64, error) {
			// a seal pass commits in between: its time is after the job's start
			clock = clock.Add(2 * time.Millisecond)
			sealedAt = clock
			clock = clock.Add(time.Millisecond)
			return audit.NoHold, nil
		},
		Applied: func(_ context.Context, r AuditPrunedRun) error { runs = append(runs, r); return nil },
	}
	if err := auditRetentionJob(rt, policy)(ctx); err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs %+v", runs)
	}
	r := runs[0]
	if r.RunAt.Before(sealedAt) {
		t.Fatalf("run at %v is before the seal at %v", r.RunAt, sealedAt)
	}
	if !r.Items[0].Cutoff.Equal(r.RunAt.AddDate(0, 0, -90)) {
		t.Fatalf("cutoff %v for run at %v", r.Items[0].Cutoff, r.RunAt)
	}
}
