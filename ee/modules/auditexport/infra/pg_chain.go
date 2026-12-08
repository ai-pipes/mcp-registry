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
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
)

// PgChain is the chain's tables (ee_auditexport). The audit records of a write (chain started, a
// segment, a pruning) are written with it, in its transaction (auditlog.Append).
type PgChain struct{ pool *pgxpool.Pool }

var _ app.ChainStore = (*PgChain)(nil)

// NewPgChain is the chain store over pool.
func NewPgChain(pool *pgxpool.Pool) *PgChain { return &PgChain{pool: pool} }

// Append holds the state row's lock (select ... for update) for the whole write, so concurrent
// appends (two leaders for a moment) queue and the second drops what the first sealed.
func (c *PgChain) Append(ctx context.Context, candidates []domain.Record, build func(app.Head, []domain.Record) app.Plan) (int, error) {
	if len(candidates) == 0 {
		return 0, nil
	}
	written := 0
	err := db.InTx(ctx, c.pool, func(tx pgx.Tx) error {
		var h app.Head
		var segment *int64
		if err := tx.QueryRow(ctx, `select st.last_seq, st.last_hash, st.segment_id, s.key_fingerprint
			from ee_auditexport.state st left join ee_auditexport.segments s on s.id = st.segment_id
			for update of st`).Scan(&h.Seq, &h.Hash, &segment, &h.Fingerprint); err != nil {
			return fmt.Errorf("audit export: chain head: %w", err)
		}
		h.HasSegment = segment != nil
		ids := make([]int64, len(candidates))
		for i, r := range candidates {
			ids[i] = r.ID
		}
		rows, err := tx.Query(ctx, `select audit_id from ee_auditexport.chain where audit_id = any($1)`, ids)
		if err != nil {
			return fmt.Errorf("audit export: sealed ids: %w", err)
		}
		done, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return fmt.Errorf("audit export: sealed ids: %w", err)
		}
		sealed := make(map[int64]bool, len(done))
		for _, id := range done {
			sealed[id] = true
		}
		var fresh []domain.Record
		for _, r := range candidates {
			if !sealed[r.ID] {
				fresh = append(fresh, r)
			}
		}
		if len(fresh) == 0 {
			return nil
		}
		p := build(h, fresh)
		if p.NewSegment {
			var id int64
			if err := tx.QueryRow(ctx, `insert into ee_auditexport.segments (from_seq, key_fingerprint, created_at) values ($1, $2, $3) returning id`,
				h.Seq+1, p.Fingerprint, p.At).Scan(&id); err != nil {
				return fmt.Errorf("audit export: new segment: %w", err)
			}
			segment = &id
			if p.SegmentMAC != nil {
				if _, err := tx.Exec(ctx, `update ee_auditexport.segments set seg_mac = $2 where id = $1`, id, p.SegmentMAC(id)); err != nil {
					return fmt.Errorf("audit export: segment mac: %w", err)
				}
			}
		}
		n := len(p.Rows)
		seqs, auditIDs := make([]int64, n), make([]int64, n)
		ats, actions, hashes, macs := make([]time.Time, n), make([]string, n), make([][]byte, n), make([][]byte, n)
		for i, s := range p.Rows {
			seqs[i], auditIDs[i], ats[i], actions[i], hashes[i], macs[i] = s.Seq, s.Record.ID, s.Record.At, s.Record.Action, s.Hash, s.RowMAC
		}
		if _, err := tx.Exec(ctx, `insert into ee_auditexport.chain (seq, audit_id, at, action, hash, row_mac, segment_id, sealed_at)
			select seq, audit_id, at, action, hash, row_mac, $7, $8
			from unnest($1::bigint[], $2::bigint[], $3::timestamptz[], $4::text[], $5::bytea[], $6::bytea[]) as x(seq, audit_id, at, action, hash, row_mac)`,
			seqs, auditIDs, ats, actions, hashes, macs, *segment, p.At); err != nil {
			return fmt.Errorf("audit export: chain rows: %w", err)
		}
		last := p.Rows[n-1]
		if _, err := tx.Exec(ctx, `update ee_auditexport.state set last_seq = $1, last_hash = $2, segment_id = $3, head_mac = $4`,
			last.Seq, last.Hash, *segment, p.HeadMAC); err != nil {
			return fmt.Errorf("audit export: chain head: %w", err)
		}
		if err := auditlog.Append(ctx, tx, p.Audit); err != nil {
			return fmt.Errorf("audit export: audit: %w", err)
		}
		written = n
		return nil
	})
	if err != nil {
		return 0, err
	}
	return written, nil
}

// RecordPruned inserts the rows and the records in one transaction.
func (c *PgChain) RecordPruned(ctx context.Context, rows []domain.PruningRecord, macs [][]byte, audit []kernel.AuditEntry) error {
	return db.InTx(ctx, c.pool, func(tx pgx.Tx) error {
		for i, p := range rows {
			if _, err := tx.Exec(ctx, `insert into ee_auditexport.prunings (run_at, prefix, cutoff, before_id, deleted, mac)
				values ($1, $2, $3, $4, $5, $6)`, p.RunAt, p.Prefix, p.Cutoff, p.BeforeID, p.Deleted, macs[i]); err != nil {
				return fmt.Errorf("audit export: pruning: %w", err)
			}
		}
		if err := auditlog.Append(ctx, tx, audit); err != nil {
			return fmt.Errorf("audit export: audit: %w", err)
		}
		return nil
	})
}

// Oldest reads the first chain rows by seq (primary key) and whether their record still exists
// (the audit log's primary key).
func (c *PgChain) Oldest(ctx context.Context, limit int) ([]app.ChainRow, error) {
	rows, err := c.pool.Query(ctx, `select c.seq, c.at, not exists (select 1 from platform.audit_log a where a.id = c.audit_id), c.hash
		from ee_auditexport.chain c order by c.seq limit $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("audit export: oldest chain rows: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (app.ChainRow, error) {
		var x app.ChainRow
		err := r.Scan(&x.Seq, &x.At, &x.Gone, &x.Hash)
		return x, err
	})
	if err != nil {
		return nil, fmt.Errorf("audit export: oldest chain rows: %w", err)
	}
	return out, nil
}

// DropThrough deletes the rows up to seq and moves the anchor there with its MAC (never back).
func (c *PgChain) DropThrough(ctx context.Context, seq int64, hash, mac []byte) error {
	return db.InTx(ctx, c.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `delete from ee_auditexport.chain where seq <= $1`, seq); err != nil {
			return fmt.Errorf("audit export: chain prune: %w", err)
		}
		if _, err := tx.Exec(ctx, `update ee_auditexport.anchor set seq = $1, hash = $2, mac = $3 where seq is null or seq < $1`, seq, hash, mac); err != nil {
			return fmt.Errorf("audit export: anchor: %w", err)
		}
		return nil
	})
}
