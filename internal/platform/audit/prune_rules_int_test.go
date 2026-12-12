//go:build integration

package audit

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

func seed(t *testing.T, pool *pgxpool.Pool, now time.Time, actions ...string) []int64 {
	t.Helper()
	var ids []int64
	for _, a := range actions {
		var id int64
		if err := pool.QueryRow(context.Background(),
			`insert into platform.audit_log (at, action) values ($1, $2) returning id`, now.Add(-100*24*time.Hour), a).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

func left(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var s *string
	if err := pool.QueryRow(context.Background(), `select string_agg(action, ',' order by id) from platform.audit_log`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	if s == nil {
		return ""
	}
	return *s
}

var oldActions = []string{"auth.login", "auth.link_issued", "token.create", "user.create"}

func TestPruneByRulesUsesTheLongestPrefix(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	now := time.Now()
	seed(t, pool, now, oldActions...)
	rest := now.AddDate(0, 0, -30)
	got, err := PruneByRules(context.Background(), pool,
		[]Rule{{"auth.", 90}, {"auth.link", 200}}, &rest, now, NoHold)
	if err != nil {
		t.Fatal(err)
	}
	if l := left(t, pool); l != "auth.link_issued" {
		t.Fatalf("left %q", l)
	}
	if len(got) != 3 || got[0].Deleted != 1 || got[1].Deleted != 0 || got[2].Prefix != "" || got[2].Deleted != 2 {
		t.Fatalf("pruned %+v", got)
	}
}

func TestPruneByRulesNeverDeletesAtOrAboveBeforeID(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	now := time.Now()
	ids := seed(t, pool, now, oldActions...)
	rest := now.AddDate(0, 0, -30)
	if _, err := PruneByRules(context.Background(), pool, []Rule{{"auth.", 90}}, &rest, now, ids[1]); err != nil {
		t.Fatal(err)
	}
	if l := left(t, pool); l != "auth.link_issued,token.create,user.create" {
		t.Fatalf("left %q", l)
	}
}

func TestPruneByRulesWithoutRestKeepsUnmatched(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	now := time.Now()
	seed(t, pool, now, oldActions...)
	if _, err := PruneByRules(context.Background(), pool, []Rule{{"auth.", 90}}, nil, now, NoHold); err != nil {
		t.Fatal(err)
	}
	if l := left(t, pool); l != "token.create,user.create" {
		t.Fatalf("left %q", l)
	}
}

func TestPrefixIsLiteral(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	now := time.Now()
	seed(t, pool, now, "a_b.c", "axb.c", "a%b.c")
	if _, err := PruneByRules(context.Background(), pool, []Rule{{"a_b.", 90}, {"a%", 90}}, nil, now, NoHold); err != nil {
		t.Fatal(err)
	}
	if l := left(t, pool); l != "axb.c" {
		t.Fatalf("left %q", l)
	}
}

func TestPruneByRulesRefusesAnEmptyPrefix(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	if _, err := PruneByRules(context.Background(), pool, []Rule{{"", 1}}, nil, time.Now(), NoHold); err == nil {
		t.Fatal("empty prefix accepted")
	}
}
