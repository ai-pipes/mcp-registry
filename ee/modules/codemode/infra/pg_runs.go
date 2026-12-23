// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"context"
	"errors"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var errLimit = errors.New("codemode: a run log page needs a positive limit")

// pgRunLog is app.RunLog over ee_codemode.run_slots and ee_codemode.runs.
type pgRunLog struct{ pool *pgxpool.Pool }

// NewPgRunLog builds the run log on pool.
func NewPgRunLog(pool *pgxpool.Pool) app.RunLog { return &pgRunLog{pool: pool} }

// AcquireSlot takes a run slot of userID. With a cap (limit not nil) the transaction-level advisory
// lock on the person makes the count and the insert one step for every replica: two replicas never
// both see one free slot; a cap of 0 or less refuses. With the cap off (limit nil) the slot is
// inserted without a lock or a count. The slot's time and the window come from the database's clock (now(), the transaction's
// start), so replicas whose clocks drift apart still count each other's slots.
func (l *pgRunLog) AcquireSlot(ctx context.Context, userID string, limit *int, window time.Duration) (string, bool, error) {
	var runID string
	err := db.InTx(ctx, l.pool, func(tx pgx.Tx) error {
		if limit != nil {
			if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('ee_codemode.run_slots'), hashtext($1::text))`, userID); err != nil {
				return err
			}
			var held int
			if err := tx.QueryRow(ctx, `select count(*) from ee_codemode.run_slots
				where user_id = $1 and started_at > now() - make_interval(secs => $2)`,
				userID, window.Seconds()).Scan(&held); err != nil {
				return err
			}
			if held >= *limit {
				return nil
			}
		}
		return tx.QueryRow(ctx, `insert into ee_codemode.run_slots (user_id, started_at) values ($1, now()) returning run_id::text`,
			userID).Scan(&runID)
	})
	if err != nil {
		return "", false, err
	}
	return runID, runID != "", nil
}

func (l *pgRunLog) RefreshSlot(ctx context.Context, runID string) error {
	_, err := l.pool.Exec(ctx, `update ee_codemode.run_slots set started_at = now() where run_id = $1`, runID)
	return err
}

func (l *pgRunLog) ReleaseSlot(ctx context.Context, runID string) error {
	_, err := l.pool.Exec(ctx, `delete from ee_codemode.run_slots where run_id = $1`, runID)
	return err
}

// Record writes r with its start time truncated to the millisecond, the precision of the run log
// API's cursor (as the core's call log): a cursor read back from the API then never skips a run
// that started within the same millisecond.
func (l *pgRunLog) Record(ctx context.Context, r app.RunRecord) error {
	functions := r.Functions
	if functions == nil {
		functions = []string{}
	}
	_, err := l.pool.Exec(ctx, `insert into ee_codemode.runs
		(id, user_id, token_id, request_id, started_at, duration_ms, code_sha256, code_bytes, functions, calls, outcome)
		values (coalesce(nullif($1, '')::uuid, gen_random_uuid()), $2, nullif($3, '')::uuid, nullif($4, ''), $5, $6, $7, $8, $9, $10, $11)`,
		r.ID, r.UserID, r.TokenID, r.RequestID, r.StartedAt.UTC().Truncate(time.Millisecond), r.Duration.Milliseconds(), r.CodeSHA256, r.CodeBytes,
		functions, r.Calls, string(r.Outcome))
	return err
}

func (l *pgRunLog) List(ctx context.Context, q app.ListRunsQuery) ([]app.RunRecord, error) {
	if q.Limit <= 0 {
		return nil, errLimit
	}
	const columns = `select id::text, user_id::text, coalesce(token_id::text, ''), coalesce(request_id, ''), started_at,
		duration_ms, code_sha256, code_bytes, functions, calls, outcome from ee_codemode.runs`
	const order = ` order by started_at desc, id desc limit $1`
	var rows pgx.Rows
	var err error
	switch {
	case q.Before == nil:
		rows, err = l.pool.Query(ctx, columns+order, q.Limit)
	case q.BeforeID == nil:
		rows, err = l.pool.Query(ctx, columns+` where started_at < $2`+order, q.Limit, pgTime(*q.Before))
	default:
		rows, err = l.pool.Query(ctx, columns+` where (started_at, id) < ($2, $3::uuid)`+order, q.Limit, pgTime(*q.Before), *q.BeforeID)
	}
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (app.RunRecord, error) {
		var r app.RunRecord
		var ms int64
		var outcome string
		err := row.Scan(&r.ID, &r.UserID, &r.TokenID, &r.RequestID, &r.StartedAt, &ms, &r.CodeSHA256, &r.CodeBytes,
			&r.Functions, &r.Calls, &outcome)
		r.Duration, r.Outcome = time.Duration(ms)*time.Millisecond, domain.Outcome(outcome)
		return r, err
	})
}

func (l *pgRunLog) Prune(ctx context.Context, before time.Time, window time.Duration) (int64, error) {
	var runs int64
	err := db.InTx(ctx, l.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `delete from ee_codemode.runs where started_at < $1`, pgTime(before))
		if err != nil {
			return err
		}
		runs = tag.RowsAffected()
		_, err = tx.Exec(ctx, `delete from ee_codemode.run_slots where started_at <= now() - make_interval(secs => $1)`,
			window.Seconds())
		return err
	})
	if err != nil {
		return 0, err
	}
	return runs, nil
}
