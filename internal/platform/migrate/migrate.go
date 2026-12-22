// Package migrate applies the versioned SQL files embedded by the root package migrations, the same
// files and the same bookkeeping (platform.schema_migrations) as the 1.x (TypeScript) releases.
package migrate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// lockKey is the advisory lock key the TypeScript server uses too, so two servers of different
// versions on one database still take turns.
const lockKey = 727002

// A file that waits longer than lockTimeout for one of its table locks gives up and is run again, up
// to lockAttempts times, lockPause longer after every attempt. While a file waits for a lock, every
// later query on that table queues behind it: without the limit one long transaction would stop the
// replicas that still serve.
const (
	lockTimeout  = 5 * time.Second
	lockAttempts = 5
	lockPause    = time.Second
)

// lockNotAvailable is the SQLSTATE of a statement cancelled by lock_timeout.
const lockNotAvailable = "55P03"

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
	text := "migration " + e.File + " failed (" + kernel.ErrorLabel(e.Err) + ")"
	if isLockTimeout(e.Err) {
		text += fmt.Sprintf(": another session kept a lock it needs through %d attempts; end that session or start again later", lockAttempts)
	}
	return text
}

func (e *MigrationError) Unwrap() error { return e.Err }

func isLockTimeout(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == lockNotAvailable
}

// plan is the files of the sets of one run: each set's in name order.
type plan struct {
	sets  []Set
	lists [][]string
}

// planOf reads the sets; a set that cannot be applied is a SetError.
func planOf(sets []Set) (plan, error) {
	if len(sets) == 0 || sets[0].Name != CoreSet {
		first := ""
		if len(sets) > 0 {
			first = sets[0].Name
		}
		return plan{}, &SetError{Set: first}
	}
	p := plan{sets: sets, lists: make([][]string, len(sets))}
	seen := map[string]bool{}
	for i, s := range sets {
		if seen[s.Name] || (s.Name != CoreSet && !setNameRe.MatchString(s.Name)) {
			return plan{}, &SetError{Set: s.Name}
		}
		seen[s.Name] = true
		var err error
		if p.lists[i], err = filesOf(s); err != nil {
			return plan{}, err
		}
	}
	return p, nil
}

// step is one file to apply.
type step struct {
	set  Set
	name string
}

// pending is the files that the journal (the names recorded in the database) lacks, in the order they
// are applied. A recorded name of a shipped set that is not one of its files, or of no known shape,
// is a NewerDatabaseError; one of another edition's set is skipped.
func (p plan) pending(journal []string) ([]step, error) {
	// Sorted here, not by the database: its collation is not byte order.
	slices.Sort(journal)
	for _, name := range journal {
		set, ok := setOf(name)
		if !ok {
			// Of no known shape: it may come from a version that names its files differently.
			return nil, &NewerDatabaseError{Migration: name}
		}
		i := slices.IndexFunc(p.sets, func(s Set) bool { return s.Name == set })
		if i >= 0 && !slices.Contains(p.lists[i], name) {
			return nil, &NewerDatabaseError{Migration: name}
		}
	}
	var steps []step
	for i, s := range p.sets {
		for _, name := range p.lists[i] {
			if !slices.Contains(journal, name) {
				steps = append(steps, step{s, name})
			}
		}
	}
	return steps, nil
}

// querier is a pool or one of its connections.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// journalOf reads the recorded names; a database without the journal has none.
func journalOf(ctx context.Context, q querier) ([]string, error) {
	var exists bool
	if err := q.QueryRow(ctx, `select to_regclass('platform.schema_migrations') is not null`).Scan(&exists); err != nil {
		return nil, &MigrationError{File: "(bookkeeping)", Err: err}
	}
	if !exists {
		return nil, nil
	}
	rows, err := q.Query(ctx, `select name from platform.schema_migrations`)
	if err != nil {
		return nil, &MigrationError{File: "(bookkeeping)", Err: err}
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, &MigrationError{File: "(bookkeeping)", Err: err}
	}
	return names, nil
}

// Pending lists the files of the sets that the database does not have yet, in the order Run applies
// them, and refuses a newer database as Run does. It only reads, takes no lock and keeps no session
// state, so it also works through a pooler in transaction mode.
func Pending(ctx context.Context, pool *pgxpool.Pool, sets ...Set) ([]string, error) {
	p, err := planOf(sets)
	if err != nil {
		return nil, err
	}
	steps, err := pendingIn(ctx, pool, p)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, s := range steps {
		names = append(names, s.name)
	}
	return names, nil
}

func pendingIn(ctx context.Context, q querier, p plan) ([]step, error) {
	journal, err := journalOf(ctx, q)
	if err != nil {
		return nil, err
	}
	return p.pending(journal)
}

// Run applies every migration file of the sets (each read at its root, in the order given, the
// first being core) that platform.schema_migrations does not list, in name order, and returns
// the names it applied. When the journal lists them all, which is the ordinary start, Run only reads
// it: no lock is taken and nothing is written. Otherwise a session advisory lock on one dedicated
// connection spans the whole run;
// each file runs in its own transaction together with its bookkeeping row, so a failed file
// leaves nothing behind. A file waits at most lockTimeout for each table lock and is run again when
// that was not enough (lockAttempts). When the run fails, applied lists the files that were committed
// before it.
//
// ctx cancels the wait for a connection and for the advisory lock (another server is migrating):
// Run then returns an error that wraps ctx's, having applied nothing. Once the lock is held a file is
// never cut off half way and the lock is always released: ctx ends the run only in the pause before a
// file is run again.
func Run(ctx context.Context, pool *pgxpool.Pool, sets ...Set) (applied []string, err error) {
	p, err := planOf(sets)
	if err != nil {
		return nil, err
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, &MigrationError{File: "(connection)", Err: err}
	}
	release := conn.Release
	defer func() { release() }()

	if steps, err := pendingIn(ctx, conn, p); err != nil || len(steps) == 0 {
		return nil, err
	}

	// A migration, and the wait for another server's migration, may take longer than the pool's
	// statement timeout (DB_STATEMENT_TIMEOUT_MS): when the pool carries one, this connection runs
	// without it and gets the setting back before it is returned (a connection that cannot be
	// reset is closed). Without one nothing is sent: a session SET must not reach a pooler.
	if hasStatementTimeout(pool) {
		if _, err := conn.Exec(ctx, `set statement_timeout = 0`); err != nil {
			return nil, &MigrationError{File: "(connection)", Err: err}
		}
		release = func() {
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if _, err := conn.Exec(rctx, `reset statement_timeout`); err != nil {
				_ = conn.Hijack().Close(rctx)
				return
			}
			conn.Release()
		}
	}

	if _, err := conn.Exec(ctx, `select pg_advisory_lock($1)`, int64(lockKey)); err != nil {
		// An interrupted wait may still have been granted the lock on the server's side: closing
		// the connection frees it, a pooled connection would keep it.
		release = func() { _ = conn.Hijack().Close(context.WithoutCancel(ctx)) }
		return nil, &MigrationError{File: "(bookkeeping)", Err: err}
	}
	// From here on no statement is cancelled with the caller's context.
	caller := ctx
	ctx = context.WithoutCancel(ctx)
	defer func() {
		uctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, uerr := conn.Exec(uctx, `select pg_advisory_unlock($1)`, int64(lockKey)); uerr != nil {
			// A connection whose lock could not be released must not go back to the pool still holding it.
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

	// Read again under the lock: another server may have applied files while this one waited.
	steps, err := pendingIn(ctx, conn, p)
	if err != nil {
		return nil, err
	}
	for _, s := range steps {
		text, err := fs.ReadFile(s.set.Files, s.name)
		if err != nil {
			return applied, fmt.Errorf("read migration %s: %w", s.name, err)
		}
		if err := applyWithRetry(ctx, caller, conn, s.name, string(text)); err != nil {
			return applied, err
		}
		applied = append(applied, s.name)
	}
	return applied, nil
}

// applyWithRetry applies one file, again after a pause while it fails only because a lock was not
// free within lockTimeout. The end of the caller's context ends the pause.
func applyWithRetry(ctx, caller context.Context, conn *pgxpool.Conn, name, text string) error {
	for attempt := 1; ; attempt++ {
		err := apply(ctx, conn, name, text)
		if err == nil || !isLockTimeout(err) || attempt == lockAttempts {
			return err
		}
		select {
		case <-caller.Done():
			return &MigrationError{File: name, Err: caller.Err()}
		case <-time.After(time.Duration(attempt) * lockPause):
		}
	}
}

// apply runs one file as a single multi-statement query (pgx uses the simple protocol when a
// query has no arguments, like conn.unsafe in the Node client) plus its bookkeeping row. The
// lock_timeout ends with the transaction.
func apply(ctx context.Context, conn *pgxpool.Conn, name, text string) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return &MigrationError{File: name, Err: err}
	}
	if _, err := tx.Exec(ctx, fmt.Sprintf(`set local lock_timeout = %d`, lockTimeout.Milliseconds())); err != nil {
		_ = tx.Rollback(context.WithoutCancel(ctx))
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
