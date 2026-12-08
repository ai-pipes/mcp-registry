// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"errors"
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

// ErrChainDoesNotVerify is the chain prune's refusal: a row in the range it would remove, or the
// chain before it, does not verify; nothing is removed.
var ErrChainDoesNotVerify = errors.New("audit export: the chain does not verify; chain pruning stopped")

// ChainPrune removes the oldest chain entries from the anchor on that verify-audit's walk (with the
// configured key alone) judges clean: metadata verified under the configured key, record gone and
// judged pruned by an authenticated run, sealed for a record older than the longest retention plus
// 30 days; up to the first entry that is not (a row the configured key cannot check, an earlier
// key's or an unkeyed one, stops it quietly). It moves the anchor to the last one removed, with its
// MAC under the configured key: the number removed. A problem in that range, or before it, moves
// nothing and is ErrChainDoesNotVerify. Without any retention nothing is removed.
func ChainPrune(ctx context.Context, d Deps) (int64, error) {
	return chainPrune(ctx, d, ChainPruneBatch)
}

func chainPrune(ctx context.Context, d Deps, batch int) (int64, error) {
	cutoff, ok := domain.ChainPruneCutoff(d.Clock.Now(), d.Rules, d.RestDays)
	if !ok {
		return 0, nil
	}
	keys := map[string]domain.MAC{}
	if d.MAC != nil {
		keys[d.KeyFingerprint] = d.MAC
	}
	scan := &pruneScan{cutoff: cutoff, open: true}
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
	case scan.seq == 0:
		return 0, nil
	}
	mac := domain.KeyedMAC(d.MAC, domain.CanonicalAnchor(scan.seq, scan.hash))
	if err := d.Chain.DropThrough(ctx, scan.seq, scan.hash, mac); err != nil {
		return 0, err
	}
	return scan.seq - from, nil
}
