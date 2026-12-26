//go:build integration

package app

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

// restrictionsOn creates the table the enterprise edition's first migration creates, with the
// restrictions active.
func restrictionsOn(t *testing.T, url string) {
	t.Helper()
	exec(t, url, `create schema ee_platform;
create table ee_platform.restrictions (id boolean primary key default true check (id), active boolean not null default false);
insert into ee_platform.restrictions default values;
update ee_platform.restrictions set active = true`)
}

func fatalRecords(t *testing.T, in *instance) []map[string]any {
	t.Helper()
	var fatal []map[string]any
	for _, r := range in.logs.records(t) {
		if levelOf(r) == levelFatal {
			fatal = append(fatal, r)
		}
	}
	return fatal
}

func TestTheCoreRefusesActiveRestrictions(t *testing.T) {
	url := pgtest.StartURL(t)
	key := newKey(t)
	startInstance(t, baseConfig(url, key), nil).stop("SIGTERM")
	restrictionsOn(t, url)

	cfg := baseConfig(url, key)
	cfg.Port = pgtest.FreePort(t)
	in := launch(t, cfg, nil)
	if code := in.exit(); code != 1 {
		t.Fatalf("exit %d; log:\n%s", code, in.logs.String())
	}
	fatal := fatalRecords(t, in)
	if len(fatal) != 1 || fatal[0]["msg"] != msgEERestrictions {
		t.Fatalf("fatal records: %v", fatal)
	}
	if len(in.logs.find(t, "listening")) != 0 {
		t.Fatal("listening after a refused start")
	}
	eventuallyNoConnections(t, url)
}

func TestAllowEEDowngradeStartsWithAWarning(t *testing.T) {
	url := pgtest.StartURL(t)
	key := newKey(t)
	startInstance(t, baseConfig(url, key), nil).stop("SIGTERM")
	restrictionsOn(t, url)

	cfg := baseConfig(url, key)
	cfg.AllowEEDowngrade = true
	in := startInstance(t, cfg, nil)
	warns := in.logs.find(t, msgEEDowngradeAllowed)
	if len(warns) != 1 || warns[0]["level"].(float64) != 40 {
		t.Fatalf("warn records: %v", warns)
	}
	if code := in.stop("SIGTERM"); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestAnEEBuildIgnoresTheGuard(t *testing.T) {
	url := pgtest.StartURL(t)
	cfg := baseConfig(url, newKey(t))
	// The ee set creates the table and activates it itself; with the set passed the guard is off.
	ddl := `create schema ee_platform;
create table ee_platform.restrictions (id boolean primary key default true check (id), active boolean not null default false);
insert into ee_platform.restrictions default values;
update ee_platform.restrictions set active = true;`
	in := startInstance(t, cfg, func(o *Options) {
		o.MigrationSets = []migrate.Set{{Name: "ee", Files: fstest.MapFS{"ee_0001_platform.sql": {Data: []byte(ddl)}}}}
	})
	if len(in.logs.find(t, msgEEDowngradeAllowed)) != 0 || len(fatalRecords(t, in)) != 0 {
		t.Fatalf("log:\n%s", in.logs.String())
	}
	in.stop("SIGTERM")
}

func TestTheCLIRefusesActiveRestrictions(t *testing.T) {
	url := pgtest.StartURL(t)
	key := newKey(t)
	var calls stubCalls
	runCLI(t, url, key, &calls, "stub")
	restrictionsOn(t, url)
	before := len(calls.order)

	r := runCLI(t, url, key, &calls, "stub")
	if r.code != 1 || r.stdout != "" || r.stderr != "error: "+msgEERestrictions+"\n" {
		t.Fatalf("%+v", r)
	}
	if len(calls.order) != before {
		t.Errorf("the command ran against restricted data: %v", calls.order)
	}

	cfg := baseConfig(url, key)
	cfg.AllowEEDowngrade = true
	var out, errOut bytes.Buffer
	code := RunCLI(context.Background(), CLIOptions{
		Config: cfg, Version: "9.9.9-test", Args: []string{"stub"},
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, modules: calls.module,
	})
	if code != 0 || !strings.Contains(errOut.String(), msgEEDowngradeAllowed) {
		t.Fatalf("code %d, stderr %q", code, errOut.String())
	}
}

// A refused core applies nothing: the guard runs before the first migration.
func TestARefusedCoreAppliesNoMigration(t *testing.T) {
	url := pgtest.StartURL(t)
	restrictionsOn(t, url)

	cfg := baseConfig(url, newKey(t))
	cfg.Port = pgtest.FreePort(t)
	in := launch(t, cfg, nil)
	if code := in.exit(); code != 1 {
		t.Fatalf("exit %d; log:\n%s", code, in.logs.String())
	}
	if fatal := fatalRecords(t, in); len(fatal) != 1 || fatal[0]["msg"] != msgEERestrictions {
		t.Fatalf("fatal records: %v", fatal)
	}
	assertNothingMigrated(t, url)

	var calls stubCalls
	r := runCLI(t, url, newKey(t), &calls, "no-such-command")
	if r.code != 1 || r.stderr != "error: "+msgEERestrictions+"\n" {
		t.Fatalf("a mistyped command on a restricted database: %+v", r)
	}
	assertNothingMigrated(t, url)
}

func assertNothingMigrated(t *testing.T, url string) {
	t.Helper()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var present bool
	if err := pool.QueryRow(ctx, `select to_regclass('platform.schema_migrations') is not null`).Scan(&present); err != nil {
		t.Fatal(err)
	}
	if present {
		var n int
		if err := pool.QueryRow(ctx, `select count(*) from platform.schema_migrations`).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%d migrations applied by a refused start (%v)", n, err)
		}
	}
}
