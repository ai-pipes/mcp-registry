package domain_test

import (
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

func TestWatchBackoff(t *testing.T) {
	for n, want := range map[int]time.Duration{
		-1: 0, 0: 0, 1: 5 * time.Second, 2: 10 * time.Second, 3: 20 * time.Second, 4: 40 * time.Second,
		5: 80 * time.Second, 6: 160 * time.Second, 7: 5 * time.Minute, 8: 5 * time.Minute, 1000: 5 * time.Minute,
	} {
		if got := domain.WatchBackoff(n); got != want {
			t.Errorf("WatchBackoff(%d) = %v, want %v", n, got, want)
		}
	}
}

func TestNextWatchFailures(t *testing.T) {
	for _, c := range []struct {
		failures    int
		established bool
		lasted      time.Duration
		want        int
	}{
		{0, false, 0, 1},
		{3, false, time.Hour, 4}, // never established: the time spent in setup does not count
		{3, true, 29 * time.Second, 4},
		{3, true, domain.WatchStableAfter, 0},
		{0, true, time.Hour, 0},
	} {
		if got := domain.NextWatchFailures(c.failures, c.established, c.lasted); got != c.want {
			t.Errorf("%+v: %d", c, got)
		}
	}
}

func TestWatchable(t *testing.T) {
	s := make1(t)
	if domain.Watchable(s) {
		t.Fatal("unknown capability")
	}
	s.ApplySync(domain.SyncSuccess(nil, t1, "2026-07-28").WithListChanged(true))
	if !domain.Watchable(s) {
		t.Fatal("active and announced")
	}
	s.SetStatus(domain.StatusDisabled, t1)
	if domain.Watchable(s) {
		t.Fatal("disabled")
	}
}

// The key changes with whatever may change the stream: an edit, a status change, another sync
// owner, the capability; not a sync that changed only last_sync_at.
func TestWatchKeyOf(t *testing.T) {
	s := make1(t)
	s.ApplySync(domain.SyncSuccess(nil, t1, "2026-07-28").WithListChanged(true))
	k := domain.WatchKeyOf(s)
	if domain.WatchKeyOf(s) != k {
		t.Fatal("stable")
	}
	synced := make1(t)
	synced.ApplySync(domain.SyncSuccess(nil, t1, "2026-07-28").WithListChanged(true))
	synced.ApplySync(domain.SyncSuccess(nil, t1.Add(time.Hour), "2026-07-28").WithListChanged(true))
	if domain.WatchKeyOf(synced) != k {
		t.Fatal("a later sync that changed nothing else keeps it")
	}
	owned := make1(t)
	owned.ApplySync(domain.SyncSuccess(nil, t1, "2026-07-28").WithListChanged(true))
	owner := "admin-2"
	owned.ApplySync(domain.SyncSuccess(&owner, t1.Add(time.Hour), "2026-07-28").WithListChanged(true))
	if domain.WatchKeyOf(owned) == k || domain.WatchKeyOf(owned).SyncOwner != owner {
		t.Fatal("another sync owner changes it")
	}
	edited := make1(t)
	edited.ApplySync(domain.SyncSuccess(nil, t1, "2026-07-28").WithListChanged(true))
	if _, err := edited.Update(domain.Changes{Name: domain.Some("Other")}, t1.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if domain.WatchKeyOf(edited) == k {
		t.Fatal("an edit changes it")
	}
	disabled := make1(t)
	disabled.ApplySync(domain.SyncSuccess(nil, t1, "2026-07-28").WithListChanged(true))
	disabled.SetStatus(domain.StatusDisabled, t0)
	if domain.WatchKeyOf(disabled) == k {
		t.Fatal("the status changes it")
	}
}
