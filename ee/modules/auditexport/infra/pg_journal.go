// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
)

// recordColumns read a platform.audit_log row (alias a) as domain.Record wants it: ip as its bare
// address (host()), meta as the text the stored jsonb prints.
const recordColumns = `a.id, a.at, a.actor_id::text, a.action, a.target, coalesce(a.meta::text, ''), host(a.ip), a.request_id, a.via`

// PgJournal reads platform.audit_log (never writes it) through its primary key and
// audit_log_at_idx.
type PgJournal struct{ pool *pgxpool.Pool }

var _ app.Journal = (*PgJournal)(nil)

// NewPgJournal is the journal over pool.
func NewPgJournal(pool *pgxpool.Pool) *PgJournal { return &PgJournal{pool: pool} }

// Unsealed reads the largest sealed id first (the chain's unique index), then the ids of the two
// bounded, indexed scans: ids above it minus margin (the primary key; the chain side is bounded
// the same way, so its index is not read from the start), and records written within window
// (audit_log_at_idx); each keeps at most limit unsealed ids, and the union the lowest limit. The
// rows are then read by id (the primary key): one statement joining both would hash-join a
// sequential scan of the whole log.
func (j *PgJournal) Unsealed(ctx context.Context, window time.Duration, margin int64, limit int) ([]domain.Record, error) {
	var sealed int64
	if err := j.pool.QueryRow(ctx, `select coalesce(max(audit_id), 0) from ee_auditexport.chain`).Scan(&sealed); err != nil {
		return nil, fmt.Errorf("audit export: newest sealed id: %w", err)
	}
	rows, err := j.pool.Query(ctx, `(select b.id from platform.audit_log b
		  where b.id > $1 and not exists (select 1 from ee_auditexport.chain c where c.audit_id = b.id and c.audit_id > $1)
		  order by b.id limit $3)
		union
		(select b.id from platform.audit_log b
		  where b.at > now() - make_interval(secs => $2) and not exists (select 1 from ee_auditexport.chain c where c.audit_id = b.id)
		  order by b.id limit $3)
		order by 1 limit $3`, sealed-margin, window.Seconds(), limit)
	if err != nil {
		return nil, fmt.Errorf("audit export: unsealed records: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("audit export: unsealed records: %w", err)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return j.byID(ctx, ids)
}

// byID reads the records of ids, in id order.
func (j *PgJournal) byID(ctx context.Context, ids []int64) ([]domain.Record, error) {
	rows, err := j.pool.Query(ctx, `select `+recordColumns+` from platform.audit_log a where a.id = any($1) order by a.id`, ids)
	if err != nil {
		return nil, fmt.Errorf("audit export: records: %w", err)
	}
	return collectRecords(rows)
}

// UnsealedAnywhere scans at most scan ids above afterID by the primary key.
func (j *PgJournal) UnsealedAnywhere(ctx context.Context, afterID int64, scan int) ([]domain.Record, int64, error) {
	next := afterID
	if err := j.pool.QueryRow(ctx, `select coalesce(max(id), $1) from (
		select id from platform.audit_log where id > $1 order by id limit $2) s`, afterID, scan).Scan(&next); err != nil {
		return nil, 0, fmt.Errorf("audit export: catch-up scan: %w", err)
	}
	if next == afterID {
		return nil, next, nil
	}
	rows, err := j.pool.Query(ctx, `select `+recordColumns+` from platform.audit_log a
		where a.id > $1 and a.id <= $2 and not exists (select 1 from ee_auditexport.chain c where c.audit_id = a.id)
		order by a.id`, afterID, next)
	if err != nil {
		return nil, 0, fmt.Errorf("audit export: catch-up records: %w", err)
	}
	recs, err := collectRecords(rows)
	return recs, next, err
}

// Newest is the largest id (the primary key).
func (j *PgJournal) Newest(ctx context.Context) (int64, error) {
	var id int64
	if err := j.pool.QueryRow(ctx, `select coalesce(max(id), 0) from platform.audit_log`).Scan(&id); err != nil {
		return 0, fmt.Errorf("audit export: newest record: %w", err)
	}
	return id, nil
}

func collectRecords(rows pgx.Rows) ([]domain.Record, error) {
	defer rows.Close()
	var out []domain.Record
	for rows.Next() {
		var r domain.Record
		if err := rows.Scan(&r.ID, &r.At, &r.ActorID, &r.Action, &r.Target, &r.MetaText, &r.IP, &r.RequestID, &r.Via); err != nil {
			return nil, fmt.Errorf("audit export: read record: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("audit export: read records: %w", err)
	}
	return out, nil
}
