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

// `license` is the enterprise binary's command (exit 0 whatever the status) and an unknown command
// of the core's (exit 2): review point 5 of 2.5.0. A refused LICENSE_KEY_FILE, SCIM,
// SCIM_GROUP_NAME, AUDIT_CHAIN_KEY or AUDIT_RETENTION is a configuration error of the enterprise
// binary.
func TestTheLicenseCommandIsTheEnterpriseEditions(t *testing.T) {
	env := map[string]string{
		"DATABASE_URL": pgtest.StartURL(t),
		"PUBLIC_URL":   "http://localhost:3000",
		"SECRETS_KEY":  "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
	}
	ctx := context.Background()
	ed := eeapp.Edition()
	ed.Version = "9.9.9-test"
	var out, errOut bytes.Buffer
	if code := entry.Run(ctx, ed, []string{"license"}, env, strings.NewReader(""), &out, &errOut); code != 0 ||
		!strings.HasPrefix(out.String(), "edition: ee\nstatus: none\n") {
		t.Fatalf("ee: exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}

	out.Reset()
	errOut.Reset()
	core := entry.Edition{Name: "core", Version: "9.9.9-test"}
	if code := entry.Run(ctx, core, []string{"license"}, env, strings.NewReader(""), &out, &errOut); code != 2 ||
		!strings.HasPrefix(errOut.String(), `error: unknown command "license"`) {
		t.Fatalf("core: exit %d, stderr %q", code, errOut.String())
	}

	out.Reset()
	errOut.Reset()
	env["LICENSE_KEY_FILE"] = "/nonexistent/licence"
	if code := entry.Run(ctx, ed, []string{"license"}, env, strings.NewReader(""), &out, &errOut); code != 1 ||
		errOut.String() != "Invalid configuration:\n  LICENSE_KEY_FILE: cannot read the file /nonexistent/licence\n" {
		t.Fatalf("a missing key file: exit %d, stderr %q", code, errOut.String())
	}
	delete(env, "LICENSE_KEY_FILE")

	// SCIM, SCIM_GROUP_NAME, AUDIT_CHAIN_KEY and AUDIT_RETENTION are the edition's settings: a bad
	// value is a configuration error naming the variable (never the key).
	for name, want := range map[string]string{
		"SCIM":            "SCIM: must be on or off",
		"SCIM_GROUP_NAME": "SCIM_GROUP_NAME: must be displayName or externalId",
		"AUDIT_CHAIN_KEY": "AUDIT_CHAIN_KEY: must be base64 of at least 32 bytes (openssl rand -base64 32)",
		"AUDIT_RETENTION": "AUDIT_RETENTION: yes: want <action prefix>=<days>",
	} {
		out.Reset()
		errOut.Reset()
		env[name] = "yes"
		if code := entry.Run(ctx, ed, []string{"license"}, env, strings.NewReader(""), &out, &errOut); code != 1 ||
			errOut.String() != "Invalid configuration:\n  "+want+"\n" {
			t.Fatalf("%s=yes: exit %d, stderr %q", name, code, errOut.String())
		}
		delete(env, name)
	}
}

// A known command of the edition given wrong arguments prints only its own usage and the hint
// line (decided cli-own-usage), like a core command.
func TestAnEnterpriseCommandsBadArgumentsPrintItsOwnUsage(t *testing.T) {
	env := map[string]string{
		"DATABASE_URL": pgtest.StartURL(t),
		"PUBLIC_URL":   "http://localhost:3000",
		"SECRETS_KEY":  "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
	}
	ed := eeapp.Edition()
	ed.Version = "9.9.9-test"
	for _, args := range [][]string{{"create-scim-token", "--foo"}, {"list-scim-tokens", "x"}, {"revoke-scim-token"}, {"verify-audit", "--foo"}, {"audit-export-status", "x"}} {
		var out, errOut bytes.Buffer
		code := entry.Run(context.Background(), ed, args, env, strings.NewReader(""), &out, &errOut)
		got := errOut.String()
		if code != 2 || out.Len() != 0 || !strings.HasPrefix(got, "error: ") || !strings.Contains(got, "\nUsage: mcp-registry\n  "+args[0]) ||
			!strings.HasSuffix(got, "Run \"mcp-registry help\" to see every command.\n") {
			t.Errorf("%v: exit %d stdout %q stderr %q", args, code, out.String(), got)
		}
		for _, other := range []string{"create-user", "license", "create-scim-token", "list-scim-tokens", "revoke-scim-token", "verify-audit", "audit-export-status"} {
			if other != args[0] && strings.Contains(got, other) {
				t.Errorf("%v: the usage names %s: %q", args, other, got)
			}
		}
	}
}
