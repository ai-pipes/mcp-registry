//go:build compat

package compat_test

import (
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
		if got := countSQL(t, s, "select count(*) from platform.schema_migrations"); got != len(before)+1 {
			t.Fatalf("%d migrations recorded, want %d: the start applied or removed something", got, len(before)+1)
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
