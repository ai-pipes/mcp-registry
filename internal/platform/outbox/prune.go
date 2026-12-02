package outbox

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Prune deletes delivered events (processed_at set) that were delivered before olderThan and
// returns how many. A pending event is never deleted, whatever its age.
func Prune(ctx context.Context, pool *pgxpool.Pool, olderThan time.Time) (int64, error) {
	tag, err := pool.Exec(ctx, `delete from platform.outbox where processed_at is not null and processed_at < $1`, olderThan)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
