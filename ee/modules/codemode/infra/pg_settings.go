// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"context"
	"errors"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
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
	var l domain.Limits
	err := s.pool.QueryRow(ctx, `select script_bytes, run_timeout_ms, cpu_ms, memory_bytes, max_calls, result_bytes,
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

// Save writes the row, inserting it the first time, and fx's audit records in one transaction.
func (s *pgSettings) Save(ctx context.Context, l domain.Limits, by string, fx kernel.Effects) error {
	if s.pool == nil {
		return errNoPool
	}
	_, err := inTxWithAudit(ctx, s.pool, fx, func(tx pgx.Tx) (bool, error) {
		_, err := tx.Exec(ctx, `insert into ee_codemode.settings
			(id, script_bytes, run_timeout_ms, cpu_ms, memory_bytes, max_calls, result_bytes, answer_bytes, runs_per_person, updated_at, updated_by)
			values (true, $1, $2, $3, $4, $5, $6, $7, $8, now(), $9)
			on conflict (id) do update set script_bytes = excluded.script_bytes, run_timeout_ms = excluded.run_timeout_ms,
				cpu_ms = excluded.cpu_ms, memory_bytes = excluded.memory_bytes, max_calls = excluded.max_calls,
				result_bytes = excluded.result_bytes, answer_bytes = excluded.answer_bytes,
				runs_per_person = excluded.runs_per_person, updated_at = now(), updated_by = excluded.updated_by`,
			l.ScriptBytes, l.RunTimeoutMs, l.CPUMs, l.MemoryBytes, l.MaxCalls, l.ResultBytes, l.AnswerBytes, l.RunsPerPerson, by)
		return err == nil, err
	})
	return err
}
