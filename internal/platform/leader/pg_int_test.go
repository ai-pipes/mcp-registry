//go:build integration

package leader

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

const testTTL = 2 * time.Second

func acquire(t *testing.T, s *PgStore, holder string) bool {
	t.Helper()
	held, err := s.Acquire(context.Background(), "leader", holder, testTTL)
	if err != nil {
		t.Fatal(err)
	}
	return held
}

func leaseRow(t *testing.T, pool *pgxpool.Pool) (holder string, started, expires time.Time) {
	t.Helper()
	err := pool.QueryRow(context.Background(),
		`select holder, holder_started_at, expires_at from platform.leases where name = 'leader'`).Scan(&holder, &started, &expires)
	if err != nil {
		t.Fatal(err)
	}
	return holder, started, expires
}

func TestOnlyOneHolderAcquires(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	s := NewPgStore(pool)
	if !acquire(t, s, "a") {
		t.Fatal("A did not take a free lease")
	}
	if acquire(t, s, "b") {
		t.Fatal("B took a lease A holds")
	}
	holder, started, expires := leaseRow(t, pool)
	if holder != "a" || expires.Sub(started) != testTTL {
		t.Fatalf("row %s %v %v", holder, started, expires)
	}
}

func TestTheHolderRenews(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	s := NewPgStore(pool)
	acquire(t, s, "a")
	_, started, expires := leaseRow(t, pool)
	time.Sleep(50 * time.Millisecond)
	if !acquire(t, s, "a") {
		t.Fatal("A could not renew its own lease")
	}
	_, started2, expires2 := leaseRow(t, pool)
	if !expires2.After(expires) {
		t.Fatalf("expires_at not moved: %v then %v", expires, expires2)
	}
	if !started2.Equal(started) {
		t.Fatalf("a renewal changed holder_started_at: %v then %v", started, started2)
	}
}

func TestAnExpiredLeaseIsTaken(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	s := NewPgStore(pool)
	acquire(t, s, "a")
	_, startedA, _ := leaseRow(t, pool)
	time.Sleep(testTTL + 500*time.Millisecond)
	if !acquire(t, s, "b") {
		t.Fatal("B could not take an expired lease")
	}
	if acquire(t, s, "a") {
		t.Fatal("A took the lease back from B")
	}
	holder, startedB, _ := leaseRow(t, pool)
	if holder != "b" || !startedB.After(startedA) {
		t.Fatalf("row %s, started %v (A's %v)", holder, startedB, startedA)
	}
}

func TestReleaseFreesAtOnce(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	s := NewPgStore(pool)
	acquire(t, s, "a")
	if err := s.Release(context.Background(), "leader", "b"); err != nil {
		t.Fatal(err)
	}
	if acquire(t, s, "b") {
		t.Fatal("a release by another holder freed A's lease")
	}
	if err := s.Release(context.Background(), "leader", "a"); err != nil {
		t.Fatal(err)
	}
	if !acquire(t, s, "b") {
		t.Fatal("B could not take a released lease")
	}
}

func TestAFailingDatabaseIsAnError(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	s := NewPgStore(pool)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Acquire(ctx, "leader", "a", testTTL); err == nil {
		t.Fatal("Acquire on a cancelled context reported no error")
	}
	if err := s.Release(ctx, "leader", "a"); err == nil {
		t.Fatal("Release on a cancelled context reported no error")
	}
}

// Two electors on one database: exactly one leads, and the other takes over once the leader
// releases.
func TestTwoElectorsOneLeader(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	a := New(NewPgStore(pool), NewHolder(), Options{Name: "leader"})
	b := New(NewPgStore(pool), NewHolder(), Options{Name: "leader"})
	if !a.TryFirst(context.Background()) {
		t.Fatal("A did not lead on a free lease")
	}
	if b.TryFirst(context.Background()) {
		t.Fatal("B led while A holds the lease")
	}
	a.Release(context.Background())
	if !b.TryFirst(context.Background()) {
		t.Fatal("B did not lead after A released")
	}
}
