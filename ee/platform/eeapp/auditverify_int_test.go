// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	auditapp "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/app"
	auditdomain "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	"github.com/ai-pipes/mcp-registry/ee/platform/eecrypto"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/audit"
)

// verify-audit is judged through the CLI of the edition (app.RunCLI with its extensions), over
// a chain the module's own use cases sealed; the licence is not needed.

// otherChainKey is a second valid AUDIT_CHAIN_KEY.
var otherChainKey = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{8}, 32))

// verifyStack is a migrated database whose CLI has env (AUDIT_CHAIN_KEY = chainKey unless env
// says otherwise; no licence).
func verifyStack(t *testing.T, env map[string]string) *eeStack {
	t.Helper()
	if _, ok := env["AUDIT_CHAIN_KEY"]; !ok {
		env["AUDIT_CHAIN_KEY"] = chainKey
	}
	s := newEEStack(t, env, nil)
	s.migrate()
	return s
}

// withEnv is the same database with the CLI configured by env.
func (s *eeStack) withEnv(env map[string]string) *eeStack {
	s.t.Helper()
	ext, err := extensionsWith(env, testKeys(s.t))
	if err != nil {
		s.t.Fatal(err)
	}
	c := *s
	c.ext = ext
	return &c
}

// verifyAudit runs verify-audit: exit code, stdout, stderr.
func (s *eeStack) verifyAudit(args ...string) (int, string, string) {
	s.t.Helper()
	return s.cli(append([]string{"verify-audit"}, args...)...)
}

// counts are the four count lines of a report.
func counts(sealed, verified, pruned, unsealed int) string {
	return "sealed: " + strconv.Itoa(sealed) + "\nverified: " + strconv.Itoa(verified) + "\npruned: " + strconv.Itoa(pruned) +
		"\nunsealed: " + strconv.Itoa(unsealed) + "\n"
}

func expectFailure(t *testing.T, code int, errOut string) {
	t.Helper()
	if code != 1 || errOut != "error: the audit chain does not verify\n" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
}

func TestVerifyAuditACleanChain(t *testing.T) {
	s := verifyStack(t, map[string]string{})
	ctx := context.Background()
	for range 3 {
		insertAudit(t, s.db, "test.clean")
	}
	sealAll(t, auditDeps(t, s.db)) // 3 and audit.chain_started
	code, out, errOut := s.verifyAudit()
	if code != 0 || errOut != "" || out != counts(4, 4, 0, 0)+"segment 1: verified\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	var meta, via string
	if err := s.db.QueryRow(ctx, `select meta::text, via from platform.audit_log where action = 'audit.verified'`).Scan(&meta, &via); err != nil ||
		meta != `{"pruned": 0, "sealed": 4, "problems": 0, "unsealed": 0, "verified": 4}` || via != "cli" {
		t.Fatalf("audit.verified %s %s %v", meta, via, err)
	}
	// The record of the first run is not sealed yet: listed, not a failure.
	code, out, _ = s.verifyAudit()
	if code != 0 || !regexp.MustCompile(`(?s)^`+regexp.QuoteMeta(counts(4, 4, 0, 1))+`segment 1: verified\nunsealed id=\d+\n$`).MatchString(out) {
		t.Fatalf("exit %d: %q", code, out)
	}
}

// meta as the stored jsonb prints it (numbers, escapes, nested keys) is what was sealed: it never
// reads as changed.
func TestVerifyAcceptsUnusualMeta(t *testing.T) {
	s := verifyStack(t, map[string]string{})
	ctx := context.Background()
	for _, meta := range []string{`{"a":1.0,"b":"ü","c":{"z":1,"a":2}}`, `{"n":1e2,"m":-0.0,"e":"ü\n","big":12345678901234567890.5}`, `[]`, `"x"`} {
		if _, err := s.db.Exec(ctx, `insert into platform.audit_log (action, meta, ip, target, request_id, via) values ('test.meta', $1::jsonb, '2001:db8::1', 'tgt', 'req', 'cli')`, meta); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(ctx, `insert into platform.audit_log (action) values ('test.nometa')`); err != nil {
		t.Fatal(err)
	}
	sealAll(t, auditDeps(t, s.db))
	if code, out, errOut := s.verifyAudit(); code != 0 || out != counts(6, 6, 0, 0)+"segment 1: verified\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestVerifyAuditFindsAChangedRecord(t *testing.T) {
	s := verifyStack(t, map[string]string{})
	ids := []int64{insertAudit(t, s.db, "test.a"), insertAudit(t, s.db, "test.b"), insertAudit(t, s.db, "test.c")}
	sealAll(t, auditDeps(t, s.db))
	if _, err := s.db.Exec(context.Background(), `update platform.audit_log set target = 'x' where id = $1`, ids[1]); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := s.verifyAudit()
	expectFailure(t, code, errOut)
	want := counts(4, 3, 0, 0) + "segment 1: verified\nchanged seq=" + strconv.FormatInt(seqOf(t, s.db, ids[1]), 10) + " id=" + strconv.FormatInt(ids[1], 10) + "\n"
	if out != want {
		t.Fatalf("%q, want %q", out, want)
	}
}

// pruneWith runs one retention run as the core does with the module's policy: the hold, the
// deletion by rules, the record of the run.
func pruneWith(t *testing.T, m app.Module, s *eeStack, rules []audit.Rule) {
	t.Helper()
	ctx := context.Background()
	p := m.AuditRetention
	bound, err := p.Hold(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	pruned, err := audit.PruneByRules(ctx, s.db, rules, nil, now, bound)
	if err != nil {
		t.Fatal(err)
	}
	items := make([]app.AuditPruned, len(pruned))
	var deleted int64
	for i, x := range pruned {
		items[i] = app.AuditPruned{Prefix: x.Prefix, Cutoff: x.Cutoff, Deleted: x.Deleted}
		deleted += x.Deleted
	}
	if deleted == 0 {
		t.Fatal("the run deleted nothing")
	}
	if err := p.Applied(ctx, app.AuditPrunedRun{RunAt: now, BeforeID: bound, Items: items}); err != nil {
		t.Fatal(err)
	}
}

func insertAuditAt(t *testing.T, s *eeStack, action string, age time.Duration) int64 {
	t.Helper()
	var id int64
	if err := s.db.QueryRow(context.Background(), `insert into platform.audit_log (at, action) values (now() - make_interval(secs => $1), $2) returning id`,
		age.Seconds(), action).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

const day = 24 * time.Hour

// A record deleted inside its retention is deleted; one a recorded run removed is pruned.
func TestVerifyAuditJudgesDeletedRecords(t *testing.T) {
	s := verifyStack(t, map[string]string{})
	ctx := context.Background()
	m := auditModule(t, s.db, map[string]string{"AUDIT_RETENTION": "x.=1"}, &logSink{})
	old := insertAuditAt(t, s, "x.old", 3*day)
	recent := insertAuditAt(t, s, "x.recent", time.Hour)
	if err := m.Jobs[0].Run(ctx); err != nil { // audit-seal
		t.Fatal(err)
	}
	// Deleted by hand, inside retention.
	if _, err := s.db.Exec(ctx, `delete from platform.audit_log where id = $1`, recent); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := s.verifyAudit()
	expectFailure(t, code, errOut)
	if !strings.Contains(out, "\ndeleted seq="+strconv.FormatInt(seqOf(t, s.db, recent), 10)+" id="+strconv.FormatInt(recent, 10)+"\n") {
		t.Fatalf("%q", out)
	}
	// Restored is fine again; then the old one goes by retention: pruned.
	if _, err := s.db.Exec(ctx, `insert into platform.audit_log (id, at, action) select $1, at, action from ee_auditexport.chain where audit_id = $1`, recent); err != nil {
		t.Fatal(err)
	}
	pruneWith(t, m, s, []audit.Rule{{Prefix: "x.", Days: 1}})
	// (unsealed: audit.chain_started, the first run's audit.verified, audit.pruned)
	code, out, errOut = s.verifyAudit()
	if code != 0 || errOut != "" || !strings.HasPrefix(out, counts(2, 1, 1, 3)) {
		t.Fatalf("exit %d, stdout %q, stderr %q (old %d)", code, out, errOut, old)
	}
}

// The verdict rests on the recorded runs, not on today's configuration.
func TestPrunedVerdictSurvivesARetentionChange(t *testing.T) {
	s := verifyStack(t, map[string]string{})
	ctx := context.Background()
	m := auditModule(t, s.db, map[string]string{"AUDIT_RETENTION": "auth.=90"}, &logSink{})
	insertAuditAt(t, s, "auth.login", 100*day)
	gone := insertAuditAt(t, s, "auth.logout", 10*day)
	if err := m.Jobs[0].Run(ctx); err != nil {
		t.Fatal(err)
	}
	pruneWith(t, m, s, []audit.Rule{{Prefix: "auth.", Days: 90}})
	if _, err := s.db.Exec(ctx, `delete from platform.audit_log where id = $1`, gone); err != nil {
		t.Fatal(err)
	}
	// The operator now keeps auth. for a year, with the licence.
	later := s.withEnv(map[string]string{
		"AUDIT_CHAIN_KEY": chainKey, "AUDIT_RETENTION": "auth.=365",
		"LICENSE_KEY": testLicence(t, time.Now().Add(time.Hour), false, "audit_export"),
	})
	code, out, errOut := later.verifyAudit()
	expectFailure(t, code, errOut)
	if !strings.HasPrefix(out, counts(2, 0, 1, 2)) || !strings.Contains(out, "\ndeleted seq="+strconv.FormatInt(seqOf(t, s.db, gone), 10)+" id=") {
		t.Fatalf("%q", out)
	}
}

func TestVerifyAuditFindsABrokenChain(t *testing.T) {
	s := verifyStack(t, map[string]string{})
	ctx := context.Background()
	ids := []int64{insertAudit(t, s.db, "test.a"), insertAudit(t, s.db, "test.b"), insertAudit(t, s.db, "test.c")}
	sealAll(t, auditDeps(t, s.db))
	seq := seqOf(t, s.db, ids[1])
	if _, err := s.db.Exec(ctx, `delete from ee_auditexport.chain where seq = $1`, seq); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := s.verifyAudit()
	expectFailure(t, code, errOut)
	if !strings.Contains(out, "\nchain broken at seq="+strconv.FormatInt(seq, 10)+"\n") || !strings.Contains(out, "\nunsealed id="+strconv.FormatInt(ids[1], 10)+"\n") {
		t.Fatalf("%q", out)
	}
}

// A pruning row whose MAC is not the key's excuses nothing and is reported.
func TestVerifyAuditRefusesAForgedPruning(t *testing.T) {
	s := verifyStack(t, map[string]string{})
	ctx := context.Background()
	id := insertAuditAt(t, s, "x.old", 3*day)
	sealAll(t, auditDeps(t, s.db))
	if _, err := s.db.Exec(ctx, `delete from platform.audit_log where id = $1`, id); err != nil {
		t.Fatal(err)
	}
	forger := eecrypto.NewChainMAC(kernel.NewSecretBytes(bytes.Repeat([]byte{1}, 32)))
	p := auditdomain.PruningRecord{RunAt: time.Now(), Prefix: "x.", Cutoff: time.Now().Add(-day), BeforeID: id + 100, Deleted: 1}
	var pid int64
	if err := s.db.QueryRow(ctx, `insert into ee_auditexport.prunings (run_at, prefix, cutoff, before_id, deleted, mac) values ($1, $2, $3, $4, $5, $6) returning id`,
		p.RunAt, p.Prefix, p.Cutoff, p.BeforeID, p.Deleted, auditdomain.PruningMAC(forger, p)).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := s.verifyAudit()
	expectFailure(t, code, errOut)
	if !strings.Contains(out, "\nchanged pruning id="+strconv.FormatInt(pid, 10)+"\n") || !strings.Contains(out, "\ndeleted seq=1 id="+strconv.FormatInt(id, 10)+"\n") {
		t.Fatalf("%q", out)
	}
}

// A new key opens a segment; each segment needs its own key.
func TestVerifyAuditAcrossAKeyRotation(t *testing.T) {
	s := verifyStack(t, map[string]string{"AUDIT_CHAIN_KEY": otherChainKey})
	ctx := context.Background()
	insertAudit(t, s.db, "test.a")
	sealAll(t, auditDeps(t, s.db)) // seq 1-2 under chainKey
	newKey, _ := chainKeyBytes(otherChainKey)
	mac := eecrypto.NewChainMAC(kernel.NewSecretBytes(newKey))
	d := auditDeps(t, s.db)
	d.Previous, d.PreviousFingerprint = d.MAC, d.KeyFingerprint // the rotation keeps the old key as the previous one
	d.MAC, d.KeyFingerprint = mac, mac.Fingerprint()
	insertAudit(t, s.db, "test.b")
	sealAll(t, d) // seq 3 on, under otherChainKey, with audit.chain_segment
	var from int64
	if err := s.db.QueryRow(ctx, `select max(from_seq) from ee_auditexport.segments`).Scan(&from); err != nil || from != 3 {
		t.Fatalf("segment from %d %v", from, err)
	}
	// Without the old key its segment cannot be checked: the run fails, saying why.
	code, out, errOut := s.verifyAudit()
	if out != counts(4, 2, 0, 0)+"segment 1: not verified: key not given\nsegment 3: verified\n" {
		t.Fatalf("stdout %q", out)
	}
	expectFailure(t, code, errOut)
	old := filepath.Join(t.TempDir(), "old-key")
	if err := os.WriteFile(old, []byte(chainKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ = s.verifyAudit("--key-file", old)
	if code != 0 || !strings.HasPrefix(out, counts(4, 4, 0, 1)+"segment 1: verified\nsegment 3: verified\n") {
		t.Fatalf("exit %d: %q", code, out)
	}
}

func TestVerifyAuditOfAChainSealedWithoutAKey(t *testing.T) {
	s := verifyStack(t, map[string]string{})
	insertAudit(t, s.db, "test.a")
	d := auditDeps(t, s.db)
	d.MAC = nil
	sealAll(t, d)
	code, out, errOut := s.verifyAudit()
	if out != counts(2, 0, 0, 0)+"segment 1: not verified: no hash\n" {
		t.Fatalf("stdout %q", out)
	}
	expectFailure(t, code, errOut)
}

// After the chain prune removed the oldest entries, verification starts from the anchor.
func TestVerifyAuditStartsFromTheAnchor(t *testing.T) {
	s := verifyStack(t, map[string]string{})
	ctx := context.Background()
	m := auditModule(t, s.db, map[string]string{"AUDIT_RETENTION": "x.=1"}, &logSink{})
	for range 3 {
		insertAuditAt(t, s, "x.old", 200*day)
	}
	insertAudit(t, s.db, "test.kept")
	if err := m.Jobs[0].Run(ctx); err != nil {
		t.Fatal(err)
	}
	pruneWith(t, m, s, []audit.Rule{{Prefix: "x.", Days: 1}})
	if err := m.Jobs[2].Run(ctx); err != nil { // audit-chain-prune
		t.Fatal(err)
	}
	var anchor int64
	if err := s.db.QueryRow(ctx, `select coalesce(seq, 0) from ee_auditexport.anchor`).Scan(&anchor); err != nil || anchor != 3 {
		t.Fatalf("anchor %d %v", anchor, err)
	}
	// From the anchor: the kept record (unsealed: audit.chain_started and audit.pruned).
	code, out, errOut := s.verifyAudit()
	if code != 0 || errOut != "" || !strings.HasPrefix(out, counts(1, 1, 0, 2)+"segment 1: verified\nunsealed id=") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// Without the feature in the licence (none at all) the command runs.
func TestVerifyAuditNeedsNoLicence(t *testing.T) {
	s := verifyStack(t, map[string]string{})
	if code, out, errOut := s.verifyAudit(); code != 0 || out != counts(0, 0, 0, 0) || errOut != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// The attacks on the chain's own tables: a deleted record whose chain row was moved back into a
// recorded run's cutoff, a segment downgraded to no key, a head replayed after the tail was cut, a
// forged anchor.
func TestVerifyAuditResistsEditsOfTheChainTables(t *testing.T) {
	ctx := context.Background()
	exec := func(s *eeStack, sql string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("a chain row moved back in time", func(t *testing.T) {
		s := verifyStack(t, map[string]string{})
		m := auditModule(t, s.db, map[string]string{"AUDIT_RETENTION": "x.=1"}, &logSink{})
		insertAuditAt(t, s, "x.old", 3*day)
		recent := insertAuditAt(t, s, "x.recent", time.Hour)
		if err := m.Jobs[0].Run(ctx); err != nil {
			t.Fatal(err)
		}
		pruneWith(t, m, s, []audit.Rule{{Prefix: "x.", Days: 1}})
		exec(s, `delete from platform.audit_log where id = $1`, recent)
		exec(s, `update ee_auditexport.chain set at = at - interval '10 days' where audit_id = $1`, recent)
		code, out, errOut := s.verifyAudit()
		expectFailure(t, code, errOut)
		if !strings.Contains(out, "\ndeleted seq="+strconv.FormatInt(seqOf(t, s.db, recent), 10)+" id=") || !strings.Contains(out, "\npruned: 1\n") {
			t.Fatalf("%q", out)
		}
	})
	t.Run("a segment downgraded", func(t *testing.T) {
		s := verifyStack(t, map[string]string{})
		insertAudit(t, s.db, "test.a")
		sealAll(t, auditDeps(t, s.db))
		exec(s, `update ee_auditexport.segments set key_fingerprint = null`)
		code, out, errOut := s.verifyAudit()
		expectFailure(t, code, errOut)
		if !strings.Contains(out, "segment 1: not verified: no hash\n") {
			t.Fatalf("%q", out)
		}
		exec(s, `update ee_auditexport.segments set key_fingerprint = 'feedfeedfeedfeedfeedfeedfeedfeed'`)
		code, out, errOut = s.verifyAudit()
		expectFailure(t, code, errOut)
		if !strings.Contains(out, "segment 1: not verified: key not given\n") {
			t.Fatalf("%q", out)
		}
	})
	t.Run("a segment row changed", func(t *testing.T) {
		s := verifyStack(t, map[string]string{})
		insertAudit(t, s.db, "test.a")
		sealAll(t, auditDeps(t, s.db))
		// Its creation time moved (it picks the segments that judge a pruning).
		exec(s, `update ee_auditexport.segments set created_at = created_at - interval '1 day'`)
		code, out, errOut := s.verifyAudit()
		expectFailure(t, code, errOut)
		if !strings.Contains(out, "\nchanged segment from_seq=1\n") {
			t.Fatalf("%q", out)
		}
		exec(s, `update ee_auditexport.segments set seg_mac = '\x00'`)
		code, out, errOut = s.verifyAudit()
		expectFailure(t, code, errOut)
		if !strings.Contains(out, "\nchanged segment from_seq=1\n") {
			t.Fatalf("%q", out)
		}
	})
	t.Run("the key removed after a keyed segment", func(t *testing.T) {
		s := verifyStack(t, map[string]string{})
		insertAudit(t, s.db, "test.a")
		sealAll(t, auditDeps(t, s.db))
		d := auditDeps(t, s.db)
		d.MAC, d.KeyFingerprint = nil, ""
		insertAudit(t, s.db, "test.b")
		// Without the key the sealer opens no unkeyed stretch after a keyed one: it seals nothing.
		if n, err := auditapp.SealPass(ctx, d); !errors.Is(err, auditapp.ErrHeadKeyNotHeld) || n != 0 {
			t.Fatalf("%d %v", n, err)
		}
		// An unkeyed segment after a keyed one, even with no row in it, is reported as changed.
		exec(s, `insert into ee_auditexport.segments (from_seq, key_fingerprint) select last_seq + 1, null from ee_auditexport.state`)
		code, out, errOut := s.verifyAudit()
		expectFailure(t, code, errOut)
		if !strings.Contains(out, "\nchanged segment from_seq=") {
			t.Fatalf("%q", out)
		}
	})
	t.Run("a row's seal time moved", func(t *testing.T) {
		s := verifyStack(t, map[string]string{})
		id := insertAudit(t, s.db, "test.a")
		sealAll(t, auditDeps(t, s.db))
		exec(s, `update ee_auditexport.chain set sealed_at = sealed_at - interval '1 day' where audit_id = $1`, id)
		code, out, errOut := s.verifyAudit()
		expectFailure(t, code, errOut)
		if !strings.Contains(out, "\nchanged seq=") {
			t.Fatalf("%q", out)
		}
	})
	t.Run("the tail cut and an older head replayed", func(t *testing.T) {
		s := verifyStack(t, map[string]string{})
		insertAudit(t, s.db, "test.a")
		sealAll(t, auditDeps(t, s.db)) // seq 1, 2
		var hash, mac []byte
		if err := s.db.QueryRow(ctx, `select last_hash, head_mac from ee_auditexport.state`).Scan(&hash, &mac); err != nil {
			t.Fatal(err)
		}
		insertAudit(t, s.db, "test.b")
		sealAll(t, auditDeps(t, s.db)) // seq 3
		// Cutting seq 3 alone: the head names it.
		exec(s, `delete from ee_auditexport.chain where seq = 3`)
		code, out, errOut := s.verifyAudit()
		expectFailure(t, code, errOut)
		if !strings.Contains(out, "\nchain broken at seq=3\n") {
			t.Fatalf("%q", out)
		}
		// A head that does not match the chain's end (its hash) is caught too.
		exec(s, `update ee_auditexport.state set last_seq = 2, last_hash = '\x00', head_mac = $1`, mac)
		code, out, errOut = s.verifyAudit()
		expectFailure(t, code, errOut)
		if !strings.Contains(out, "\nchain broken at seq=3\n") {
			t.Fatalf("%q", out)
		}
		// The whole old head replayed with the tail cut is not detectable from the database
		// alone (only against an exported copy): the chain then ends where the old head says.
		exec(s, `update ee_auditexport.state set last_seq = 2, last_hash = $1, head_mac = $2`, hash, mac)
		if _, out, _ := s.verifyAudit(); strings.Contains(out, "chain broken") {
			t.Fatalf("%q", out)
		}
	})
	t.Run("a forged anchor", func(t *testing.T) {
		s := verifyStack(t, map[string]string{})
		insertAudit(t, s.db, "test.a")
		insertAudit(t, s.db, "test.b")
		sealAll(t, auditDeps(t, s.db))
		exec(s, `delete from ee_auditexport.chain where seq = 1`)
		exec(s, `update ee_auditexport.anchor set seq = 1, hash = '\x00', mac = '\x00'`)
		code, out, errOut := s.verifyAudit()
		expectFailure(t, code, errOut)
		if !strings.Contains(out, "\nchanged anchor\n") {
			t.Fatalf("%q", out)
		}
	})
}

// The jobs never authenticate what an attacker wrote: the chain prune does not move the anchor over
// deleted records whose chain rows were backdated, and the sealer does not re-seal after a head
// that was cut back; both say so once, and verify-audit still fails.
func TestTheJobsRefuseToAuthenticateAnEditedChain(t *testing.T) {
	ctx := context.Background()
	exec := func(s *eeStack, sql string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	count := func(s *eeStack, sql string) int64 {
		t.Helper()
		var n int64
		if err := s.db.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	t.Run("the chain prune over deleted, backdated records", func(t *testing.T) {
		s := verifyStack(t, map[string]string{})
		logs := &logSink{}
		m := auditModule(t, s.db, map[string]string{"AUDIT_RETENTION": "x.=1"}, logs)
		a := insertAuditAt(t, s, "x.a", 40*day)
		b := insertAuditAt(t, s, "x.b", 40*day)
		insertAuditAt(t, s, "x.c", time.Hour)
		if err := m.Jobs[0].Run(ctx); err != nil {
			t.Fatal(err)
		}
		exec(s, `delete from platform.audit_log where id in ($1, $2)`, a, b)
		exec(s, `update ee_auditexport.chain set at = at - interval '3650 days' where audit_id in ($1, $2)`, a, b)
		for range 2 {
			runCtx, told := kernel.WithJobRun(ctx)
			if err := m.Jobs[2].Run(runCtx); err != nil {
				t.Fatal(err)
			}
			if told.Failure() == "" {
				t.Fatal("the refusal did not fail the run")
			}
		}
		if n := count(s, `select count(*) from ee_auditexport.anchor where seq is not null`); n != 0 {
			t.Fatal("the anchor moved")
		}
		if got := strings.Count(logs.String(), `"msg":"audit export: the chain does not verify; chain pruning stopped"`); got != 2 {
			t.Fatalf("%d records: %s", got, logs.String())
		}
		code, out, errOut := s.verifyAudit()
		expectFailure(t, code, errOut)
		for _, id := range []int64{a, b} {
			if !strings.Contains(out, "\ndeleted seq="+strconv.FormatInt(seqOf(t, s.db, id), 10)+" id="+strconv.FormatInt(id, 10)+"\n") {
				t.Fatalf("%q", out)
			}
		}
	})
	t.Run("the sealer after a head cut back", func(t *testing.T) {
		s := verifyStack(t, map[string]string{})
		logs := &logSink{}
		m := auditModule(t, s.db, map[string]string{}, logs)
		insertAudit(t, s.db, "x.a")
		b := insertAudit(t, s.db, "x.b")
		insertAudit(t, s.db, "x.c")
		if err := m.Jobs[0].Run(ctx); err != nil {
			t.Fatal(err)
		}
		exec(s, `delete from ee_auditexport.chain where seq > 1`)
		exec(s, `update ee_auditexport.state set last_seq = 1, last_hash = (select hash from ee_auditexport.chain where seq = 1)`)
		exec(s, `update platform.audit_log set action = 'x.edited' where id = $1`, b)
		for range 2 {
			if err := m.Jobs[0].Run(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if err := m.Jobs[1].Run(ctx); err != nil {
			t.Fatal(err)
		}
		if n := count(s, `select count(*) from ee_auditexport.chain`); n != 1 {
			t.Fatalf("%d chain rows", n)
		}
		if got := strings.Count(logs.String(), `"msg":"audit export: the chain head does not verify; sealing stopped"`); got != 1 {
			t.Fatalf("%d records: %s", got, logs.String())
		}
		if bound, err := m.AuditRetention.Hold(ctx); err != nil || bound != 1 {
			t.Fatalf("hold %d %v", bound, err)
		}
		code, out, errOut := s.verifyAudit()
		expectFailure(t, code, errOut)
		if !strings.Contains(out, "\nchain broken at seq=2\n") {
			t.Fatalf("%q", out)
		}
	})
}

// chainKey2 is a second chain key, for rotations.
var chainKey2 = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{8}, 32))

// The jobs vouch only for what a key they hold verifies (re-review variants): a forged segment
// with a foreign fingerprint and a forged pruning it judges, a rotation K -> K2 -> K without the
// previous key, a foreign fingerprint on the head's segment (or the head redirected to a forged
// segment), and an emptied chain with a forged anchor. Each time the job refuses or does nothing,
// says so, and verify-audit (with AUDIT_CHAIN_KEY alone) still fails.
func TestTheJobsVouchOnlyForHeldKeys(t *testing.T) {
	ctx := context.Background()
	exec := func(s *eeStack, sql string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	scalar := func(s *eeStack, sql string) int64 {
		t.Helper()
		var n *int64
		if err := s.db.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == nil {
			return 0
		}
		return *n
	}
	run := func(m app.Module, job int) {
		t.Helper()
		if err := m.Jobs[job].Run(ctx); err != nil {
			t.Fatal(err)
		}
	}
	logged := func(logs *logSink, msg string) int {
		return strings.Count(logs.String(), `"msg":"`+msg+`"`)
	}
	const headKeyMsg = "audit export: the chain head was sealed with a key that is not configured; set AUDIT_CHAIN_KEY_PREVIOUS"
	t.Run("a forged segment and pruning above the head", func(t *testing.T) {
		s := verifyStack(t, map[string]string{})
		logs := &logSink{}
		m := auditModule(t, s.db, map[string]string{"AUDIT_RETENTION": "auth.=90"}, logs)
		a := insertAuditAt(t, s, "user.a", 200*day)
		b := insertAuditAt(t, s, "user.b", 200*day)
		insertAuditAt(t, s, "user.c", time.Hour)
		run(m, 0)
		exec(s, `delete from platform.audit_log where id in ($1, $2)`, a, b)
		exec(s, `insert into ee_auditexport.segments (from_seq, key_fingerprint, created_at) values (1000, 'x', now() - interval '1 day')`)
		// The run is stamped with this process's clock, like the sealing before it: by the clock of a
		// database that is behind, the run would come before the sealing and excuse nothing.
		exec(s, `insert into ee_auditexport.prunings (prefix, cutoff, before_id, deleted, run_at, mac)
			values ('', now() - interval '150 days', $1, 2, $2, '\x00')`, b+1, time.Now())
		run(m, 2)
		if n := scalar(s, `select seq from ee_auditexport.anchor`); n != 0 {
			t.Fatalf("the anchor moved to %d", n)
		}
		if logged(logs, "audit export: chain pruning stopped at segment 1000: its key is not configured") != 1 {
			t.Fatal(logs.String())
		}
		code, _, errOut := s.verifyAudit()
		expectFailure(t, code, errOut)
	})
	t.Run("AUDIT_CHAIN_KEY removed after a keyed chain", func(t *testing.T) {
		s := verifyStack(t, map[string]string{})
		logs := &logSink{}
		insertAudit(t, s.db, "x.a")
		run(auditModule(t, s.db, map[string]string{}, logs), 0)
		insertAudit(t, s.db, "x.b")
		keyless := auditModule(t, s.db, map[string]string{"AUDIT_CHAIN_KEY": ""}, logs)
		run(keyless, 0)
		run(keyless, 0)
		const msg = "audit export: the chain head was sealed with a key that is not configured; restore AUDIT_CHAIN_KEY"
		if logged(logs, msg) != 1 || logged(logs, headKeyMsg) != 0 {
			t.Fatal(logs.String())
		}
	})
	t.Run("a rotation K, K2, K", func(t *testing.T) {
		s := verifyStack(t, map[string]string{})
		logs := &logSink{}
		k := auditModule(t, s.db, map[string]string{"AUDIT_RETENTION": "x.=1"}, logs)
		insertAuditAt(t, s, "x.a", 40*day)
		insertAuditAt(t, s, "x.b", 40*day)
		run(k, 0)
		// K2 without the previous key: the head K sealed is not verified, nothing is sealed.
		k2alone := auditModule(t, s.db, map[string]string{"AUDIT_CHAIN_KEY": chainKey2, "AUDIT_RETENTION": "x.=1"}, logs)
		insertAudit(t, s.db, "y.c")
		run(k2alone, 0)
		run(k2alone, 0)
		if n := scalar(s, `select count(*) from ee_auditexport.chain`); n != 2 || logged(logs, headKeyMsg) != 1 {
			t.Fatalf("%d rows: %s", n, logs.String())
		}
		if bound, err := k2alone.AuditRetention.Hold(ctx); err != nil || bound != 1 {
			t.Fatalf("hold %d %v", bound, err)
		}
		// K2 with K as the previous key: the K2 segment opens; its run deletes the x. records.
		k2 := auditModule(t, s.db, map[string]string{"AUDIT_CHAIN_KEY": chainKey2, "AUDIT_CHAIN_KEY_PREVIOUS": chainKey, "AUDIT_RETENTION": "x.=1"}, logs)
		run(k2, 0)
		k2From := scalar(s, `select max(from_seq) from ee_auditexport.segments`)
		pruneWith(t, k2, s, []audit.Rule{{Prefix: "x.", Days: 1}})
		// Back to K, with K2 as the previous key.
		back := auditModule(t, s.db, map[string]string{"AUDIT_CHAIN_KEY": chainKey, "AUDIT_CHAIN_KEY_PREVIOUS": chainKey2, "AUDIT_RETENTION": "x.=1"}, logs)
		insertAudit(t, s.db, "y.d")
		run(back, 0)
		// K alone: the run K2 recorded cannot be verified, so the prune stops at K2's segment.
		kAlone := auditModule(t, s.db, map[string]string{"AUDIT_RETENTION": "x.=1"}, logs)
		run(kAlone, 2)
		if n := scalar(s, `select seq from ee_auditexport.anchor`); n != 0 {
			t.Fatalf("the anchor moved to %d", n)
		}
		if logged(logs, "audit export: chain pruning stopped at segment "+strconv.FormatInt(k2From, 10)+": its key is not configured") != 1 {
			t.Fatal(logs.String())
		}
		code, _, errOut := s.verifyAudit()
		expectFailure(t, code, errOut)
		// With K2 as the previous key the prune moves over the two rows, and verify-audit with both
		// keys passes.
		run(back, 2)
		if n := scalar(s, `select seq from ee_auditexport.anchor`); n != 2 {
			t.Fatalf("anchor %d: %s", n, logs.String())
		}
		run(back, 0) // seals the announcement of K's new segment
		key2File := filepath.Join(t.TempDir(), "k2")
		if err := os.WriteFile(key2File, []byte(chainKey2), 0o600); err != nil {
			t.Fatal(err)
		}
		if code, out, errOut := s.verifyAudit("--key-file", key2File); code != 0 {
			t.Fatalf("%d %q %q", code, out, errOut)
		}
	})
	for name, attack := range map[string]string{
		"a foreign fingerprint on the head's segment": `update ee_auditexport.segments set key_fingerprint = 'x'
			where id = (select segment_id from ee_auditexport.state)`,
		"the head redirected to a forged segment": "",
	} {
		t.Run(name, func(t *testing.T) {
			s := verifyStack(t, map[string]string{})
			logs := &logSink{}
			m := auditModule(t, s.db, map[string]string{}, logs)
			insertAudit(t, s.db, "x.a")
			b := insertAudit(t, s.db, "x.b")
			insertAudit(t, s.db, "x.c")
			run(m, 0)
			exec(s, `delete from ee_auditexport.chain where seq > 1`)
			exec(s, `update ee_auditexport.state set last_seq = 1, last_hash = (select hash from ee_auditexport.chain where seq = 1)`)
			if strings.HasPrefix(name, "the head redirected") {
				exec(s, `insert into ee_auditexport.segments (from_seq, key_fingerprint) values (0, 'x')`)
				exec(s, `update ee_auditexport.chain set segment_id = (select id from ee_auditexport.segments where from_seq = 0)`)
				exec(s, `update ee_auditexport.state set segment_id = (select id from ee_auditexport.segments where from_seq = 0)`)
			} else {
				exec(s, attack)
			}
			exec(s, `update platform.audit_log set action = 'x.edited' where id = $1`, b)
			run(m, 0)
			run(m, 1)
			if n := scalar(s, `select count(*) from ee_auditexport.chain`); n != 1 || logged(logs, headKeyMsg) != 1 {
				t.Fatalf("%d rows: %s", n, logs.String())
			}
			if bound, err := m.AuditRetention.Hold(ctx); err != nil || bound != 1 {
				t.Fatalf("hold %d %v", bound, err)
			}
			code, _, errOut := s.verifyAudit()
			expectFailure(t, code, errOut)
		})
	}
	t.Run("an emptied chain with a forged anchor", func(t *testing.T) {
		s := verifyStack(t, map[string]string{})
		logs := &logSink{}
		m := auditModule(t, s.db, map[string]string{"AUDIT_RETENTION": "x.=1"}, logs)
		insertAuditAt(t, s, "x.a", 40*day)
		b := insertAudit(t, s.db, "x.b")
		run(m, 0)
		exec(s, `update ee_auditexport.anchor set seq = 2, hash = (select hash from ee_auditexport.chain where seq = 2), mac = '\x00'`)
		exec(s, `delete from ee_auditexport.chain`)
		exec(s, `update platform.audit_log set action = 'x.edited' where id = $1`, b)
		insertAudit(t, s.db, "x.c")
		run(m, 0)
		run(m, 2)
		if n := scalar(s, `select count(*) from ee_auditexport.chain`); n != 0 ||
			logged(logs, "audit export: the chain head does not verify; sealing stopped") != 1 ||
			logged(logs, "audit export: the chain does not verify; chain pruning stopped") != 1 {
			t.Fatalf("%d rows: %s", n, logs.String())
		}
		code, _, errOut := s.verifyAudit()
		expectFailure(t, code, errOut)
	})
}
