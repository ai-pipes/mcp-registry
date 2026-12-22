// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// errEvents refuses a write that carries outbox events: code mode publishes none, and the registry
// would drop them silently otherwise.
var errEvents = errors.New("codemode: the registry stores no events")

// pgRegistry is app.Registry over ee_codemode.contracts and ee_codemode.tools.
type pgRegistry struct{ pool *pgxpool.Pool }

// NewPgRegistry builds the registry on pool.
func NewPgRegistry(pool *pgxpool.Pool) app.Registry { return &pgRegistry{pool: pool} }

// pgTime is t as Postgres keeps it (UTC, microseconds), so a value read back equals it.
func pgTime(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

// nullJSON is raw as a jsonb parameter: NULL when empty.
func nullJSON(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	return string(raw)
}

// inTxWithAudit runs fn and then appends fx's audit records (only when fn says it stored
// something) in one transaction.
func inTxWithAudit(ctx context.Context, pool *pgxpool.Pool, fx kernel.Effects, fn func(tx pgx.Tx) (bool, error)) (bool, error) {
	if len(fx.Events) != 0 {
		return false, errEvents
	}
	var stored bool
	err := db.InTx(ctx, pool, func(tx pgx.Tx) error {
		var err error
		if stored, err = fn(tx); err != nil || !stored {
			return err
		}
		return auditlog.Append(ctx, tx, fx.Audit)
	})
	if err != nil {
		return false, err
	}
	return stored, nil
}

func (r *pgRegistry) Contracts(ctx context.Context, server string) ([]app.StoredContract, error) {
	rows, err := r.pool.Query(ctx, `select server_slug, tool, contract, sha256, pack_name, pack_version, imported_by, imported_at
		from ee_codemode.contracts where server_slug = $1 order by tool`, server)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (app.StoredContract, error) {
		var c app.StoredContract
		var contract []byte
		err := row.Scan(&c.Server, &c.Tool, &contract, &c.SHA256, &c.PackName, &c.PackVersion, &c.ImportedBy, &c.ImportedAt)
		c.Contract = contract
		return c, err
	})
}

func (r *pgRegistry) Enabled(ctx context.Context, server string) ([]app.EnabledTool, error) {
	rows, err := r.pool.Query(ctx, `select server_slug, tool, contract_sha256, input_sha256, paging, confirmed_reads_only, enabled_by, enabled_at, violations
		from ee_codemode.tools where $1 = '' or server_slug = $1 order by server_slug, tool`, server)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (app.EnabledTool, error) {
		var t app.EnabledTool
		var paging []byte
		err := row.Scan(&t.Server, &t.Tool, &t.ContractSHA256, &t.InputSHA256, &paging, &t.ConfirmedReadsOnly, &t.EnabledBy, &t.EnabledAt, &t.Violations)
		t.Paging = paging
		return t, err
	})
}

func (r *pgRegistry) ReplaceContracts(ctx context.Context, server string, rows []app.StoredContract, fx kernel.Effects) error {
	for _, c := range rows {
		if c.Server != server {
			return fmt.Errorf("codemode: a contract of server %q in the set of %q", c.Server, server)
		}
	}
	_, err := inTxWithAudit(ctx, r.pool, fx, func(tx pgx.Tx) (bool, error) {
		if _, err := tx.Exec(ctx, `delete from ee_codemode.contracts where server_slug = $1`, server); err != nil {
			return false, err
		}
		batch := &pgx.Batch{}
		for _, c := range rows {
			batch.Queue(`insert into ee_codemode.contracts
				(server_slug, tool, contract, sha256, pack_name, pack_version, imported_by, imported_at)
				values ($1, $2, $3, $4, $5, $6, $7, $8)`,
				server, c.Tool, nullJSON(c.Contract), c.SHA256, c.PackName, c.PackVersion, c.ImportedBy, pgTime(c.ImportedAt))
		}
		return true, tx.SendBatch(ctx, batch).Close()
	})
	return err
}

func (r *pgRegistry) Enable(ctx context.Context, t app.EnabledTool, fx kernel.Effects) error {
	_, err := inTxWithAudit(ctx, r.pool, fx, func(tx pgx.Tx) (bool, error) {
		_, err := tx.Exec(ctx, `insert into ee_codemode.tools
			(server_slug, tool, contract_sha256, input_sha256, paging, confirmed_reads_only, enabled_by, enabled_at, violations)
			values ($1, $2, $3, $4, $5, $6, $7, $8, '{}')
			on conflict (server_slug, tool) do update set contract_sha256 = excluded.contract_sha256,
				input_sha256 = excluded.input_sha256, paging = excluded.paging,
				confirmed_reads_only = excluded.confirmed_reads_only, enabled_by = excluded.enabled_by,
				enabled_at = excluded.enabled_at, violations = '{}'`,
			t.Server, t.Tool, t.ContractSHA256, t.InputSHA256, nullJSON(t.Paging), t.ConfirmedReadsOnly, t.EnabledBy, pgTime(t.EnabledAt))
		return true, err
	})
	return err
}

func (r *pgRegistry) Disable(ctx context.Context, server, tool string, fx kernel.Effects) (bool, error) {
	return inTxWithAudit(ctx, r.pool, fx, func(tx pgx.Tx) (bool, error) {
		tag, err := tx.Exec(ctx, `delete from ee_codemode.tools where server_slug = $1 and tool = $2`, server, tool)
		return tag.RowsAffected() == 1, err
	})
}

// AddViolation is domain.AddViolation in SQL: append, then keep the last ViolationsToBlock.
func (r *pgRegistry) AddViolation(ctx context.Context, server, tool string, at time.Time) error {
	_, err := r.pool.Exec(ctx, `update ee_codemode.tools
		set violations = (array_append(violations, $3::timestamptz))[greatest(cardinality(violations) + 2 - $4::int, 1):]
		where server_slug = $1 and tool = $2`, server, tool, pgTime(at), domain.ViolationsToBlock)
	return err
}
