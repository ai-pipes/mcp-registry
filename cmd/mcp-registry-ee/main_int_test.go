//go:build integration

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/internal/entry"
	"github.com/ai-pipes/mcp-registry/ee/platform/eeapp"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestTheEEBuildAppliesItsSet: the program run with the enterprise edition applies the edition's
// migration set besides the core's (here through a CLI command that reaches the database: the
// migrations run before the command is looked up), and the restrictions mark it creates is off.
func TestTheEEBuildAppliesItsSet(t *testing.T) {
	url := pgtest.StartURL(t)
	env := map[string]string{
		"DATABASE_URL": url,
		"PUBLIC_URL":   "http://localhost:3000",
		"SECRETS_KEY":  "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
	}
	ed := eeapp.Edition()
	ed.Version = "9.9.9-test"
	var out, errOut bytes.Buffer
	if code := entry.Run(context.Background(), ed, []string{"no-such-command"}, env, strings.NewReader(""), &out, &errOut); code != 2 {
		t.Fatalf("exit %d, want 2 (unknown command after the migrations): %s", code, errOut.String())
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var n int
	if err := pool.QueryRow(ctx, "select count(*) from platform.schema_migrations where name = 'ee_0001_platform.sql'").Scan(&n); err != nil || n != 1 {
		t.Fatalf("ee_0001_platform.sql recorded %d times (%v)", n, err)
	}
	active, err := migrate.EERestrictionsActive(ctx, pool)
	if err != nil || active {
		t.Fatalf("restrictions active = %v (%v), want false", active, err)
	}
}

// TestTheCoreTakesOverAnEEDatabase: the enterprise entry migrates a database, then the core entry
// runs on the same database (restrictions off): it is not refused, applies nothing new and leaves
// the ee set's row where it is.
func TestTheCoreTakesOverAnEEDatabase(t *testing.T) {
	url := pgtest.StartURL(t)
	env := map[string]string{
		"DATABASE_URL": url,
		"PUBLIC_URL":   "http://localhost:3000",
		"SECRETS_KEY":  "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
	}
	ctx := context.Background()
	ed := eeapp.Edition()
	ed.Version = "9.9.9-test"
	var out, errOut bytes.Buffer
	if code := entry.Run(ctx, ed, []string{"no-such-command"}, env, strings.NewReader(""), &out, &errOut); code != 2 {
		t.Fatalf("ee: exit %d, want 2: %s", code, errOut.String())
	}

	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	names := func() string {
		var s string
		if err := pool.QueryRow(ctx, "select string_agg(name, ',' order by name) from platform.schema_migrations").Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := names()

	out.Reset()
	errOut.Reset()
	core := entry.Edition{Name: "core", Version: "9.9.9-test"}
	if code := entry.Run(ctx, core, []string{"no-such-command"}, env, strings.NewReader(""), &out, &errOut); code != 2 {
		t.Fatalf("core: exit %d, want 2 (not refused): %s", code, errOut.String())
	}
	if after := names(); after != before || !strings.Contains(after, "ee_0001_platform.sql") {
		t.Fatalf("migrations changed or lost the ee row:\nbefore %s\nafter  %s", before, after)
	}
}
