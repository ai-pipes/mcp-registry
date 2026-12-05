//go:build integration

package outbox

import (
	"context"
	"testing"
	"time"
)

func TestPendingCountsUndeliveredEventsAndTheOldestAge(t *testing.T) {
	ctx := context.Background()
	pool := fresh(t)

	empty, err := Pending(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if empty.Pending != 0 || empty.OldestSeconds != 0 {
		t.Fatalf("empty outbox: %+v", empty)
	}

	now := time.Now()
	for _, r := range []struct {
		created   time.Time
		processed *time.Time
	}{
		{now.Add(-90 * time.Second), nil},
		{now.Add(-10 * time.Second), nil},
		{now.Add(-time.Hour), ptr(now)},
	} {
		if _, err := pool.Exec(ctx, `insert into platform.outbox (type, payload, created_at, processed_at)
			values ('t', '{}'::jsonb, $1, $2)`, r.created, r.processed); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Pending(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if s.Pending != 2 {
		t.Fatalf("pending = %d, want 2 (a delivered event is not pending)", s.Pending)
	}
	if s.OldestSeconds < 89 || s.OldestSeconds > 150 {
		t.Fatalf("oldest pending = %v s, want about 90", s.OldestSeconds)
	}
}
