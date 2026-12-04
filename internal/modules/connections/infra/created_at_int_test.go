//go:build integration

package infra

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/connections/domain"
)

func servers(cs []*domain.Connection) []string {
	out := []string{}
	for _, c := range cs {
		out = append(out, c.Server())
	}
	return out
}

// created_at is the connect time: written by a connect, kept by refreshes, expiry and re-seals
// (WithLock writes the aggregate back), replaced by a reconnect.
func TestCreatedAtIsWrittenOnConnectAndKeptByLaterWrites(t *testing.T) {
	_, s := setup(t)
	ctx := ctxT(t)
	connected := time.Date(2026, 11, 22, 10, 0, 0, 123456789, time.UTC)
	save(t, s, oauthConn(userA, "gitea", connected))
	got, _ := s.Connections.Get(ctx, userA, "gitea")
	if !got.CreatedAt().Equal(connected.Truncate(time.Microsecond)) || got.CreatedAt().Location() != time.UTC {
		t.Fatalf("created at %v", got.CreatedAt())
	}
	// A refresh, then an expiry, each written under the lock.
	later := connected.Add(time.Hour)
	err := s.Connections.WithLock(ctx, userA, "gitea", func(_ context.Context, cur *domain.Connection) (*domain.Connection, error) {
		cur.Refreshed(domain.SealedTokens{Access: domain.NewSealed([]byte("a2"))}, later)
		cur.Expire(later.Add(time.Minute))
		if err := cur.ReplaceSealed(domain.NewSealed([]byte("a3")), cur.RefreshToken()); err != nil {
			return nil, err
		}
		return cur, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got, _ = s.Connections.Get(ctx, userA, "gitea")
	if !got.CreatedAt().Equal(connected.Truncate(time.Microsecond)) || !got.UpdatedAt().Equal(later.Add(time.Minute).Truncate(time.Millisecond)) {
		t.Fatalf("after later writes: created %v, updated %v", got.CreatedAt(), got.UpdatedAt())
	}
	// A reconnect is a new connection.
	save(t, s, oauthConn(userA, "gitea", later))
	got, _ = s.Connections.Get(ctx, userA, "gitea")
	if !got.CreatedAt().Equal(later.Truncate(time.Microsecond)) {
		t.Fatalf("after a reconnect: created %v", got.CreatedAt())
	}
}

// A row written without created_at (the 2.1.0 server after a rollback, or any insert that names
// the reference's columns only) gets the time of the insert.
func TestARowWithoutCreatedAtGetsTheInsertTime(t *testing.T) {
	pool, s := setup(t)
	ctx := ctxT(t)
	before := time.Now().Add(-time.Minute)
	if _, err := pool.Exec(ctx, `insert into connections.connections (user_id, server, kind, access, refresh, expires_at, status, issued_for, revoke_url, updated_at)
	  values ($1, 'yt', 'pat', 'a', null, null, 'ready', $2, null, '2026-01-01 00:00:00+00')`, userA, fpOAuth); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Connections.Get(ctx, userA, "yt")
	if got.CreatedAt().Before(before) || got.CreatedAt().After(time.Now().Add(time.Minute)) {
		t.Fatalf("created at %v", got.CreatedAt())
	}
}

func TestDeleteCreatedUpTo(t *testing.T) {
	_, s := setup(t)
	ctx := ctxT(t)
	at := t0.Add(time.Hour)
	save(t, s, oauthConn(userA, "gitea", t0))
	save(t, s, domain.ConnectPAT(domain.PATConnect{UserID: userA, Server: "yt", Token: domain.NewSealed([]byte("p")), IssuedFor: fpOAuth, Now: at}))
	save(t, s, oauthConn(userA, "later", at.Add(time.Microsecond)))
	save(t, s, oauthConn(userB, "gitea", t0))

	removed, err := s.Connections.DeleteCreatedUpTo(ctx, userA, at)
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
	again, err := s.Connections.DeleteCreatedUpTo(ctx, userA, at)
	if err != nil || again == nil || len(again) != 0 {
		t.Fatalf("again %v, %v", again, err)
	}
}
