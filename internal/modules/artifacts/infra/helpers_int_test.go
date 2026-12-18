//go:build integration

package infra

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	t0 = time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	t1 = time.Date(2026, 12, 13, 11, 0, 0, 0, time.UTC)
)

const adminA = "22222222-2222-2222-2222-222222222222"

func setup(t *testing.T) (*pgxpool.Pool, Repos) {
	t.Helper()
	pool := pgtest.StartMigrated(t)
	return pool, NewPg(pool)
}

func mustOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantCode(t *testing.T, err error, want, msg string) {
	t.Helper()
	de, ok := kernel.AsDomainError(err)
	if !ok || de.Code != want || (msg != "" && de.Message != msg) {
		t.Fatalf("error = %v, want %s %q", err, want, msg)
	}
}

type outboxRow struct {
	Type    string
	Payload map[string]any
}

func outboxRows(t *testing.T, pool *pgxpool.Pool) []outboxRow {
	t.Helper()
	rows, err := pool.Query(context.Background(), `select type, payload from platform.outbox order by id`)
	mustOK(t, err)
	defer rows.Close()
	out := []outboxRow{}
	for rows.Next() {
		var r outboxRow
		mustOK(t, rows.Scan(&r.Type, &r.Payload))
		out = append(out, r)
	}
	mustOK(t, rows.Err())
	return out
}

type auditRow struct {
	ActorID *string
	Action  string
	Target  *string
	Meta    map[string]any
}

func auditRows(t *testing.T, pool *pgxpool.Pool) []auditRow {
	t.Helper()
	rows, err := pool.Query(context.Background(), `select actor_id::text, action, target, meta from platform.audit_log order by id`)
	mustOK(t, err)
	defer rows.Close()
	out := []auditRow{}
	for rows.Next() {
		var r auditRow
		mustOK(t, rows.Scan(&r.ActorID, &r.Action, &r.Target, &r.Meta))
		out = append(out, r)
	}
	mustOK(t, rows.Err())
	return out
}

func auditEntry(action, target string) kernel.AuditEntry {
	actor := adminA
	return kernel.AuditEntry{ActorID: &actor, Action: action, Target: &target}
}

// gate starts every function at once and waits for all of them.
func gate(fns ...func()) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, f := range fns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			f()
		}()
	}
	close(start)
	wg.Wait()
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.After(30 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for !cond() {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		case <-tick.C:
		}
	}
}

// blockedBackends counts the sessions of the test database that wait on another one's lock.
func blockedBackends(pool *pgxpool.Pool) int {
	var n int
	if err := pool.QueryRow(context.Background(), `select count(*) from pg_stat_activity
      where datname = current_database() and cardinality(pg_blocking_pids(pid)) > 0`).Scan(&n); err != nil {
		panic(err)
	}
	return n
}
