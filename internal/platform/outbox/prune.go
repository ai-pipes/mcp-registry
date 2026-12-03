package outbox

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// pruneBatch is how many rows one statement of Prune removes at most (a variable only so the
// integration test can make it small).
var pruneBatch = kernel.RetentionBatch

// Prune deletes delivered events (processed_at set) that were delivered before olderThan and
// returns how many. A pending event is never deleted, whatever its age. It deletes in batches of
// kernel.RetentionBatch rows, oldest id first, one statement each, until a batch comes short; a
// cancelled context stops it between batches.
func Prune(ctx context.Context, pool *pgxpool.Pool, olderThan time.Time) (int64, error) {
	return kernel.InBatches(ctx, pruneBatch, func(ctx context.Context, limit int) (int64, error) {
		return pruneStep(ctx, pool, olderThan, limit)
	})
}

// pruneStep is one batch of Prune.
func pruneStep(ctx context.Context, pool *pgxpool.Pool, olderThan time.Time, limit int) (int64, error) {
	tag, err := pool.Exec(ctx, `delete from platform.outbox where id in (
		select id from platform.outbox where processed_at is not null and processed_at < $1 order by id limit $2)`,
		olderThan, limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
