//go:build integration

package outbox

import (
	"context"
	"testing"
	"time"
)

func TestPruneDeletesOnlyProcessedRowsOlderThanTheBound(t *testing.T) {
	ctx := context.Background()
	pool := fresh(t)
	now := time.Now()
	for _, r := range []struct {
		typ       string
		processed *time.Time
		created   time.Time
	}{
		{"processed.8d", ptr(now.Add(-8 * 24 * time.Hour)), now.Add(-9 * 24 * time.Hour)},
		{"processed.6d", ptr(now.Add(-6 * 24 * time.Hour)), now.Add(-9 * 24 * time.Hour)},
		{"pending.30d", nil, now.Add(-30 * 24 * time.Hour)},
	} {
		if _, err := pool.Exec(ctx, `insert into platform.outbox (type, payload, created_at, processed_at)
			values ($1, '{}'::jsonb, $2, $3)`, r.typ, r.created, r.processed); err != nil {
			t.Fatal(err)
		}
	}

	n, err := Prune(ctx, pool, now.Add(-7*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("deleted %d rows, want 1", n)
	}
	rows, err := pool.Query(ctx, `select type from platform.outbox order by type`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var left []string
	for rows.Next() {
		var typ string
		if err := rows.Scan(&typ); err != nil {
			t.Fatal(err)
		}
		left = append(left, typ)
	}
	if len(left) != 2 || left[0] != "pending.30d" || left[1] != "processed.6d" {
		t.Fatalf("left %v", left)
	}
}

func ptr(t time.Time) *time.Time { return &t }
