// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Package app holds the audit export module's use cases (sealing the audit log into the chain, the
// retention hold, recording prunings, pruning the chain) and declares its ports.
package app

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// Journal reads the core's audit log (platform.audit_log), never writes it.
type Journal interface {
	// Unsealed is the records with no chain entry among those the sealer looks at, in id order, at
	// most limit: ids above the largest sealed id minus margin, and records written within window
	// (the database's clock). Both reads use an index.
	Unsealed(ctx context.Context, window time.Duration, margin int64, limit int) ([]domain.Record, error)
	// UnsealedAnywhere scans at most scan records with ids above afterID, in id order, and returns
	// those without a chain entry and the last id it scanned (afterID when there was none).
	UnsealedAnywhere(ctx context.Context, afterID int64, scan int) (recs []domain.Record, next int64, err error)
	// Newest is the largest record id, 0 for an empty log.
	Newest(ctx context.Context) (int64, error)
}

// Head is the chain's end as the state row holds it: the last seq and hash, and the segment it
// belongs to (HasSegment false before the first seal; Fingerprint nil for an unkeyed segment).
type Head struct {
	Seq         int64
	Hash        []byte
	HasSegment  bool
	Fingerprint *string
}

// Plan is what one append writes: a new segment (from Head.Seq+1, with Fingerprint) when
// NewSegment, with seg_mac SegmentMAC(its id) when SegmentMAC is set (a keyed segment); the chain
// rows (non-empty, each with its row_mac); the head's head_mac (nil without a key); and the
// audit records that go with them.
type Plan struct {
	// At is the pass's time (microseconds): the new segment's created_at and every row's sealed_at.
	At          time.Time
	NewSegment  bool
	Fingerprint *string
	SegmentMAC  func(id int64) []byte
	Rows        []domain.Sealed
	HeadMAC     []byte
	Audit       []kernel.AuditEntry
}

// ChainRow is a chain entry as the chain prune sees it: Gone when its record no longer exists.
type ChainRow struct {
	Seq  int64
	At   time.Time
	Gone bool
	Hash []byte
}

// ChainStore is the module's own tables (ee_auditexport).
type ChainStore interface {
	// Append locks the state row, keeps of candidates those that have no chain entry yet (in the
	// order given) and, when any is left, writes what build makes of the head and them: the
	// segment, the rows, the new head and the audit records, in that one transaction. It returns
	// the number of rows written. Two concurrent appends never fork the chain: the second sees the
	// first's head and drops what the first sealed.
	Append(ctx context.Context, candidates []domain.Record, build func(head Head, fresh []domain.Record) Plan) (int, error)
	// RecordPruned writes the pruning rows (macs[i] is rows[i]'s, nil without a key) and the audit
	// records in one transaction.
	RecordPruned(ctx context.Context, rows []domain.PruningRecord, macs [][]byte, audit []kernel.AuditEntry) error
	// Oldest is the first limit chain entries by seq.
	Oldest(ctx context.Context, limit int) ([]ChainRow, error)
	// DropThrough removes the chain entries up to seq and makes (seq, hash) the anchor with its
	// MAC (nil without a key), in one transaction; the anchor never moves back.
	DropThrough(ctx context.Context, seq int64, hash, mac []byte) error
}

// ChainEntry is a chain row as the verifier reads it, with its record (nil when it is gone).
type ChainEntry struct {
	Seq      int64
	AuditID  int64
	At       time.Time
	Action   string
	Hash     []byte
	SealedAt time.Time
	RowMAC   []byte
	Record   *domain.Record
}

// StoredPruning is a row of ee_auditexport.prunings with its id and MAC (nil without a key).
type StoredPruning struct {
	ID      int64
	Pruning domain.PruningRecord
	MAC     []byte
}

// Mark is a stored (seq, hash) and its MAC: the anchor or the head.
type Mark struct {
	Seq  int64
	Hash []byte
	MAC  []byte
}

// ChainReader reads the chain and the audit log for verification, all within one snapshot.
type ChainReader interface {
	// Anchor is where the chain prune left the chain: Seq 0 when it removed nothing.
	Anchor(ctx context.Context) (Mark, error)
	// Head is the chain's end as the state row holds it (Seq 0 before the first seal).
	Head(ctx context.Context) (Mark, error)
	// Segments are every segment, by from_seq.
	Segments(ctx context.Context) ([]domain.Segment, error)
	// Prunings are every recorded pruning.
	Prunings(ctx context.Context) ([]StoredPruning, error)
	// ChainAfter is at most limit chain rows after afterSeq, by seq, each with its record.
	ChainAfter(ctx context.Context, afterSeq int64, limit int) ([]ChainEntry, error)
	// SealedThrough is the largest audit id among the chain rows sealed at or before at (0: none).
	SealedThrough(ctx context.Context, at time.Time) (int64, error)
	// UnsealedRecords scans at most scan records with ids above afterID, in id order, and returns
	// those without a chain entry and the last id it scanned (afterID when there was none).
	UnsealedRecords(ctx context.Context, afterID int64, scan int) (recs []domain.Record, next int64, err error)
}

// ChainSnapshots runs fn over a reader that sees one consistent, read-only snapshot.
type ChainSnapshots interface {
	InSnapshot(ctx context.Context, fn func(ChainReader) error) error
}

// Deps are the module's ports and settings. MAC nil is no AUDIT_CHAIN_KEY (KeyFingerprint is then
// ignored). Rules and RestDays (AUDIT_RETENTION_DAYS, 0 = unset) are the retention in force, which
// the chain prune keeps chain rows for.
type Deps struct {
	Journal        Journal
	Chain          ChainStore
	MAC            domain.MAC
	KeyFingerprint string
	Clock          kernel.Clock
	Rules          []domain.Rule
	RestDays       int
	// Verify and Audit are verify-audit's: the snapshot it reads and where its record goes (no
	// data write goes with it).
	Verify ChainSnapshots
	Audit  kernel.AuditLog
}

// fingerprint is the configured key's fingerprint, nil without a key.
func (d Deps) fingerprint() *string {
	if d.MAC == nil {
		return nil
	}
	fp := d.KeyFingerprint
	return &fp
}
