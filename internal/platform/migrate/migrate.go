// Package migrate applies the versioned SQL files embedded by the root package migrations, the same
// files and the same bookkeeping (platform.schema_migrations) as the 1.x (TypeScript) releases.
package migrate

import (
	"context"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// lockKey is the advisory lock key the TypeScript server uses too, so two servers of different
// versions on one database still take turns.
const lockKey = 727002

// CoreSet is the name of the set every build ships first.
const CoreSet = "core"

// EESet is the name of the enterprise edition's set.
const EESet = "ee"

var (
	coreFile   = regexp.MustCompile(`^\d{4}_.+\.sql$`)
	setNameRe  = regexp.MustCompile(`^[a-z]+$`)
	coreShape  = regexp.MustCompile(`^\d{4}_`)
	otherShape = regexp.MustCompile(`^([a-z]+)_\d{4}_`)
)

// Set is one family of migration files: the core's (files `NNNN_name.sql`) or another edition's
// (files `<Name>_NNNN_name.sql`, Name lower-case letters). Each set is read at the root of Files.
type Set struct {
	Name  string
	Files fs.FS
}

// SetError is a set that cannot be applied: a file outside the pattern of its set, a set name that
// repeats or is malformed, or a first set that is not core. File is empty when the set as a whole is
// at fault. It is returned before the database is touched.
type SetError struct{ Set, File string }

func (e *SetError) Error() string {
	if e.File == "" {
		return fmt.Sprintf("migration set %q is not valid here (the first set must be core, names are unique lower-case words)", e.Set)
	}
	return fmt.Sprintf("migration file %s does not belong to the migration set %q", e.File, e.Set)
}

// setOf reads the set a recorded migration name belongs to from its shape: `NNNN_` is core,
// `<word>_NNNN_` is that word, anything else belongs to no set (ok is false).
func setOf(name string) (set string, ok bool) {
	if coreShape.MatchString(name) {
		return CoreSet, true
	}
	if m := otherShape.FindStringSubmatch(name); m != nil {
		return m[1], true
	}
	return "", false
}

// filesOf lists the migration files of one set in name order. A .sql file whose name has the shape
// of another set is a SetError; a name of no known shape is ignored, as it always was.
func filesOf(s Set) ([]string, error) {
	entries, err := fs.ReadDir(s.Files, ".")
	if err != nil {
		return nil, fmt.Errorf("read migrations: %w", err)
	}
	own := coreFile
	if s.Name != CoreSet {
		own = regexp.MustCompile(`^` + s.Name + `_\d{4}_.+\.sql$`)
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".sql") {
			continue
		}
		if own.MatchString(n) {
			names = append(names, n)
			continue
		}
		if set, ok := setOf(n); ok && set != s.Name {
			return nil, &SetError{Set: s.Name, File: n}
		}
	}
	slices.Sort(names)
	return names, nil
}

// NewerDatabaseError means the database holds a migration this build does not ship: it was
// migrated by a newer version.
type NewerDatabaseError struct{ Migration string }

func (e *NewerDatabaseError) Error() string {
	return fmt.Sprintf("the database was migrated by a newer version of mcp-registry (unknown migration: %s); start that version or restore the backup taken before the upgrade", e.Migration)
}

// MigrationError is a failed migration step. Its text names the file and the content-free label
// of the cause (type and SQLSTATE), never the driver's message, which can quote data; Unwrap
// reaches the driver error.
type MigrationError struct {
	File string
	Err  error
}

func (e *MigrationError) Error() string {
	return "migration " + e.File + " failed (" + kernel.ErrorLabel(e.Err) + ")"
}

func (e *MigrationError) Unwrap() error { return e.Err }

// Run applies every migration file of the sets (each read at its root, in the order given, the
// first being core) that platform.schema_migrations does not list, in name order, and returns
// the names it applied. A session advisory lock on one dedicated connection spans the whole run;
// each file runs in its own transaction together with its bookkeeping row, so a failed file
// leaves nothing behind. When the run fails, applied lists the files that were committed before
// it.
//
// ctx cancels the wait for a connection and for the advisory lock (another server is migrating):
// Run then returns an error that wraps ctx's, having applied nothing. Once the lock is held the
// run is not interrupted by ctx, so a file is never cut off half way and the lock is always
// released; it ends when the files are applied.
func Run(ctx context.Context, pool *pgxpool.Pool, sets ...Set) (applied []string, err error) {
	if len(sets) == 0 || sets[0].Name != CoreSet {
		first := ""
		if len(sets) > 0 {
			first = sets[0].Name
		}
		return nil, &SetError{Set: first}
	}
	seen := map[string]bool{}
	lists := make([][]string, len(sets))
	shipped := map[string][]string{}
	for i, s := range sets {
		if seen[s.Name] || (s.Name != CoreSet && !setNameRe.MatchString(s.Name)) {
			return nil, &SetError{Set: s.Name}
		}
		seen[s.Name] = true
		if lists[i], err = filesOf(s); err != nil {
			return nil, err
		}
		shipped[s.Name] = lists[i]
	}

	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, &MigrationError{File: "(connection)", Err: err}
	}
	// A migration, and the wait for another server's migration, may take longer than the pool's
	// statement timeout (DB_STATEMENT_TIMEOUT_MS): when the pool carries one, this connection runs
	// without it and gets the setting back before it is returned (a connection that cannot be
	// reset is closed). Without one nothing is sent: a session SET must not reach a pooler.
	limited := hasStatementTimeout(pool)
	if limited {
		if _, err := conn.Exec(ctx, `set statement_timeout = 0`); err != nil {
			conn.Release()
			return nil, &MigrationError{File: "(connection)", Err: err}
		}
	}
	// A connection whose lock could not be released must not go back to the pool still holding it.
	release := func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if limited {
			if _, err := conn.Exec(rctx, `reset statement_timeout`); err != nil {
				_ = conn.Hijack().Close(rctx)
				return
			}
		}
		conn.Release()
	}
	defer func() { release() }()

	if _, err := conn.Exec(ctx, `select pg_advisory_lock($1)`, int64(lockKey)); err != nil {
		// An interrupted wait may still have been granted the lock on the server's side: closing
		// the connection frees it, a pooled connection would keep it.
		release = func() { _ = conn.Hijack().Close(context.WithoutCancel(ctx)) }
		return nil, &MigrationError{File: "(bookkeeping)", Err: err}
	}
	// From here on the run is not cancellable.
	ctx = context.WithoutCancel(ctx)
	defer func() {
		uctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, uerr := conn.Exec(uctx, `select pg_advisory_unlock($1)`, int64(lockKey)); uerr != nil {
			release = func() { _ = conn.Hijack().Close(ctx) }
		}
	}()

	if _, err := conn.Exec(ctx, `create schema if not exists platform`); err != nil {
		return nil, &MigrationError{File: "(bookkeeping)", Err: err}
	}
	if _, err := conn.Exec(ctx, `create table if not exists platform.schema_migrations (
		name text primary key,
		applied_at timestamptz not null default now()
	)`); err != nil {
		return nil, &MigrationError{File: "(bookkeeping)", Err: err}
	}

	rows, err := conn.Query(ctx, `select name from platform.schema_migrations`)
	if err != nil {
		return nil, &MigrationError{File: "(bookkeeping)", Err: err}
	}
	done, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, &MigrationError{File: "(bookkeeping)", Err: err}
	}
	// Sorted here, not by the database: its collation is not byte order.
	slices.Sort(done)
	for _, name := range done {
		set, ok := setOf(name)
		if !ok {
			// Of no known shape: it may come from a version that names its files differently.
			return nil, &NewerDatabaseError{Migration: name}
		}
		names, isShipped := shipped[set]
		if !isShipped {
			continue // another edition's set, which this build does not ship
		}
		if !slices.Contains(names, name) {
			return nil, &NewerDatabaseError{Migration: name}
		}
	}

	for i, s := range sets {
		for _, name := range lists[i] {
			if slices.Contains(done, name) {
				continue
			}
			text, err := fs.ReadFile(s.Files, name)
			if err != nil {
				return applied, fmt.Errorf("read migration %s: %w", name, err)
			}
			if err := apply(ctx, conn, name, string(text)); err != nil {
				return applied, err
			}
			applied = append(applied, name)
		}
	}
	return applied, nil
}

// apply runs one file as a single multi-statement query (pgx uses the simple protocol when a
// query has no arguments, like conn.unsafe in the Node client) plus its bookkeeping row.
func apply(ctx context.Context, conn *pgxpool.Conn, name, text string) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return &MigrationError{File: name, Err: err}
	}
	if _, err := tx.Exec(ctx, text); err != nil {
		_ = tx.Rollback(context.WithoutCancel(ctx))
		return &MigrationError{File: name, Err: err}
	}
	if _, err := tx.Exec(ctx, `insert into platform.schema_migrations (name) values ($1)`, name); err != nil {
		_ = tx.Rollback(context.WithoutCancel(ctx))
		return &MigrationError{File: name, Err: err}
	}
	if err := tx.Commit(ctx); err != nil {
		return &MigrationError{File: name, Err: err}
	}
	return nil
}

// hasStatementTimeout reports whether the pool's connections start with a statement_timeout
// (DB_STATEMENT_TIMEOUT_MS or the connection string's own parameter).
func hasStatementTimeout(pool *pgxpool.Pool) bool {
	_, ok := pool.Config().ConnConfig.RuntimeParams["statement_timeout"]
	return ok
}
