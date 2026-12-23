//go:build integration

package infra

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
	"github.com/jackc/pgx/v5"
)

var devRule = domain.Access{Kind: domain.AccessGroups, Groups: []string{"dev"}, Users: []string{adminA}}

// giveRule sets rule on the named tools as the use case does, with one audit record.
func giveRule(r Repos, server string, rule *domain.Access, names ...string) error {
	return r.Tools.EditTools(context.Background(), server, names, func(tools []*domain.Tool) ([]*domain.Tool, kernel.Effects, error) {
		var changed []*domain.Tool
		for _, t := range tools {
			ok, err := t.SetAccess(rule)
			if err != nil {
				return nil, kernel.Effects{}, err
			}
			if ok {
				changed = append(changed, t)
			}
		}
		return changed, kernel.Effects{Audit: []kernel.AuditEntry{entry("tool.access", server, nil)}}, nil
	})
}

func wantRule(t *testing.T, r Repos, name string, want *domain.Access) {
	t.Helper()
	if got := mustTool(t, r, "gitea", name).Access(); !reflect.DeepEqual(got, want) {
		t.Fatalf("rule of %s = %+v, want %+v", name, got, want)
	}
}

func TestEditToolsAndListRules(t *testing.T) {
	ctx := context.Background()
	pool, _ := setup(t)
	r := NewPg(singleConnection(t, pool))
	create(t, r, newServer(t, "gitea"))
	create(t, r, newServer(t, "other"))
	for _, server := range []string{"gitea", "other"} {
		_, err := r.Tools.ApplySnapshot(ctx, server, []domain.ToolSnapshot{snap("a"), snap("b"), snap("c"), snap("d")}, t0)
		mustOK(t, err)
	}
	clearOutbox(t, pool)

	mustOK(t, giveRule(r, "gitea", &devRule, "c", "a", "b"))
	wantRule(t, r, "a", &devRule)
	wantRule(t, r, "d", nil)
	if len(auditRows(t, pool)) != 1 || len(outboxRows(t, pool)) != 0 {
		t.Fatal("want one audit record and no event")
	}
	// The hidden flag goes the same way, with its event; the rule stays.
	mustOK(t, r.Tools.EditTools(ctx, "gitea", []string{"b"}, func(tools []*domain.Tool) ([]*domain.Tool, kernel.Effects, error) {
		_, err := tools[0].SetHidden(true, t0)
		return tools, kernel.Effects{Events: tools[0].PullEvents()}, err
	}))
	wantRule(t, r, "b", &devRule)
	if !mustTool(t, r, "gitea", "b").Hidden() || !slices.Equal(outboxTypes(t, pool), []string{"catalog.tools_changed"}) {
		t.Fatal("the hidden flag or its event is missing")
	}
	// c goes: neither hidden nor removed tools are listed.
	_, err := r.Tools.ApplySnapshot(ctx, "gitea", []domain.ToolSnapshot{snap("a"), snap("b"), snap("d")}, t1)
	mustOK(t, err)
	want := []app.ToolRule{{Server: "gitea", Name: "a", Access: devRule}}
	if got := must(r.Tools.ListRules(ctx)); !reflect.DeepEqual(got, want) {
		t.Fatalf("rules %+v", got)
	}
	mustOK(t, giveRule(r, "gitea", nil, "a"))
	var isNull bool
	mustOK(t, pool.QueryRow(ctx, `select access is null from catalog.tools where server = 'gitea' and name = 'a'`).Scan(&isNull))
	if !isNull {
		t.Fatal("a removed rule is not SQL null")
	}
	// The rule came back with the tool of the same name.
	_, err = r.Tools.ApplySnapshot(ctx, "gitea", []domain.ToolSnapshot{snap("a"), snap("b"), snap("c"), snap("d")}, t2)
	mustOK(t, err)
	wantRule(t, r, "c", &devRule)

	exec(t, pool, `update catalog.tools set access = '"broken"' where server = 'gitea' and name = 'c'`)
	if _, err := r.Tools.ListRules(ctx); err == nil {
		t.Fatal("an unreadable rule was passed over")
	}
	if _, err := r.Tools.Find(ctx, "gitea", "c"); err == nil {
		t.Fatal("an unreadable rule was read as none")
	}
}

func TestARefusedBatchWritesNothing(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	create(t, r, newServer(t, "gitea"))
	_, err := r.Tools.ApplySnapshot(ctx, "gitea", []domain.ToolSnapshot{snap("a"), snap("b")}, t0)
	mustOK(t, err)
	wantCode(t, giveRule(r, "nope", &devRule, "a"), domain.CodeNotFound, `server "nope" not found`)
	wantCode(t, giveRule(r, "gitea", &devRule, "a", "nope"), domain.CodeNotFound, `tool "gitea.nope" not found`)
	boom := errors.New("boom")
	if err := r.Tools.EditTools(ctx, "gitea", []string{"a"}, func([]*domain.Tool) ([]*domain.Tool, kernel.Effects, error) {
		return nil, kernel.Effects{}, boom
	}); !errors.Is(err, boom) {
		t.Fatalf("%v", err)
	}
	failAuditInserts(t, pool)
	if err := giveRule(r, "gitea", &devRule, "a", "b"); err == nil {
		t.Fatal("the audit insert should have failed")
	}
	wantRule(t, r, "a", nil)
	wantRule(t, r, "b", nil)
}

// A synchronisation that read the tool before the rule was written, and a hide of a tool read before
// it, keep the rule.
func TestARuleSurvivesConcurrentWrites(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	create(t, r, newServer(t, "gitea"))
	_, err := r.Tools.ApplySnapshot(ctx, "gitea", []domain.ToolSnapshot{snap("x")}, t0)
	mustOK(t, err)
	stale := mustTool(t, r, "gitea", "x")

	other, err := pool.Begin(ctx)
	mustOK(t, err)
	defer func() { _ = other.Rollback(context.WithoutCancel(ctx)) }()
	_, err = other.Exec(ctx, `update catalog.tools set access = '{"kind":"groups","groups":["dev"],"users":["`+adminA+`"]}' where name = 'x'`)
	mustOK(t, err)
	changed := snap("x")
	changed.Description = "changed"
	result := make(chan error, 1)
	go func() {
		_, err := r.Tools.ApplySnapshot(ctx, "gitea", []domain.ToolSnapshot{changed}, t1)
		result <- err
	}()
	eventually(t, "the snapshot to block on the tool row", func() bool { return blockedBackends(pool) >= 1 })
	mustOK(t, other.Commit(ctx))
	mustOK(t, <-result)
	wantRule(t, r, "x", &devRule)

	_, err = stale.SetHidden(true, t1)
	mustOK(t, err)
	mustOK(t, r.Tools.Save(ctx, stale, kernel.Effects{Events: stale.PullEvents()}))
	wantRule(t, r, "x", &devRule)
}

// During a rolling upgrade a replica of 3.0 keeps running on this schema. These are its statements,
// verbatim: they work and never lose a rule. It does not know the rules, though: it reads a closed
// tool like any other, so rules are set only once every replica is upgraded (UPGRADING.md).
func TestTheStatementsOf30RunOnThisSchema(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	exec(t, pool, `insert into catalog.servers (slug, name, description, url, auth, secret, access,
            timeout_ms, daily_limit, status, last_sync_at, last_sync_error, sync_user_id, created_at, updated_at)
          values ($1, $2, $3, $4, $5::text::jsonb, $6, $7::text::jsonb, $8, $9, $10, $11, $12, $13::uuid, $14, $15)`,
		"gitea", "Gitea", "", "https://mcp.example.com/gitea", `{"kind":"none"}`, nil, `{"kind":"all"}`, 30000, nil, "active", nil, nil, nil, t0, t0)
	const upsert = `insert into catalog.tools (server, name, title, description, input_schema,
                output_schema, annotations, hidden, removed_at, synced_at)
              select server, name, title, description, input_schema, output_schema, annotations,
                hidden, removed_at, synced_at
              from jsonb_to_recordset($1::text::jsonb) as x(
                server text, name text, title text, description text, input_schema jsonb,
                output_schema jsonb, annotations jsonb, hidden boolean, removed_at timestamptz,
                synced_at timestamptz)
              on conflict (server, name) do update set
                title = excluded.title, description = excluded.description,
                input_schema = excluded.input_schema, output_schema = excluded.output_schema,
                annotations = excluded.annotations, removed_at = excluded.removed_at,
                synced_at = excluded.synced_at`
	row := func(description string) string {
		return `[{"server":"gitea","name":"x","title":null,"description":"` + description + `","input_schema":{},"output_schema":null,"annotations":{},"hidden":false,"removed_at":null,"synced_at":"2026-10-30T10:00:00Z"}]`
	}
	exec(t, pool, upsert, row("one"))
	wantRule(t, r, "x", nil)
	mustOK(t, giveRule(r, "gitea", &devRule, "x"))
	exec(t, pool, upsert, row("two"))
	exec(t, pool, `update catalog.tools set hidden = $3 where server = $1 and name = $2`, "gitea", "x", false)
	wantRule(t, r, "x", &devRule)
	if got := mustTool(t, r, "gitea", "x").Description(); got != "two" {
		t.Fatalf("description %q", got)
	}
	var newTools, name string
	mustOK(t, pool.QueryRow(ctx, `select new_tools from catalog.servers where slug = 'gitea'`).Scan(&newTools))
	if newTools != "show" {
		t.Fatalf("a server 3.0 created has new_tools %q", newTools)
	}
	// Its read of the tool has no rule to judge: the row comes back.
	err := pool.QueryRow(ctx, `select name from catalog.tools where server = $1 and name = $2 and not hidden and removed_at is null`, "gitea", "x").Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) || err != nil {
		t.Fatalf("the closed tool as 3.0 reads it: %v", err)
	}
}

func TestNewToolsIsStoredAndReadUnderTheServerLock(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	create(t, r, newServer(t, "gitea"))
	s := must(r.Servers.FindBySlug(ctx, "gitea"))
	if s.NewTools() != domain.ShowNewTools {
		t.Fatalf("default %q", s.NewTools())
	}
	_, err := s.Update(domain.Changes{NewTools: domain.Some(domain.HideNewTools)}, t1)
	mustOK(t, err)
	mustOK(t, r.Servers.Save(ctx, s, kernel.Effects{}))
	if list := must(r.Servers.List(ctx)); list[0].Server.NewTools() != domain.HideNewTools {
		t.Fatalf("listed %q", list[0].Server.NewTools())
	}
	exec(t, pool, `update catalog.servers set new_tools = 'show'`)

	// An edit that is not committed yet: the synchronisation waits and then follows it.
	other, err := pool.Begin(ctx)
	mustOK(t, err)
	defer func() { _ = other.Rollback(context.WithoutCancel(ctx)) }()
	_, err = other.Exec(ctx, `update catalog.servers set new_tools = 'hide' where slug = 'gitea'`)
	mustOK(t, err)
	result := make(chan error, 1)
	go func() {
		_, err := r.Tools.ApplySnapshot(ctx, "gitea", []domain.ToolSnapshot{snap("x")}, t1)
		result <- err
	}()
	eventually(t, "the snapshot to block on the server row", func() bool { return blockedBackends(pool) >= 1 })
	mustOK(t, other.Commit(ctx))
	mustOK(t, <-result)
	if !mustTool(t, r, "gitea", "x").Hidden() {
		t.Fatal("a new tool is visible although the setting was changed first")
	}
}
