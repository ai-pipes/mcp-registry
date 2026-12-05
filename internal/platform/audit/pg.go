// Package audit writes the audit log (platform.audit_log).
package audit

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
)

type pgAuditLog struct{ pool *pgxpool.Pool }

// NewPgAuditLog returns the Postgres implementation of kernel.AuditLog: each Record is its own
// transaction through auditlog.Append (the request context comes from ctx, an entry without meta
// is stored with meta = {}). A record that goes with a change is written by the repository in the
// change's transaction instead (kernel.Effects).
func NewPgAuditLog(pool *pgxpool.Pool) kernel.AuditLog { return &pgAuditLog{pool: pool} }

func (a *pgAuditLog) Record(ctx context.Context, e kernel.AuditEntry) error {
	return pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		return auditlog.Append(ctx, tx, []kernel.AuditEntry{e})
	})
}
