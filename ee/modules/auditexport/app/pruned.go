// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// ChainPruneBatch is how many chain rows the chain prune reads at a time.
const ChainPruneBatch = 1000

// PrunedItem is what one retention rule (Prefix "" = the rest) deleted in a run.
type PrunedItem struct {
	Prefix  string
	Cutoff  time.Time
	Deleted int64
}

// PrunedRun is one retention run that deleted records: its time, the hold it kept (no record
// from BeforeID on was deleted) and one item per rule.
type PrunedRun struct {
	RunAt    time.Time
	BeforeID int64
	Items    []PrunedItem
}

// RecordPruned keeps the run: one ee_auditexport.prunings row per item, its MAC over the row's
// canonical bytes (none without a key), and one audit.pruned record per item that deleted
// records, in one transaction.
func RecordPruned(ctx context.Context, d Deps, run PrunedRun) error {
	rows := make([]domain.PruningRecord, len(run.Items))
	macs := make([][]byte, len(run.Items))
	var audit []kernel.AuditEntry
	for i, it := range run.Items {
		rows[i] = domain.PruningRecord{RunAt: run.RunAt, Prefix: it.Prefix, Cutoff: it.Cutoff, BeforeID: run.BeforeID, Deleted: it.Deleted}
		macs[i] = domain.PruningMAC(d.MAC, rows[i])
		if it.Deleted > 0 {
			audit = append(audit, kernel.AuditEntry{Action: ActionPruned, Meta: map[string]any{
				"prefix": it.Prefix, "cutoff": it.Cutoff.UTC().Format(time.RFC3339Nano),
				"deleted": it.Deleted, "beforeId": run.BeforeID,
			}})
		}
	}
	return d.Chain.RecordPruned(ctx, rows, macs, audit)
}

// RecordPrunedIfChained is RecordPruned once a chain exists (domain.HeadView.Chained), else nothing:
// the record of a retention run while the feature is off at start (an ended trial, or no licence), so the
// records it deleted that were sealed before stay excused; an install that never sealed records
// nothing.
func RecordPrunedIfChained(ctx context.Context, d Deps, run PrunedRun) error {
	h, err := d.Chain.HeadView(ctx)
	if err != nil {
		return err
	}
	if !h.Chained() {
		return nil
	}
	return RecordPruned(ctx, d, run)
}

// ErrChainDoesNotVerify is the chain prune's refusal: a row in the range it would remove, or the
// chain before it, does not verify; nothing is removed.
var ErrChainDoesNotVerify = errors.New("audit export: the chain does not verify; chain pruning stopped")

// PruneStoppedError says the chain prune stopped at a segment whose key is not held (AUDIT_CHAIN_KEY
// or AUDIT_CHAIN_KEY_PREVIOUS), or, Unkeyed, at one sealed without a key (nothing can vouch for its
// rows); what it verified before that segment was removed.
type PruneStoppedError struct {
	FromSeq int64
	Unkeyed bool
}

func (e PruneStoppedError) Error() string {
	if e.Unkeyed {
		return fmt.Sprintf("audit export: chain pruning stopped at segment %d: it was sealed without a key", e.FromSeq)
	}
	return fmt.Sprintf("audit export: chain pruning stopped at segment %d: its key is not configured", e.FromSeq)
}

// ChainPrune removes the oldest chain entries from the anchor on that verify-audit's walk, with the
// held keys alone (AUDIT_CHAIN_KEY and AUDIT_CHAIN_KEY_PREVIOUS), judges clean: the anchor verified
// under a held key, each entry's metadata verified under a held key, its record gone and judged
// pruned by a run whose MAC verified under a held key, sealed for a record older than the longest
// retention plus 30 days; up to the first entry that is not. It moves the anchor to the last one
// removed, with its MAC under the configured key: the number removed. A problem in that range, or
// before it, moves nothing and is ErrChainDoesNotVerify; a segment whose key is not held (its rows,
// the judge of the run excusing a record, or the anchor's) stops it there with PruneStoppedError.
// It never moves the anchor past the lowest position of a configured sink. Without a key or any
// retention nothing is removed.
func ChainPrune(ctx context.Context, d Deps) (int64, error) {
	return chainPrune(ctx, d, ChainPruneBatch)
}

func chainPrune(ctx context.Context, d Deps, batch int) (int64, error) {
	cutoff, ok := domain.ChainPruneCutoff(d.Clock.Now(), d.Rules, d.RestDays)
	if !ok {
		return 0, nil
	}
	if d.MAC == nil {
		return 0, nil
	}
	keys := d.held()
	scan := &pruneScan{cutoff: cutoff, open: true}
	// Rows a configured sink has not passed stay.
	if slowest, ok, err := slowestSink(ctx, d); err != nil {
		return 0, err
	} else if ok {
		scan.limit = &slowest
	}
	var from int64
	err := d.Verify.InSnapshot(ctx, func(rd ChainReader) error {
		var r Report
		w, err := newWalk(ctx, rd, keys, &r)
		if err != nil {
			return err
		}
		if err := w.capRuns(ctx, rd, batch); err != nil {
			return err
		}
		from, w.prune = w.anchor.Seq, scan
		return w.chain(ctx, rd, batch)
	})
	switch {
	case err != nil:
		return 0, err
	case scan.failed:
		return 0, ErrChainDoesNotVerify
	}
	var n int64
	if scan.seq > 0 {
		mac := domain.KeyedMAC(d.MAC, domain.CanonicalAnchor(scan.seq, scan.hash))
		if err := d.Chain.DropThrough(ctx, scan.seq, scan.hash, mac); err != nil {
			return 0, err
		}
		n = scan.seq - from
	}
	if scan.stopAt != nil {
		return n, PruneStoppedError{FromSeq: *scan.stopAt, Unkeyed: scan.stopUnkeyed}
	}
	return n, nil
}
