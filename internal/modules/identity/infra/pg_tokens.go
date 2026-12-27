package infra

import (
	"context"
	"errors"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pgTokenRepository is app.TokenRepository on identity.tokens.
type pgTokenRepository struct{ pool *pgxpool.Pool }

var _ app.TokenRepository = (*pgTokenRepository)(nil)

const apiRowColumns = `id::text, user_id::text, name, prefix, hash, created_at, last_used_at, revoked_at, revoked_reason, expires_at`

func scanToken(row pgx.Row) (app.TokenRecord, error) {
	var t app.TokenRecord
	var created, expires time.Time
	if err := row.Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.Hash, &created, &t.LastUsedAt, &t.RevokedAt, &t.RevokedReason, &expires); err != nil {
		return app.TokenRecord{}, err
	}
	t.CreatedAt = created.UTC()
	t.ExpiresAt = expires.UTC()
	t.LastUsedAt = utcPtr(t.LastUsedAt)
	t.RevokedAt = utcPtr(t.RevokedAt)
	return t, nil
}

// insertTokenSQL locks the owner row FOR SHARE (FOR KEY SHARE would not conflict with the disable's
// non-key update) and inserts only while the owner is not disabled.
const insertTokenSQL = `
      with owner as (
        select id from identity.users where id = $1 and not disabled for share
      )
      insert into identity.tokens (user_id, name, prefix, hash, created_at, expires_at)
      select owner.id, $2, $3, $4, $5, $6 from owner
      returning ` + apiRowColumns

// Insert writes the token only while its owner exists and is not disabled, holding a share lock on
// the owner row until the statement's transaction commits. A disable that has updated the row and
// not committed makes the insert wait; once it commits, READ COMMITTED re-checks the row, sees
// disabled and inserts nothing (nil). An insert that locked first makes the disable's update wait
// until the token is committed, so the revoke that follows the update (a later statement, a fresh
// snapshot) sees and revokes it. Either way no live token remains on a disabled account. Also nil
// for an unknown owner. The audit records built from the stored row are written in the insert's
// transaction, so the share lock is held until they commit too; nothing stored, no records.
func (r *pgTokenRepository) Insert(ctx context.Context, t app.NewToken, audit app.AuditFor[app.TokenRecord]) (*app.TokenRecord, error) {
	var rec *app.TokenRecord
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		var err error
		rec, err = one(scanToken(tx.QueryRow(ctx, insertTokenSQL,
			t.UserID, t.Name, t.Prefix, t.Hash, us(t.CreatedAt), us(t.ExpiresAt))))
		if err != nil || rec == nil {
			return err
		}
		return appendAudit(ctx, tx, audit, *rec)
	})
	if err != nil {
		return nil, err
	}
	return rec, nil
}

// Rotate runs in one transaction, taking the locks in the order DisableTx takes them (the owner row,
// then the tokens), so the two never deadlock: the owner row FOR SHARE while it is not disabled
// (an unknown or disabled owner stores nothing; a disabled owner has no live tokens after
// DisableTx in any case), then the owner's live tokens of that name FOR UPDATE. No live token
// stores nothing. Each one's expiry becomes domain.RotationDeadline (never later than it was),
// then the new token is inserted with the owner check of Insert and the audit records built from
// what was stored are written (token.rotate). A failure (a failed audit insert included) rolls all
// of it back.
func (r *pgTokenRepository) Rotate(ctx context.Context, in app.RotateTokens, audit app.AuditFor[app.RotatedTokens]) (app.RotatedTokens, error) {
	if !isUUID(in.New.UserID) {
		return app.RotatedTokens{}, nil
	}
	var out app.RotatedTokens
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		var owner string
		err := tx.QueryRow(ctx, `select id::text from identity.users where id = $1 and not disabled for share`, in.New.UserID).Scan(&owner)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
      select id::text, expires_at from identity.tokens
      where user_id = $1 and name = $2 and revoked_at is null and expires_at > $3
      order by id for update`, in.New.UserID, in.New.Name, us(in.Now))
		if err != nil {
			return err
		}
		type live struct {
			id  string
			exp time.Time
		}
		var found []live
		for rows.Next() {
			var l live
			if err := rows.Scan(&l.id, &l.exp); err != nil {
				rows.Close()
				return err
			}
			found = append(found, l)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(found) == 0 {
			return nil
		}
		var until time.Time
		for _, l := range found {
			cut := domain.RotationDeadline(l.exp.UTC(), in.Now, in.Grace)
			if _, err := tx.Exec(ctx, `update identity.tokens set expires_at = $1 where id = $2`, us(cut), l.id); err != nil {
				return err
			}
			if cut.After(until) {
				until = cut
			}
		}
		t := in.New
		rec, err := one(scanToken(tx.QueryRow(ctx, insertTokenSQL,
			t.UserID, t.Name, t.Prefix, t.Hash, us(t.CreatedAt), us(t.ExpiresAt))))
		if err != nil {
			return err
		}
		out = app.RotatedTokens{Record: rec, Replaced: len(found), OldUntil: us(until)}
		if rec == nil {
			return nil
		}
		return appendAudit(ctx, tx, audit, out)
	})
	if err != nil {
		return app.RotatedTokens{}, err
	}
	return out, nil
}

func (r *pgTokenRepository) FindByHash(ctx context.Context, hash string) (*app.TokenRecord, error) {
	return one(scanToken(r.pool.QueryRow(ctx, `select `+apiRowColumns+` from identity.tokens where hash = $1`, hash)))
}

func (r *pgTokenRepository) FindByID(ctx context.Context, id string) (*app.TokenRecord, error) {
	if !isUUID(id) {
		return nil, nil
	}
	return one(scanToken(r.pool.QueryRow(ctx, `select `+apiRowColumns+` from identity.tokens where id = $1`, id)))
}

func (r *pgTokenRepository) ListByUser(ctx context.Context, userID string) ([]app.TokenRecord, error) {
	out := []app.TokenRecord{}
	rows, err := r.pool.Query(ctx, `select `+apiRowColumns+` from identity.tokens where user_id = $1 order by created_at desc`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Revoke sets revoked_at unless it is set; only a revoke that set it writes the audit records, in
// its transaction.
func (r *pgTokenRepository) Revoke(ctx context.Context, id string, at time.Time, audit []kernel.AuditEntry) error {
	_, err := changeTx(ctx, r.pool, audit, func(tx pgx.Tx) (pgconn.CommandTag, error) {
		return tx.Exec(ctx, `update identity.tokens set revoked_at = $1 where id = $2 and revoked_at is null`, us(at), id)
	})
	return err
}

func (r *pgTokenRepository) RevokeAllByUser(ctx context.Context, userID string, at time.Time) error {
	_, err := r.pool.Exec(ctx, `update identity.tokens set revoked_at = $1 where user_id = $2 and revoked_at is null`, us(at), userID)
	return err
}

func (r *pgTokenRepository) Touch(ctx context.Context, id string, at time.Time) error {
	_, err := r.pool.Exec(ctx, `update identity.tokens set last_used_at = $1 where id = $2`, us(at), id)
	return err
}

func (r *pgTokenRepository) ListOfServiceAccounts(ctx context.Context, since time.Time) ([]domain.ServiceToken, error) {
	rows, err := r.pool.Query(ctx, `
      select t.id::text, u.id::text, u.name, t.name, t.created_at, t.expires_at, t.last_used_at, t.revoked_at
      from identity.tokens t join identity.users u on u.id = t.user_id
      where u.kind = 'service' and not u.disabled and t.expires_at >= $1`, us(since))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.ServiceToken, error) {
		var t domain.ServiceToken
		err := row.Scan(&t.TokenID, &t.UserID, &t.UserName, &t.Name, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt, &t.RevokedAt)
		t.CreatedAt, t.ExpiresAt = t.CreatedAt.UTC(), t.ExpiresAt.UTC()
		t.LastUsedAt, t.RevokedAt = utcPtr(t.LastUsedAt), utcPtr(t.RevokedAt)
		return t, err
	})
}
