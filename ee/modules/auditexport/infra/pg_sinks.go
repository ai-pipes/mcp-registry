// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
)

// PgSinks is ee_auditexport.sinks and what the sinks read: the chain rows (by seq, the primary
// key) joined to their records (platform.audit_log by id).
type PgSinks struct{ pool *pgxpool.Pool }

var _ app.SinkStore = (*PgSinks)(nil)

// NewPgSinks is the sink store over pool.
func NewPgSinks(pool *pgxpool.Pool) *PgSinks { return &PgSinks{pool: pool} }

// Ensure inserts the row at the head's (or the anchor's) seq, read in the same statement, unless
// one exists, and returns the stored position.
func (s *PgSinks) Ensure(ctx context.Context, name string, fromStart bool) (int64, error) {
	if _, err := s.pool.Exec(ctx, `insert into ee_auditexport.sinks (name, position)
		select $1, case when $2 then coalesce((select seq from ee_auditexport.anchor), 0)
			else (select last_seq from ee_auditexport.state) end
		on conflict (name) do nothing`, name, fromStart); err != nil {
		return 0, fmt.Errorf("audit export: sink %s: %w", name, err)
	}
	var pos int64
	if err := s.pool.QueryRow(ctx, `select position from ee_auditexport.sinks where name = $1`, name).Scan(&pos); err != nil {
		return 0, fmt.Errorf("audit export: sink %s: %w", name, err)
	}
	return pos, nil
}

// Pending reads the chain rows after after, never above the state's head, with their records.
func (s *PgSinks) Pending(ctx context.Context, after int64, limit int) ([]app.ExportItem, error) {
	rows, err := s.pool.Query(ctx, `select c.seq, c.audit_id, c.hash, a.id, a.at, a.actor_id::text, a.action, a.target,
			coalesce(a.meta::text, ''), host(a.ip), a.request_id, a.via
		from ee_auditexport.chain c left join platform.audit_log a on a.id = c.audit_id
		where c.seq > $1 and c.seq <= (select last_seq from ee_auditexport.state)
		order by c.seq limit $2`, after, limit)
	if err != nil {
		return nil, fmt.Errorf("audit export: pending records: %w", err)
	}
	defer rows.Close()
	var out []app.ExportItem
	for rows.Next() {
		var it app.ExportItem
		var id *int64
		var at *time.Time
		var action, meta *string
		var r domain.Record
		if err := rows.Scan(&it.Seq, &it.AuditID, &it.Hash, &id, &at, &r.ActorID, &action, &r.Target, &meta, &r.IP, &r.RequestID, &r.Via); err != nil {
			return nil, fmt.Errorf("audit export: pending record: %w", err)
		}
		if id != nil {
			r.ID, r.At, r.Action, r.MetaText = *id, *at, *action, *meta
			it.Record = &r
		}
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("audit export: pending records: %w", err)
	}
	return out, nil
}

// Advance moves the position from from to to, in one statement, and reports whether the sink
// was failing.
func (s *PgSinks) Advance(ctx context.Context, name string, from, to int64, at time.Time) (bool, error) {
	var was bool
	err := s.pool.QueryRow(ctx, `update ee_auditexport.sinks n
		set position = $3, last_success_at = $4, last_error = null, failing_since = null
		from (select failing_since from ee_auditexport.sinks where name = $1 and position = $2 for update) o
		where n.name = $1 and n.position = $2
		returning o.failing_since is not null`, name, from, to, at).Scan(&was)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("audit export: sink %s position: %w", name, err)
	}
	return was, nil
}

// Failing stores the reason and the streak's start (kept when one runs).
func (s *PgSinks) Failing(ctx context.Context, name, reason string, at time.Time) (bool, error) {
	var first bool
	err := s.pool.QueryRow(ctx, `update ee_auditexport.sinks n
		set last_error = $2, failing_since = coalesce(o.failing_since, $3)
		from (select failing_since from ee_auditexport.sinks where name = $1 for update) o
		where n.name = $1
		returning o.failing_since is null`, name, reason, at).Scan(&first)
	if err != nil {
		return false, fmt.Errorf("audit export: sink %s failure: %w", name, err)
	}
	return first, nil
}

// LowestAuditIDAfter reads the chain rows after seq (the primary key's range).
func (s *PgSinks) LowestAuditIDAfter(ctx context.Context, seq int64) (*int64, error) {
	var id *int64
	if err := s.pool.QueryRow(ctx, `select min(audit_id) from ee_auditexport.chain where seq > $1`, seq).Scan(&id); err != nil {
		return nil, fmt.Errorf("audit export: unsent records: %w", err)
	}
	return id, nil
}

// PgStatus is what audit-export-status reads: the state row with its segment, the sinks' rows and
// the count of unsealed records in the sealer's window.
type PgStatus struct{ pool *pgxpool.Pool }

var _ app.StatusSource = (*PgStatus)(nil)

// NewPgStatus is the status source over pool.
func NewPgStatus(pool *pgxpool.Pool) *PgStatus { return &PgStatus{pool: pool} }

// ChainState reads the state row and its segment (one row each).
func (s *PgStatus) ChainState(ctx context.Context) (app.ChainState, error) {
	var c app.ChainState
	err := s.pool.QueryRow(ctx, `select st.last_seq, g.from_seq, coalesce(g.key_fingerprint is not null, false)
		from ee_auditexport.state st left join ee_auditexport.segments g on g.id = st.segment_id`).Scan(&c.LastSeq, &c.SegmentFrom, &c.Keyed)
	if err != nil {
		return app.ChainState{}, fmt.Errorf("audit export: chain state: %w", err)
	}
	return c, nil
}

// UnsealedCount counts what Journal.Unsealed would read without its limit: the same two indexed
// scans (ids above the largest sealed id minus margin; records written within window).
func (s *PgStatus) UnsealedCount(ctx context.Context, window time.Duration, margin int64) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `select count(*) from (
		  (select b.id from platform.audit_log b
		    where b.id > (select coalesce(max(audit_id), 0) from ee_auditexport.chain) - $1
		      and not exists (select 1 from ee_auditexport.chain c where c.audit_id = b.id))
		  union
		  (select b.id from platform.audit_log b
		    where b.at > now() - make_interval(secs => $2)
		      and not exists (select 1 from ee_auditexport.chain c where c.audit_id = b.id))) u`, margin, window.Seconds()).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("audit export: unsealed records: %w", err)
	}
	return n, nil
}

// SinkStates reads every row of ee_auditexport.sinks (at most three).
func (s *PgStatus) SinkStates(ctx context.Context) ([]app.SinkState, error) {
	rows, err := s.pool.Query(ctx, `select name, position, last_success_at, failing_since, last_error from ee_auditexport.sinks order by name`)
	if err != nil {
		return nil, fmt.Errorf("audit export: sinks: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (app.SinkState, error) {
		var st app.SinkState
		err := r.Scan(&st.Name, &st.Position, &st.LastSuccess, &st.FailingSince, &st.LastError)
		return st, err
	})
	if err != nil {
		return nil, fmt.Errorf("audit export: sinks: %w", err)
	}
	return out, nil
}
