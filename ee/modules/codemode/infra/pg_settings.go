// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"context"
	"errors"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// errNoPool is a store built without a pool (a module built but not serving): a read error, which
// the settings' cache turns into the defaults.
var errNoPool = errors.New("codemode: the settings store has no database")

// pgSettings is app.SettingsStore over ee_codemode.settings, one row.
type pgSettings struct{ pool *pgxpool.Pool }

// NewPgSettings builds the settings store on pool.
func NewPgSettings(pool *pgxpool.Pool) app.SettingsStore { return &pgSettings{pool: pool} }

func (s *pgSettings) Load(ctx context.Context) (domain.Limits, bool, error) {
	if s.pool == nil {
		return domain.Limits{}, false, errNoPool
	}
	return loadLimits(ctx, s.pool)
}

// rowQuerier is a pool or a transaction.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// loadLimits reads the row through q; ok false when there is none.
func loadLimits(ctx context.Context, q rowQuerier) (domain.Limits, bool, error) {
	var l domain.Limits
	err := q.QueryRow(ctx, `select script_bytes, run_timeout_ms, cpu_ms, memory_bytes, max_calls, result_bytes,
		answer_bytes, runs_per_person from ee_codemode.settings where id`).Scan(
		&l.ScriptBytes, &l.RunTimeoutMs, &l.CPUMs, &l.MemoryBytes, &l.MaxCalls, &l.ResultBytes, &l.AnswerBytes, &l.RunsPerPerson)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Limits{}, false, nil
	}
	if err != nil {
		return domain.Limits{}, false, err
	}
	return l, true, nil
}

// Save writes the row, inserting it the first time, and the audit records of the limits it
// replaces, in one transaction. The table lock (share row exclusive: it conflicts with itself and
// with writes, not with Load's reads) makes concurrent saves, on any replica, follow each other, so
// each reads the row the one before it wrote, even when there was no row to lock yet.
func (s *pgSettings) Save(ctx context.Context, l domain.Limits, by string, audit func(old domain.Limits) kernel.Effects) error {
	if s.pool == nil {
		return errNoPool
	}
	return db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `lock table ee_codemode.settings in share row exclusive mode`); err != nil {
			return err
		}
		old, ok, err := loadLimits(ctx, tx)
		if err != nil {
			return err
		}
		if !ok {
			old = domain.DefaultLimits()
		}
		fx := audit(old)
		if len(fx.Events) != 0 {
			return errEvents
		}
		if _, err := tx.Exec(ctx, `insert into ee_codemode.settings
			(id, script_bytes, run_timeout_ms, cpu_ms, memory_bytes, max_calls, result_bytes, answer_bytes, runs_per_person, updated_at, updated_by)
			values (true, $1, $2, $3, $4, $5, $6, $7, $8, now(), $9)
			on conflict (id) do update set script_bytes = excluded.script_bytes, run_timeout_ms = excluded.run_timeout_ms,
				cpu_ms = excluded.cpu_ms, memory_bytes = excluded.memory_bytes, max_calls = excluded.max_calls,
				result_bytes = excluded.result_bytes, answer_bytes = excluded.answer_bytes,
				runs_per_person = excluded.runs_per_person, updated_at = now(), updated_by = excluded.updated_by`,
			l.ScriptBytes, l.RunTimeoutMs, l.CPUMs, l.MemoryBytes, l.MaxCalls, l.ResultBytes, l.AnswerBytes, l.RunsPerPerson, by); err != nil {
			return err
		}
		return auditlog.Append(ctx, tx, fx.Audit)
	})
}
