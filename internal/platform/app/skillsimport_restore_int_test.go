//go:build integration

package app

import (
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

// TestImportSkillsRegistryFromARestoredDump runs the cutover's step 5 (UPGRADING.md, "From the
// skills-registry server") with the commands written there, on the standard fixture: a custom-format
// dump of the source, a new database owned by a role that is not a superuser (mcp after "The database
// role"), made from template0, its extensions created by the superuser, and pg_restore as that role
// with the dump's EXTENSION entries left out. In 3.0.0 the documented pg_restore stopped at the
// dump's COMMENT ON EXTENSION citext, which only the extension's owner may run. The import then reads
// the restored copy through that role and copies everything.
func TestImportSkillsRegistryFromARestoredDump(t *testing.T) {
	e := newImportEnv(t)
	src, err := url.Parse(e.srcURL)
	if err != nil {
		t.Fatal(err)
	}
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	suffix := hex.EncodeToString(b[:])
	role, db, dump, list := "importer_"+suffix, "import_"+suffix, "/tmp/ts-"+suffix+".dump", "/tmp/ts-"+suffix+".list"

	run := func(cmd ...string) string {
		t.Helper()
		code, out := pgtest.Exec(t, cmd...)
		if code != 0 {
			t.Fatalf("%s: exit %d\n%s", strings.Join(cmd, " "), code, out)
		}
		return out
	}
	t.Cleanup(func() {
		pgtest.Exec(t, "rm", "-f", dump, list)
		pgtest.Exec(t, "psql", "-U", "postgres", "-d", "postgres", "-c", "drop database if exists "+db+" with (force)", "-c", "drop role if exists "+role)
	})

	// Step 4: the dump of the source.
	run("pg_dump", "-Fc", "-U", "postgres", "-d", strings.TrimPrefix(src.Path, "/"), "-f", dump)
	// Step 5, as UPGRADING.md writes it (mcp is the role here).
	run("psql", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres",
		"-c", "create role "+role+" login password 'restore'",
		"-c", "create database "+db+" owner "+role+" template template0")
	run("psql", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", db,
		"-c", "create extension if not exists vector", "-c", "create extension if not exists citext")
	run("sh", "-c", "pg_restore -l "+dump+" | grep -v ' EXTENSION ' > "+list)
	run("pg_restore", "-U", role, "-d", db, "--no-owner", "--no-acl", "--exit-on-error", "-L", list, dump)
	if out := run("psql", "-U", "postgres", "-d", db, "-Atc", "select rolsuper from pg_roles where rolname = '"+role+"'"); strings.TrimSpace(out) != "f" {
		t.Fatalf("%s is a superuser: %q", role, out)
	}

	restored := *src
	restored.User = url.UserPassword(role, "restore")
	restored.Path = "/" + db
	r := e.run("import-skills-registry", restored.String())
	if r.code != 0 || r.stdout != standardImport || r.stderr != "" {
		t.Fatalf("import from the restored dump: %+v\nwant stdout\n%s", r, standardImport)
	}
}
