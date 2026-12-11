//go:build compat

package compat_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// editionRow is a migration of a second edition (the `ee` set), which this image does not ship.
const editionRow = "ee_0001_platform.sql"

// eeTreeMigrations is every file of the `ee` set this tree ships (ee/migrations/ee_*.sql), in
// name order: what the enterprise image applies, so a new file of the set needs no edit here.
func eeTreeMigrations(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join("..", "ee", "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "ee_") && strings.HasSuffix(e.Name(), ".sql") {
			out = append(out, e.Name())
		}
	}
	if len(out) == 0 {
		t.Fatal("ee/migrations holds no file of the ee set")
	}
	slices.Sort(out)
	return out
}

// withEEMigrations is names plus every file of the tree's `ee` set that names lacks, in name order.
func withEEMigrations(t *testing.T, names []string) []string {
	t.Helper()
	out := slices.Clone(names)
	for _, name := range eeTreeMigrations(t) {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// eeMigrationsOf is the names of the `ee` set among names, in their order.
func eeMigrationsOf(names []string) []string {
	var out []string
	for _, name := range names {
		if strings.HasPrefix(name, "ee_") {
			out = append(out, name)
		}
	}
	return out
}

// requireTheEESet fails unless names holds the core's first migration and exactly the tree's `ee`
// set.
func requireTheEESet(t *testing.T, names []string) {
	t.Helper()
	if want := eeTreeMigrations(t); !slices.Contains(names, "0001_platform.sql") || !slices.Equal(eeMigrationsOf(names), want) {
		t.Fatalf("the enterprise image recorded the migrations %v, want the core's and exactly %v", names, want)
	}
}

// TestPlatformIgnoresAnotherEditionsMigrations judges a database that another edition migrated:
// the core skips the rows of a set it does not ship (decided migration-sets), where the reference
// refuses the database as one migrated by a newer version.
//
// The enterprise image ships the set `ee`, so for it the row is its own: it recorded the row at its
// first start, and a row of the `ee` set it does not ship is refused like any newer migration.
func TestPlatformIgnoresAnotherEditionsMigrations(t *testing.T) {
	s := harness.Start(t, harness.Options{Env: map[string]string{"SECRETS_KEY": newKey(t)}})
	image, cli := platformImage(), harness.DefaultCLI()
	before := migrationNames(t, s)

	if harness.EE() {
		eeOwnSetRecordedAndANewerOneRefused(t, s, before)
		return
	}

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
//
// The enterprise image is the edition that sets the mark: its first migration created the table
// (one row, inactive), and it starts on the database with the mark active, without the variable.
func TestPlatformRefusesToLiftEERestrictions(t *testing.T) {
	s := harness.Start(t, harness.Options{Env: map[string]string{"SECRETS_KEY": newKey(t)}})
	image, cli := platformImage(), harness.DefaultCLI()
	if harness.EE() {
		eeRestrictionsInactive(t, s)
		execSQL(t, s, `update ee_platform.restrictions set active = true`)
		eeStartsOnActiveRestrictions(t, s, image, cli)
		return
	}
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

// eeNewerRow is a migration of the `ee` set that no build ships (a database of a newer enterprise
// edition).
const eeNewerRow = "ee_9999_compat_newer.sql"

const licenceNoneMsg = "licence none: running as the core edition"

// eeOwnSetRecordedAndANewerOneRefused is the enterprise branch of
// TestPlatformIgnoresAnotherEditionsMigrations: the image recorded its own set (every file of the
// tree's ee/migrations) once at its first start (before holds the names it recorded); a restart applies nothing; a
// database that holds a row of the `ee` set this build does not ship is refused with exit 1, one
// fatal record naming it and nothing applied; without that row it starts again.
func eeOwnSetRecordedAndANewerOneRefused(t *testing.T, s *harness.Stack, before []string) {
	t.Helper()
	image, cli := platformImage(), harness.DefaultCLI()
	requireTheEESet(t, before)
	s.SwapImage(t, image, cli)
	if got := migrationNames(t, s); !slices.Equal(got, before) {
		t.Fatalf("migrations %v after a restart, want %v", got, before)
	}

	execSQL(t, s, `insert into platform.schema_migrations (name) values ($1)`, eeNewerRow)
	code, logs := s.SwapImageExpectingExit(t, image, cli, nil)
	if code != 1 {
		t.Fatalf("exit code %d, logs: %s", code, logs)
	}
	recs, _ := logRecords(t, logs)
	fatal := recordsAt(recs, "fatal")
	if len(fatal) != 1 {
		t.Fatalf("fatal records: %v", fatal)
	}
	if msg, _ := fatal[0]["msg"].(string); !strings.Contains(msg, "migrated by a newer version of mcp-registry (unknown migration: "+eeNewerRow+")") {
		t.Fatalf("fatal message: %q", msg)
	}
	if got := migrationNames(t, s); len(got) != len(before)+1 {
		t.Fatalf("migrations after the refusal: %v", got)
	}
	execSQL(t, s, `delete from platform.schema_migrations where name = $1`, eeNewerRow)
	s.SwapImage(t, image, cli)
	s.Answers(t)
	if got := migrationNames(t, s); !slices.Equal(got, before) {
		t.Fatalf("migrations %v after the row was removed, want %v", got, before)
	}
}

// eeRestrictionsInactive asserts what the `ee` set's first migration leaves: one row, inactive.
func eeRestrictionsInactive(t *testing.T, s *harness.Stack) {
	t.Helper()
	if n := countSQL(t, s, `select count(*) from ee_platform.restrictions`); n != 1 {
		t.Fatalf("ee_platform.restrictions holds %d rows, want 1", n)
	}
	if n := countSQL(t, s, `select count(*) from ee_platform.restrictions where active`); n != 0 {
		t.Fatal("the enterprise restrictions are active on a fresh database")
	}
}

// eeStartsOnActiveRestrictions swaps in the enterprise image on a database whose restrictions are
// active: it starts without ALLOW_EE_DOWNGRADE, logs no fatal record and no downgrade warning, and
// leaves the mark as it was.
func eeStartsOnActiveRestrictions(t *testing.T, s *harness.Stack, image, cli string) {
	t.Helper()
	s.SwapImage(t, image, cli)
	s.Answers(t)
	recs, _ := logRecords(t, s.Logs(t))
	if fatal := recordsAt(recs, "fatal"); len(fatal) != 0 {
		t.Fatalf("fatal records of the enterprise image on active restrictions: %v", fatal)
	}
	for _, r := range recordsAt(recs, "warn") {
		if msg, _ := r["msg"].(string); strings.Contains(msg, "ALLOW_EE_DOWNGRADE") {
			t.Fatalf("the enterprise image warned about a downgrade: %v", r)
		}
	}
	if n := countSQL(t, s, `select count(*) from ee_platform.restrictions where active`); n != 1 {
		t.Fatal("the enterprise image changed the restrictions mark")
	}
}

// TestPlatformEditionHandOver hands one database between the two images of this tree: the
// enterprise image (harness.EEImage, make compat-image-ee) creates it with people, a token, a
// shared_secret server and connections; the core under test takes it over (it starts, applies
// nothing, keeps the rows of the ee set, accepts the sessions, the token, the server's sealed
// secret and the connections); the enterprise image takes it back (it starts and applies nothing);
// then, with the restrictions mark active, the core refuses to start (the guard's one fatal record)
// and the enterprise image still starts.
//
// It judges the core built from this tree (decided migration-sets and ee-downgrade-guard): with
// COMPAT_FIXED not selecting migration-sets (the reference under test) it is skipped, since the
// reference refuses the enterprise database by design (TestPlatformReverseHandOver judges that); in
// the enterprise run (COMPAT_EDITION=ee) it is skipped, since the core run already judges both
// directions between the same two images.
func TestPlatformEditionHandOver(t *testing.T) {
	if harness.EE() {
		t.Skip("COMPAT_EDITION=ee: the hand-over between the editions is judged by the core run, which boots both images")
	}
	if !harness.FixedInEnv(t, harness.DevMigrationSets) {
		t.Skip("COMPAT_FIXED does not select migration-sets: the image under test is the reference, which refuses a database of the enterprise edition (TestPlatformReverseHandOver)")
	}
	eeImage := harness.RequireEEImage(t)
	key := newKey(t)
	s := harness.Start(t, harness.Options{Image: eeImage, CLI: harness.EECLI(), Env: map[string]string{"SECRETS_KEY": key}})
	core, coreCLI := platformImage(), harness.DefaultCLI()

	migrations := migrationNames(t, s)
	requireTheEESet(t, migrations)
	eeRestrictionsInactive(t, s)
	check := keyCheckBytes(t, s)
	people := createHandOverPeople(t, s)
	server := createHandOverServer(t, people)
	conns := createHandOverConnections(t, s, people)
	kept := &handOverKeptLogs{}
	connLeakCheck(t, s, people.admin)
	kept.scanAtEnd(t, connNoted)

	// unchanged asserts that the image the stack runs now applied nothing and kept the key check,
	// and that its start logged nothing at error level or above.
	unchanged := func(t *testing.T, who string) {
		t.Helper()
		if got := migrationNames(t, s); !slices.Equal(got, migrations) {
			t.Fatalf("migrations after %s started: %v, want %v", who, got, migrations)
		}
		if n := countSQL(t, s, "select count(*) from platform.key_check"); n != 1 || string(keyCheckBytes(t, s)) != string(check) {
			t.Fatalf("the key check changed under %s (%d rows)", who, n)
		}
		recs, _ := logRecords(t, s.Logs(t))
		if bad := recordsFrom(recs, "error"); len(bad) != 0 {
			t.Fatalf("records at error level or above when %s started: %v", who, bad)
		}
		if n := len(recordsWithMsg(recs, keyCreatedMsg)); n != 0 {
			t.Fatalf("%s recorded the key check again", who)
		}
	}

	t.Run("the core takes the enterprise database over: nothing applied, the enterprise row kept, everything accepted", func(t *testing.T) {
		kept.keep(t, s)
		s.SwapImage(t, core, coreCLI)
		unchanged(t, "the core")
		checkHandOverPeople(t, s, people)
		checkHandOverServer(t, s, people, server)
		checkHandOverConnections(t, s, people, conns)
		if r := identityMCPInitialize(t, s.Anonymous(), people.tokenValue); r.Status != 200 {
			t.Fatalf("the enterprise image's token on the core: %d %.200s", r.Status, r.Body)
		}
	})

	t.Run("the enterprise image takes it back: nothing applied, the sessions and the token accepted", func(t *testing.T) {
		kept.keep(t, s)
		s.SwapImage(t, eeImage, harness.EECLI())
		unchanged(t, "the enterprise image")
		if me := whoami(t, people.admin); me.UserID != people.adminID || me.Role != "admin" {
			t.Fatalf("the admin's session: %+v, want %s as admin", me, people.adminID)
		}
		if r := identityMCPInitialize(t, s.Anonymous(), people.tokenValue); r.Status != 200 {
			t.Fatalf("the token on the enterprise image: %d %.200s", r.Status, r.Body)
		}
	})

	t.Run("active restrictions: the core refuses with one fatal record, the enterprise image starts", func(t *testing.T) {
		if !harness.FixedInEnv(t, harness.DevEEDowngradeGuard) {
			t.Skip("COMPAT_FIXED does not select ee-downgrade-guard: the core's refusal is that deviation's decided behaviour")
		}
		execSQL(t, s, `update ee_platform.restrictions set active = true`)
		kept.keep(t, s)
		code, logs := s.SwapImageExpectingExit(t, core, coreCLI, nil)
		kept.add(logs)
		if code != 1 {
			t.Fatalf("exit code %d, logs: %s", code, logs)
		}
		recs, _ := logRecords(t, logs)
		fatal := recordsAt(recs, "fatal")
		if len(fatal) != 1 || fatal[0]["msg"] != eeRestrictionsFatal {
			t.Fatalf("fatal records: %v", fatal)
		}
		assertNoKey(t, logs, key)
		if got := migrationNames(t, s); !slices.Equal(got, migrations) {
			t.Fatalf("migrations after the refusal: %v, want %v", got, migrations)
		}
		eeStartsOnActiveRestrictions(t, s, eeImage, harness.EECLI())
		unchanged(t, "the enterprise image")
	})
}
