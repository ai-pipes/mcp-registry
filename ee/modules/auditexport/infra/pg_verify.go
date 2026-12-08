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

// PgVerify reads the chain and the audit log for verify-audit in one read-only, repeatable-read
// transaction, so every read sees the same snapshot (a seal or a retention run committing
// meanwhile is not half seen). It writes nothing.
type PgVerify struct{ pool *pgxpool.Pool }

var _ app.ChainSnapshots = (*PgVerify)(nil)

// NewPgVerify is the verifier's reader over pool.
func NewPgVerify(pool *pgxpool.Pool) *PgVerify { return &PgVerify{pool: pool} }

// InSnapshot runs fn in the snapshot and ends the transaction (it wrote nothing).
func (v *PgVerify) InSnapshot(ctx context.Context, fn func(app.ChainReader) error) error {
	tx, err := v.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return fmt.Errorf("audit export: verify snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	return fn(snapshot{tx: tx})
}

type snapshot struct{ tx pgx.Tx }

func (s snapshot) Anchor(ctx context.Context) (int64, []byte, error) {
	var seq *int64
	var hash []byte
	if err := s.tx.QueryRow(ctx, `select seq, hash from ee_auditexport.anchor`).Scan(&seq, &hash); err != nil {
		return 0, nil, fmt.Errorf("audit export: anchor: %w", err)
	}
	if seq == nil {
		return 0, nil, nil
	}
	return *seq, hash, nil
}

func (s snapshot) LastSeq(ctx context.Context) (int64, error) {
	var seq int64
	if err := s.tx.QueryRow(ctx, `select last_seq from ee_auditexport.state`).Scan(&seq); err != nil {
		return 0, fmt.Errorf("audit export: chain head: %w", err)
	}
	return seq, nil
}

func (s snapshot) Segments(ctx context.Context) ([]domain.Segment, error) {
	rows, err := s.tx.Query(ctx, `select from_seq, key_fingerprint, created_at from ee_auditexport.segments order by from_seq`)
	if err != nil {
		return nil, fmt.Errorf("audit export: segments: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.Segment, error) {
		var x domain.Segment
		err := r.Scan(&x.FromSeq, &x.Fingerprint, &x.CreatedAt)
		return x, err
	})
	if err != nil {
		return nil, fmt.Errorf("audit export: segments: %w", err)
	}
	return out, nil
}

func (s snapshot) Prunings(ctx context.Context) ([]app.StoredPruning, error) {
	rows, err := s.tx.Query(ctx, `select id, run_at, prefix, cutoff, before_id, deleted, mac from ee_auditexport.prunings order by id`)
	if err != nil {
		return nil, fmt.Errorf("audit export: prunings: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (app.StoredPruning, error) {
		var x app.StoredPruning
		p := &x.Pruning
		err := r.Scan(&x.ID, &p.RunAt, &p.Prefix, &p.Cutoff, &p.BeforeID, &p.Deleted, &x.MAC)
		return x, err
	})
	if err != nil {
		return nil, fmt.Errorf("audit export: prunings: %w", err)
	}
	return out, nil
}

// ChainAfter reads the rows by the chain's primary key and each record by the audit log's.
func (s snapshot) ChainAfter(ctx context.Context, afterSeq int64, limit int) ([]app.ChainEntry, error) {
	rows, err := s.tx.Query(ctx, `select c.seq, c.audit_id, c.at, c.action, c.hash, a.id is not null, `+recordColumns+`
		from ee_auditexport.chain c left join platform.audit_log a on a.id = c.audit_id
		where c.seq > $1 order by c.seq limit $2`, afterSeq, limit)
	if err != nil {
		return nil, fmt.Errorf("audit export: chain rows: %w", err)
	}
	defer rows.Close()
	var out []app.ChainEntry
	for rows.Next() {
		var e app.ChainEntry
		var present bool
		var id *int64
		var at *time.Time
		var action *string
		var r domain.Record
		if err := rows.Scan(&e.Seq, &e.AuditID, &e.At, &e.Action, &e.Hash, &present,
			&id, &at, &r.ActorID, &action, &r.Target, &r.MetaText, &r.IP, &r.RequestID, &r.Via); err != nil {
			return nil, fmt.Errorf("audit export: chain row: %w", err)
		}
		if present {
			if id == nil || at == nil || action == nil {
				return nil, errors.New("audit export: chain row: a record without id, time or action")
			}
			r.ID, r.At, r.Action = *id, *at, *action
			e.Record = &r
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("audit export: chain rows: %w", err)
	}
	return out, nil
}

// UnsealedIDs scans by the audit log's primary key, as the catch-up does.
func (s snapshot) UnsealedIDs(ctx context.Context, afterID int64, scan int) ([]int64, int64, error) {
	next := afterID
	if err := s.tx.QueryRow(ctx, `select coalesce(max(id), $1) from (
		select id from platform.audit_log where id > $1 order by id limit $2) s`, afterID, scan).Scan(&next); err != nil {
		return nil, 0, fmt.Errorf("audit export: unsealed scan: %w", err)
	}
	if next == afterID {
		return nil, next, nil
	}
	rows, err := s.tx.Query(ctx, `select a.id from platform.audit_log a
		where a.id > $1 and a.id <= $2 and not exists (select 1 from ee_auditexport.chain c where c.audit_id = a.id)
		order by a.id`, afterID, next)
	if err != nil {
		return nil, 0, fmt.Errorf("audit export: unsealed ids: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, 0, fmt.Errorf("audit export: unsealed ids: %w", err)
	}
	return ids, next, nil
}
