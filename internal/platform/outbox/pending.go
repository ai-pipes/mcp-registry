package outbox

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PendingStats is what the metrics read of the outbox at scrape time: the events not delivered yet
// and the age of the oldest one in seconds (0 when none waits), on the database's clock.
type PendingStats struct {
	Pending       int64
	OldestSeconds float64
}

// Pending reads PendingStats in one statement.
func Pending(ctx context.Context, pool *pgxpool.Pool) (PendingStats, error) {
	var s PendingStats
	err := pool.QueryRow(ctx, `select count(*),
		coalesce(extract(epoch from now() - min(created_at)), 0)::float8
		from platform.outbox where processed_at is null`).Scan(&s.Pending, &s.OldestSeconds)
	return s, err
}
