//go:build integration

package infra

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

// disableFixture is two people with a session, a login link and a live token each; the first also
// has a token revoked earlier.
type disableFixture struct {
	pool             *pgxpool.Pool
	a                Adapters
	u, o             domain.User
	live, old, other *app.TokenRecord
}

func newDisableFixture(t *testing.T) disableFixture {
	t.Helper()
	ctx := context.Background()
	pool, a := setup(t)
	f := disableFixture{pool: pool, a: a, u: newUser(t, a, "dis-user"), o: newUser(t, a, "dis-other")}
	h := func(c string) string { return strings.Repeat(c, 64) }
	for i, id := range []string{f.u.ID, f.o.ID} {
		c := string(rune('1' + i))
		if err := a.Sessions.Insert(ctx, app.SessionRecord{IDHash: h(c), UserID: id, CreatedAt: t0, LastSeenAt: t0, ExpiresAt: t0.Add(time.Hour)}, nil); err != nil {
			t.Fatal(err)
		}
		if err := a.LoginLinks.Issue(ctx, app.LoginLinkRecord{CodeHash: h(c), UserID: id, CreatedAt: t0, ExpiresAt: t0.Add(time.Hour)}, nil); err != nil {
			t.Fatal(err)
		}
	}
	f.live = must(a.Tokens.Insert(ctx, app.NewToken{UserID: f.u.ID, Name: "live", Prefix: "sk_a", Hash: h("a"), CreatedAt: t0, ExpiresAt: t0.Add(90 * 24 * time.Hour)}, nil))
	f.old = must(a.Tokens.Insert(ctx, app.NewToken{UserID: f.u.ID, Name: "old", Prefix: "sk_b", Hash: h("b"), CreatedAt: t0, ExpiresAt: t0.Add(90 * 24 * time.Hour)}, nil))
	if err := a.Tokens.Revoke(ctx, f.old.ID, t0.Add(time.Minute), nil); err != nil {
		t.Fatal(err)
	}
	f.other = must(a.Tokens.Insert(ctx, app.NewToken{UserID: f.o.ID, Name: "other", Prefix: "sk_c", Hash: h("c"), CreatedAt: t0, ExpiresAt: t0.Add(90 * 24 * time.Hour)}, nil))
	return f
}

// dbNow is the database's clock now.
func (f disableFixture) dbNow(t *testing.T) time.Time {
	t.Helper()
	var now time.Time
	if err := f.pool.QueryRow(context.Background(), `select clock_timestamp()`).Scan(&now); err != nil {
		t.Fatal(err)
	}
	return now
}

func (f disableFixture) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// state is what disabling userID changes: the flag, sessions, links and live tokens.
func (f disableFixture) state(t *testing.T, userID string) (disabled bool, sessions, links, liveTokens int) {
	t.Helper()
	u := must(f.a.Users.FindByID(context.Background(), userID))
	return u.Disabled,
		f.count(t, `select count(*) from identity.sessions where user_id = $1`, userID),
		f.count(t, `select count(*) from identity.login_links where user_id = $1`, userID),
		f.count(t, `select count(*) from identity.tokens where user_id = $1 and revoked_at is null`, userID)
}

type outboxEvent struct {
	Type    string
	Payload map[string]any
}

func (f disableFixture) events(t *testing.T) []outboxEvent {
	t.Helper()
	rows, err := f.pool.Query(context.Background(), `select type, payload from platform.outbox order by id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []outboxEvent
	for rows.Next() {
		var e outboxEvent
		if err := rows.Scan(&e.Type, &e.Payload); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDisablingWritesTheEventInTheSameTransaction(t *testing.T) {
	ctx := context.Background()
	f := newDisableFixture(t)
	at := t0.Add(2 * time.Hour)
	const admin = "11111111-2222-4333-8444-555555555555"

	before := f.dbNow(t)
	found, err := f.a.Users.DisableTx(ctx, f.u.ID, admin, at, nil)
	if err != nil || !found {
		t.Fatalf("DisableTx = %v, %v", found, err)
	}
	after := f.dbNow(t)
	if d, s, l, tk := f.state(t, f.u.ID); !d || s != 0 || l != 0 || tk != 0 {
		t.Fatalf("person: disabled %v, sessions %d, links %d, live tokens %d", d, s, l, tk)
	}
	live := must(f.a.Tokens.FindByID(ctx, f.live.ID))
	old := must(f.a.Tokens.FindByID(ctx, f.old.ID))
	if live.RevokedAt == nil || !live.RevokedAt.Equal(us(at)) || !old.RevokedAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("revoked at: live %v, old %v", live.RevokedAt, old.RevokedAt)
	}
	if d, s, l, tk := f.state(t, f.o.ID); d || s != 1 || l != 1 || tk != 1 {
		t.Fatalf("the other person changed: disabled %v, sessions %d, links %d, live tokens %d", d, s, l, tk)
	}
	ev := f.events(t)
	if len(ev) != 1 || ev[0].Type != "identity.user_disabled" {
		t.Fatalf("outbox = %+v", ev)
	}
	// The event's at is the database's clock (connections.created_at is written with it), not the
	// process clock handed in (which dates the token revocations).
	evAt, err := time.Parse(time.RFC3339Nano, fmt.Sprint(ev[0].Payload["at"]))
	if err != nil || evAt.Before(before) || evAt.After(after) {
		t.Fatalf("event at %v (%v), want the database's now() between %v and %v", ev[0].Payload["at"], err, before, after)
	}
	want := map[string]any{"userId": f.u.ID, "by": admin, "at": evAt.UTC().Format(time.RFC3339Nano)}
	if !reflect.DeepEqual(ev[0].Payload, want) {
		t.Fatalf("payload = %v, want %v", ev[0].Payload, want)
	}

	// Nobody to disable: not found and nothing written (a malformed id never reaches the database).
	for _, id := range []string{noSuchID, "not-a-uuid"} {
		if found, err := f.a.Users.DisableTx(ctx, id, admin, at, nil); found || err != nil {
			t.Fatalf("DisableTx(%s) = %v, %v", id, found, err)
		}
	}
	if n := len(f.events(t)); n != 1 {
		t.Fatalf("events after unknown people: %d", n)
	}
}

// TestDisableTxRollsBackOnFailure: the event is part of the change. When the outbox cannot take it
// (the table is moved away inside this test database), the flag, sessions, links and tokens are
// all left as they were and no event exists. The admin id is only carried in the event: one that
// is not a uuid is no obstacle.
func TestDisableTxRollsBackOnFailure(t *testing.T) {
	ctx := context.Background()
	f := newDisableFixture(t)
	at := t0.Add(2 * time.Hour)

	if _, err := f.pool.Exec(ctx, `alter table platform.outbox rename to outbox_moved_away`); err != nil {
		t.Fatal(err)
	}
	found, err := f.a.Users.DisableTx(ctx, f.u.ID, "admin", at, nil)
	if err == nil || !strings.Contains(err.Error(), "outbox") {
		t.Fatalf("DisableTx with no outbox = %v, %v; want the outbox error", found, err)
	}
	if d, s, l, tk := f.state(t, f.u.ID); d || s != 1 || l != 1 || tk != 1 {
		t.Fatalf("not rolled back: disabled %v, sessions %d, links %d, live tokens %d", d, s, l, tk)
	}
	if _, err := f.pool.Exec(ctx, `alter table platform.outbox_moved_away rename to outbox`); err != nil {
		t.Fatal(err)
	}
	if n := len(f.events(t)); n != 0 {
		t.Fatalf("events after the failure: %d", n)
	}

	// The same call with the outbox in place goes through, the non-uuid admin in the event.
	if found, err := f.a.Users.DisableTx(ctx, f.u.ID, "admin", at, nil); err != nil || !found {
		t.Fatalf("DisableTx = %v, %v", found, err)
	}
	if ev := f.events(t); len(ev) != 1 || ev[0].Payload["by"] != "admin" {
		t.Fatalf("outbox = %+v", ev)
	}
}
