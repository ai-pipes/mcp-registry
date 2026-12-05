//go:build integration

package auditlog_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

type stored struct {
	actor, target, ip, requestID, via *string
	meta                              string
}

func readOne(t *testing.T, pool *pgxpool.Pool, action string) stored {
	t.Helper()
	var s stored
	if err := pool.QueryRow(context.Background(), `select actor_id::text, target, host(ip), request_id, via, meta::text
		from platform.audit_log where action = $1`, action).Scan(&s.actor, &s.target, &s.ip, &s.requestID, &s.via, &s.meta); err != nil {
		t.Fatalf("%s: %v", action, err)
	}
	return s
}

func is(p *string, want string) bool { return p != nil && *p == want }

func appendInTx(ctx context.Context, t *testing.T, pool *pgxpool.Pool, entries ...kernel.AuditEntry) {
	t.Helper()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := auditlog.Append(ctx, tx, entries); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestAppendFillsTheContextFromCtx(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	ctx := kernel.WithAuditContext(context.Background(), kernel.AuditContext{IP: "203.0.113.7", RequestID: "r1", Via: kernel.AuditViaSession})
	actor, target := "6f1c2a3e-1b2c-4d5e-8f90-123456789abc", "gitea"
	appendInTx(ctx, t, pool,
		kernel.AuditEntry{ActorID: &actor, Action: "a.one", Target: &target, Meta: map[string]any{"n": 1}},
		kernel.AuditEntry{Action: "a.two"},
	)
	one := readOne(t, pool, "a.one")
	if !is(one.actor, actor) || !is(one.target, target) || one.meta != `{"n": 1}` ||
		!is(one.ip, "203.0.113.7") || !is(one.requestID, "r1") || !is(one.via, "session") {
		t.Fatalf("a.one: %+v", one)
	}
	two := readOne(t, pool, "a.two")
	if two.actor != nil || two.target != nil || two.meta != "{}" || !is(two.ip, "203.0.113.7") || !is(two.requestID, "r1") || !is(two.via, "session") {
		t.Fatalf("a.two: %+v", two)
	}
}

func TestAppendKeepsExplicitFields(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	ctx := kernel.WithAuditContext(context.Background(), kernel.AuditContext{IP: "203.0.113.7", RequestID: "r1", Via: kernel.AuditViaSession})
	appendInTx(ctx, t, pool, kernel.AuditEntry{Action: "a.explicit", IP: "2001:db8::5", RequestID: "r9", Via: kernel.AuditViaSystem})
	got := readOne(t, pool, "a.explicit")
	if !is(got.ip, "2001:db8::5") || !is(got.requestID, "r9") || !is(got.via, "system") {
		t.Fatalf("a.explicit: %+v", got)
	}
	// Nothing in the context and nothing given: NULL, not an empty string.
	appendInTx(context.Background(), t, pool, kernel.AuditEntry{Action: "a.bare"})
	bare := readOne(t, pool, "a.bare")
	if bare.ip != nil || bare.requestID != nil || bare.via != nil {
		t.Fatalf("a.bare: %+v", bare)
	}
}

func TestAppendStoresAnUnparsableIPAsNull(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	ctx := kernel.WithAuditContext(context.Background(), kernel.AuditContext{IP: "unknown", RequestID: "r1"})
	appendInTx(ctx, t, pool, kernel.AuditEntry{Action: "a.unknown-ip"}, kernel.AuditEntry{Action: "a.zone", IP: "fe80::1%eth0"})
	if got := readOne(t, pool, "a.unknown-ip"); got.ip != nil || !is(got.requestID, "r1") {
		t.Fatalf("a.unknown-ip: %+v", got)
	}
	// A zone is dropped (inet has none); the address stays.
	if got := readOne(t, pool, "a.zone"); !is(got.ip, "fe80::1") {
		t.Fatalf("a.zone: %+v", got)
	}
}

func TestAppendWritesNothingWhenTheTransactionRollsBack(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := auditlog.Append(ctx, tx, []kernel.AuditEntry{{Action: "a.rolled-back"}}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from platform.audit_log`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d records after a rollback, %v", n, err)
	}
	// No entries, no query: a transaction already aborted is not touched.
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `select 1/0`); err == nil {
		t.Fatal("division by zero succeeded")
	}
	if err := auditlog.Append(ctx, tx, nil); err != nil {
		t.Fatalf("no entries ran a query: %v", err)
	}
	if err := auditlog.Append(ctx, tx, []kernel.AuditEntry{{Action: "a.x"}}); err == nil {
		t.Fatal("an append in an aborted transaction succeeded")
	}
}

func TestAppendRefusesAMetaThatIsNotJSON(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	err = auditlog.Append(ctx, tx, []kernel.AuditEntry{{Action: "a.bad", Meta: map[string]any{"f": func() {}}}})
	if err == nil {
		t.Fatal("a meta that is not JSON was written")
	}
	var jerr interface{ Unwrap() error }
	if !errors.As(err, &jerr) {
		t.Fatalf("error %v does not wrap the cause", err)
	}
}
