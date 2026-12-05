package infra

import (
	"context"
	"errors"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The audit records of a write go in the write's own transaction (auditlog.Append on its tx), never
// through a second pool connection: they commit or roll back with the change, and a failed audit
// insert is the write's error.

// appendAudit writes what audit builds from stored on tx (nothing without one).
func appendAudit[T any](ctx context.Context, tx pgx.Tx, audit app.AuditFor[T], stored T) error {
	if audit == nil {
		return nil
	}
	return auditlog.Append(ctx, tx, audit(stored))
}

// errNothingStored ends a transaction that found nothing to change: it rolls back (no audit record
// is written) and the caller answers "not found" or "unchanged" without an error.
var errNothingStored = errors.New("nothing stored")

// changeTx runs change in a transaction and, when it changed a row, writes the audit records in the
// same transaction. changed is false, and nothing is written, when change touched no row.
func changeTx(ctx context.Context, pool *pgxpool.Pool, audit []kernel.AuditEntry, change func(pgx.Tx) (pgconn.CommandTag, error)) (changed bool, err error) {
	err = db.InTx(ctx, pool, func(tx pgx.Tx) error {
		tag, err := change(tx)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNothingStored
		}
		return auditlog.Append(ctx, tx, audit)
	})
	if errors.Is(err, errNothingStored) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// writeTx runs write and then writes the audit records, in one transaction, whatever write changed.
func writeTx(ctx context.Context, pool *pgxpool.Pool, audit []kernel.AuditEntry, write func(pgx.Tx) error) error {
	return db.InTx(ctx, pool, func(tx pgx.Tx) error {
		if err := write(tx); err != nil {
			return err
		}
		return auditlog.Append(ctx, tx, audit)
	})
}
