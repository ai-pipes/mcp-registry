package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/crypto"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/ai-pipes/mcp-registry/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
)

// migrationAddressError is a DATABASE_MIGRATION_URL that cannot be used. Its text is written for the
// operator and never quotes the address.
type migrationAddressError struct{ reason string }

func (e *migrationAddressError) Error() string { return "DATABASE_MIGRATION_URL: " + e.reason }

const msgMigrationOtherDatabase = "names another database than DATABASE_URL: the migrations applied there are missing here"

// applyMigrations brings the database of pool up to date with the core's migrations and those of
// sets, and returns the names it applied. With DATABASE_MIGRATION_URL they run through that address (a
// pooler in transaction mode, which DATABASE_URL may name, cannot hold the session lock they take);
// it is opened only when there is something to apply, so an ordinary start does not depend on it.
func applyMigrations(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, sets []migrate.Set) ([]string, error) {
	all := append([]migrate.Set{{Name: migrate.CoreSet, Files: migrations.FS}}, sets...)
	if !cfg.DatabaseMigrationURL.IsSet() {
		return migrate.Run(ctx, pool, all...)
	}
	if pending, err := migrate.Pending(ctx, pool, all...); err != nil || len(pending) == 0 {
		return nil, err
	}
	openCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	direct, err := db.Open(openCtx, cfg.DatabaseMigrationURL.Reveal(), databasePassword(cfg), db.Options{MaxConns: 1})
	cancel()
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("open the migration address: %w", ctx.Err())
		}
		return nil, &migrationAddressError{reason: err.Error()} // db.Open's text quotes neither the address nor a password
	}
	defer direct.Close()
	applied, err := migrate.Run(ctx, direct, all...)
	if err != nil {
		return applied, err
	}
	left, err := migrate.Pending(context.WithoutCancel(ctx), pool, all...)
	if err != nil {
		return applied, err
	}
	if len(left) > 0 {
		return applied, &migrationAddressError{reason: msgMigrationOtherDatabase}
	}
	return applied, nil
}

// migrationFailure is the text of a failed applyMigrations when it was written for the operator (it
// carries no data); ok is false for any other error.
func migrationFailure(err error) (text string, ok bool) {
	var newer *migrate.NewerDatabaseError
	var failed *migrate.MigrationError
	var badSet *migrate.SetError
	var address *migrationAddressError
	if errors.As(err, &newer) || errors.As(err, &failed) || errors.As(err, &badSet) || errors.As(err, &address) {
		return err.Error(), true
	}
	return "", false
}

// cmdMigrate is the command that only prepares the database, for a step that runs before new replicas
// start (the chart's migration Job).
const cmdMigrate = "migrate"

// msgMigrateKeyMismatch: the replicas of this configuration would refuse to start, so the schema stays
// as the running ones know it.
const msgMigrateKeyMismatch = `SECRETS_KEY does not match the data in this database; no migration was applied. See "Recovering from a key mismatch" in the README.`

// refuseMigrate judges the key before `migrate` changes anything: a migration ahead of replicas that
// then refuse to start would leave the old ones unable to restart.
func refuseMigrate(ctx context.Context, cfg config.Config, pool *pgxpool.Pool) error {
	verdict, err := inspectKey(ctx, cfg, pool)
	if err != nil {
		return CommandError("secrets key check failed")
	}
	if verdict == crypto.KeyCheckMismatch {
		return CommandError(msgMigrateKeyMismatch)
	}
	return nil
}

func inspectKey(ctx context.Context, cfg config.Config, pool *pgxpool.Pool) (string, error) {
	return crypto.Inspect(ctx, pool, crypto.NewKeys(cfg.SecretsKey.Reveal(), cfg.SecretsKeyOld.Reveal()))
}

// migrateCommand reports what RunCLI has done by the time a command runs: every command applies the
// migrations first, this one does nothing else.
func migrateCommand(rt Runtime) CLICommand {
	return CLICommand{Name: cmdMigrate, Usage: `  migrate
      Apply the pending database migrations, check SECRETS_KEY against the database and exit. The
      server does both at every start: use it as a step before new replicas start.
`, Guard: GuardNone, Run: func(ctx context.Context, cio CLIIO, args []string) error {
		p, err := argSpec{}.parse(args)
		if err != nil {
			return err
		}
		if err := p.expectPositionals(0); err != nil {
			return err
		}
		verdict, err := inspectKey(ctx, rt.Config, rt.Pool)
		if err != nil {
			return interrupted(ctx, err)
		}
		line := fmt.Sprintf("migrations: %d applied", len(rt.Applied))
		if len(rt.Applied) > 0 {
			line += " (" + strings.Join(rt.Applied, ", ") + ")"
		}
		out(cio, line)
		out(cio, "key check: "+migrateKeyText(verdict))
		return nil
	}}
}

// migrateKeyText is what `migrate` says about the key check; a mismatch never gets this far.
func migrateKeyText(verdict string) string {
	switch verdict {
	case crypto.KeyCheckOK:
		return "ok"
	case crypto.KeyCheckNeedsRotation:
		return "the stored check still has the old key: run rotate-secrets-key once every replica has the new one"
	default:
		return "none stored (the first server start records the key)"
	}
}
