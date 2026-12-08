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
// NewSegment, the chain rows (non-empty) and the audit records that go with them.
type Plan struct {
	NewSegment  bool
	Fingerprint *string
	Rows        []domain.Sealed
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
	// DropThrough removes the chain entries up to seq and makes (seq, hash) the anchor, in one
	// transaction; the anchor never moves back.
	DropThrough(ctx context.Context, seq int64, hash []byte) error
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
}

// fingerprint is the configured key's fingerprint, nil without a key.
func (d Deps) fingerprint() *string {
	if d.MAC == nil {
		return nil
	}
	fp := d.KeyFingerprint
	return &fp
}
