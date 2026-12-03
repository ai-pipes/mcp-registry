package kernel

import (
	"context"
	"errors"
)

// RetentionBatch is the most rows one statement of a retention delete removes (the call log, the
// quota counters, sessions, login links, delivered outbox events, audit records). Small batches
// keep each statement under DB_STATEMENT_TIMEOUT_MS and its locks short on a large table.
const RetentionBatch = 10000

// InBatches runs step, which deletes at most limit rows and returns how many it removed, until a
// step removes fewer than limit rows, and returns the total. The context is checked before every
// step: a cancelled one ends the loop with the total so far and the context's error. An error of
// a step ends it too (rows removed by earlier steps stay removed). A limit below 1 is refused.
func InBatches(ctx context.Context, limit int, step func(ctx context.Context, limit int) (int64, error)) (int64, error) {
	if limit < 1 {
		return 0, errors.New("batch limit must be at least 1")
	}
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, err := step(ctx, limit)
		total += n
		if err != nil {
			return total, err
		}
		if n < int64(limit) {
			return total, nil
		}
	}
}
