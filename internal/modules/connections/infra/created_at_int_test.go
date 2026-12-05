//go:build integration

package infra

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

func servers(cs []*domain.Connection) []string {
	out := []string{}
	for _, c := range cs {
		out = append(out, c.Server())
	}
	return out
}

// dbNow is the database's clock now.
func dbNow(t *testing.T, pool *pgxpool.Pool) time.Time {
	t.Helper()
	var now time.Time
	if err := pool.QueryRow(context.Background(), `select clock_timestamp()`).Scan(&now); err != nil {
		t.Fatal(err)
	}
	return now
}

// createdAt is c as stored with the creation time at (a row the store read back).
func createdAt(c *domain.Connection, at time.Time) *domain.Connection {
	s := c.Snapshot()
	s.CreatedAt = at
	return domain.Restore(s)
}

// created_at is the connect time on the DATABASE's clock (the clock identity dates a disabling
// with), whatever the process clock says: written by a connect, kept by refreshes, expiry and
// re-seals (WithLock writes the aggregate back), replaced by a reconnect.
func TestCreatedAtIsTheDatabaseClockOnConnectAndKeptByLaterWrites(t *testing.T) {
	pool, s := setup(t)
	ctx := ctxT(t)
	skewed := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC) // a process clock years ahead
	before := dbNow(t, pool)
	save(t, s, oauthConn(userA, "gitea", skewed))
	after := dbNow(t, pool)
	got, _ := s.Connections.Get(ctx, userA, "gitea")
	created := got.CreatedAt()
	if created.Before(before) || created.After(after) || created.Location() != time.UTC {
		t.Fatalf("created at %v, want the database's now() between %v and %v", created, before, after)
	}
	// A refresh, then an expiry, each written under the lock.
	later := skewed.Add(time.Hour)
	err := s.Connections.WithLock(ctx, userA, "gitea", func(_ context.Context, cur *domain.Connection) (*domain.Connection, []kernel.AuditEntry, error) {
		cur.Refreshed(domain.SealedTokens{Access: domain.NewSealed([]byte("a2"))}, later)
		cur.Expire(later.Add(time.Minute))
		if err := cur.ReplaceSealed(domain.NewSealed([]byte("a3")), cur.RefreshToken()); err != nil {
			return nil, nil, err
		}
		return cur, nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got, _ = s.Connections.Get(ctx, userA, "gitea")
	if !got.CreatedAt().Equal(created) || !got.UpdatedAt().Equal(later.Add(time.Minute).Truncate(time.Millisecond)) {
		t.Fatalf("after later writes: created %v, updated %v", got.CreatedAt(), got.UpdatedAt())
	}
	// A reconnect is a new connection: a new database time.
	save(t, s, oauthConn(userA, "gitea", skewed))
	got, _ = s.Connections.Get(ctx, userA, "gitea")
	if !got.CreatedAt().After(created) || got.CreatedAt().Before(after) {
		t.Fatalf("after a reconnect: created %v (first %v)", got.CreatedAt(), created)
	}
}

// A row written without created_at (the 2.1.0 server after a rollback, or any insert that names
// the reference's columns only) gets the time of the insert.
func TestARowWithoutCreatedAtGetsTheInsertTime(t *testing.T) {
	pool, s := setup(t)
	ctx := ctxT(t)
	before := dbNow(t, pool)
	if _, err := pool.Exec(ctx, `insert into connections.connections (user_id, server, kind, access, refresh, expires_at, status, issued_for, revoke_url, updated_at)
	  values ($1, 'yt', 'pat', 'a', null, null, 'ready', $2, null, '2026-01-01 00:00:00+00')`, userA, fpOAuth); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Connections.Get(ctx, userA, "yt")
	if got.CreatedAt().Before(before) || got.CreatedAt().After(dbNow(t, pool)) {
		t.Fatalf("created at %v", got.CreatedAt())
	}
}

func TestDeleteCreatedUpTo(t *testing.T) {
	_, s := setup(t)
	ctx := ctxT(t)
	at := t0.Add(time.Hour)
	save(t, s, createdAt(oauthConn(userA, "gitea", t0), t0))
	save(t, s, createdAt(domain.ConnectPAT(domain.PATConnect{UserID: userA, Server: "yt", Token: domain.NewSealed([]byte("p")), IssuedFor: fpOAuth, Now: at}), at))
	save(t, s, createdAt(oauthConn(userA, "later", at), at.Add(time.Microsecond)))
	save(t, s, createdAt(oauthConn(userB, "gitea", t0), t0))

	removed, err := s.Connections.DeleteCreatedUpTo(ctx, userA, at, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := servers(removed); !slices.Equal(got, []string{"gitea", "yt"}) {
		t.Fatalf("removed %v", got)
	}
	r := removed[0].Snapshot()
	if r.Kind != domain.KindOAuth || string(r.Refresh.Bytes()) != "sealed-refresh" || r.RevokeURL == nil || !r.CreatedAt.Equal(t0) {
		t.Fatalf("removed row %+v", r)
	}
	left, _ := s.Connections.ListKeys(ctx)
	if len(left) != 2 || left[0].UserID != userA || left[0].Server != "later" || left[1].UserID != userB {
		t.Fatalf("left %v", left)
	}
	// Again: nothing (an empty list, not nil).
	again, err := s.Connections.DeleteCreatedUpTo(ctx, userA, at, nil)
	if err != nil || again == nil || len(again) != 0 {
		t.Fatalf("again %v, %v", again, err)
	}
}

// writeNew writes c under the lock, as a connect does, and returns it (it has learned the stored
// creation time).
func writeNew(t *testing.T, s Stores, c *domain.Connection) *domain.Connection {
	t.Helper()
	if err := s.Connections.WithLock(ctxT(t), c.UserID(), c.Server(), func(context.Context, *domain.Connection) (*domain.Connection, []kernel.AuditEntry, error) {
		return c, nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	return c
}

// The written connection learns the creation time the database gave it; a re-seal keeps that time,
// so the connect's delete by it still hits the re-sealed row; another time misses.
func TestAWriteReportsItsCreationTimeAndAReSealKeepsIt(t *testing.T) {
	_, s := setup(t)
	ctx := ctxT(t)
	c := writeNew(t, s, oauthConn(userA, "gitea", t0))
	stored, _ := s.Connections.Get(ctx, userA, "gitea")
	if c.CreatedAt().IsZero() || !c.CreatedAt().Equal(stored.CreatedAt()) {
		t.Fatalf("learned %v, stored %v", c.CreatedAt(), stored.CreatedAt())
	}
	err := s.Connections.WithLock(ctx, userA, "gitea", func(_ context.Context, cur *domain.Connection) (*domain.Connection, []kernel.AuditEntry, error) {
		if err := cur.ReplaceSealed(domain.NewSealed([]byte("resealed-access")), domain.NewSealed([]byte("resealed-refresh"))); err != nil {
			return nil, nil, err
		}
		return cur, nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Connections.DeleteIfCreatedAt(ctx, userA, "gitea", c.CreatedAt().Add(time.Microsecond), nil); got != nil || err != nil {
		t.Fatalf("another time: %v, %v", got, err)
	}
	got, err := s.Connections.DeleteIfCreatedAt(ctx, userA, "gitea", c.CreatedAt(), nil)
	if err != nil || got == nil || string(got.AccessToken().Bytes()) != "resealed-access" {
		t.Fatalf("the re-sealed row: %v, %v", got, err)
	}
	if left, _ := s.Connections.ListKeys(ctx); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}

// A reconnect is a new connection with a new creation time: the first connect's delete by its own
// time misses the reconnect's row.
func TestAReconnectGetsADifferentCreationTime(t *testing.T) {
	_, s := setup(t)
	ctx := ctxT(t)
	first := writeNew(t, s, oauthConn(userA, "gitea", t0))
	second := writeNew(t, s, oauthConn(userA, "gitea", t0))
	if second.CreatedAt().Equal(first.CreatedAt()) {
		t.Fatalf("reconnect kept the creation time %v", first.CreatedAt())
	}
	if got, err := s.Connections.DeleteIfCreatedAt(ctx, userA, "gitea", first.CreatedAt(), nil); got != nil || err != nil {
		t.Fatalf("the first connect's delete hit the reconnect: %v, %v", got, err)
	}
	if left, _ := s.Connections.ListKeys(ctx); len(left) != 1 {
		t.Fatalf("left %v", left)
	}
}

// DeleteForUser removes every row of the person, whatever its creation time.
func TestDeleteForUser(t *testing.T) {
	_, s := setup(t)
	ctx := ctxT(t)
	save(t, s, createdAt(oauthConn(userA, "later", t0), t0.Add(24*time.Hour)))
	save(t, s, oauthConn(userA, "gitea", t0))
	save(t, s, oauthConn(userB, "gitea", t0))
	removed, err := s.Connections.DeleteForUser(ctx, userA, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := servers(removed); !slices.Equal(got, []string{"gitea", "later"}) {
		t.Fatalf("removed %v", got)
	}
	left, _ := s.Connections.ListKeys(ctx)
	if len(left) != 1 || left[0].UserID != userB {
		t.Fatalf("left %v", left)
	}
	again, err := s.Connections.DeleteForUser(ctx, userA, nil)
	if err != nil || again == nil || len(again) != 0 {
		t.Fatalf("again %v, %v", again, err)
	}
}
