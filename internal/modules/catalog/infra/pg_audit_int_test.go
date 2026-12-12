//go:build integration

package infra

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The audit records of a change are written by the repository in the change's transaction
// (auditlog.Append on its tx): never through a second pool connection, never without the change.

type auditRow struct {
	ActorID   *string
	Action    string
	Target    *string
	Meta      map[string]any
	IP        *string
	RequestID *string
	Via       *string
}

func auditRows(t *testing.T, pool *pgxpool.Pool) []auditRow {
	t.Helper()
	rows, err := pool.Query(context.Background(), `select actor_id::text, action, target, meta, host(ip), request_id, via
		from platform.audit_log order by id`)
	mustOK(t, err)
	defer rows.Close()
	out := []auditRow{}
	for rows.Next() {
		var r auditRow
		mustOK(t, rows.Scan(&r.ActorID, &r.Action, &r.Target, &r.Meta, &r.IP, &r.RequestID, &r.Via))
		out = append(out, r)
	}
	mustOK(t, rows.Err())
	return out
}

func auditActionsOf(rows []auditRow) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, r.Action)
	}
	return out
}

func entry(action, target string, meta map[string]any) kernel.AuditEntry {
	actor := adminA
	return kernel.AuditEntry{ActorID: &actor, Action: action, Target: &target, Meta: meta}
}

// singleConnection is a pool of exactly one connection on the same database: a write that needed
// a second connection for its audit would wait for itself until the context ends.
func singleConnection(t *testing.T, pool *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	cfg := pool.Config()
	cfg.MaxConns, cfg.MinConns = 1, 0
	one, err := pgxpool.NewWithConfig(context.Background(), cfg)
	mustOK(t, err)
	t.Cleanup(one.Close)
	return one
}

// failAuditInserts makes every insert into platform.audit_log raise, as a failing audit write would.
func failAuditInserts(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	exec(t, pool, `create function test_fail_audit() returns trigger language plpgsql as $$
		begin raise exception 'audit insert refused by the test'; end $$`)
	exec(t, pool, `create trigger fail_audit before insert on platform.audit_log
		for each row execute function test_fail_audit()`)
}

func TestServerSaveWritesAuditInTheSameTransaction(t *testing.T) {
	pool, _ := setup(t)
	r := NewPg(singleConnection(t, pool))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ctx = kernel.WithAuditContext(ctx, kernel.AuditContext{IP: "203.0.113.7", RequestID: "req-1", Via: kernel.AuditViaSession})

	s := newServer(t, "gitea", withAuth(sharedAuth))
	mustOK(t, s.SetSealedSecret([]byte{1}, t0))
	mustOK(t, r.Servers.Create(ctx, s, kernel.Effects{Events: s.PullEvents(), Audit: []kernel.AuditEntry{
		entry("server.create", "gitea", map[string]any{"auth": "shared_secret"}), entry("server.secret_set", "gitea", nil),
	}}))
	l := load(t, r, "gitea")
	l.SetStatus(domain.StatusDisabled, t1)
	mustOK(t, r.Servers.Save(ctx, l, kernel.Effects{Events: l.PullEvents(), Audit: []kernel.AuditEntry{
		entry("server.status", "gitea", map[string]any{"status": "disabled"}),
	}}))
	mustOK(t, r.Servers.SaveSyncState(ctx, "gitea", domain.SyncFailureRecord(domain.Problem(domain.FailureTimeout), t1), []kernel.AuditEntry{
		entry("server.sync", "gitea", map[string]any{"error": "timeout"}),
	}))
	_, err := r.Tools.ApplySnapshot(ctx, "gitea", []domain.ToolSnapshot{snap("a")}, t1)
	mustOK(t, err)
	tool := mustTool(t, r, "gitea", "a")
	_, err = tool.SetHidden(true, t2)
	mustOK(t, err)
	mustOK(t, r.Tools.Save(ctx, tool, kernel.Effects{Events: tool.PullEvents(), Audit: []kernel.AuditEntry{entry("tool.hide", "gitea.a", nil)}}))

	got := auditRows(t, pool)
	equal(t, auditActionsOf(got), []string{"server.create", "server.secret_set", "server.status", "server.sync", "tool.hide"})
	ip, req, via, actor, target := "203.0.113.7", "req-1", "session", adminA, "gitea"
	want := auditRow{ActorID: &actor, Action: "server.status", Target: &target, Meta: map[string]any{"status": "disabled"}, IP: &ip, RequestID: &req, Via: &via}
	if !reflect.DeepEqual(got[2], want) {
		t.Fatalf("row = %+v", got[2])
	}
	if got[1].Meta == nil || len(got[1].Meta) != 0 {
		t.Fatalf("an entry without meta is stored with {}: %+v", got[1].Meta)
	}

	t.Run("the records are visible only with the change, after commit", func(t *testing.T) {
		exec(t, pool, `truncate platform.audit_log`)
		seen := -1
		repo := &pgServers{pool: singleConnection(t, pool), afterEvents: func() error {
			seen = len(auditRows(t, pool)) // another connection, while the transaction is open
			return nil
		}}
		l := load(t, r, "gitea")
		l.SetStatus(domain.StatusActive, t2)
		mustOK(t, repo.Save(ctx, l, kernel.Effects{Events: l.PullEvents(), Audit: []kernel.AuditEntry{entry("server.status", "gitea", nil)}}))
		if seen != 0 || len(auditRows(t, pool)) != 1 {
			t.Fatalf("seen %d during the transaction, %d after", seen, len(auditRows(t, pool)))
		}
	})
}

func TestAFailedAuditInsertRollsTheSaveBack(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	create(t, r, newServer(t, "gitea"))
	_, err := r.Tools.ApplySnapshot(ctx, "gitea", []domain.ToolSnapshot{snap("a")}, t0)
	mustOK(t, err)
	clearOutbox(t, pool)
	failAuditInserts(t, pool)

	t.Run("Save", func(t *testing.T) {
		l := load(t, r, "gitea")
		l.SetStatus(domain.StatusDisabled, t1)
		if err := r.Servers.Save(ctx, l, kernel.Effects{Events: l.PullEvents(), Audit: []kernel.AuditEntry{entry("server.status", "gitea", nil)}}); err == nil {
			t.Fatal("saved without its audit record")
		}
		got := load(t, r, "gitea")
		if got.Version() != 0 || got.Status() != domain.StatusActive || len(outboxRows(t, pool)) != 0 {
			t.Fatalf("version %d, status %s, events %d", got.Version(), got.Status(), len(outboxRows(t, pool)))
		}
	})
	t.Run("Create", func(t *testing.T) {
		s := newServer(t, "other")
		if err := r.Servers.Create(ctx, s, kernel.Effects{Events: s.PullEvents(), Audit: []kernel.AuditEntry{entry("server.create", "other", nil)}}); err == nil {
			t.Fatal("created without its audit record")
		}
		if got, err := r.Servers.FindBySlug(ctx, "other"); err != nil || got != nil || len(outboxRows(t, pool)) != 0 {
			t.Fatalf("server %v (%v), events %d", got, err, len(outboxRows(t, pool)))
		}
	})
	t.Run("SaveSyncState", func(t *testing.T) {
		if err := r.Servers.SaveSyncState(ctx, "gitea", domain.SyncFailureRecord(domain.Problem(domain.FailureTimeout), t1), []kernel.AuditEntry{entry("server.sync", "gitea", nil)}); err == nil {
			t.Fatal("sync state saved without its audit record")
		}
		if got := load(t, r, "gitea"); got.LastSyncAt() != nil || got.LastSyncError() != nil {
			t.Fatalf("sync state stayed: %v %v", got.LastSyncAt(), got.LastSyncError())
		}
	})
	t.Run("Tool.Save", func(t *testing.T) {
		tool := mustTool(t, r, "gitea", "a")
		_, err := tool.SetHidden(true, t1)
		mustOK(t, err)
		if err := r.Tools.Save(ctx, tool, kernel.Effects{Events: tool.PullEvents(), Audit: []kernel.AuditEntry{entry("tool.hide", "gitea.a", nil)}}); err == nil {
			t.Fatal("tool saved without its audit record")
		}
		if mustTool(t, r, "gitea", "a").Hidden() || len(outboxRows(t, pool)) != 0 {
			t.Fatal("hidden or events survived the rollback")
		}
	})
	t.Run("a write without records does not touch the audit log", func(t *testing.T) {
		mustOK(t, r.Servers.SaveSyncState(ctx, "gitea", domain.SyncSuccess(nil, t2, ""), nil))
	})
}

func TestServerConflictWritesNoAudit(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	create(t, r, newServer(t, "gitea"))
	first, stale := load(t, r, "gitea"), load(t, r, "gitea")
	first.SetStatus(domain.StatusDisabled, t1)
	mustOK(t, save(t, r, first))
	stale.SetStatus(domain.StatusDisabled, t1)
	err := r.Servers.Save(ctx, stale, kernel.Effects{Events: stale.PullEvents(), Audit: []kernel.AuditEntry{entry("server.status", "gitea", nil)}})
	wantCode(t, err, domain.CodeServerConflict, `server "gitea" was changed meanwhile; reload it and try again`)
	ghost := newServer(t, "ghost")
	wantCode(t, r.Servers.Save(ctx, ghost, kernel.Effects{Audit: []kernel.AuditEntry{entry("server.update", "ghost", nil)}}), domain.CodeNotFound, `server "ghost" not found`)
	wantCode(t, r.Servers.SaveSyncState(ctx, "ghost", domain.SyncSuccess(nil, t0, ""), []kernel.AuditEntry{entry("server.sync", "ghost", nil)}), domain.CodeNotFound, `server "ghost" not found`)
	gone := domain.RehydrateTool(domain.ToolState{ToolSnapshot: snap("ghost"), Server: "gitea"})
	wantCode(t, r.Tools.Save(ctx, gone, kernel.Effects{Audit: []kernel.AuditEntry{entry("tool.hide", "gitea.ghost", nil)}}), domain.CodeNotFound, `tool "gitea.ghost" not found`)
	if rows := auditRows(t, pool); len(rows) != 0 {
		t.Fatalf("audit rows = %+v", rows)
	}
}

// An attempt older than the stored one leaves the sync state as it is (Server.ApplySync), but it
// happened: its record is written, as it was when the record followed the state write.
func TestAnOlderSyncAttemptStillWritesItsRecord(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	create(t, r, newServer(t, "gitea"))
	mustOK(t, r.Servers.SaveSyncState(ctx, "gitea", domain.SyncSuccess(nil, t1, ""), nil))
	mustOK(t, r.Servers.SaveSyncState(ctx, "gitea", domain.SyncFailureRecord(domain.Problem(domain.FailureTimeout), t0), []kernel.AuditEntry{entry("server.sync", "gitea", nil)}))
	if got := load(t, r, "gitea"); got.LastSyncError() != nil || !got.LastSyncAt().Equal(t1) {
		t.Fatalf("the older attempt changed the state: %v %v", got.LastSyncAt(), got.LastSyncError())
	}
	equal(t, auditActionsOf(auditRows(t, pool)), []string{"server.sync"})
}

func equal(t *testing.T, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
