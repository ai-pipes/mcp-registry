// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"context"
	"errors"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const tokenColumns = `id::text, name, hash, created_at, last_used_at, revoked_at` //nolint:gosec // G101: a column list, not a credential

// PgTokens is app.TokenStore over ee_scim.tokens.
type PgTokens struct{ pool *pgxpool.Pool }

// NewPgTokens builds the token store on pool.
func NewPgTokens(pool *pgxpool.Pool) *PgTokens { return &PgTokens{pool: pool} }

var _ app.TokenStore = (*PgTokens)(nil)

func scanToken(row pgx.Row) (*app.TokenRecord, error) {
	var r app.TokenRecord
	if err := row.Scan(&r.ID, &r.Name, &r.Hash, &r.CreatedAt, &r.LastUsedAt, &r.RevokedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &r, nil
}

// writeWithAudit runs one statement returning a token row and, when it returned one, the audit
// records built from it, in one transaction.
func (s *PgTokens) writeWithAudit(ctx context.Context, audit kernel.AuditFor[app.TokenRecord], sql string, args ...any) (*app.TokenRecord, error) {
	var stored *app.TokenRecord
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		rec, err := scanToken(tx.QueryRow(ctx, sql, args...))
		if err != nil || rec == nil {
			return err
		}
		if err := auditlog.Append(ctx, tx, audit(*rec)); err != nil {
			return err
		}
		stored = rec
		return nil
	})
	if err != nil {
		return nil, err
	}
	return stored, nil
}

// Insert stores a token; a name a live token has stores nothing and returns (nil, nil).
func (s *PgTokens) Insert(ctx context.Context, name, hash string, audit kernel.AuditFor[app.TokenRecord]) (*app.TokenRecord, error) {
	return s.writeWithAudit(ctx, audit, `insert into ee_scim.tokens (name, hash) values ($1, $2)
		on conflict (name) where revoked_at is null do nothing returning `+tokenColumns, name, hash)
}

// List is every token by name.
func (s *PgTokens) List(ctx context.Context) ([]app.TokenRecord, error) {
	rows, err := s.pool.Query(ctx, `select `+tokenColumns+` from ee_scim.tokens order by name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []app.TokenRecord{}
	for rows.Next() {
		rec, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rec)
	}
	return out, rows.Err()
}

// Revoke marks the live token of name revoked; (nil, nil) when it has none.
func (s *PgTokens) Revoke(ctx context.Context, name string, at time.Time, audit kernel.AuditFor[app.TokenRecord]) (*app.TokenRecord, error) {
	return s.writeWithAudit(ctx, audit, `update ee_scim.tokens set revoked_at = $2
		where name = $1 and revoked_at is null returning `+tokenColumns, name, at.UTC().Truncate(time.Microsecond))
}

// FindByHash is the token of hash (an equality lookup on the unique index), revoked or not.
func (s *PgTokens) FindByHash(ctx context.Context, hash string) (*app.TokenRecord, error) {
	return scanToken(s.pool.QueryRow(ctx, `select `+tokenColumns+` from ee_scim.tokens where hash = $1`, hash))
}

// Touch writes a token's last use.
func (s *PgTokens) Touch(ctx context.Context, id string, at time.Time) error {
	_, err := s.pool.Exec(ctx, `update ee_scim.tokens set last_used_at = $2 where id = $1`, id, at.UTC().Truncate(time.Microsecond))
	return err
}
