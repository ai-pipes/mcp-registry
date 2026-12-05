package infra

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pgLoginLinkRepository is app.LoginLinkRepository on identity.login_links.
type pgLoginLinkRepository struct {
	pool *pgxpool.Pool
	// batch is how many rows one statement of DeleteExpired removes at most
	// (kernel.RetentionBatch; smaller in a test).
	batch int
}

var _ app.LoginLinkRepository = (*pgLoginLinkRepository)(nil)

// Issue deletes the person's earlier links, inserts l and writes the audit records, in one
// transaction: a person never has two live links, and the record commits with the link.
func (r *pgLoginLinkRepository) Issue(ctx context.Context, l app.LoginLinkRecord, audit []kernel.AuditEntry) error {
	return writeTx(ctx, r.pool, audit, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `delete from identity.login_links where user_id = $1`, l.UserID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `insert into identity.login_links (code_hash, user_id, created_at, expires_at)
      values ($1, $2, $3, $4)`, l.CodeHash, l.UserID, us(l.CreatedAt), us(l.ExpiresAt))
		return err
	})
}

// Consume is a single delete ... returning, so concurrent callers give the row to exactly one.
func (r *pgLoginLinkRepository) Consume(ctx context.Context, codeHash string) (*app.LoginLinkRecord, error) {
	var l app.LoginLinkRecord
	var created, exp time.Time
	err := r.pool.QueryRow(ctx, `delete from identity.login_links where code_hash = $1
      returning code_hash, user_id::text, created_at, expires_at`, codeHash).Scan(&l.CodeHash, &l.UserID, &created, &exp)
	l.CreatedAt, l.ExpiresAt = created.UTC(), exp.UTC()
	return one(l, err)
}

// DeleteExpired deletes in batches of r.batch rows, one statement each, until a batch comes short;
// a cancelled context stops it between batches.
func (r *pgLoginLinkRepository) DeleteExpired(ctx context.Context, now time.Time) (int, error) {
	n, err := kernel.InBatches(ctx, r.batch, func(ctx context.Context, limit int) (int64, error) {
		return r.deleteExpiredStep(ctx, now, limit)
	})
	return int(n), err
}

// deleteExpiredStep is one batch of DeleteExpired.
func (r *pgLoginLinkRepository) deleteExpiredStep(ctx context.Context, now time.Time, limit int) (int64, error) {
	tag, err := r.pool.Exec(ctx, `delete from identity.login_links where code_hash in (
		select code_hash from identity.login_links where expires_at <= $1 limit $2)`, us(now), limit)
	return tag.RowsAffected(), err
}
