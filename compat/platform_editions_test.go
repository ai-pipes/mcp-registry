//go:build compat

package compat_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// editionRow is a migration of a second edition (the `ee` set), which this image does not ship.
const editionRow = "ee_0001_platform.sql"

// TestPlatformIgnoresAnotherEditionsMigrations judges a database that another edition migrated:
// the core skips the rows of a set it does not ship (decided migration-sets), where the reference
// refuses the database as one migrated by a newer version.
func TestPlatformIgnoresAnotherEditionsMigrations(t *testing.T) {
	s := harness.Start(t, harness.Options{Env: map[string]string{"SECRETS_KEY": newKey(t)}})
	image, cli := platformImage(), harness.DefaultCLI()
	before := migrationNames(t, s)

	execSQL(t, s, `insert into platform.schema_migrations (name) values ($1)`, editionRow)

	if s.Fixed(harness.DevMigrationSets) {
		s.SwapImage(t, image, cli)
		s.Answers(t)
		recs, _ := logRecords(t, s.Logs(t))
		if fatal := recordsAt(recs, "fatal"); len(fatal) != 0 {
			t.Fatalf("fatal records on a database with another edition's migration: %v", fatal)
		}
		if n := countSQL(t, s, "select count(*) from platform.schema_migrations where name = $1", editionRow); n != 1 {
			t.Fatalf("the row %s is not kept untouched: %d rows by that name", editionRow, n)
		}
		var core []string
		for _, name := range migrationNames(t, s) {
			if name != editionRow {
				core = append(core, name)
			}
		}
		if !slices.Equal(core, before) {
			t.Fatalf("the core migrations changed: %v, want %v", core, before)
		}
		return
	}
	code, logs := s.SwapImageExpectingExit(t, image, cli, nil)
	if code != 1 {
		t.Fatalf("exit code %d, logs: %s", code, logs)
	}
	recs, _ := logRecords(t, logs)
	fatal := recordsAt(recs, "fatal")
	if len(fatal) != 1 {
		t.Fatalf("fatal records: %v", fatal)
	}
	if msg, _ := fatal[0]["msg"].(string); !strings.Contains(msg, "unknown migration: "+editionRow+")") {
		t.Fatalf("fatal message: %q", msg)
	}
}

// eeRestrictionsDDL is what the enterprise edition's first migration creates, switched on.
const eeRestrictionsDDL = `create schema ee_platform;
create table ee_platform.restrictions (id boolean primary key default true check (id), active boolean not null default false);
insert into ee_platform.restrictions default values;
update ee_platform.restrictions set active = true`

const eeRestrictionsFatal = "this database carries restrictions of the enterprise edition; the core edition would lift them. Start mcp-registry-ee, or set ALLOW_EE_DOWNGRADE=true to start without them"

// TestPlatformRefusesToLiftEERestrictions judges a database whose enterprise restrictions are
// active (decided ee-downgrade-guard): the core refuses to start on it unless ALLOW_EE_DOWNGRADE=true,
// where the reference does not look at the table and starts.
func TestPlatformRefusesToLiftEERestrictions(t *testing.T) {
	s := harness.Start(t, harness.Options{Env: map[string]string{"SECRETS_KEY": newKey(t)}})
	image, cli := platformImage(), harness.DefaultCLI()
	execSQL(t, s, eeRestrictionsDDL)

	if !s.Fixed(harness.DevEEDowngradeGuard) {
		s.SwapImage(t, image, cli)
		s.Answers(t)
		recs, _ := logRecords(t, s.Logs(t))
		if fatal := recordsAt(recs, "fatal"); len(fatal) != 0 {
			t.Fatalf("fatal records on a database with active restrictions: %v", fatal)
		}
		return
	}
	code, logs := s.SwapImageExpectingExit(t, image, cli, nil)
	if code != 1 {
		t.Fatalf("exit code %d, logs: %s", code, logs)
	}
	recs, _ := logRecords(t, logs)
	fatal := recordsAt(recs, "fatal")
	if len(fatal) != 1 {
		t.Fatalf("fatal records: %v", fatal)
	}
	if msg, _ := fatal[0]["msg"].(string); msg != eeRestrictionsFatal {
		t.Fatalf("fatal message: %q", msg)
	}

	s.SwapImage(t, image, cli, map[string]string{"ALLOW_EE_DOWNGRADE": "true"})
	s.Answers(t)
	recs, _ = logRecords(t, s.Logs(t))
	warn := 0
	for _, r := range recordsAt(recs, "warn") {
		if msg, _ := r["msg"].(string); msg == "ALLOW_EE_DOWNGRADE=true: starting without the enterprise edition's restrictions" {
			warn++
		}
	}
	if warn != 1 {
		t.Fatalf("warn records of the downgrade: %d", warn)
	}
}
