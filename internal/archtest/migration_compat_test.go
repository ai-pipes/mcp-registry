package archtest

import (
	"slices"
	"testing"
)

// During a rolling upgrade the previous version serves on the new schema (CONTRIBUTING.md,
// "Migrations"): no new migration takes away what it uses, except by an agreed, marked exception.
func TestNoMigrationBreaksThePreviousVersion(t *testing.T) {
	v, err := BreakingMigrations(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range v {
		t.Errorf("%s: the previous version still runs on this schema during an upgrade; see CONTRIBUTING.md, \"Migrations\"", x)
	}
}

// Every refused form is found on its own line, an exception without a reason included.
func TestBreakingMigrationsNamesEveryForm(t *testing.T) {
	got, err := BreakingMigrations("testdata/migration-breaks-previous")
	if err != nil {
		t.Fatal(err)
	}
	const f = "migrations/0030_breaks.sql:"
	want := []string{
		f + "2: DROP COLUMN", f + "3: DROP COLUMN", f + "4: DROP TABLE", f + "5: RENAME", f + "7: ALTER COLUMN ... TYPE",
		f + "9: ALTER COLUMN ... TYPE", f + "10: SET NOT NULL", f + "11: DROP SCHEMA", f + "13: RENAME", f + "16: DROP TABLE",
		"ee/migrations/ee_0005_breaks.sql:2: DROP COLUMN",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}
