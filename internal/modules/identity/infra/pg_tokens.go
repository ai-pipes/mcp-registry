package infra

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/jackc/pgx/v5"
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
// for an unknown owner.
func (r *pgTokenRepository) Insert(ctx context.Context, t app.NewToken) (*app.TokenRecord, error) {
	return one(scanToken(r.pool.QueryRow(ctx, insertTokenSQL,
		t.UserID, t.Name, t.Prefix, t.Hash, us(t.CreatedAt), us(t.ExpiresAt))))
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

func (r *pgTokenRepository) Revoke(ctx context.Context, id string, at time.Time) error {
	_, err := r.pool.Exec(ctx, `update identity.tokens set revoked_at = $1 where id = $2 and revoked_at is null`, us(at), id)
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
