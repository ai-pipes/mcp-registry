// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	auditinfra "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/infra"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/audit"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
	"github.com/jackc/pgx/v5/pgxpool"
)

// sinkModule builds the audit export extension of env over pool (licensed, keyed, with the audit
// log of the server) as a process does at its start.
func sinkModule(t *testing.T, pool *pgxpool.Pool, env map[string]string, logs *logSink) app.Module {
	t.Helper()
	if env["LICENSE_KEY"] == "" {
		env["LICENSE_KEY"] = testLicence(t, time.Now().Add(time.Hour), false, "audit_export")
	}
	env["AUDIT_CHAIN_KEY"] = chainKey
	ext, err := extensionsWith(env, testKeys(t))
	if err != nil {
		t.Fatal(err)
	}
	return ext[2](app.Runtime{
		Pool: pool, Clock: kernel.SystemClock{}, Config: config.Config{}, Audit: audit.NewPgAuditLog(pool),
		Logger: logging.New("info", logs), Metrics: kernel.NoMetrics,
	}, app.Core{})
}

// runJob runs the module's job name once.
func runJob(t *testing.T, m app.Module, name string) {
	t.Helper()
	for _, j := range m.Jobs {
		if j.Name == name {
			if err := j.Run(context.Background()); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			return
		}
	}
	t.Fatalf("no job %s", name)
}

// exportedRecord is a record the stdout sink logged.
type exportedRecord struct {
	Seq    int64           `json:"seq"`
	ID     int64           `json:"id"`
	Action string          `json:"action"`
	Hash   *string         `json:"hash"`
	Meta   json.RawMessage `json:"meta"`
	Pruned bool            `json:"pruned"`
	V      int             `json:"v"`
}

// exported are the records the stdout sink logged, in the order logged.
func exported(t *testing.T, logs *logSink) []exportedRecord {
	t.Helper()
	var out []exportedRecord
	for _, line := range strings.Split(logs.String(), "\n") {
		if !strings.Contains(line, `"msg":"audit"`) {
			continue
		}
		var rec struct {
			Level int            `json:"level"`
			Audit exportedRecord `json:"audit"`
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("%v: %s", err, line)
		}
		if rec.Level != 30 || rec.Audit.V != 1 {
			t.Fatalf("not an info record of v1: %s", line)
		}
		out = append(out, rec.Audit)
	}
	return out
}

func seqsOf(recs []exportedRecord) []int64 {
	out := make([]int64, len(recs))
	for i, r := range recs {
		out[i] = r.Seq
	}
	return out
}

// chainSeqs are the seqs of the chain, in order.
func chainSeqs(t *testing.T, pool *pgxpool.Pool, after int64) []int64 {
	t.Helper()
	rows, err := pool.Query(context.Background(), `select seq from ee_auditexport.chain where seq > $1 order by seq`, after)
	if err != nil {
		t.Fatal(err)
	}
	var out []int64
	for rows.Next() {
		var s int64
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func sinkPosition(t *testing.T, pool *pgxpool.Pool, name string) int64 {
	t.Helper()
	var pos int64
	if err := pool.QueryRow(context.Background(), `select position from ee_auditexport.sinks where name = $1`, name).Scan(&pos); err != nil {
		t.Fatalf("sink %s: %v", name, err)
	}
	return pos
}

// Each sealed record is logged once, in seq order, with its hash; a second pass sends nothing
// again, a new record is sent on the next run, and a restarted process (a new module, new
// back-off memory) continues from the stored position.
func TestStdoutSinkWritesEachRecordOnce(t *testing.T) {
	pool := eeDatabase(t)
	logs := &logSink{}
	env := func() map[string]string { return map[string]string{"AUDIT_STDOUT": "on", "AUDIT_EXPORT_FROM": "start"} }
	m := sinkModule(t, pool, env(), logs)
	for range 3 {
		insertAudit(t, pool, "x.one")
	}
	runJob(t, m, jobAuditSeal)
	runJob(t, m, "audit-export-stdout")
	got := exported(t, logs)
	if !slices.Equal(seqsOf(got), []int64{1, 2, 3}) {
		t.Fatalf("%v", seqsOf(got))
	}
	for _, r := range got {
		if r.Action != "x.one" || r.Hash == nil || len(*r.Hash) != 64 || string(r.Meta) != `{"n":1.0}` || r.Pruned {
			t.Fatalf("%+v", r)
		}
	}
	runJob(t, m, "audit-export-stdout")
	if n := len(exported(t, logs)); n != 3 {
		t.Fatalf("sent again: %d", n)
	}
	insertAudit(t, pool, "x.two")
	runJob(t, m, jobAuditSeal) // the chain_started record and x.two
	runJob(t, m, "audit-export-stdout")
	// A restart.
	m = sinkModule(t, pool, env(), logs)
	insertAudit(t, pool, "x.three")
	runJob(t, m, jobAuditSeal)
	runJob(t, m, "audit-export-stdout")
	runJob(t, m, "audit-export-stdout")
	all := chainSeqs(t, pool, 0)
	if got := seqsOf(exported(t, logs)); !slices.Equal(got, all) || len(all) != 6 {
		t.Fatalf("exported %v, chain %v", got, all)
	}
	var lastSuccess *time.Time
	var failing *time.Time
	if err := pool.QueryRow(context.Background(), `select last_success_at, failing_since from ee_auditexport.sinks where name = 'stdout'`).
		Scan(&lastSuccess, &failing); err != nil || lastSuccess == nil || failing != nil || sinkPosition(t, pool, "stdout") != 6 {
		t.Fatalf("%v %v %v", lastSuccess, failing, err)
	}
}

// A sink configured on an install that sealed for a while starts at the head: only records sealed
// afterwards go.
func TestASinkConfiguredLaterStartsAtTheHead(t *testing.T) {
	pool := eeDatabase(t)
	logs := &logSink{}
	m := sinkModule(t, pool, map[string]string{}, logs)
	for range 3 {
		insertAudit(t, pool, "x.before")
	}
	runJob(t, m, jobAuditSeal)
	head := len(chainSeqs(t, pool, 0))
	m = sinkModule(t, pool, map[string]string{"AUDIT_STDOUT": "on"}, logs)
	runJob(t, m, "audit-export-stdout")
	if n := len(exported(t, logs)); n != 0 || sinkPosition(t, pool, "stdout") != int64(head) {
		t.Fatalf("%d sent, position %d, head %d", n, sinkPosition(t, pool, "stdout"), head)
	}
	insertAudit(t, pool, "x.after")
	runJob(t, m, jobAuditSeal)
	runJob(t, m, "audit-export-stdout")
	got := exported(t, logs)
	if !slices.Equal(seqsOf(got), chainSeqs(t, pool, int64(head))) || got[0].Seq != int64(head)+1 {
		t.Fatalf("%v", seqsOf(got))
	}
	for _, r := range got {
		if r.Action == "x.before" {
			t.Fatalf("an earlier record went: %+v", r)
		}
	}
}

// AUDIT_EXPORT_FROM=start sends from the anchor's seq on; a record gone (pruned before the sink
// started) is sent as pruned.
func TestExportFromStartSendsFromTheAnchor(t *testing.T) {
	pool := eeDatabase(t)
	ctx := context.Background()
	logs := &logSink{}
	m := sinkModule(t, pool, map[string]string{}, logs)
	var ids []int64
	for range 5 {
		ids = append(ids, insertAudit(t, pool, "x.r"))
	}
	runJob(t, m, jobAuditSeal)
	// The chain prune left the anchor at seq 2; the record of seq 4 was deleted by retention.
	if _, err := pool.Exec(ctx, `update ee_auditexport.anchor set seq = 2`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `delete from platform.audit_log where id = $1`, ids[3]); err != nil {
		t.Fatal(err)
	}
	m = sinkModule(t, pool, map[string]string{"AUDIT_STDOUT": "on", "AUDIT_EXPORT_FROM": "start"}, logs)
	runJob(t, m, "audit-export-stdout")
	got := exported(t, logs)
	if !slices.Equal(seqsOf(got), []int64{3, 4, 5}) {
		t.Fatalf("%v", seqsOf(got))
	}
	if !got[1].Pruned || got[1].ID != ids[3] || got[1].Action != "" || got[0].Pruned || got[0].ID != ids[2] {
		t.Fatalf("%+v", got)
	}
}

// Retention keeps every record the slowest configured sink has not delivered; a sink row of a
// sink no longer configured holds nothing.
func TestHoldWaitsForTheSlowestSink(t *testing.T) {
	pool := eeDatabase(t)
	ctx := context.Background()
	logs := &logSink{}
	m := sinkModule(t, pool, map[string]string{"AUDIT_STDOUT": "on", "AUDIT_EXPORT_FROM": "start", "AUDIT_RETENTION": "x.=1"}, logs)
	if _, err := pool.Exec(ctx, `insert into ee_auditexport.sinks (name, position) values ('webhook', 0)`); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := pool.Exec(ctx, `insert into platform.audit_log (at, action) values (now() - interval '3 days', 'x.old')`); err != nil {
			t.Fatal(err)
		}
	}
	runJob(t, m, jobAuditSeal)
	prune := func() int64 {
		t.Helper()
		bound, err := m.AuditRetention.Hold(ctx)
		if err != nil {
			t.Fatal(err)
		}
		pruned, err := audit.PruneByRules(ctx, pool, []audit.Rule{{Prefix: "x.", Days: 1}}, nil, time.Now(), bound)
		if err != nil {
			t.Fatal(err)
		}
		return pruned[0].Deleted
	}
	if n := prune(); n != 0 {
		t.Fatalf("deleted %d records the sink had not sent", n)
	}
	runJob(t, m, "audit-export-stdout")
	if n := prune(); n != 3 {
		t.Fatalf("deleted %d once sent", n)
	}
	if sinkPosition(t, pool, "webhook") != 0 {
		t.Fatal("the webhook's row moved")
	}
}

// A chain row above the state's head (not written by the sealer) is never sent.
func TestTheSinkNeverPassesTheHead(t *testing.T) {
	pool := eeDatabase(t)
	ctx := context.Background()
	logs := &logSink{}
	m := sinkModule(t, pool, map[string]string{"AUDIT_STDOUT": "on", "AUDIT_EXPORT_FROM": "start"}, logs)
	insertAudit(t, pool, "x.r")
	runJob(t, m, jobAuditSeal)
	stray := insertAudit(t, pool, "x.stray")
	if _, err := pool.Exec(ctx, `insert into ee_auditexport.chain (seq, audit_id, at, action, segment_id)
		select s.last_seq + 1, a.id, a.at, a.action, s.segment_id from ee_auditexport.state s, platform.audit_log a where a.id = $1`, stray); err != nil {
		t.Fatal(err)
	}
	runJob(t, m, "audit-export-stdout")
	if got := seqsOf(exported(t, logs)); !slices.Equal(got, []int64{1}) || sinkPosition(t, pool, "stdout") != 1 {
		t.Fatalf("%v", got)
	}
}

// The store's failure streak and its compare-and-set advance.
func TestSinkStoreStreakAndAdvance(t *testing.T) {
	pool := eeDatabase(t)
	ctx := context.Background()
	s := auditinfra.NewPgSinks(pool)
	if pos, err := s.Ensure(ctx, "syslog", false); err != nil || pos != 0 {
		t.Fatalf("%d %v", pos, err)
	}
	t0 := time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)
	for i, want := range []bool{true, false} {
		first, err := s.Failing(ctx, "syslog", "dial", t0.Add(time.Duration(i)*time.Minute))
		if err != nil || first != want {
			t.Fatalf("failure %d: %v %v", i, first, err)
		}
	}
	var since time.Time
	var label string
	if err := pool.QueryRow(ctx, `select failing_since, last_error from ee_auditexport.sinks where name = 'syslog'`).Scan(&since, &label); err != nil ||
		!since.Equal(t0) || label != "dial" {
		t.Fatalf("%v %q %v", since, label, err)
	}
	if recovered, err := s.Advance(ctx, "syslog", 3, 5, t0); err != nil || recovered || sinkPosition(t, pool, "syslog") != 0 {
		t.Fatalf("a stale advance: %v %v", recovered, err)
	}
	if recovered, err := s.Advance(ctx, "syslog", 0, 5, t0); err != nil || !recovered || sinkPosition(t, pool, "syslog") != 5 {
		t.Fatalf("%v %v", recovered, err)
	}
	if recovered, err := s.Advance(ctx, "syslog", 5, 6, t0); err != nil || recovered {
		t.Fatalf("%v %v", recovered, err)
	}
	if pos, err := s.Ensure(ctx, "syslog", true); err != nil || pos != 6 {
		t.Fatalf("an existing row stays: %d %v", pos, err)
	}
	if low, err := s.LowestAuditIDAfter(ctx, 0); err != nil || low != nil {
		t.Fatalf("%v %v", low, err)
	}
	if _, err := s.Ensure(ctx, "other", false); err == nil {
		t.Fatal("an unknown sink name is refused by the table")
	}
}

// A paid licence lapsed: records are still sealed, nothing is sent, and retention keeps what no
// sink got. After the renewal the sink sends all of it, in order and once.
func TestALapsedPaidLicenceSealsAndSendsAfterTheRenewal(t *testing.T) {
	pool := eeDatabase(t)
	first := &logSink{}
	insertAudit(t, pool, "x.before")
	m := sinkModule(t, pool, map[string]string{"AUDIT_STDOUT": "on", "AUDIT_EXPORT_FROM": "start"}, first)
	runJob(t, m, "audit-seal")
	runJob(t, m, "audit-export-stdout")
	if got := exported(t, first); len(got) != 1 {
		t.Fatalf("before the lapse: %+v", got)
	}

	lapsed := &logSink{}
	m = sinkModule(t, pool, map[string]string{
		"AUDIT_STDOUT": "on", "AUDIT_EXPORT_FROM": "start",
		"LICENSE_KEY": testLicence(t, time.Now().Add(-60*24*time.Hour), false, "audit_export"),
	}, lapsed)
	unsent := insertAudit(t, pool, "x.lapsed")
	insertAudit(t, pool, "x.lapsed")
	for range 2 {
		runJob(t, m, "audit-seal")
		runJob(t, m, "audit-export-stdout")
	}
	if n := checkChain(t, pool); n < 3 {
		t.Fatalf("sealed %d records", n)
	}
	if got := exported(t, lapsed); len(got) != 0 {
		t.Fatalf("sent while lapsed: %+v", got)
	}
	if hold, err := m.AuditRetention.Hold(context.Background()); err != nil || hold > unsent {
		t.Fatalf("hold %d (%v): record %d was not sent", hold, err, unsent)
	}
	if n := strings.Count(lapsed.String(), msgAuditSendingStopped); n != 1 || strings.Contains(lapsed.String(), msgAuditLapsed) {
		t.Fatalf("%d records of the stop: %s", n, lapsed.String())
	}

	renewed := &logSink{}
	m = sinkModule(t, pool, map[string]string{"AUDIT_STDOUT": "on", "AUDIT_EXPORT_FROM": "start"}, renewed)
	runJob(t, m, "audit-export-stdout")
	if got, want := seqsOf(exported(t, renewed)), chainSeqs(t, pool, 1); !slices.Equal(got, want) {
		t.Fatalf("after the renewal %v, want %v", got, want)
	}
}
