// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
)

// ListRuns is one page of the run log, newest first (administrators only).
func ListRuns(ctx context.Context, d Deps, p Principal, q ListRunsQuery) ([]RunRecord, error) {
	if err := requireAdmin(p); err != nil {
		return nil, err
	}
	return d.Runs.List(ctx, q)
}

// PruneRuns deletes the runs started more than retentionDays plain 24-hour days ago, and the run
// slots older than domain.RunSlotWindow (a dead replica's); it is how many runs it deleted.
func PruneRuns(ctx context.Context, d Deps, retentionDays int) (int64, error) {
	now := d.Clock.Now()
	return d.Runs.Prune(ctx, now.Add(-time.Duration(retentionDays)*24*time.Hour), now.Add(-domain.RunSlotWindow))
}
