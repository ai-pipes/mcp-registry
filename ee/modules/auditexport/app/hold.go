// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
)

// HoldBound is the id from which retention must keep every record: the lowest record the sealer's
// window shows unsealed, else one above the newest record, and at most the lowest record id of
// the chain rows the slowest configured sink has not sent yet (a sink not configured holds
// nothing; a configured one without a row gets it here, where it would start); 1 (keep
// everything) while the sealer cannot trust the chain's head, since it seals nothing then.
func HoldBound(ctx context.Context, d Deps) (int64, error) {
	head, err := d.Chain.HeadView(ctx)
	if err != nil {
		return 0, err
	}
	if head.Judge(d.held()) != domain.HeadTrusted {
		return 1, nil
	}
	newest, err := d.Journal.Newest(ctx)
	if err != nil {
		return 0, err
	}
	recs, err := d.Journal.Unsealed(ctx, SealWindow, SealMargin, 1)
	if err != nil {
		return 0, err
	}
	var low *int64
	if len(recs) > 0 {
		low = &recs[0].ID
	}
	bound := domain.HoldBound(low, newest)
	if len(d.Configured) == 0 {
		return bound, nil
	}
	slowest, _, err := slowestSink(ctx, d)
	if err != nil {
		return 0, err
	}
	unsent, err := d.Sinks.LowestAuditIDAfter(ctx, slowest)
	if err != nil {
		return 0, err
	}
	if unsent != nil {
		bound = min(bound, *unsent)
	}
	return bound, nil
}

// slowestSink is the lowest position of the configured sinks (ok false: none is configured).
func slowestSink(ctx context.Context, d Deps) (slowest int64, ok bool, err error) {
	for _, name := range d.Configured {
		pos, err := d.Sinks.Ensure(ctx, name, d.ExportFromStart)
		if err != nil {
			return 0, false, err
		}
		if !ok || pos < slowest {
			slowest, ok = pos, true
		}
	}
	return slowest, ok, nil
}
