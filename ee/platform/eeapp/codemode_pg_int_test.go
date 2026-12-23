// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	cmapp "github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	cmdomain "github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	cminfra "github.com/ai-pipes/mcp-registry/ee/modules/codemode/infra"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/jackc/pgx/v5/pgxpool"
)

// codeModePool is a pool on a fresh, migrated database, closed when the test ends.
func codeModePool(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func storedContract(server, tool, sha string, at time.Time) cmapp.StoredContract {
	return cmapp.StoredContract{
		Server: server, Tool: tool, Contract: json.RawMessage(`{"tool":"` + tool + `"}`), SHA256: sha,
		PackName: "pack", PackVersion: "1.0.0", ImportedBy: "admin", ImportedAt: at,
	}
}

func importEffects(server string) kernel.Effects {
	return kernel.Effects{Audit: []kernel.AuditEntry{{Action: "codemode.contract_import", Target: &server}}}
}

func countRows(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRegistryReplacesAServersContractsAndAudits(t *testing.T) {
	pool := codeModePool(t, pgtestURLMigrated(t))
	reg := cminfra.NewPgRegistry(pool)
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Microsecond)

	if err := reg.ReplaceContracts(ctx, "gitea", []cmapp.StoredContract{
		storedContract("gitea", "list_repos", "a1", at), storedContract("gitea", "get_issue", "b1", at),
	}, importEffects("gitea")); err != nil {
		t.Fatal(err)
	}
	// Another server's contracts are left alone by a replace.
	if err := reg.ReplaceContracts(ctx, "jira", []cmapp.StoredContract{storedContract("jira", "search", "c1", at)}, kernel.Effects{}); err != nil {
		t.Fatal(err)
	}
	if err := reg.ReplaceContracts(ctx, "gitea", []cmapp.StoredContract{storedContract("gitea", "list_repos", "a2", at)}, importEffects("gitea")); err != nil {
		t.Fatal(err)
	}

	got, err := reg.Contracts(ctx, "gitea")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Tool != "list_repos" || got[0].SHA256 != "a2" || got[0].PackName != "pack" ||
		got[0].PackVersion != "1.0.0" || got[0].ImportedBy != "admin" || !got[0].ImportedAt.Equal(at) {
		t.Fatalf("contracts = %+v", got)
	}
	var c map[string]string
	if err := json.Unmarshal(got[0].Contract, &c); err != nil || c["tool"] != "list_repos" {
		t.Fatalf("contract = %s (%v)", got[0].Contract, err)
	}
	if other, err := reg.Contracts(ctx, "jira"); err != nil || len(other) != 1 {
		t.Fatalf("jira = %+v, %v", other, err)
	}
	if n := countRows(t, pool, `select count(*) from platform.audit_log where action = 'codemode.contract_import' and target = 'gitea'`); n != 2 {
		t.Fatalf("audit records = %d, want 2", n)
	}

	// A row of another server is refused whole: nothing changes, nothing is audited.
	if err := reg.ReplaceContracts(ctx, "gitea", []cmapp.StoredContract{storedContract("jira", "x", "d", at)}, importEffects("gitea")); err == nil {
		t.Fatal("a row of another server was stored")
	}
	if got, _ := reg.Contracts(ctx, "gitea"); len(got) != 1 || got[0].SHA256 != "a2" {
		t.Fatalf("after a refused replace: %+v", got)
	}
	if n := countRows(t, pool, `select count(*) from platform.audit_log where action = 'codemode.contract_import'`); n != 2 {
		t.Fatalf("audit records = %d, want 2", n)
	}
}

func TestEnableResetsViolationsAndDisableReportsAbsence(t *testing.T) {
	pool := codeModePool(t, pgtestURLMigrated(t))
	reg := cminfra.NewPgRegistry(pool)
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Microsecond)
	enable := func(tool string, paging json.RawMessage, confirmed bool) {
		t.Helper()
		target := "gitea/" + tool
		if err := reg.Enable(ctx, cmapp.EnabledTool{
			Server: "gitea", Tool: tool, ContractSHA256: "c-" + tool, InputSHA256: "i-" + tool, Paging: paging,
			ConfirmedReadsOnly: confirmed, EnabledBy: "admin", EnabledAt: at,
		}, kernel.Effects{Audit: []kernel.AuditEntry{{Action: "codemode.tool_enable", Target: &target}}}); err != nil {
			t.Fatal(err)
		}
	}
	enable("list_repos", json.RawMessage(`"none"`), true)
	enable("get_issue", nil, true)
	for i := range cmdomain.ViolationsToBlock {
		v := cmdomain.Violation{At: at, Person: fmt.Sprintf("00000000-0000-0000-0000-00000000000%d", i)}
		if err := reg.AddViolation(ctx, "gitea", "list_repos", v); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := reg.Enabled(ctx, "gitea"); got[1].ViolatedAt == nil {
		t.Fatalf("not violated: %+v", got[1])
	}
	// Again: the violations start empty, the tool is no longer violated, and the confirmation is the new decision's.
	enable("list_repos", json.RawMessage(`{"kind":"offset"}`), false)

	all, err := reg.Enabled(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Tool != "get_issue" || all[1].Tool != "list_repos" {
		t.Fatalf("enabled = %+v", all)
	}
	if all[0].Paging != nil || all[0].ContractSHA256 != "c-get_issue" || all[0].InputSHA256 != "i-get_issue" ||
		all[0].EnabledBy != "admin" || !all[0].EnabledAt.Equal(at) || !all[0].ConfirmedReadsOnly {
		t.Fatalf("pinned row = %+v", all[0])
	}
	var paging map[string]string
	if err := json.Unmarshal(all[1].Paging, &paging); err != nil || paging["kind"] != "offset" {
		t.Fatalf("paging = %s (%v)", all[1].Paging, err)
	}
	if all[1].ConfirmedReadsOnly {
		t.Fatal("enabling again without confirmation kept the old one")
	}
	if len(all[1].Violations) != 0 || all[1].ViolatedAt != nil {
		t.Fatalf("violations after enabling again = %v, violated at %v", all[1].Violations, all[1].ViolatedAt)
	}
	if none, err := reg.Enabled(ctx, "jira"); err != nil || len(none) != 0 {
		t.Fatalf("jira = %+v, %v", none, err)
	}

	target := "gitea/list_repos"
	fx := kernel.Effects{Audit: []kernel.AuditEntry{{Action: "codemode.tool_disable", Target: &target}}}
	if ok, err := reg.Disable(ctx, "gitea", "list_repos", fx); err != nil || !ok {
		t.Fatalf("disable = %v, %v", ok, err)
	}
	if ok, err := reg.Disable(ctx, "gitea", "list_repos", fx); err != nil || ok {
		t.Fatalf("second disable = %v, %v", ok, err)
	}
	if left, _ := reg.Enabled(ctx, "gitea"); len(left) != 1 || left[0].Tool != "get_issue" {
		t.Fatalf("left = %+v", left)
	}
	if n := countRows(t, pool, `select count(*) from platform.audit_log where action = 'codemode.tool_enable'`); n != 3 {
		t.Fatalf("enable records = %d, want 3", n)
	}
	// Only the disable that removed a row is audited.
	if n := countRows(t, pool, `select count(*) from platform.audit_log where action = 'codemode.tool_disable'`); n != 1 {
		t.Fatalf("disable records = %d, want 1", n)
	}
}

// The store follows domain.AddViolation: one person's violations never make a tool violated and
// are kept bounded; a second person's makes it violated, with the people recorded, and it stays so.
func TestAddViolationNeedsTwoPeople(t *testing.T) {
	pool := codeModePool(t, pgtestURLMigrated(t))
	reg := cminfra.NewPgRegistry(pool)
	ctx := context.Background()
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	if err := reg.Enable(ctx, cmapp.EnabledTool{
		Server: "gitea", Tool: "t", ContractSHA256: "c", InputSHA256: "i",
		EnabledBy: "admin", EnabledAt: t0,
	}, kernel.Effects{}); err != nil {
		t.Fatal(err)
	}
	const alice, bob = "00000000-0000-0000-0000-00000000000a", "00000000-0000-0000-0000-00000000000b"
	add := func(person string, at time.Time) cmapp.EnabledTool {
		t.Helper()
		if err := reg.AddViolation(ctx, "gitea", "t", cmdomain.Violation{At: at, Person: person}); err != nil {
			t.Fatal(err)
		}
		got, err := reg.Enabled(ctx, "gitea")
		if err != nil || len(got) != 1 {
			t.Fatalf("enabled = %+v, %v", got, err)
		}
		return got[0]
	}
	var row cmapp.EnabledTool
	for i := range 5 {
		row = add(alice, t0.Add(time.Duration(i)*time.Minute))
	}
	if row.ViolatedAt != nil {
		t.Fatalf("5 violations of one person made the tool violated: %+v", row)
	}
	if len(row.Violations) != 2 || !row.Violations[1].At.Equal(t0.Add(4*time.Minute)) || row.Violations[1].Person != alice {
		t.Fatalf("violations = %+v", row.Violations)
	}
	at := t0.Add(time.Hour)
	row = add(bob, at)
	if row.ViolatedAt == nil || !row.ViolatedAt.Equal(at) {
		t.Fatalf("violated at = %v, want %v", row.ViolatedAt, at)
	}
	if len(row.Violations) != 3 || row.Violations[2].Person != bob {
		t.Fatalf("violations = %+v", row.Violations)
	}
	// Sticky: later violations change nothing.
	if later := add(alice, t0.Add(72*time.Hour)); !later.ViolatedAt.Equal(at) || len(later.Violations) != 3 {
		t.Fatalf("after a later violation: %+v", later)
	}
	// A tool that is not enabled has nowhere to keep a violation: nothing happens.
	if err := reg.AddViolation(ctx, "gitea", "absent", cmdomain.Violation{At: t0, Person: alice}); err != nil {
		t.Fatal(err)
	}
}

// The cap and window of the slot tests: a cap of 2 and the window of the default 120 s run.
const slotWindow = 130 * time.Second

// slotCap is a cap of 2.
var slotCap = func() *int { n := 2; return &n }()

func TestRunSlotsCapAcrossPools(t *testing.T) {
	url := pgtestURLMigrated(t)
	// Two replicas of the gateway: two pools, no connection in common.
	logs := []cmapp.RunLog{cminfra.NewPgRunLog(codeModePool(t, url)), cminfra.NewPgRunLog(codeModePool(t, url))}
	ctx := context.Background()

	// Several rounds, each with a fresh person, so a lost race has several chances to show.
	for round := range 10 {
		user := fmt.Sprintf("00000000-0000-4000-8000-%012d", round)
		if _, ok, err := logs[0].AcquireSlot(ctx, user, slotCap, slotWindow); err != nil || !ok {
			t.Fatalf("round %d: the run already in progress: %v, %v", round, ok, err)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		var mu sync.Mutex
		granted, errs := 0, []error{}
		for i := range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, ok, err := logs[i%2].AcquireSlot(ctx, user, slotCap, slotWindow)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					errs = append(errs, err)
				}
				if ok {
					granted++
				}
			}()
		}
		close(start) // all four at once
		wg.Wait()
		if len(errs) != 0 || granted != *slotCap-1 {
			t.Fatalf("round %d: granted %d, errors %v; want exactly %d", round, granted, errs, *slotCap-1)
		}
	}
}

func TestRunSlotsReleaseFreesASlot(t *testing.T) {
	pool := codeModePool(t, pgtestURLMigrated(t))
	runs := cminfra.NewPgRunLog(pool)
	ctx := context.Background()
	user := "00000000-0000-4000-8000-000000000001"
	first, ok1, err1 := runs.AcquireSlot(ctx, user, slotCap, slotWindow)
	_, ok2, err2 := runs.AcquireSlot(ctx, user, slotCap, slotWindow)
	_, ok3, err3 := runs.AcquireSlot(ctx, user, slotCap, slotWindow)
	if err1 != nil || err2 != nil || err3 != nil || !ok1 || !ok2 || ok3 {
		t.Fatalf("acquire: %v %v %v / %v %v %v", ok1, ok2, ok3, err1, err2, err3)
	}
	if first != strings.ToLower(first) || len(first) != 36 {
		t.Fatalf("run id = %q", first)
	}
	// Another person has slots of their own.
	if _, ok, err := runs.AcquireSlot(ctx, "00000000-0000-4000-8000-000000000002", slotCap, slotWindow); err != nil || !ok {
		t.Fatalf("another person: %v, %v", ok, err)
	}
	if err := runs.ReleaseSlot(ctx, first); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := runs.AcquireSlot(ctx, user, slotCap, slotWindow); err != nil || !ok {
		t.Fatalf("after release: %v, %v", ok, err)
	}
}

// Slot times come from the database's clock, not the replica's: a dead replica's slots just past
// the window count no more, and the retention job prunes them.
func TestRunSlotsIgnoreSlotsOlderThanTheWindow(t *testing.T) {
	pool := codeModePool(t, pgtestURLMigrated(t))
	runs := cminfra.NewPgRunLog(pool)
	ctx := context.Background()
	user := "00000000-0000-4000-8000-000000000001"
	// A dead replica's two slots, just past the window by the database's clock.
	for range 2 {
		if _, err := pool.Exec(ctx, `insert into ee_codemode.run_slots (user_id, started_at)
			values ($1, now() - interval '130 seconds' - interval '1 millisecond')`, user); err != nil {
			t.Fatal(err)
		}
	}
	fresh, ok, err := runs.AcquireSlot(ctx, user, slotCap, slotWindow)
	if err != nil || !ok {
		t.Fatalf("a slot past the window still counts: %v, %v", ok, err)
	}
	// The slot's time is the database's.
	var skew float64
	if err := pool.QueryRow(ctx, `select abs(extract(epoch from (now() - started_at))) from ee_codemode.run_slots where run_id = $1`,
		fresh).Scan(&skew); err != nil || skew > 5 {
		t.Fatalf("slot time %v s from the database's clock (%v)", skew, err)
	}
	// A slot inside the window counts: with the fresh one, the cap is reached.
	if _, err := pool.Exec(ctx, `insert into ee_codemode.run_slots (user_id, started_at)
		values ($1, now() - interval '125 seconds')`, user); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := runs.AcquireSlot(ctx, user, slotCap, slotWindow); err != nil || ok {
		t.Fatalf("a slot inside the window did not count: %v, %v", ok, err)
	}
	if n, err := runs.Prune(ctx, time.Now().Add(-time.Hour), slotWindow); err != nil || n != 0 {
		t.Fatalf("prune = %d, %v", n, err)
	}
	if n := countRows(t, pool, `select count(*) from ee_codemode.run_slots`); n != 2 {
		t.Fatalf("slots left = %d, want 2", n)
	}
	if n := countRows(t, pool, `select count(*) from ee_codemode.run_slots where run_id = $1`, fresh); n != 1 {
		t.Fatal("the fresh slot was pruned")
	}
}

// RefreshSlot restarts a slot's time at the database's now: an old slot counts again.
func TestRunSlotsRefreshRestartsTheTime(t *testing.T) {
	pool := codeModePool(t, pgtestURLMigrated(t))
	runs := cminfra.NewPgRunLog(pool)
	ctx := context.Background()
	user := "00000000-0000-4000-8000-000000000001"
	var old string
	if err := pool.QueryRow(ctx, `insert into ee_codemode.run_slots (user_id, started_at)
		values ($1, now() - interval '100 seconds') returning run_id::text`, user).Scan(&old); err != nil {
		t.Fatal(err)
	}
	if err := runs.RefreshSlot(ctx, old); err != nil {
		t.Fatal(err)
	}
	var age float64
	if err := pool.QueryRow(ctx, `select extract(epoch from (now() - started_at)) from ee_codemode.run_slots where run_id = $1`,
		old).Scan(&age); err != nil || age > 5 || age < -5 {
		t.Fatalf("slot age after refresh = %v s (%v)", age, err)
	}
	// A slot already gone is not an error.
	if err := runs.RefreshSlot(ctx, "00000000-0000-4000-8000-0000000000ff"); err != nil {
		t.Fatal(err)
	}
}

func runAt(user string, at time.Time, outcome cmdomain.Outcome) cmapp.RunRecord {
	return cmapp.RunRecord{
		UserID: user, StartedAt: at, Duration: 1500 * time.Millisecond, CodeSHA256: "h",
		CodeBytes: 10, Functions: []string{"gitea.list_repos"}, Calls: 1, Outcome: outcome,
	}
}

func TestRunsAreListedNewestFirstWithACursor(t *testing.T) {
	pool := codeModePool(t, pgtestURLMigrated(t))
	runs := cminfra.NewPgRunLog(pool)
	ctx := context.Background()
	user := "00000000-0000-4000-8000-000000000001"
	t0 := time.Now().UTC().Truncate(time.Millisecond)

	slotID, _, err := runs.AcquireSlot(ctx, user, slotCap, slotWindow)
	if err != nil {
		t.Fatal(err)
	}
	full := runAt(user, t0.Add(3*time.Second), cmdomain.OutcomeCancelled)
	full.ID, full.TokenID, full.RequestID = slotID, "00000000-0000-4000-8000-0000000000aa", "req-1"
	records := []cmapp.RunRecord{
		runAt(user, t0, cmdomain.OutcomeOK), runAt(user, t0.Add(time.Second), cmdomain.OutcomeLimit),
		runAt(user, t0.Add(time.Second), cmdomain.OutcomeSyntax), runAt(user, t0.Add(2*time.Second), cmdomain.OutcomeTool), full,
	}
	for _, r := range records {
		if err := runs.Record(ctx, r); err != nil {
			t.Fatal(err)
		}
	}

	var pages [][]cmapp.RunRecord
	q := cmapp.ListRunsQuery{Limit: 2}
	for {
		page, err := runs.List(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		pages = append(pages, page)
		last := page[len(page)-1]
		q = cmapp.ListRunsQuery{Before: &last.StartedAt, BeforeID: &last.ID, Limit: 2}
	}
	if len(pages) != 3 || len(pages[0]) != 2 || len(pages[2]) != 1 {
		t.Fatalf("pages = %+v", pages)
	}
	var all []cmapp.RunRecord
	for _, p := range pages {
		all = append(all, p...)
	}
	seen := map[string]bool{}
	for i, r := range all {
		if seen[r.ID] {
			t.Fatalf("run %s listed twice", r.ID)
		}
		seen[r.ID] = true
		if i > 0 {
			prev := all[i-1]
			if r.StartedAt.After(prev.StartedAt) || (r.StartedAt.Equal(prev.StartedAt) && r.ID > prev.ID) {
				t.Fatalf("not newest first at %d: %+v", i, all)
			}
		}
	}
	got := all[0]
	if got.ID != slotID || got.UserID != user || got.TokenID != full.TokenID || got.RequestID != "req-1" ||
		!got.StartedAt.Equal(full.StartedAt) || got.Duration != 1500*time.Millisecond || got.CodeSHA256 != "h" ||
		got.CodeBytes != 10 || len(got.Functions) != 1 || got.Functions[0] != "gitea.list_repos" || got.Calls != 1 ||
		got.Outcome != cmdomain.OutcomeCancelled {
		t.Fatalf("newest = %+v", got)
	}
	if all[4].TokenID != "" || all[4].RequestID != "" || all[4].Outcome != cmdomain.OutcomeOK {
		t.Fatalf("oldest = %+v", all[4])
	}

	// A cursor on the time alone lists what started before it.
	before := t0.Add(time.Second)
	if older, err := runs.List(ctx, cmapp.ListRunsQuery{Before: &before, Limit: 10}); err != nil || len(older) != 1 {
		t.Fatalf("before %v: %+v, %v", before, older, err)
	}

	// Prune drops the runs that started before the cut and reports how many.
	if n, err := runs.Prune(ctx, t0.Add(1500*time.Millisecond), slotWindow); err != nil || n != 3 {
		t.Fatalf("prune = %d, %v", n, err)
	}
	if n := countRows(t, pool, `select count(*) from ee_codemode.runs`); n != 2 {
		t.Fatalf("runs left = %d", n)
	}
}

// The API writes a run's start to the millisecond and pages with it as the cursor: two runs 300 µs
// apart within one millisecond, on either side of a page boundary, are both listed.
func TestRunsPageAcrossRunsWithinOneMillisecond(t *testing.T) {
	pool := codeModePool(t, pgtestURLMigrated(t))
	runs := cminfra.NewPgRunLog(pool)
	ctx := context.Background()
	user := "00000000-0000-4000-8000-000000000001"
	ms := time.Now().UTC().Truncate(time.Millisecond)
	for _, at := range []time.Time{ms.Add(200 * time.Microsecond), ms.Add(500 * time.Microsecond)} {
		if err := runs.Record(ctx, runAt(user, at, cmdomain.OutcomeOK)); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	q := cmapp.ListRunsQuery{Limit: 1}
	for range 3 {
		page, err := runs.List(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		r := page[0]
		seen[r.ID] = true
		// The cursor as the API hands it back: its startedAt to the millisecond.
		before, err := time.Parse(time.RFC3339Nano, r.StartedAt.UTC().Format("2006-01-02T15:04:05.000Z"))
		if err != nil {
			t.Fatal(err)
		}
		q = cmapp.ListRunsQuery{Before: &before, BeforeID: &r.ID, Limit: 1}
	}
	if len(seen) != 2 {
		t.Fatalf("listed %d of 2 runs", len(seen))
	}
}

func TestRunRowHoldsNoCode(t *testing.T) {
	pool := codeModePool(t, pgtestURLMigrated(t))
	runs := cminfra.NewPgRunLog(pool)
	ctx := context.Background()
	script := `const repos = await gitea.list_repos({ owner: "secret-owner-name" }); return repos.length;`
	sum := sha256.Sum256([]byte(script))
	r := runAt("00000000-0000-4000-8000-000000000001", time.Now().UTC(), cmdomain.OutcomeOK)
	r.CodeSHA256, r.CodeBytes = hex.EncodeToString(sum[:]), len(script)
	if err := runs.Record(ctx, r); err != nil {
		t.Fatal(err)
	}
	var row string
	if err := pool.QueryRow(ctx, `select row_to_json(r)::text from ee_codemode.runs r`).Scan(&row); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(row, "secret-owner-name") || strings.Contains(row, "await") {
		t.Fatalf("the run row holds the script: %s", row)
	}
	if !strings.Contains(row, r.CodeSHA256) {
		t.Fatalf("the run row lacks the code hash: %s", row)
	}
}

func TestSettingsWithoutARowAreTheDefaults(t *testing.T) {
	store := cminfra.NewPgSettings(codeModePool(t, pgtestURLMigrated(t)))
	l, ok, err := store.Load(context.Background())
	if err != nil || ok || l != (cmdomain.Limits{}) {
		t.Fatalf("load = %+v, %v, %v; want no row", l, ok, err)
	}
	s := cmapp.NewSettings(store, kernel.SystemClock{}, slog.New(slog.DiscardHandler))
	if got := s.Limits(context.Background()); !reflect.DeepEqual(got, cmdomain.DefaultLimits()) {
		t.Fatalf("limits = %+v", got)
	}
}

func TestSettingsSaveThenLoadRoundTripsAndAudits(t *testing.T) {
	pool := codeModePool(t, pgtestURLMigrated(t))
	store := cminfra.NewPgSettings(pool)
	ctx := context.Background()
	target := "limits"
	fx := func(cmdomain.Limits) kernel.Effects {
		return kernel.Effects{Audit: []kernel.AuditEntry{{Action: "codemode.limits_update", Target: &target}}}
	}
	cap4 := 4
	first := cmdomain.Limits{
		ScriptBytes: 1024, RunTimeoutMs: 600_000, CPUMs: 60_000, MemoryBytes: 256 << 20, MaxCalls: 10_000,
		ResultBytes: 100_000, AnswerBytes: 64 << 10, RunsPerPerson: &cap4,
	}
	if err := store.Save(ctx, first, "admin-1", fx); err != nil {
		t.Fatal(err)
	}
	got, ok, err := store.Load(ctx)
	if err != nil || !ok || !reflect.DeepEqual(got, first) {
		t.Fatalf("load = %+v, %v, %v; want %+v", got, ok, err, first)
	}
	// Again: one row, replaced; the cap back off.
	second := cmdomain.DefaultLimits()
	if err := store.Save(ctx, second, "admin-2", fx); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := store.Load(ctx); err != nil || !ok || !reflect.DeepEqual(got, second) {
		t.Fatalf("load = %+v, %v, %v; want %+v", got, ok, err, second)
	}
	if n := countRows(t, pool, `select count(*) from ee_codemode.settings`); n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
	var by string
	var skew float64
	if err := pool.QueryRow(ctx, `select updated_by, abs(extract(epoch from (now() - updated_at))) from ee_codemode.settings`).Scan(&by, &skew); err != nil ||
		by != "admin-2" || skew > 5 {
		t.Fatalf("updated by %q, %v s from the database's clock (%v)", by, skew, err)
	}
	if n := countRows(t, pool, `select count(*) from platform.audit_log where action = 'codemode.limits_update'`); n != 2 {
		t.Fatalf("audit records = %d, want 2", n)
	}
	// The table holds one row and the bounds, whatever a writer does.
	if _, err := pool.Exec(ctx, `insert into ee_codemode.settings (id, script_bytes, run_timeout_ms, cpu_ms, memory_bytes, max_calls,
		result_bytes, answer_bytes, updated_by) values (false, 65536, 120000, 10000, 67108864, 1000, 24000, 2097152, 'x')`); err == nil {
		t.Fatal("a second row was stored")
	}
	if _, err := pool.Exec(ctx, `update ee_codemode.settings set answer_bytes = 2097153`); err == nil {
		t.Fatal("answer_bytes past its ceiling was stored")
	}
	if _, err := pool.Exec(ctx, `update ee_codemode.settings set runs_per_person = 0`); err == nil {
		t.Fatal("a cap of 0 was stored")
	}
}

// Updates racing on two replicas each audit the limits they replaced: every record's old values are
// the new values of the record before it, the first's are the defaults.
func TestConcurrentSettingsUpdatesAuditTheExactOldValues(t *testing.T) {
	url := pgtestURLMigrated(t)
	pool := codeModePool(t, url)
	log := slog.New(slog.DiscardHandler)
	replicas := []cmapp.Deps{
		{Settings: cmapp.NewSettings(cminfra.NewPgSettings(pool), kernel.SystemClock{}, log)},
		{Settings: cmapp.NewSettings(cminfra.NewPgSettings(codeModePool(t, url)), kernel.SystemClock{}, log)},
	}
	admin := cmapp.Principal{UserID: "00000000-0000-4000-8000-0000000000a1", Role: identity.RoleAdmin}
	const updates = 16
	var wg sync.WaitGroup
	errs := make([]error, updates)
	for i := range updates {
		wg.Go(func() {
			l := cmdomain.DefaultLimits()
			l.MaxCalls = i + 1
			_, errs[i] = cmapp.UpdateSettings(context.Background(), replicas[i%2], admin, l)
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("update %d: %v", i, err)
		}
	}
	rows, err := pool.Query(context.Background(), `select (meta->'old'->>'maxCalls')::int, (meta->'new'->>'maxCalls')::int
		from platform.audit_log where action = 'codemode.limits_update' order by id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	prev, n := 1000, 0
	for rows.Next() {
		var old, nw int
		if err := rows.Scan(&old, &nw); err != nil {
			t.Fatal(err)
		}
		if old != prev {
			t.Errorf("record %d: old maxCalls %d, want %d (the record before's new)", n, old, prev)
		}
		prev, n = nw, n+1
	}
	if err := rows.Err(); err != nil || n != updates {
		t.Fatalf("records = %d (%v), want %d", n, err, updates)
	}
}

// The cache reads the store again once its TTL has passed, never before.
func TestSettingsCacheTTLOverTheStore(t *testing.T) {
	store := cminfra.NewPgSettings(codeModePool(t, pgtestURLMigrated(t)))
	ctx := context.Background()
	clock := &stepClock{t: time.Now()}
	s := cmapp.NewSettings(store, clock, slog.New(slog.DiscardHandler))
	if got := s.Limits(ctx); got.MaxCalls != 1000 {
		t.Fatalf("maxCalls = %d", got.MaxCalls)
	}
	// Another replica's change.
	changed := cmdomain.DefaultLimits()
	changed.MaxCalls = 42
	if err := store.Save(ctx, changed, "admin", func(cmdomain.Limits) kernel.Effects { return kernel.Effects{} }); err != nil {
		t.Fatal(err)
	}
	start := clock.Now()
	clock.set(start.Add(cmapp.SettingsTTL - time.Second))
	if got := s.Limits(ctx); got.MaxCalls != 1000 {
		t.Fatalf("within the TTL: maxCalls = %d, want the cached 1000", got.MaxCalls)
	}
	clock.set(start.Add(cmapp.SettingsTTL))
	if got := s.Limits(ctx); got.MaxCalls != 42 {
		t.Fatalf("after the TTL: maxCalls = %d, want 42", got.MaxCalls)
	}
}

// With the cap off a person's slots are inserted and never refused, across replicas.
func TestRunSlotsWithTheCapOffNeverRefuse(t *testing.T) {
	url := pgtestURLMigrated(t)
	pool := codeModePool(t, url)
	logs := []cmapp.RunLog{cminfra.NewPgRunLog(pool), cminfra.NewPgRunLog(codeModePool(t, url))}
	ctx := context.Background()
	user := "00000000-0000-4000-8000-000000000009"
	var wg sync.WaitGroup
	var mu sync.Mutex
	var errs []error
	granted := 0
	for i := range 20 {
		wg.Go(func() {
			_, ok, err := logs[i%2].AcquireSlot(ctx, user, nil, slotWindow)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
			}
			if ok {
				granted++
			}
		})
	}
	wg.Wait()
	if len(errs) != 0 || granted != 20 {
		t.Fatalf("granted %d of 20, errors %v", granted, errs)
	}
	if n := countRows(t, pool, `select count(*) from ee_codemode.run_slots where user_id = $1`, user); n != 20 {
		t.Fatalf("slots = %d, want 20: each run is still tracked", n)
	}
}
