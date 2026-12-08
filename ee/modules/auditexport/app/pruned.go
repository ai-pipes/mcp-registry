// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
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

// ChainPrune removes the oldest chain entries whose record is gone and which were sealed for a
// record older than the longest retention plus 30 days, up to the first entry that does not
// qualify (the chain stays contiguous from the anchor), and moves the anchor to the last one
// removed, with its MAC under the configured key: the number removed. Without any retention nothing is removed.
func ChainPrune(ctx context.Context, d Deps) (int64, error) {
	return chainPrune(ctx, d, ChainPruneBatch)
}

func chainPrune(ctx context.Context, d Deps, batch int) (int64, error) {
	cutoff, ok := domain.ChainPruneCutoff(d.Clock.Now(), d.Rules, d.RestDays)
	if !ok {
		return 0, nil
	}
	var total int64
	for {
		rows, err := d.Chain.Oldest(ctx, batch)
		if err != nil {
			return total, err
		}
		k := -1
		for i, r := range rows {
			if !domain.ChainRowPrunable(r.At, r.Gone, cutoff) {
				break
			}
			k = i
		}
		if k < 0 {
			return total, nil
		}
		mac := domain.KeyedMAC(d.MAC, domain.CanonicalAnchor(rows[k].Seq, rows[k].Hash))
		if err := d.Chain.DropThrough(ctx, rows[k].Seq, rows[k].Hash, mac); err != nil {
			return total, err
		}
		total += int64(k + 1)
		if k < len(rows)-1 || len(rows) < batch {
			return total, nil
		}
	}
}
