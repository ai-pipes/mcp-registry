package infra

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pgSessionRepository is app.SessionRepository on identity.sessions.
type pgSessionRepository struct {
	pool *pgxpool.Pool
	// batch is how many rows one statement of DeleteDead removes at most
	// (kernel.RetentionBatch; smaller in a test).
	batch int
}

var _ app.SessionRepository = (*pgSessionRepository)(nil)

// Insert stores the session and writes the audit records (the sign-in's auth.login) in one
// transaction.
func (r *pgSessionRepository) Insert(ctx context.Context, s app.SessionRecord, audit []kernel.AuditEntry) error {
	return writeTx(ctx, r.pool, audit, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `insert into identity.sessions (id_hash, user_id, created_at, last_seen_at, expires_at)
      values ($1, $2, $3, $4, $5)`, s.IDHash, s.UserID, us(s.CreatedAt), us(s.LastSeenAt), us(s.ExpiresAt))
		return err
	})
}

func (r *pgSessionRepository) FindByHash(ctx context.Context, idHash string) (*app.SessionRecord, error) {
	var s app.SessionRecord
	var created, seen, exp time.Time
	err := r.pool.QueryRow(ctx, `select id_hash, user_id::text, created_at, last_seen_at, expires_at
      from identity.sessions where id_hash = $1`, idHash).Scan(&s.IDHash, &s.UserID, &created, &seen, &exp)
	s.CreatedAt, s.LastSeenAt, s.ExpiresAt = created.UTC(), seen.UTC(), exp.UTC()
	return one(s, err)
}

func (r *pgSessionRepository) Touch(ctx context.Context, idHash string, at time.Time) error {
	_, err := r.pool.Exec(ctx, `update identity.sessions set last_seen_at = $1 where id_hash = $2`, us(at), idHash)
	return err
}

// Delete removes one session; the audit records are written in the same transaction, only when a
// session was removed.
func (r *pgSessionRepository) Delete(ctx context.Context, idHash string, audit []kernel.AuditEntry) error {
	_, err := changeTx(ctx, r.pool, audit, func(tx pgx.Tx) (pgconn.CommandTag, error) {
		return tx.Exec(ctx, `delete from identity.sessions where id_hash = $1`, idHash)
	})
	return err
}

// LogoutAll deletes every session and every pending sign-in link of the person and writes the
// audit records, in one transaction.
func (r *pgSessionRepository) LogoutAll(ctx context.Context, userID string, audit []kernel.AuditEntry) error {
	return writeTx(ctx, r.pool, audit, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `delete from identity.login_links where user_id = $1`, userID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `delete from identity.sessions where user_id = $1`, userID)
		return err
	})
}

// DeleteDead deletes in batches of r.batch rows, one statement each, until a batch comes short;
// a cancelled context stops it between batches.
func (r *pgSessionRepository) DeleteDead(ctx context.Context, c domain.SessionCutoffs) (int, error) {
	n, err := kernel.InBatches(ctx, r.batch, func(ctx context.Context, limit int) (int64, error) {
		return r.deleteDeadStep(ctx, c, limit)
	})
	return int(n), err
}

// deleteDeadStep is one batch of DeleteDead.
func (r *pgSessionRepository) deleteDeadStep(ctx context.Context, c domain.SessionCutoffs, limit int) (int64, error) {
	tag, err := r.pool.Exec(ctx, `delete from identity.sessions where id_hash in (
		select id_hash from identity.sessions where expires_at <= $1 or last_seen_at < $2 limit $3)`,
		us(c.ExpiresAtOrBefore), us(c.LastSeenBefore), limit)
	return tag.RowsAffected(), err
}
