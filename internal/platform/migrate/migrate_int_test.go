//go:build integration

package migrate_test

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/ai-pipes/mcp-registry/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// run applies files as the core set.
func run(ctx context.Context, pool *pgxpool.Pool, files fs.FS) ([]string, error) {
	return migrate.Run(ctx, pool, migrate.Set{Name: "core", Files: files})
}

func count(t *testing.T, pool *pgxpool.Pool, query string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func bundled(t *testing.T) []string {
	t.Helper()
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestRunAppliesEveryFileOnceThenNothing(t *testing.T) {
	pool := pgtest.Start(t)
	ctx := context.Background()

	applied, err := run(ctx, pool, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	// Compared with the directory, so a new migration needs no edit here.
	all := bundled(t)
	if len(all) == 0 || all[0] != "0001_platform.sql" || !slices.Contains(all, "0013_access_suspension.sql") || !slices.Equal(applied, all) {
		t.Fatalf("applied %v, bundled %v", applied, all)
	}
	if n := count(t, pool, `select count(*) from platform.schema_migrations`); n != len(all) {
		t.Fatalf("recorded %d", n)
	}

	again, err := run(ctx, pool, migrations.FS)
	if err != nil || len(again) != 0 {
		t.Fatalf("second run: %v %v", again, err)
	}
}

func TestRunRefusesADatabaseNewerThanTheBinary(t *testing.T) {
	pool := pgtest.Start(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `create schema platform;
		create table platform.schema_migrations (name text primary key, applied_at timestamptz not null default now());
		insert into platform.schema_migrations (name) values ('0099_from_the_future.sql'), ('0100_later.sql')`); err != nil {
		t.Fatal(err)
	}

	applied, err := run(ctx, pool, migrations.FS)
	var newer *migrate.NewerDatabaseError
	if !errors.As(err, &newer) || newer.Migration != "0099_from_the_future.sql" {
		t.Fatalf("want NewerDatabaseError for the first unknown name, got %v", err)
	}
	const want = "the database was migrated by a newer version of mcp-registry (unknown migration: 0099_from_the_future.sql); start that version or restore the backup taken before the upgrade"
	if err.Error() != want {
		t.Fatalf("text:\n%s", err.Error())
	}
	if len(applied) != 0 {
		t.Fatalf("applied %v", applied)
	}
	if n := count(t, pool, `select count(*) from platform.schema_migrations`); n != 2 {
		t.Fatalf("recorded %d, want the 2 that were there", n)
	}
	if n := count(t, pool, `select count(*) from information_schema.schemata where schema_name = 'identity'`); n != 0 {
		t.Fatal("a file was applied before the newer-database check")
	}
}

func TestRunRollsBackAFileThatFailsInTheMiddle(t *testing.T) {
	pool := pgtest.Start(t)
	files := fstest.MapFS{
		"0002_bad.sql":  {Data: []byte("create table public.b1 (x int); insert into public.b1 values (1); select 1/0 as marker_value_Q7; create table public.b2 (x int); -- marker_value_Q7")},
		"0001_good.sql": {Data: []byte("create table public.a (x int);")},
		"README.sql":    {Data: []byte("this is not a migration name")},
		"notes.txt":     {Data: []byte("nor is this")},
		"0003_next.sql": {Data: []byte("create table public.c (x int);")},
	}

	applied, err := run(context.Background(), pool, files)
	if err == nil || !strings.Contains(err.Error(), "0002_bad.sql") {
		t.Fatalf("want an error naming the file, got %v", err)
	}
	var me *migrate.MigrationError
	if !errors.As(err, &me) || me.File != "0002_bad.sql" {
		t.Fatalf("want *MigrationError for the file, got %T", err)
	}
	if !strings.Contains(err.Error(), "22012") || strings.Contains(err.Error(), "marker_value_Q7") || strings.Contains(err.Error(), "division") {
		t.Fatalf("message must carry the file and SQLSTATE only: %q", err)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "22012" {
		t.Fatalf("errors.As must reach the driver error, got %v", err)
	}
	if !slices.Equal(applied, []string{"0001_good.sql"}) {
		t.Fatalf("applied %v", applied)
	}
	if n := count(t, pool, `select count(*) from pg_tables where schemaname = 'public' and tablename in ('b1', 'b2', 'c')`); n != 0 {
		t.Fatalf("%d tables of the failed file or later ones exist", n)
	}
	if n := count(t, pool, `select count(*) from platform.schema_migrations where name = '0001_good.sql'`); n != 1 {
		t.Fatal("the file before the failure must stay recorded")
	}
	if n := count(t, pool, `select count(*) from platform.schema_migrations`); n != 1 {
		t.Fatalf("recorded %d names", n)
	}
	if n := count(t, pool, `select count(*) from pg_locks where locktype = 'advisory' and objid = 727002`); n != 0 {
		t.Fatalf("%d advisory locks with key 727002 remain after the failed run", n)
	}
	// The lock is free: a following run with a short deadline gets it and applies the rest.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	delete(files, "0002_bad.sql")
	applied, err = run(ctx, pool, files)
	if err != nil || !slices.Equal(applied, []string{"0003_next.sql"}) {
		t.Fatalf("follow-up run: %v %v", applied, err)
	}
}

func TestRunReportsTheFirstUnknownNameInByteOrder(t *testing.T) {
	pool := pgtest.Start(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `create schema platform;
		create table platform.schema_migrations (name text primary key, applied_at timestamptz not null default now());
		insert into platform.schema_migrations (name) values ('0099_a.sql'), ('0099_B.sql')`); err != nil {
		t.Fatal(err)
	}
	_, err := run(ctx, pool, migrations.FS)
	var newer *migrate.NewerDatabaseError
	if !errors.As(err, &newer) || newer.Migration != "0099_B.sql" {
		t.Fatalf("want 0099_B.sql (byte order), got %v", err)
	}
}

func TestRunAppliesANewMigrationOnTopOfTheKnownOnes(t *testing.T) {
	pool := pgtest.Start(t)
	ctx := context.Background()
	if applied, err := run(ctx, pool, migrations.FS); err != nil || !slices.Equal(applied, bundled(t)) {
		t.Fatalf("%v %v", applied, err)
	}
	merged := fstest.MapFS{"0099_extra.sql": {Data: []byte("create table public.extra (x int);")}}
	for _, name := range bundled(t) {
		b, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		merged[name] = &fstest.MapFile{Data: b}
	}
	applied, err := run(ctx, pool, merged)
	if err != nil || !slices.Equal(applied, []string{"0099_extra.sql"}) {
		t.Fatalf("%v %v", applied, err)
	}
	if n := count(t, pool, `select count(*) from platform.schema_migrations`); n != len(bundled(t))+1 {
		t.Fatalf("recorded %d", n)
	}
}

func TestRunNeedsNoMigrationFilesToBeUnderSomeDirectory(t *testing.T) {
	pool := pgtest.Start(t)
	applied, err := run(context.Background(), pool, fstest.MapFS{})
	if err != nil || len(applied) != 0 {
		t.Fatalf("%v %v", applied, err)
	}
}

func TestConcurrentRunsApplyEachFileExactlyOnce(t *testing.T) {
	address := pgtest.StartURL(t)
	// Slow files, so that the second run really waits on the first one's lock.
	files := fstest.MapFS{}
	for _, name := range []string{"0001_a.sql", "0002_b.sql", "0003_c.sql"} {
		files[name] = &fstest.MapFile{Data: []byte("select pg_sleep(0.3); create table public.t_" + name[:4] + " (x int);")}
	}

	var wg sync.WaitGroup
	results := make([][]string, 2)
	errs := make([]error, 2)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pool, err := db.Open(context.Background(), address, nil, db.Options{})
			if err != nil {
				errs[i] = err
				return
			}
			defer pool.Close()
			results[i], errs[i] = run(context.Background(), pool, files)
		}()
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	// The lock spans the whole run, not each file: one run did everything, the other nothing.
	if len(results[0])+len(results[1]) != 3 || (len(results[0]) != 0 && len(results[1]) != 0) {
		t.Fatalf("one run must apply all files and the other none, got %v and %v", results[0], results[1])
	}
	all := slices.Concat(results[0], results[1])
	slices.Sort(all)
	if !slices.Equal(all, []string{"0001_a.sql", "0002_b.sql", "0003_c.sql"}) {
		t.Fatalf("applied %v and %v: every file must be applied exactly once between them", results[0], results[1])
	}
}

// holdLock takes the migration advisory lock on its own connection, as another server would.
func holdLock(t *testing.T, address string) (release func()) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `select pg_advisory_lock(727002)`); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release = func() {
		once.Do(func() {
			_, _ = conn.Exec(ctx, `select pg_advisory_unlock(727002)`)
			_ = conn.Close(ctx)
		})
	}
	t.Cleanup(release)
	return release
}

// waitForQuery polls pg_stat_activity until a backend runs a query containing needle.
func waitForQuery(t *testing.T, pool *pgxpool.Pool, needle string) {
	t.Helper()
	deadline := time.After(30 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		if count(t, pool, `select count(*) from pg_stat_activity where state = 'active' and query like '%`+needle+`%' and pid <> pg_backend_pid()`) > 0 {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("no backend ran %q", needle)
		case <-tick.C:
		}
	}
}

func TestRunStopsWaitingForTheLockWhenCancelled(t *testing.T) {
	address := pgtest.StartURL(t)
	release := holdLock(t, address)
	pool, err := db.Open(context.Background(), address, nil, db.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		applied []string
		err     error
	}
	done := make(chan result, 1)
	go func() {
		a, err := run(ctx, pool, migrations.FS)
		done <- result{a, err}
	}()
	waitForQuery(t, pool, "pg_advisory_lock")
	cancel()
	select {
	case r := <-done:
		if !errors.Is(r.err, context.Canceled) || len(r.applied) != 0 {
			t.Fatalf("applied %v, err %v", r.applied, r.err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Run kept waiting for the lock after the context was cancelled")
	}

	// Nothing was applied, and the interrupted waiter does not keep the lock once the holder lets go.
	release()
	again, err := run(context.Background(), pool, migrations.FS)
	if err != nil || !slices.Equal(again, bundled(t)) {
		t.Fatalf("run after the holder released: %v %v", again, err)
	}
}

func TestRunAlreadyCancelledAppliesNothing(t *testing.T) {
	pool := pgtest.Start(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	applied, err := run(ctx, pool, migrations.FS)
	if !errors.Is(err, context.Canceled) || len(applied) != 0 {
		t.Fatalf("applied %v, err %v", applied, err)
	}
}

func TestRunFinishesWhatItBeganWhenCancelledWhileApplying(t *testing.T) {
	address := pgtest.StartURL(t)
	pool, err := db.Open(context.Background(), address, nil, db.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	files := fstest.MapFS{
		"0001_slow.sql": {Data: []byte("select pg_sleep(1); create table public.t_slow (x int);")},
		"0002_next.sql": {Data: []byte("create table public.t_next (x int);")},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		applied []string
		err     error
	}
	done := make(chan result, 1)
	go func() {
		a, err := run(ctx, pool, files)
		done <- result{a, err}
	}()
	waitForQuery(t, pool, "pg_sleep")
	cancel()
	r := <-done
	if r.err != nil || !slices.Equal(r.applied, []string{"0001_slow.sql", "0002_next.sql"}) {
		t.Fatalf("a run that began must finish: applied %v, err %v", r.applied, r.err)
	}
}

// A pool's statement timeout (DB_STATEMENT_TIMEOUT_MS) must not cut a slow migration, and the
// connection that ran it goes back to the pool with the timeout again.
func TestRunIgnoresThePoolsStatementTimeoutAndRestoresIt(t *testing.T) {
	pool, err := db.Open(context.Background(), pgtest.StartURL(t), nil, db.Options{MaxConns: 1, StatementTimeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	files := fstest.MapFS{"0001_slow.sql": {Data: []byte(`select pg_sleep(0.4); create table public.slow_done (id int);`)}}
	applied, err := run(context.Background(), pool, files)
	if err != nil || len(applied) != 1 {
		t.Fatalf("applied %v, err %v", applied, err)
	}
	var shown string
	if err := pool.QueryRow(context.Background(), `show statement_timeout`).Scan(&shown); err != nil || shown != "100ms" {
		t.Fatalf("statement_timeout after the run = %q, %v", shown, err)
	}
}

// upTo is the bundled migrations whose names sort before stop: a database as an older release left it.
func upTo(t *testing.T, stop string) fstest.MapFS {
	t.Helper()
	m := fstest.MapFS{}
	for _, name := range bundled(t) {
		if name >= stop {
			continue
		}
		b, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		m[name] = &fstest.MapFile{Data: b}
	}
	return m
}

func TestTokenExpiryMigrationRevokesLiveTokens(t *testing.T) {
	pool := pgtest.Start(t)
	ctx := context.Background()
	if applied, err := run(ctx, pool, upTo(t, "0011_token_expiry.sql")); err != nil || len(applied) != 10 {
		t.Fatalf("%v %v", applied, err)
	}
	var userID string
	if err := pool.QueryRow(ctx, `insert into identity.users (oidc_sub, name, role) values ('a', 'A', 'member') returning id::text`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		insert into identity.tokens (user_id, name, prefix, hash, revoked_at) values
		  ($1, 'live', 'sk_live', repeat('a', 64), null),
		  ($1, 'old', 'sk_old', repeat('b', 64), now() - interval '1 day')`, userID); err != nil {
		t.Fatal(err)
	}
	// 0011 and whatever this tree adds after it.
	if applied, err := run(ctx, pool, migrations.FS); err != nil || len(applied) == 0 || applied[0] != "0011_token_expiry.sql" || !slices.Equal(applied, bundled(t)[10:]) {
		t.Fatalf("%v %v", applied, err)
	}
	type row struct {
		revokedAt *time.Time
		reason    *string
		expiresAt *time.Time
	}
	read := func(name string) row {
		t.Helper()
		var r row
		if err := pool.QueryRow(ctx, `select revoked_at, revoked_reason, expires_at from identity.tokens where name = $1`, name).
			Scan(&r.revokedAt, &r.reason, &r.expiresAt); err != nil {
			t.Fatal(err)
		}
		return r
	}
	live, old := read("live"), read("old")
	if live.revokedAt == nil || live.reason == nil || *live.reason != "upgrade" || live.expiresAt == nil {
		t.Fatalf("live token after 0011: %+v", live)
	}
	if old.revokedAt == nil || time.Since(*old.revokedAt) < 23*time.Hour || old.reason != nil || old.expiresAt == nil {
		t.Fatalf("revoked token after 0011: %+v", old)
	}
	if _, err := pool.Exec(ctx, `update identity.tokens set revoked_reason = 'other' where name = 'live'`); err == nil {
		t.Fatal("an unknown revoked_reason was accepted")
	}
	if _, err := pool.Exec(ctx, `insert into identity.tokens (user_id, name, prefix, hash) values ($1, 'x', 'sk_x', repeat('c', 64))`, userID); err == nil {
		t.Fatal("a token without expires_at was accepted")
	}
}

// 0015 adds connections.pending.started_by: an attempt a 2.1 server left (no starter) reads as the
// account's own, and the column takes an admin's id.
func TestPendingStartedByMigrationKeepsOldAttempts(t *testing.T) {
	pool := pgtest.Start(t)
	ctx := context.Background()
	if _, err := run(ctx, pool, upTo(t, "0015_pending_started_by.sql")); err != nil {
		t.Fatal(err)
	}
	const owner, admin = "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
	if _, err := pool.Exec(ctx, `insert into connections.pending (state, user_id, server, code_verifier, issued_for, expires_at)
	  values ('old', $1, 'gitea', 'v', 'fp', now() + interval '10 minutes')`, owner); err != nil {
		t.Fatal(err)
	}
	if applied, err := run(ctx, pool, migrations.FS); err != nil || !slices.Contains(applied, "0015_pending_started_by.sql") {
		t.Fatalf("%v %v", applied, err)
	}
	var startedBy *string
	if err := pool.QueryRow(ctx, `select started_by::text from connections.pending where state = 'old'`).Scan(&startedBy); err != nil || startedBy != nil {
		t.Fatalf("started_by of a 2.1 attempt: %v %v, want NULL", startedBy, err)
	}
	if _, err := pool.Exec(ctx, `insert into connections.pending (state, user_id, server, code_verifier, issued_for, expires_at, started_by)
	  values ('new', $1, 'gitea', 'v', 'fp', now() + interval '10 minutes', $2)`, owner, admin); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `select count(*) from connections.pending where coalesce(started_by, user_id) = '`+admin+`'`); n != 1 {
		t.Fatalf("attempts started by the admin: %d", n)
	}
}

// 0016 adds the request context to platform.audit_log (ip, request_id, via) and its indexes: a
// record written before it reads with NULL in the new columns, and via takes only the known ways.
func TestAuditContextMigrationKeepsOldRows(t *testing.T) {
	pool := pgtest.Start(t)
	ctx := context.Background()
	if _, err := run(ctx, pool, upTo(t, "0016_audit_context.sql")); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into platform.audit_log (action, meta) values ('old.record', '{"via":"scheduler"}')`); err != nil {
		t.Fatal(err)
	}
	if applied, err := run(ctx, pool, migrations.FS); err != nil || !slices.Contains(applied, "0016_audit_context.sql") {
		t.Fatalf("%v %v", applied, err)
	}
	var ip, requestID, via *string
	var meta string
	if err := pool.QueryRow(ctx, `select ip::text, request_id, via, meta::text from platform.audit_log where action = 'old.record'`).
		Scan(&ip, &requestID, &via, &meta); err != nil {
		t.Fatal(err)
	}
	if ip != nil || requestID != nil || via != nil || meta != `{"via": "scheduler"}` {
		t.Fatalf("an old record after 0016: ip=%v request_id=%v via=%v meta=%s", ip, requestID, via, meta)
	}
	for _, v := range []string{"session", "token", "cli", "scheduler", "system"} {
		if _, err := pool.Exec(ctx, `insert into platform.audit_log (action, via, ip, request_id) values ('new', $1, '2001:db8::1', 'r')`, v); err != nil {
			t.Errorf("via %q refused: %v", v, err)
		}
	}
	if _, err := pool.Exec(ctx, `insert into platform.audit_log (action, via) values ('new', 'other')`); err == nil {
		t.Error("an unknown via was accepted")
	}
	for _, idx := range []string{"audit_log_at_idx", "audit_log_actor_idx", "audit_log_action_idx"} {
		if n := count(t, pool, `select count(*) from pg_indexes where schemaname = 'platform' and indexname = '`+idx+`'`); n != 1 {
			t.Errorf("index %s: %d", idx, n)
		}
	}
}

// 0017 adds the request id to the call log: a row written before reads NULL there, a new one
// keeps its id.
func TestCallRequestIDMigrationKeepsOldRows(t *testing.T) {
	pool := pgtest.Start(t)
	ctx := context.Background()
	if _, err := run(ctx, pool, upTo(t, "0017_call_request_id.sql")); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into gateway.calls (user_id, server, tool, started_at, duration_ms, outcome)
      values ('00000000-0000-4000-8000-000000000001', 'old', 'echo', now(), 1, 'ok')`); err != nil {
		t.Fatal(err)
	}
	if applied, err := run(ctx, pool, migrations.FS); err != nil || !slices.Contains(applied, "0017_call_request_id.sql") {
		t.Fatalf("%v %v", applied, err)
	}
	var requestID *string
	if err := pool.QueryRow(ctx, `select request_id from gateway.calls where server = 'old'`).Scan(&requestID); err != nil || requestID != nil {
		t.Fatalf("an old row after 0017: request_id=%v err=%v", requestID, err)
	}
	if _, err := pool.Exec(ctx, `insert into gateway.calls (user_id, server, tool, started_at, duration_ms, outcome, request_id)
      values ('00000000-0000-4000-8000-000000000001', 'new', 'echo', now(), 1, 'ok', 'r-1')`); err != nil {
		t.Fatal(err)
	}
}

// 0019 adds the OAuth tables and the via oauth: records written before it read unchanged, every
// earlier via is still accepted, oauth is accepted, an unknown one still refused.
func TestOAuthMigrationKeepsAuditRecords(t *testing.T) {
	pool := pgtest.Start(t)
	ctx := context.Background()
	if _, err := run(ctx, pool, upTo(t, "0019_oauth.sql")); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into platform.audit_log (action, meta, via, ip, request_id)
	  values ('old.session', '{"k":1}', 'session', '203.0.113.7', 'r-1'), ('old.none', '{}', null, null, null)`); err != nil {
		t.Fatal(err)
	}
	if applied, err := run(ctx, pool, migrations.FS); err != nil || !slices.Contains(applied, "0019_oauth.sql") {
		t.Fatalf("%v %v", applied, err)
	}
	var via, ip, requestID *string
	var meta string
	if err := pool.QueryRow(ctx, `select via, host(ip), request_id, meta::text from platform.audit_log where action = 'old.session'`).
		Scan(&via, &ip, &requestID, &meta); err != nil {
		t.Fatal(err)
	}
	if via == nil || *via != "session" || ip == nil || *ip != "203.0.113.7" || requestID == nil || *requestID != "r-1" || meta != `{"k": 1}` {
		t.Fatalf("an old record after 0019: via=%v ip=%v request_id=%v meta=%s", via, ip, requestID, meta)
	}
	if n := count(t, pool, `select count(*) from platform.audit_log where action = 'old.none' and via is null`); n != 1 {
		t.Fatalf("an old record without via: %d", n)
	}
	for _, v := range []string{"session", "token", "cli", "scheduler", "system", "oauth"} {
		if _, err := pool.Exec(ctx, `insert into platform.audit_log (action, via) values ('new', $1)`, v); err != nil {
			t.Errorf("via %q refused: %v", v, err)
		}
	}
	if _, err := pool.Exec(ctx, `insert into platform.audit_log (action, via) values ('new', 'other')`); err == nil {
		t.Error("an unknown via was accepted")
	}
	for _, tbl := range []string{"oauth_clients", "oauth_requests", "oauth_codes", "oauth_grants", "oauth_tokens"} {
		if n := count(t, pool, `select count(*) from information_schema.tables where table_schema = 'identity' and table_name = '`+tbl+`'`); n != 1 {
			t.Errorf("table identity.%s: %d", tbl, n)
		}
	}
	if _, err := pool.Exec(ctx, `insert into identity.oauth_clients (name, redirect_uris) values ('c', '{}')`); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `select count(*) from identity.oauth_clients where application_type = 'native'`); n != 1 {
		t.Errorf("a client without application_type is not native: %d", n)
	}
	if _, err := pool.Exec(ctx, `insert into identity.oauth_clients (name, redirect_uris, application_type) values ('c', '{}', 'desktop')`); err == nil {
		t.Error("an unknown application_type was accepted")
	}
	if _, err := pool.Exec(ctx, `insert into identity.oauth_tokens (hash, grant_id, kind, expires_at)
	  values ('h', '00000000-0000-4000-8000-000000000001', 'other', now())`); err == nil {
		t.Error("a token of an unknown kind (or an unknown chain) was accepted")
	}
}

func recordNames(t *testing.T, pool *pgxpool.Pool, names ...string) {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `create schema if not exists platform;
		create table if not exists platform.schema_migrations (name text primary key, applied_at timestamptz not null default now())`); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if _, err := pool.Exec(ctx, `insert into platform.schema_migrations (name) values ($1)`, n); err != nil {
			t.Fatal(err)
		}
	}
}

func coreSet() migrate.Set { return migrate.Set{Name: "core", Files: migrations.FS} }

func TestRunIgnoresAnUnshippedSet(t *testing.T) {
	pool := pgtest.Start(t)
	ctx := context.Background()
	if _, err := migrate.Run(ctx, pool, coreSet()); err != nil {
		t.Fatal(err)
	}
	recordNames(t, pool, "ee_0001_x.sql")
	applied, err := migrate.Run(ctx, pool, coreSet())
	if err != nil || len(applied) != 0 {
		t.Fatalf("%v %v", applied, err)
	}
}

func TestRunRefusesAnUnknownNameOfAShippedSet(t *testing.T) {
	pool := pgtest.Start(t)
	ctx := context.Background()
	ee := migrate.Set{Name: "ee", Files: fstest.MapFS{"ee_0001_x.sql": {Data: []byte("create table public.ee_t (x int);")}}}
	if _, err := migrate.Run(ctx, pool, coreSet(), ee); err != nil {
		t.Fatal(err)
	}
	recordNames(t, pool, "ee_0002_y.sql")
	_, err := migrate.Run(ctx, pool, coreSet(), ee)
	var newer *migrate.NewerDatabaseError
	if !errors.As(err, &newer) || newer.Migration != "ee_0002_y.sql" {
		t.Fatalf("want NewerDatabaseError ee_0002_y.sql, got %v", err)
	}
}

func TestRunRefusesANameOfNoKnownShape(t *testing.T) {
	for _, name := range []string{"foo.sql", "EE_0001_x.sql", "ee_01_x.sql"} {
		pool := pgtest.Start(t)
		recordNames(t, pool, name)
		_, err := migrate.Run(context.Background(), pool, coreSet())
		var newer *migrate.NewerDatabaseError
		if !errors.As(err, &newer) || newer.Migration != name {
			t.Fatalf("%s: want NewerDatabaseError, got %v", name, err)
		}
	}
}

func TestRunAppliesSetsInOrder(t *testing.T) {
	pool := pgtest.Start(t)
	core := migrate.Set{Name: "core", Files: fstest.MapFS{"0001_a.sql": {Data: []byte("create table public.base (x int primary key);")}}}
	ee := migrate.Set{Name: "ee", Files: fstest.MapFS{"ee_0001_b.sql": {Data: []byte("create table public.child (x int references public.base (x));")}}}
	applied, err := migrate.Run(context.Background(), pool, core, ee)
	if err != nil || !slices.Equal(applied, []string{"0001_a.sql", "ee_0001_b.sql"}) {
		t.Fatalf("%v %v", applied, err)
	}
}

func TestRunStillRefusesANewerCoreMigration(t *testing.T) {
	pool := pgtest.Start(t)
	recordNames(t, pool, "0099_x.sql")
	_, err := migrate.Run(context.Background(), pool, coreSet())
	var newer *migrate.NewerDatabaseError
	if !errors.As(err, &newer) || newer.Migration != "0099_x.sql" {
		t.Fatalf("got %v", err)
	}
}

// 0020 adds the tables the replicas share: the leader lease and the rate limiter counters.
func TestReplicasMigrationAddsTheSharedTables(t *testing.T) {
	pool := pgtest.Start(t)
	ctx := context.Background()
	if _, err := run(ctx, pool, upTo(t, "0020_replicas.sql")); err != nil {
		t.Fatal(err)
	}
	if applied, err := run(ctx, pool, migrations.FS); err != nil || !slices.Contains(applied, "0020_replicas.sql") {
		t.Fatalf("%v %v", applied, err)
	}
	if _, err := pool.Exec(ctx, `insert into platform.leases (name, holder, holder_started_at, expires_at) values ('leader', 'a', now(), now() + interval '15 seconds')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into platform.leases (name, holder, holder_started_at, expires_at) values ('leader', 'b', now(), now())`); err == nil {
		t.Fatal("a second lease of the same name was accepted")
	}
	if _, err := pool.Exec(ctx, `insert into platform.leases (name, holder_started_at, expires_at) values ('other', now(), now())`); err == nil {
		t.Fatal("a lease without a holder was accepted")
	}
	for _, table := range []string{"platform.job_runs", "platform.instances"} {
		if n := count(t, pool, `select count(*) from (select to_regclass('`+table+`') as r) x where r is not null`); n != 0 {
			t.Fatalf("%s exists", table)
		}
	}
	if _, err := pool.Exec(ctx, `insert into identity.rate_limits (name, key, window_start) values ('token_auth', '203.0.113.7', now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into identity.rate_limits (name, key, window_start) values ('token_auth', '203.0.113.7', now())`); err == nil {
		t.Fatal("a second counter for the same limiter and key was accepted")
	}
}

// 0021 adds the directory columns of identity.users and lets an audit record say it came through
// the SCIM interface.
func TestMigration0021AddsDirectoryColumns(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	ctx := context.Background()
	type col struct{ typ, nullable, def string }
	want := map[string]col{
		"directory_managed": {"boolean", "NO", "false"},
		"blocked":           {"boolean", "NO", "false"},
		"directory_active":  {"boolean", "NO", "true"},
	}
	rows, err := pool.Query(ctx, `select column_name, data_type, is_nullable, coalesce(column_default, '') from information_schema.columns where table_schema = 'identity' and table_name = 'users' and column_name = any($1)`, []string{"directory_managed", "blocked", "directory_active"})
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var name string
		var c col
		if err := rows.Scan(&name, &c.typ, &c.nullable, &c.def); err != nil {
			t.Fatal(err)
		}
		if want[name] != c {
			t.Errorf("column %s: got %+v, want %+v", name, c, want[name])
		}
		seen++
	}
	if seen != len(want) {
		t.Fatalf("found %d of %d directory columns", seen, len(want))
	}
	if _, err := pool.Exec(ctx, `insert into platform.audit_log (action, via) values ('scim.test', 'scim')`); err != nil {
		t.Errorf("via scim refused: %v", err)
	}
	if _, err := pool.Exec(ctx, `insert into platform.audit_log (action, via) values ('other.test', 'other')`); err == nil {
		t.Error("via other accepted")
	}
}

// twoXDocumentDigest is a digest of the 2.x columns of a search.documents row, the columns the
// upgrade check (compat/upgrade_test.go) compares byte for byte.
const twoXDocumentDigest = `select md5(row(d.ref, d.server, d.title, d.description, d.body, d.tsv, d.embedding, d.embed_failed_at, d.updated_at)::text)
	from search.documents d where ref = $1`

// 0027 adds source, kind and folder_id to search.documents. A row 2.x wrote keeps its 2.x columns
// byte for byte (vector, mark and time included) and becomes a catalog tool.
func TestTheSourcesMigrationKeepsToolRowsAsTheyWere(t *testing.T) {
	pool := pgtest.Start(t)
	ctx := context.Background()
	if _, err := run(ctx, pool, upTo(t, "0027_search_sources.sql")); err != nil {
		t.Fatal(err)
	}
	vector := "[" + strings.TrimSuffix(strings.Repeat("0.25,", 384), ",") + "]"
	if _, err := pool.Exec(ctx, `insert into search.documents (ref, server, title, description, body, tsv, embedding, embed_failed_at, updated_at)
	  values ('gitea.issues_create', 'gitea', 'Create issue', 'Creates an issue', 'owner repo',
	    setweight(to_tsvector('simple', 'gitea issues create'), 'A') || to_tsvector('english', 'Creates an issue'),
	    $1::vector, '2026-01-02T03:04:05.123456Z', '2026-01-01T00:00:00.654321Z'),
	  ('yt.x', 'yt', null, 'd', '', to_tsvector('d'), null, null, '2026-01-01T00:00:00Z')`, vector); err != nil {
		t.Fatal(err)
	}
	digest := func(ref string) string {
		t.Helper()
		var d string
		if err := pool.QueryRow(ctx, twoXDocumentDigest, ref).Scan(&d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	before := map[string]string{"gitea.issues_create": digest("gitea.issues_create"), "yt.x": digest("yt.x")}
	if applied, err := run(ctx, pool, migrations.FS); err != nil || !slices.Contains(applied, "0027_search_sources.sql") {
		t.Fatalf("%v %v", applied, err)
	}
	for ref, d := range before {
		if got := digest(ref); got != d {
			t.Errorf("%s: the 2.x columns changed", ref)
		}
		var source, kind string
		var folder *string
		if err := pool.QueryRow(ctx, `select source, kind, folder_id::text from search.documents where ref = $1`, ref).Scan(&source, &kind, &folder); err != nil {
			t.Fatal(err)
		}
		if source != "catalog" || kind != "tool" || folder != nil {
			t.Errorf("%s: source %q, kind %q, folder %v", ref, source, kind, folder)
		}
	}
}

// The ordinary start of a replica, with nothing to apply, neither waits for another server's
// migration nor writes anything.
func TestRunWithNothingToApplyTakesNoLock(t *testing.T) {
	address := pgtest.StartURL(t)
	pool, err := db.Open(context.Background(), address, nil, db.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := run(context.Background(), pool, migrations.FS); err != nil {
		t.Fatal(err)
	}
	holdLock(t, address)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if applied, err := run(ctx, pool, migrations.FS); err != nil || len(applied) != 0 {
		t.Fatalf("applied %v, err %v", applied, err)
	}
	if pending, err := migrate.Pending(ctx, pool, migrate.Set{Name: "core", Files: migrations.FS}); err != nil || len(pending) != 0 {
		t.Fatalf("pending %v, err %v", pending, err)
	}
	// A newer database is refused without the lock too, also when every file of this build is applied.
	if _, err := pool.Exec(ctx, `insert into platform.schema_migrations (name) values ('0099_from_the_future.sql')`); err != nil {
		t.Fatal(err)
	}
	var newer *migrate.NewerDatabaseError
	if _, err := run(ctx, pool, migrations.FS); !errors.As(err, &newer) || newer.Migration != "0099_from_the_future.sql" {
		t.Fatalf("want NewerDatabaseError, got %v", err)
	}
	if _, err := migrate.Pending(ctx, pool, migrate.Set{Name: "core", Files: migrations.FS}); !errors.As(err, &newer) {
		t.Fatalf("Pending: want NewerDatabaseError, got %v", err)
	}
}

func TestPendingOfAnEmptyDatabaseIsEveryFileAndWritesNothing(t *testing.T) {
	pool := pgtest.Start(t)
	pending, err := migrate.Pending(context.Background(), pool, migrate.Set{Name: "core", Files: migrations.FS})
	if err != nil || !slices.Equal(pending, bundled(t)) {
		t.Fatalf("pending %v, err %v", pending, err)
	}
	if n := count(t, pool, `select count(*) from information_schema.schemata where schema_name = 'platform'`); n != 0 {
		t.Fatal("Pending created the schema")
	}
}

// holdTable keeps a table locked, as a long transaction of a serving replica does.
func holdTable(t *testing.T, address, table string) (release func()) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `begin; lock table `+table+` in access share mode`); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release = func() { once.Do(func() { _ = conn.Close(ctx) }) }
	t.Cleanup(release)
	return release
}

// A file that cannot get its table gives up after 5 s, so the queries queued behind it go on, and is
// run again once the table is free. The connection goes back to the pool without a lock_timeout.
func TestRunTriesAgainWhenATableIsBusy(t *testing.T) {
	address := pgtest.StartURL(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, address, nil, db.Options{MaxConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	files := fstest.MapFS{"0001_a.sql": {Data: []byte("create table public.a (x int);")}}
	if _, err := run(ctx, pool, files); err != nil {
		t.Fatal(err)
	}
	release := holdTable(t, address, "public.a")
	files["0002_b.sql"] = &fstest.MapFile{Data: []byte("alter table public.a add column y int;")}

	// Released while the second attempt may already wait: the run ends well after the first timeout.
	time.AfterFunc(7*time.Second, release)
	started := time.Now()
	applied, err := run(ctx, pool, files)
	if err != nil || !slices.Equal(applied, []string{"0002_b.sql"}) {
		t.Fatalf("applied %v, err %v", applied, err)
	}
	if took := time.Since(started); took < 5*time.Second {
		t.Fatalf("the table was not busy (%s): the test proves nothing", took)
	}
	var left string
	if err := pool.QueryRow(ctx, `show lock_timeout`).Scan(&left); err != nil || left != "0" {
		t.Fatalf("lock_timeout left on the pooled connection: %q, %v", left, err)
	}
	if n := count(t, pool, `select count(*) from pg_locks where locktype = 'advisory' and objid = 727002`); n != 0 {
		t.Fatalf("%d advisory locks remain", n)
	}
}

// A table that stays busy ends the run with a text that says so; a cancel ends it in a pause.
func TestRunGivesUpOnATableThatStaysBusy(t *testing.T) {
	address := pgtest.StartURL(t)
	pool, err := db.Open(context.Background(), address, nil, db.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	files := fstest.MapFS{"0001_a.sql": {Data: []byte("create table public.a (x int);")}}
	if _, err := run(context.Background(), pool, files); err != nil {
		t.Fatal(err)
	}
	holdTable(t, address, "public.a")
	files["0002_b.sql"] = &fstest.MapFile{Data: []byte("create table public.b (x int);")}
	files["0003_c.sql"] = &fstest.MapFile{Data: []byte("alter table public.a add column y int;")}

	applied, err := run(context.Background(), pool, files)
	var failed *migrate.MigrationError
	if !errors.As(err, &failed) || failed.File != "0003_c.sql" || !strings.Contains(err.Error(), "55P03") || !strings.Contains(err.Error(), "through 5 attempts") {
		t.Fatalf("err %v", err)
	}
	if !slices.Equal(applied, []string{"0002_b.sql"}) {
		t.Fatalf("applied %v", applied)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := run(ctx, pool, files); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want the caller's deadline after the first attempt, got %v", err)
	}
}

// A lock_timeout of the session limits the wait for an advisory lock as well, so the one of a file is
// set after the migration lock, inside the file's transaction: a server never gives up waiting for
// another one's migration.
func TestALockTimeoutAlsoLimitsTheAdvisoryLock(t *testing.T) {
	address := pgtest.StartURL(t)
	holdLock(t, address)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, `set lock_timeout = 200; select pg_advisory_lock(727002)`)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("want 55P03, got %v", err)
	}
}
