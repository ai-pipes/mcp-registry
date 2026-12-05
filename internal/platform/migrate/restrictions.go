package migrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// EERestrictionsActive reports whether the database carries restrictions of the enterprise
// edition: the table ee_platform.restrictions exists (its first migration creates it) and a row
// has active = true. Without the table (a database no ee build ever migrated) it is false.
func EERestrictionsActive(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	var present bool
	if err := pool.QueryRow(ctx, `select to_regclass('ee_platform.restrictions') is not null`).Scan(&present); err != nil {
		return false, fmt.Errorf("read enterprise restrictions: %w", err)
	}
	if !present {
		return false, nil
	}
	var active bool
	if err := pool.QueryRow(ctx, `select coalesce(bool_or(active), false) from ee_platform.restrictions`).Scan(&active); err != nil {
		return false, fmt.Errorf("read enterprise restrictions: %w", err)
	}
	return active, nil
}
