// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	cmapp "github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	cmdomain "github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	cminfra "github.com/ai-pipes/mcp-registry/ee/modules/codemode/infra"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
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
	if err := reg.AddViolation(ctx, "gitea", "list_repos", at); err != nil {
		t.Fatal(err)
	}
	// Again: the violations start empty, and the confirmation is the new decision's.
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
	if len(all[1].Violations) != 0 {
		t.Fatalf("violations after enabling again = %v", all[1].Violations)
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

func TestAddViolationKeepsTheLastThree(t *testing.T) {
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
	var want []time.Time
	for i := range 4 {
		at := t0.Add(time.Duration(i) * time.Minute)
		want = cmdomain.AddViolation(want, at)
		if err := reg.AddViolation(ctx, "gitea", "t", at); err != nil {
			t.Fatal(err)
		}
	}
	// A tool that is not enabled has nowhere to keep a violation: nothing happens.
	if err := reg.AddViolation(ctx, "gitea", "absent", t0); err != nil {
		t.Fatal(err)
	}
	got, err := reg.Enabled(ctx, "gitea")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Violations) != 3 {
		t.Fatalf("enabled = %+v", got)
	}
	for i, at := range got[0].Violations {
		if !at.Equal(want[i]) || !at.Equal(t0.Add(time.Duration(i+1)*time.Minute)) {
			t.Fatalf("violations = %v, want %v", got[0].Violations, want)
		}
	}
}

func TestRunSlotsCapAcrossPools(t *testing.T) {
	url := pgtestURLMigrated(t)
	// Two replicas of the gateway: two pools, no connection in common.
	logs := []cmapp.RunLog{cminfra.NewPgRunLog(codeModePool(t, url)), cminfra.NewPgRunLog(codeModePool(t, url))}
	ctx := context.Background()
	now := time.Now().UTC()

	// Several rounds, each with a fresh person, so a lost race has several chances to show.
	for round := range 10 {
		user := fmt.Sprintf("00000000-0000-4000-8000-%012d", round)
		if _, ok, err := logs[0].AcquireSlot(ctx, user, now); err != nil || !ok {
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
				_, ok, err := logs[i%2].AcquireSlot(ctx, user, now)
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
		if len(errs) != 0 || granted != cmdomain.MaxRunsInProgress-1 {
			t.Fatalf("round %d: granted %d, errors %v; want exactly %d", round, granted, errs, cmdomain.MaxRunsInProgress-1)
		}
	}
}

func TestRunSlotsReleaseFreesASlot(t *testing.T) {
	pool := codeModePool(t, pgtestURLMigrated(t))
	runs := cminfra.NewPgRunLog(pool)
	ctx := context.Background()
	user, now := "00000000-0000-4000-8000-000000000001", time.Now().UTC()
	first, ok1, err1 := runs.AcquireSlot(ctx, user, now)
	_, ok2, err2 := runs.AcquireSlot(ctx, user, now)
	_, ok3, err3 := runs.AcquireSlot(ctx, user, now)
	if err1 != nil || err2 != nil || err3 != nil || !ok1 || !ok2 || ok3 {
		t.Fatalf("acquire: %v %v %v / %v %v %v", ok1, ok2, ok3, err1, err2, err3)
	}
	if first != strings.ToLower(first) || len(first) != 36 {
		t.Fatalf("run id = %q", first)
	}
	// Another person has slots of their own.
	if _, ok, err := runs.AcquireSlot(ctx, "00000000-0000-4000-8000-000000000002", now); err != nil || !ok {
		t.Fatalf("another person: %v, %v", ok, err)
	}
	if err := runs.ReleaseSlot(ctx, first); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := runs.AcquireSlot(ctx, user, now); err != nil || !ok {
		t.Fatalf("after release: %v, %v", ok, err)
	}
}

func TestRunSlotsIgnoreSlotsOlderThanTheWindow(t *testing.T) {
	pool := codeModePool(t, pgtestURLMigrated(t))
	runs := cminfra.NewPgRunLog(pool)
	ctx := context.Background()
	user, now := "00000000-0000-4000-8000-000000000001", time.Now().UTC().Truncate(time.Microsecond)
	old := now.Add(-130*time.Second - time.Millisecond) // a dead replica's slots, just past the window
	for range 2 {
		if _, ok, err := runs.AcquireSlot(ctx, user, old); err != nil || !ok {
			t.Fatalf("old slot: %v, %v", ok, err)
		}
	}
	fresh, ok, err := runs.AcquireSlot(ctx, user, now)
	if err != nil || !ok {
		t.Fatalf("a slot past the window still counts: %v, %v", ok, err)
	}
	if n, err := runs.Prune(ctx, now.Add(-time.Hour), now.Add(-cmdomain.RunSlotWindow)); err != nil || n != 0 {
		t.Fatalf("prune = %d, %v", n, err)
	}
	if n := countRows(t, pool, `select count(*) from ee_codemode.run_slots`); n != 1 {
		t.Fatalf("slots left = %d, want 1", n)
	}
	if n := countRows(t, pool, `select count(*) from ee_codemode.run_slots where run_id = $1`, fresh); n != 1 {
		t.Fatal("the fresh slot was pruned")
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
	t0 := time.Now().UTC().Truncate(time.Microsecond)

	slotID, _, err := runs.AcquireSlot(ctx, user, t0)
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
	if n, err := runs.Prune(ctx, t0.Add(1500*time.Millisecond), t0.Add(-time.Hour)); err != nil || n != 3 {
		t.Fatalf("prune = %d, %v", n, err)
	}
	if n := countRows(t, pool, `select count(*) from ee_codemode.runs`); n != 2 {
		t.Fatalf("runs left = %d", n)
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
