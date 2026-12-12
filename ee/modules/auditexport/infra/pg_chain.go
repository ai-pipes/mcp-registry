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
func (c *PgChain) Append(ctx context.Context, candidates []domain.Record, build func(app.Head, []domain.Record) (app.Plan, error)) (int, error) {
	if len(candidates) == 0 {
		return 0, nil
	}
	written := 0
	err := db.InTx(ctx, c.pool, func(tx pgx.Tx) error {
		h, err := readHead(ctx, tx, true)
		if err != nil {
			return err
		}
		var segment *int64
		if h.Segment != nil {
			segment = &h.Segment.ID
		}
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
		p, err := build(h, fresh)
		if err != nil {
			return err
		}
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

// HeadView reads the head as Append does, without the lock.
// Its reads share one repeatable-read snapshot: under read committed a sealer committing between
// the read of the state and that of the last chain row made a consistent head look untrusted (the
// hold then held everything back for a whole retention period).
func (c *PgChain) HeadView(ctx context.Context) (app.Head, error) {
	tx, err := c.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return app.Head{}, fmt.Errorf("audit export: chain head snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	return readHead(ctx, tx, false)
}

// readHead reads the state row (locked for the append when lock), its segment, the last chain row,
// the anchor and whether any segment is keyed.
func readHead(ctx context.Context, tx pgx.Tx, lock bool) (app.Head, error) {
	q := `select st.last_seq, st.last_hash, st.head_mac, s.id, s.from_seq, s.key_fingerprint, s.created_at, s.seg_mac
		from ee_auditexport.state st left join ee_auditexport.segments s on s.id = st.segment_id`
	if lock {
		q += ` for update of st`
	}
	var h app.Head
	var seg domain.Segment
	var segID, fromSeq *int64
	var createdAt *time.Time
	if err := tx.QueryRow(ctx, q).Scan(&h.Seq, &h.Hash, &h.MAC, &segID, &fromSeq, &seg.Fingerprint, &createdAt, &seg.MAC); err != nil {
		return app.Head{}, fmt.Errorf("audit export: chain head: %w", err)
	}
	if segID != nil {
		seg.ID, seg.FromSeq, seg.CreatedAt = *segID, *fromSeq, *createdAt
		h.Segment = &seg
	}
	var last domain.LastRow
	err := tx.QueryRow(ctx, `select seq, audit_id, at, action, hash, sealed_at, row_mac, segment_id
		from ee_auditexport.chain order by seq desc limit 1`).Scan(
		&last.Seq, &last.AuditID, &last.At, &last.Action, &last.Hash, &last.SealedAt, &last.RowMAC, &last.SegmentID)
	switch {
	case err == nil:
		h.Last = &last
	case !errors.Is(err, pgx.ErrNoRows):
		return app.Head{}, fmt.Errorf("audit export: last chain row: %w", err)
	}
	var anchor *int64
	if err := tx.QueryRow(ctx, `select a.seq, a.hash, a.mac, exists (select 1 from ee_auditexport.segments),
		exists (select 1 from ee_auditexport.segments where key_fingerprint is not null)
		from ee_auditexport.anchor a`).Scan(&anchor, &h.AnchorHash, &h.AnchorMAC, &h.AnySegment, &h.AnyKeyed); err != nil {
		return app.Head{}, fmt.Errorf("audit export: anchor: %w", err)
	}
	if anchor != nil {
		h.AnchorSeq = *anchor
	}
	return h, nil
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
