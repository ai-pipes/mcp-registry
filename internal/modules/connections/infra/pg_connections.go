package infra

import (
	"context"
	"errors"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// commitTimeout bounds what runs after the callback of WithLock returned a write: the upsert, the
// audit insert and the commit. They run on a context that outlives the caller's cancellation (see
// WithLock).
const commitTimeout = 5 * time.Second

// rollbackTimeout bounds a rollback, which also runs detached.
const rollbackTimeout = 5 * time.Second

// pgConnections is app.ConnectionStore on connections.connections (PgConnectionStore of the
// TypeScript server). Every statement is the reference's, column for column, plus created_at
// (migration 0012). The audit records of a change are written in the change's transaction
// (auditlog.Append on its tx): never through a second pool connection, never without the change.
type pgConnections struct{ pool *pgxpool.Pool }

var _ app.ConnectionStore = (*pgConnections)(nil)

const connectionColumns = `user_id::text, server, kind, access, refresh, expires_at, status, issued_for, revoke_url, updated_at, created_at`

// ms is a timestamp as the reference stores and reads one: a JavaScript Date has milliseconds, so
// anything finer is cut (the domain compares milliseconds), in UTC and without a monotonic reading.
func ms(t time.Time) time.Time { return t.Round(0).UTC().Truncate(time.Millisecond) }

func msPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := ms(*t)
	return &v
}

func scanConnection(row pgx.Row) (*domain.Connection, error) {
	var (
		s                domain.Snapshot
		kind, status     string
		access, refresh  []byte
		expires          *time.Time
		revokeURL        *string
		updated, created time.Time
	)
	if err := row.Scan(&s.UserID, &s.Server, &kind, &access, &refresh, &expires, &status, &s.IssuedFor, &revokeURL, &updated, &created); err != nil {
		return nil, err
	}
	s.Kind, s.Status = domain.Kind(kind), domain.Status(status)
	s.Access = domain.NewSealed(access)
	s.Refresh = domain.NewSealed(refresh) // none when NULL or empty
	s.ExpiresAt, s.RevokeURL, s.UpdatedAt = msPtr(expires), revokeURL, ms(updated)
	s.CreatedAt = created.UTC()
	return domain.Restore(s), nil
}

const upsertSQL = `insert into connections.connections
    (user_id, server, kind, access, refresh, expires_at, status, issued_for, revoke_url, updated_at, created_at)
  values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, coalesce($11::timestamptz, now()))
  on conflict (user_id, server) do update set
    kind = excluded.kind, access = excluded.access, refresh = excluded.refresh,
    expires_at = excluded.expires_at, status = excluded.status,
    issued_for = excluded.issued_for, revoke_url = excluded.revoke_url,
    updated_at = excluded.updated_at, created_at = excluded.created_at
  returning created_at`

func upsert(ctx context.Context, tx pgx.Tx, c *domain.Connection) error {
	s := c.Snapshot()
	var refresh any // NULL, never an empty bytea
	if !s.Refresh.IsEmpty() {
		refresh = s.Refresh.Bytes()
	}
	var expires any
	if e := msPtr(s.ExpiresAt); e != nil {
		expires = *e
	}
	var revoke any
	if s.RevokeURL != nil {
		revoke = *s.RevokeURL
	}
	// A new connection has no creation time and gets the database's now() (the clock identity takes
	// a disabling's time from); a stored one writes its own back unchanged (refreshes, re-seals).
	var created any
	if !s.CreatedAt.IsZero() {
		created = s.CreatedAt.UTC()
	}
	var stored time.Time
	if err := tx.QueryRow(ctx, upsertSQL, s.UserID, s.Server, string(s.Kind), s.Access.Bytes(), refresh, expires,
		string(s.Status), s.IssuedFor, revoke, ms(s.UpdatedAt), created).Scan(&stored); err != nil {
		return err
	}
	c.Stored(stored.UTC())
	return nil
}

func one[T any](v T, err error) (*T, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (s *pgConnections) Get(ctx context.Context, userID, server string) (*domain.Connection, error) {
	c, err := one(scanConnection(s.pool.QueryRow(ctx, `select `+connectionColumns+` from connections.connections
      where user_id = $1 and server = $2`, userID, server)))
	if err != nil || c == nil {
		return nil, err
	}
	return *c, nil
}

func (s *pgConnections) ListForUser(ctx context.Context, userID string) ([]*domain.Connection, error) {
	return scanAll(s.pool.Query(ctx, `select `+connectionColumns+` from connections.connections
      where user_id = $1 order by server`, userID))
}

var errWrongKey = errors.New("the connection to write is not the locked one")

// WithLock is `select ... for update` in one transaction on one pooled connection: a second
// process asking for the same row waits until the first commits and then sees its result. A missing
// row locks nothing; inserts of the same key still serialise on the primary key, and the later one
// updates (the statement is an upsert, as in the reference).
//
// fn gets the row as read under the lock and nothing else, so it cannot reach for a second pooled
// connection while this one is held. Acquiring the connection and the select respect ctx. Once fn
// has returned, the write and the commit run on a context detached from ctx's cancellation with
// their own timeout: the write may store what a provider answered (asked before this lock), such
// as a rotated one-time refresh token, and a caller that gave up in the meantime must not roll that
// token's storage back. The audit records fn returned are inserted after the write in the same
// transaction (and on the same connection), so a failed insert rolls the write back. An error from
// fn, a write for another key, a failed audit insert or a panic rolls back (also detached).
func (s *pgConnections) WithLock(ctx context.Context, userID, server string, fn app.LockedFunc) (err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done { // an error return or a panic unwinding through fn
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
			defer cancel()
			_ = tx.Rollback(rctx)
		}
	}()
	cur, err := one(scanConnection(tx.QueryRow(ctx, `select `+connectionColumns+` from connections.connections
      where user_id = $1 and server = $2 for update`, userID, server)))
	if err != nil {
		return err
	}
	var current *domain.Connection
	if cur != nil {
		current = *cur
	}
	write, audit, err := fn(ctx, current)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancel()
	if write != nil {
		if write.UserID() != userID || write.Server() != server {
			return errWrongKey
		}
		if err := upsert(cctx, tx, write); err != nil {
			return err
		}
	}
	if err := auditlog.Append(cctx, tx, audit); err != nil {
		return err
	}
	done = true
	if err := tx.Commit(cctx); err != nil {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		_ = tx.Rollback(rctx)
		return err
	}
	return nil
}

// Delete is one statement and, when it removed the row, the audit records, in one transaction.
func (s *pgConnections) Delete(ctx context.Context, userID, server string, audit []kernel.AuditEntry) (*domain.Connection, error) {
	return s.deleteOne(ctx, audit, `user_id = $1 and server = $2`, userID, server)
}

// DeleteCreatedUpTo is one statement: the person's rows with created_at <= at are deleted and
// returned, ordered by server; their audit records follow in the same transaction.
func (s *pgConnections) DeleteCreatedUpTo(ctx context.Context, userID string, at time.Time, audit kernel.AuditFor[[]*domain.Connection]) ([]*domain.Connection, error) {
	return s.deleteReturning(ctx, audit, `user_id = $1 and created_at <= $2`, userID, at.UTC())
}

// DeleteIfCreatedAt is one statement: the row is deleted, and returned, only while its created_at
// is exactly createdAt (renewals and re-seals keep it; a concurrent reconnect's row has another);
// the audit records follow in the same transaction when it was.
func (s *pgConnections) DeleteIfCreatedAt(ctx context.Context, userID, server string, createdAt time.Time, audit []kernel.AuditEntry) (*domain.Connection, error) {
	return s.deleteOne(ctx, audit, `user_id = $1 and server = $2 and created_at = $3`, userID, server, createdAt.UTC())
}

// DeleteForUser is one statement: every row of the person is deleted and returned, ordered by
// server; their audit records follow in the same transaction.
func (s *pgConnections) DeleteForUser(ctx context.Context, userID string, audit kernel.AuditFor[[]*domain.Connection]) ([]*domain.Connection, error) {
	return s.deleteReturning(ctx, audit, `user_id = $1`, userID)
}

// deleteOne is deleteReturning for a where that names at most one row, with fixed records.
func (s *pgConnections) deleteOne(ctx context.Context, audit []kernel.AuditEntry, where string, args ...any) (*domain.Connection, error) {
	removed, err := s.deleteReturning(ctx, func([]*domain.Connection) []kernel.AuditEntry { return audit }, where, args...)
	if err != nil || len(removed) == 0 {
		return nil, err
	}
	return removed[0], nil
}

// deleteReturning deletes the rows matching where and returns them ordered by server (a
// data-modifying CTE: returning itself has no order), then, when it removed any, writes what audit
// builds from them, in one transaction: a failed audit insert keeps the rows. where is a constant
// of this file.
func (s *pgConnections) deleteReturning(ctx context.Context, audit kernel.AuditFor[[]*domain.Connection], where string, args ...any) ([]*domain.Connection, error) {
	var out []*domain.Connection
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		removed, err := scanAll(tx.Query(ctx, `with removed as (delete from connections.connections
      where `+where+` returning *)
      select `+connectionColumns+` from removed order by server`, args...))
		if err != nil {
			return err
		}
		if len(removed) > 0 && audit != nil {
			if err := auditlog.Append(ctx, tx, audit(removed)); err != nil {
				return err
			}
		}
		out = removed
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// scanAll reads every connection of rows (closing them).
func scanAll(rows pgx.Rows, err error) ([]*domain.Connection, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*domain.Connection{}
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *pgConnections) ListKeys(ctx context.Context) ([]app.ConnectionKey, error) {
	rows, err := s.pool.Query(ctx, `select user_id::text, server from connections.connections order by user_id, server`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []app.ConnectionKey{}
	for rows.Next() {
		var k app.ConnectionKey
		if err := rows.Scan(&k.UserID, &k.Server); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}
