// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"bytes"
	"context"
	"encoding/base64"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	auditapp "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/app"
	auditdomain "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	auditinfra "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/infra"
	"github.com/ai-pipes/mcp-registry/ee/platform/eecrypto"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/audit"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/ai-pipes/mcp-registry/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
)

// testChainMAC is the MAC of the chainKey the unit tests use.
func testChainMAC(t *testing.T) *eecrypto.ChainMAC {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(chainKey)
	if err != nil {
		t.Fatal(err)
	}
	return eecrypto.NewChainMAC(kernel.NewSecretBytes(b))
}

// auditDeps are the module's ports over pool with the test key.
func auditDeps(t *testing.T, pool *pgxpool.Pool) auditapp.Deps {
	t.Helper()
	mac := testChainMAC(t)
	return auditapp.Deps{
		Journal: auditinfra.NewPgJournal(pool), Chain: auditinfra.NewPgChain(pool),
		MAC: mac, KeyFingerprint: mac.Fingerprint(), Clock: kernel.SystemClock{},
	}
}

func insertAudit(t *testing.T, pool *pgxpool.Pool, action string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(), `insert into platform.audit_log (action, meta) values ($1, '{"n": 1.0}') returning id`,
		action).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func seqOf(t *testing.T, pool *pgxpool.Pool, auditID int64) int64 {
	t.Helper()
	var seq int64
	if err := pool.QueryRow(context.Background(), `select seq from ee_auditexport.chain where audit_id = $1`, auditID).Scan(&seq); err != nil {
		t.Fatalf("seq of %d: %v", auditID, err)
	}
	return seq
}

// checkChain walks the whole chain in seq order: seqs 1..N without a gap, each audit id once, and
// every hash recomputed from the stored record after its predecessor (one keyed segment).
func checkChain(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	ctx := context.Background()
	rows, err := pool.Query(ctx, `select c.seq, c.hash, `+strings.ReplaceAll(`a.id, a.at, a.actor_id::text, a.action, a.target,
		coalesce(a.meta::text, ''), host(a.ip), a.request_id, a.via`, "\n", " ")+`
		from ee_auditexport.chain c join platform.audit_log a on a.id = c.audit_id order by c.seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	mac := testChainMAC(t)
	prev := auditdomain.ZeroHash
	n := 0
	seen := map[int64]bool{}
	for rows.Next() {
		var seq int64
		var hash []byte
		var r auditdomain.Record
		if err := rows.Scan(&seq, &hash, &r.ID, &r.At, &r.ActorID, &r.Action, &r.Target, &r.MetaText, &r.IP, &r.RequestID, &r.Via); err != nil {
			t.Fatal(err)
		}
		n++
		if seq != int64(n) || seen[r.ID] {
			t.Fatalf("seq %d (want %d), audit id %d seen before: %v", seq, n, r.ID, seen[r.ID])
		}
		seen[r.ID] = true
		want := auditdomain.NextHash(mac, prev, r)
		if !bytes.Equal(hash, want) {
			t.Fatalf("seq %d: the hash does not follow its predecessor", seq)
		}
		prev = hash
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return n
}

func sealAll(t *testing.T, d auditapp.Deps) int {
	t.Helper()
	total := 0
	for {
		n, err := auditapp.SealPass(context.Background(), d)
		if err != nil {
			t.Fatal(err)
		}
		if n > auditapp.SealBatch {
			t.Fatalf("a pass sealed %d", n)
		}
		if n == 0 {
			return total
		}
		total += n
	}
}

// A transaction that inserted its record before another one, and commits after the other was
// sealed, has its record sealed on the next pass, after the higher id.
func TestSealerSealsALateCommittingTransaction(t *testing.T) {
	pool := eeDatabase(t)
	ctx := context.Background()
	d := auditDeps(t, pool)
	txA, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = txA.Rollback(ctx) }()
	var a int64
	if err := txA.QueryRow(ctx, `insert into platform.audit_log (action) values ('test.late') returning id`).Scan(&a); err != nil {
		t.Fatal(err)
	}
	b := insertAudit(t, pool, "test.early")
	if a >= b {
		t.Fatalf("ids %d %d", a, b)
	}
	sealAll(t, d) // b and audit.chain_started
	if err := txA.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if n := sealAll(t, d); n < 1 {
		t.Fatalf("the late record was not sealed: %d", n)
	}
	if seqOf(t, pool, a) <= seqOf(t, pool, b) {
		t.Fatalf("seq of a %d, of b %d", seqOf(t, pool, a), seqOf(t, pool, b))
	}
	var started int
	if err := pool.QueryRow(ctx, `select count(*) from platform.audit_log where action = 'audit.chain_started' and meta->>'fromId' = $1::text`,
		strconv.FormatInt(b, 10)).Scan(&started); err != nil || started != 1 {
		t.Fatalf("audit.chain_started %d %v", started, err)
	}
	checkChain(t, pool)
}

// Two sealers at once (a lead changing hands mid-pass) never fork the chain.
func TestTwoSealersNeverForkTheChain(t *testing.T) {
	pool := eeDatabase(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `insert into platform.audit_log (action, meta)
		select 'test.many', jsonb_build_object('i', i) from generate_series(1, 3000) i`); err != nil {
		t.Fatal(err)
	}
	d := auditDeps(t, pool)
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				n, err := auditapp.SealPass(ctx, d)
				if err != nil {
					errs <- err
					return
				}
				if n == 0 {
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if n := checkChain(t, pool); n != 3001 {
		t.Fatalf("sealed %d", n)
	}
}

// The hold reads the chain head in one snapshot: a sealer committing between its reads of the
// state and of the last chain row never makes the head look untrusted (a hold of 1, a retention
// run that deletes nothing; seen as a flaky TestRetentionOnTheRunningServer).
func TestTheHoldSeesAConsistentHeadWhileSealing(t *testing.T) {
	pool := eeDatabase(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := auditDeps(t, pool)
	insertAudit(t, pool, "test.first")
	sealAll(t, d)
	done := make(chan error, 1)
	go func() {
		for ctx.Err() == nil {
			if _, err := pool.Exec(ctx, `insert into platform.audit_log (action) select 'test.more' from generate_series(1, 5)`); err != nil {
				done <- nil
				return
			}
			if _, err := auditapp.SealPass(ctx, d); err != nil && ctx.Err() == nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for i := range 2000 {
		bound, err := auditapp.HoldBound(ctx, d)
		if err != nil {
			t.Fatal(err)
		}
		if bound == 1 {
			t.Fatalf("read %d: the hold judged the head untrusted while a sealer ran", i)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// scanCounts are the sequential and index scans Postgres counted on platform.audit_log.
func scanCounts(t *testing.T, pool *pgxpool.Pool) (seq, idx int64) {
	t.Helper()
	ctx := context.Background()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `select pg_stat_clear_snapshot()`); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(ctx, `select coalesce(seq_scan, 0), coalesce(idx_scan, 0) from pg_stat_user_tables
		where relid = 'platform.audit_log'::regclass`).Scan(&seq, &idx); err != nil {
		t.Fatal(err)
	}
	return seq, idx
}

// passScans runs one pass on a pool of one connection and returns the sequential and index scans
// it made on platform.audit_log (the backend's statistics are flushed when it goes idle).
func passScans(t *testing.T, url string, observer *pgxpool.Pool) (sealed int, seqScans, idxScans int64) {
	t.Helper()
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	one, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	if _, err := one.Exec(ctx, `select 1`); err != nil {
		t.Fatal(err)
	}
	seq0, idx0 := scanCounts(t, observer)
	d := auditDeps(t, one)
	sealed, err = auditapp.SealPass(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := one.Exec(ctx, `select pg_stat_force_next_flush()`); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		seq1, idx1 := scanCounts(t, observer)
		if idx1 > idx0 {
			return sealed, seq1 - seq0, idx1 - idx0
		}
		if time.Now().After(deadline) {
			t.Fatal("the pass's statistics never arrived")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// An install with a big backlog turns the feature on: every pass seals at most a batch through
// the indexes (never a sequential scan of the audit log), and enough passes seal it all.
func TestSealerCatchesUpABigBacklogInBoundedPasses(t *testing.T) {
	url := pgtestURLMigrated(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `insert into platform.audit_log (at, action, meta)
		select now() - interval '2 days' + i * interval '1 ms', 'test.backlog', jsonb_build_object('i', i)
		from generate_series(1, 50000) i`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `analyze platform.audit_log`); err != nil {
		t.Fatal(err)
	}
	for pass := range 3 {
		sealed, seqScans, idxScans := passScans(t, url, pool)
		if sealed != auditapp.SealBatch || seqScans != 0 || idxScans == 0 {
			t.Fatalf("pass %d: sealed %d, %d sequential and %d index scans", pass, sealed, seqScans, idxScans)
		}
	}
	d := auditDeps(t, pool)
	sealAll(t, d)
	// The hold sees nothing unsealed: it is above the newest record.
	newest, err := d.Journal.Newest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := auditapp.HoldBound(ctx, d); err != nil || b != newest+1 {
		t.Fatalf("hold %d (newest %d) %v", b, newest, err)
	}
	if n := checkChain(t, pool); n != 50001 {
		t.Fatalf("sealed %d", n)
	}
}

// The catch-up seals a record the window does not show (committed late, far below the newest
// sealed id and written long ago).
func TestCatchUpSealsWhatTheWindowMisses(t *testing.T) {
	pool := eeDatabase(t)
	ctx := context.Background()
	d := auditDeps(t, pool)
	if _, err := pool.Exec(ctx, `insert into platform.audit_log (at, action)
		select now() - interval '2 days', 'test.old' from generate_series(1, 30)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `select setval('platform.audit_log_id_seq', 100000)`); err != nil {
		t.Fatal(err)
	}
	insertAudit(t, pool, "test.new")
	sealAll(t, d)
	// Forget one old record's seal, as if it had committed after the window had moved on.
	var lost int64
	if err := pool.QueryRow(ctx, `select min(audit_id) from ee_auditexport.chain`).Scan(&lost); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `delete from ee_auditexport.chain where audit_id = $1`, lost); err != nil {
		t.Fatal(err)
	}
	if n := sealAll(t, d); n != 0 {
		t.Fatalf("the window saw it: %d", n)
	}
	if n, err := auditapp.CatchUp(ctx, d); err != nil || n != 1 {
		t.Fatalf("catch-up %d %v", n, err)
	}
	var seq int64
	if err := pool.QueryRow(ctx, `select seq from ee_auditexport.chain where audit_id = $1`, lost).Scan(&seq); err != nil || seq < 30 {
		t.Fatalf("the lost record: seq %d %v", seq, err)
	}
}

// migrate applies the core's and the edition's migrations before the server starts (it then
// applies none), so a test can plant records first.
func (s *eeStack) migrate() {
	s.t.Helper()
	if _, err := migrate.Run(context.Background(), s.db, allMigrationSets()...); err != nil {
		s.t.Fatal(err)
	}
}

// allMigrationSets are the core's set, then the edition's.
func allMigrationSets() []migrate.Set {
	return append([]migrate.Set{{Name: migrate.CoreSet, Files: migrations.FS}}, eeMigrationSets...)
}

// pgtestURLMigrated is a fresh database with the core's and the edition's migrations: its URL.
func pgtestURLMigrated(t *testing.T) string {
	t.Helper()
	url := pgtest.StartURL(t)
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := migrate.Run(context.Background(), pool, allMigrationSets()...); err != nil {
		t.Fatal(err)
	}
	return url
}

// serveStoppable starts the server and waits until it listens; stop ends it (once; also when the
// test ends).
func (s *eeStack) serveStoppable() (stop func()) {
	s.t.Helper()
	listening := strings.Count(s.logs.String(), `"msg":"listening"`)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() {
		done <- app.Run(ctx, app.Options{
			Config: s.cfg, Version: "9.9.9-test", Edition: "ee", WebRoot: s.webRoot,
			Logger: logging.New("info", s.logs), Extensions: s.ext, MigrationSets: eeMigrationSets,
		})
	}()
	var once sync.Once
	stop = func() { once.Do(func() { cancel(); <-done }) }
	s.t.Cleanup(stop)
	waitFor(s.t, 60*time.Second, func() bool {
		select {
		case code := <-done:
			done <- code // for stop
			s.t.Fatalf("the server stopped (exit %d): %s", code, s.logs.String())
		default:
		}
		return strings.Count(s.logs.String(), `"msg":"listening"`) > listening
	}, s.logs.String)
	return stop
}

// waitFor polls cond every 100 ms until it holds or the bound passes (then the test fails with
// the log).
func waitFor(t *testing.T, bound time.Duration, cond func() bool, log func() string) {
	t.Helper()
	deadline := time.Now().Add(bound)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("not within %s: %s", bound, log())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// auditModule builds the audit export extension of env over pool with a licence allowing it.
func auditModule(t *testing.T, pool *pgxpool.Pool, env map[string]string, logs *logSink) app.Module {
	t.Helper()
	env["LICENSE_KEY"] = testLicence(t, time.Now().Add(time.Hour), false, "audit_export")
	if _, ok := env["AUDIT_CHAIN_KEY"]; !ok {
		env["AUDIT_CHAIN_KEY"] = chainKey
	}
	ext, err := extensionsWith(env, testKeys(t))
	if err != nil {
		t.Fatal(err)
	}
	return ext[2](app.Runtime{
		Pool: pool, Clock: kernel.SystemClock{}, Config: config.Config{},
		Logger: logging.New("info", logs), Metrics: kernel.NoMetrics,
	}, app.Core{})
}

// The policy keeps an old record until it is sealed; once sealed it goes, and the run is
// recorded: a pruning row per rule with its MAC, and an audit.pruned record.
func TestRetentionWaitsForTheSeal(t *testing.T) {
	pool := eeDatabase(t)
	ctx := context.Background()
	m := auditModule(t, pool, map[string]string{"AUDIT_RETENTION": "x.=1"}, &logSink{})
	var old int64
	if err := pool.QueryRow(ctx, `insert into platform.audit_log (at, action) values (now() - interval '3 days', 'x.old') returning id`).Scan(&old); err != nil {
		t.Fatal(err)
	}
	p := m.AuditRetention
	prune := func() []audit.Pruned {
		t.Helper()
		bound, err := p.Hold(ctx)
		if err != nil {
			t.Fatal(err)
		}
		pruned, err := audit.PruneByRules(ctx, pool, []audit.Rule{{Prefix: "x.", Days: 1}}, nil, time.Now(), bound)
		if err != nil {
			t.Fatal(err)
		}
		items := make([]app.AuditPruned, len(pruned))
		for i, x := range pruned {
			items[i] = app.AuditPruned{Prefix: x.Prefix, Cutoff: x.Cutoff, Deleted: x.Deleted}
		}
		if pruned[0].Deleted > 0 {
			if err := p.Applied(ctx, app.AuditPrunedRun{RunAt: time.Now(), BeforeID: bound, Items: items}); err != nil {
				t.Fatal(err)
			}
		}
		return pruned
	}
	if got := prune(); got[0].Deleted != 0 {
		t.Fatalf("an unsealed record was deleted: %+v", got)
	}
	if err := m.Jobs[0].Run(ctx); err != nil { // audit-seal
		t.Fatal(err)
	}
	if got := prune(); got[0].Deleted != 1 {
		t.Fatalf("the sealed record stayed: %+v", got)
	}
	var prefix string
	var deleted, beforeID int64
	var mac []byte
	if err := pool.QueryRow(ctx, `select prefix, deleted, before_id, mac from ee_auditexport.prunings`).Scan(&prefix, &deleted, &beforeID, &mac); err != nil ||
		prefix != "x." || deleted != 1 || beforeID <= old || len(mac) != 32 {
		t.Fatalf("pruning %q %d %d %x %v", prefix, deleted, beforeID, mac, err)
	}
	var meta string
	if err := pool.QueryRow(ctx, `select meta::text from platform.audit_log where action = 'audit.pruned'`).Scan(&meta); err != nil ||
		!strings.Contains(meta, `"prefix": "x."`) || !strings.Contains(meta, `"deleted": 1`) {
		t.Fatalf("audit.pruned %s %v", meta, err)
	}
	if seqOf(t, pool, old) < 1 {
		t.Fatal("the deleted record had been sealed")
	}
}

// The edition run end to end with AUDIT_RETENTION: the old record is deleted only after the
// sealer sealed it, and the run is recorded.
func TestRetentionOnTheRunningServer(t *testing.T) {
	s := newEEStack(t, map[string]string{
		"LICENSE_KEY":     testLicence(t, time.Now().Add(time.Hour), false, "audit_export"),
		"AUDIT_CHAIN_KEY": chainKey, "AUDIT_RETENTION": "x.=1",
	}, nil)
	ctx := context.Background()
	s.migrate()
	var old int64
	if err := s.db.QueryRow(ctx, `insert into platform.audit_log (at, action) values (now() - interval '3 days', 'x.old') returning id`).Scan(&old); err != nil {
		t.Fatal(err)
	}
	state := func() (gone bool, sealed, recorded int) {
		t.Helper()
		if err := s.db.QueryRow(ctx, `select not exists (select 1 from platform.audit_log where id = $1),
			(select count(*) from ee_auditexport.chain where audit_id = $1),
			(select count(*) from ee_auditexport.prunings where prefix = 'x.' and deleted = 1)`, old).Scan(&gone, &sealed, &recorded); err != nil {
			t.Fatal(err)
		}
		return gone, sealed, recorded
	}
	// The first start: the at-start retention and the at-start seal race; the record is deleted
	// only once sealed (if the seal came first), else it stays until the next run.
	stop := s.serveStoppable()
	waitFor(t, 30*time.Second, func() bool { _, sealed, _ := state(); return sealed == 1 }, s.logs.String)
	stop()
	if gone, sealed, recorded := state(); gone && (sealed != 1 || recorded != 1) {
		t.Fatalf("deleted with %d seals and %d prunings", sealed, recorded)
	}
	// The next start's at-start retention finds it sealed.
	stop = s.serveStoppable()
	defer stop()
	waitFor(t, 30*time.Second, func() bool { gone, _, recorded := state(); return gone && recorded == 1 }, s.logs.String)
	if strings.Contains(s.logs.String(), "AUDIT_CHAIN_KEY is not set") {
		t.Fatal("the key is set")
	}
}

// A licence without audit_export: one warn for the feature and one for AUDIT_RETENTION, nothing
// sealed, and the prefix rules are not applied.
func TestWithoutTheFeatureNothingIsSealed(t *testing.T) {
	s := newEEStack(t, map[string]string{
		"LICENSE_KEY":     testLicence(t, time.Now().Add(time.Hour), false, "scim"),
		"AUDIT_RETENTION": "x.=1",
	}, nil)
	ctx := context.Background()
	s.migrate()
	var old int64
	if err := s.db.QueryRow(ctx, `insert into platform.audit_log (at, action) values (now() - interval '3 days', 'x.old') returning id`).Scan(&old); err != nil {
		t.Fatal(err)
	}
	s.serve()
	time.Sleep(2 * time.Second) // the at-start runs, if any job had been registered
	logs := s.logs.String()
	for _, msg := range []string{msgAuditNotLicensed, msgAuditRetentionIgnored} {
		if n := strings.Count(logs, `"msg":"`+msg+`"`); n != 1 {
			t.Errorf("%q logged %d times", msg, n)
		}
	}
	var chain, kept int
	if err := s.db.QueryRow(ctx, `select (select count(*) from ee_auditexport.chain),
		(select count(*) from platform.audit_log where id = $1)`, old).Scan(&chain, &kept); err != nil || chain != 0 || kept != 1 {
		t.Fatalf("chain %d, kept %d, %v", chain, kept, err)
	}
}

// A restart while the licence is lapsed: sealing stays off, but AUDIT_RETENTION_DAYS deleting
// sealed records is still recorded (under the held key), so verify-audit excuses them.
func TestALapsedLicenceAtStartStillRecordsTheRetentionRun(t *testing.T) {
	s := newEEStack(t, map[string]string{
		"LICENSE_KEY":     testLicence(t, time.Now().Add(-time.Hour), true, "audit_export"),
		"AUDIT_CHAIN_KEY": chainKey,
	}, nil)
	s.cfg.AuditRetentionDays = 30
	ctx := context.Background()
	s.migrate()
	var old []int64
	for range 2 {
		var id int64
		if err := s.db.QueryRow(ctx, `insert into platform.audit_log (at, action) values (now() - interval '100 days', 'x.old') returning id`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		old = append(old, id)
	}
	insertAudit(t, s.db, "x.new")
	if n := sealAll(t, auditDeps(t, s.db)); n < 3 {
		t.Fatalf("sealed %d", n)
	}
	s.serve()
	waitFor(t, 30*time.Second, func() bool {
		var left, runs int
		if err := s.db.QueryRow(ctx, `select (select count(*) from platform.audit_log where id = any($1)),
			(select count(*) from ee_auditexport.prunings where prefix = '' and deleted = 2 and mac is not null)`, old).Scan(&left, &runs); err != nil {
			t.Fatal(err)
		}
		return left == 0 && runs == 1
	}, s.logs.String)
	code, out, errOut := s.verifyAudit()
	if code != 0 || !strings.Contains(out, "\npruned: 2\n") {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
}
