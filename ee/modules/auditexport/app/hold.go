// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
)

// HoldBound is the id from which retention must keep every record: the lowest record the sealer's
// window shows unsealed, else one above the newest record; 1 (keep everything) while the sealer
// cannot trust the chain's head, since it seals nothing then. (The sinks' positions join it with
// the export.)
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
	return domain.HoldBound(low, newest), nil
}
