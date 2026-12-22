//go:build integration

package app

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

// demoSet is an edition's set with one file, which records the connection that applied it.
func demoSet() []migrate.Set {
	return []migrate.Set{{Name: "demo", Files: fstest.MapFS{
		"demo_0001_who.sql": {Data: []byte(`create table public.who as select current_setting('application_name') as name`)},
	}}}
}

func migrateRun(cfg config.Config, sets []migrate.Set, args ...string) cliRun {
	var out, errOut bytes.Buffer
	code := RunCLI(context.Background(), CLIOptions{
		Config: cfg, Version: "9.9.9-test", Args: append([]string{"migrate"}, args...), Stdout: &out, Stderr: &errOut, MigrationSets: sets,
	})
	return cliRun{code, out.String(), errOut.String()}
}

func TestMigrateCommand(t *testing.T) {
	cfg := newCLIEnv(t).cfg
	catalogConfig(&cfg)

	r := migrateRun(cfg, nil)
	if r.code != 0 || r.stderr != "" || !strings.HasPrefix(r.stdout, "migrations: ") || !strings.Contains(r.stdout, " applied (0001_platform.sql, ") ||
		!strings.HasSuffix(r.stdout, "\nkey check: none stored (the first server start records the key)\n") {
		t.Fatalf("empty database: %+v", r)
	}
	// The command never records a key: the first server start does.
	startInstance(t, cfg, nil).stop("SIGTERM")
	if r = migrateRun(cfg, nil); r.code != 0 || r.stdout != "migrations: 0 applied\nkey check: ok\n" || r.stderr != "" {
		t.Fatalf("nothing to apply: %+v", r)
	}
	if r = migrateRun(cfg, nil, "now"); r.code != 2 || r.stdout != "" || !strings.Contains(r.stderr, "Usage: mcp-registry\n  migrate\n") {
		t.Fatalf("an argument: %+v", r)
	}

	// Another key: replicas started with it would refuse, so nothing is applied for them.
	other := cfg
	other.SecretsKey = config.NewSecretBytes(newKey(t))
	if r = migrateRun(other, demoSet()); r.code != 1 || r.stdout != "" || r.stderr != "error: "+msgMigrateKeyMismatch+"\n" {
		t.Fatalf("another key: %+v", r)
	}
	other.SecretsKeyOld = cfg.SecretsKey
	if r = migrateRun(other, demoSet()); r.code != 0 || !strings.HasPrefix(r.stdout, "migrations: 1 applied (demo_0001_who.sql)\nkey check: the stored check still has the old key") {
		t.Fatalf("during a rotation: %+v", r)
	}

	exec(t, cfg.DatabaseURL.Reveal(), `insert into platform.schema_migrations (name) values ('0999_later.sql')`)
	if r = migrateRun(cfg, nil); r.code != 1 || r.stdout != "" || !strings.Contains(r.stderr, "unknown migration: 0999_later.sql") {
		t.Fatalf("a newer database: %+v", r)
	}
}

// With DATABASE_MIGRATION_URL the server runs behind a pooler in transaction mode: the migrations take
// the direct address, everything else the pooler.
func TestTheServerRunsBehindATransactionPooler(t *testing.T) {
	direct := pgtest.StartURL(t)
	cfg := replicaConfig(pgtest.StartPooler(t, direct), newKey(t))
	catalogConfig(&cfg)
	cfg.DatabaseMigrationURL = config.NewSecret(direct + "&application_name=direct-migrations")
	in := startReplica(t, cfg, func(o *Options) { o.MigrationSets = demoSet() })
	if code, body, _ := get(t, in.base+"/readyz"); code != 200 {
		t.Fatalf("/readyz %d %s", code, body)
	}
	if n := queryInt(t, direct, `select count(*) from public.who where name = 'direct-migrations'`); n != 1 {
		t.Fatal("the migrations did not run through DATABASE_MIGRATION_URL")
	}
	eventually(t, waitLimit, "the replica behind the pooler leads", func() bool { return leads(t, in) })
	if code := in.stop("SIGTERM"); code != 0 {
		t.Fatalf("exit %d\n%s", code, in.logs)
	}
	if r := migrateRun(cfg, demoSet()); r.code != 0 || r.stdout != "migrations: 0 applied\nkey check: ok\n" {
		t.Fatalf("the command behind the pooler: %+v", r)
	}
}

// The migration address matters only when there is something to apply; what is wrong with it is said
// without quoting it.
func TestTheMigrationAddress(t *testing.T) {
	url := pgtest.StartURL(t)
	cfg := baseConfig(url, newKey(t))
	catalogConfig(&cfg)
	cfg.DatabaseMigrationURL = config.NewSecret("postgres://ZZ-user:ZZ-password@127.0.0.1:1/ZZ-db")
	refused := migrateRun(cfg, nil)
	if refused.code != 1 || !strings.HasPrefix(refused.stderr, "error: DATABASE_MIGRATION_URL: cannot connect to the database (") || strings.Contains(refused.stderr, "ZZ-") {
		t.Fatalf("unreachable: %+v", refused)
	}

	other := cfg
	other.DatabaseMigrationURL = config.NewSecret(pgtest.StartURL(t))
	if r := migrateRun(other, nil); r.code != 1 || r.stderr != "error: DATABASE_MIGRATION_URL: "+msgMigrationOtherDatabase+"\n" {
		t.Fatalf("another database: %+v", r)
	}

	plain := cfg
	plain.DatabaseMigrationURL = config.Secret{}
	if r := migrateRun(plain, nil); r.code != 0 {
		t.Fatalf("without the address: %+v", r)
	}
	if r := migrateRun(cfg, nil); r.code != 0 || !strings.HasPrefix(r.stdout, "migrations: 0 applied\n") {
		t.Fatalf("nothing to apply: %+v", r)
	}
}

// Changing SECRETS_KEY without a stop (OPERATIONS.md, "Without downtime"): at every step of the four
// rollouts an old and a new replica run together, and each opens what the other seals.
func TestChangingTheKeyAcrossReplicasWithoutAStop(t *testing.T) {
	e := newKeysEnv(t)
	with := func(current, old []byte) config.Config {
		cfg := e.cfg
		cfg.SecretsKey, cfg.SecretsKeyOld = config.NewSecretBytes(current), config.NewSecretBytes(old)
		return cfg
	}
	steps := []struct {
		name string
		cfg  config.Config
	}{
		{"the old key alone", with(e.old, nil)},
		{"1: the new key only opens", with(e.old, e.next)},
		{"2: the new key seals", with(e.next, e.old)},
		{"4: the new key alone", with(e.next, nil)},
	}
	start := func(cfg config.Config) (*instance, Runtime) {
		var rt Runtime
		in := startReplica(t, cfg, func(o *Options) {
			o.modules = func(r Runtime) []Module { rt = r; return nil }
		})
		return in, rt
	}
	e.addServer("stored", keysPlain)
	before, old := start(steps[0].cfg)
	for i, s := range steps[1:] {
		if i == 2 {
			// 3: every replica seals with the new key; what the old one sealed is re-sealed, twice.
			for range 2 {
				if r := e.run(e.rotate, "rotate-secrets-key"); r.code != 0 {
					t.Fatalf("rotate: %+v", r)
				}
			}
		}
		after, next := start(s.cfg) // a replica that refuses the key check does not listen
		for _, p := range []struct{ from, to Runtime }{{old, next}, {next, old}} {
			sealed, err := p.from.Box.Seal("v")
			if err != nil {
				t.Fatal(err)
			}
			if plain, err := p.to.Box.Open(sealed); err != nil || plain != "v" {
				t.Fatalf("%s: one replica cannot open what the other sealed", s.name)
			}
			if plain, err := p.to.Box.Open(e.bytes(`select secret from catalog.servers where slug = 'stored'`)); err != nil || plain != keysPlain {
				t.Fatalf("%s: a replica cannot open the stored secret", s.name)
			}
		}
		before.stop("SIGTERM")
		before, old = after, next
	}
	before.stop("SIGTERM")
}
