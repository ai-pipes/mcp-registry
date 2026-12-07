//go:build integration

package infra

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

var t0 = time.Date(2026, 3, 4, 5, 6, 7, 123456000, time.UTC)

func setup(t *testing.T) (*pgxpool.Pool, Adapters) {
	t.Helper()
	pool := pgtest.StartMigrated(t)
	return pool, NewPg(pool, kernel.FixedClock{T: t0})
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func newUser(t *testing.T, a Adapters, sub string) domain.User {
	t.Helper()
	email := sub + "@example.com"
	u, err := a.Users.UpsertFromLogin(context.Background(), app.UpsertLogin{
		Claims: domain.OIDCClaims{Sub: sub, Name: "N " + sub, Email: &email, Groups: []string{"g1", "g2"}},
		Role:   domain.RoleMember, At: t0,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return u.User
}

const noSuchID = "00000000-0000-4000-8000-000000000000"

func TestUsers(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)

	u := newUser(t, a, "sub-1")
	if len(u.ID) != 36 || u.ID != strings.ToLower(u.ID) {
		t.Fatalf("id = %q", u.ID)
	}
	if u.OIDCSub != "sub-1" || u.Name != "N sub-1" || u.Email == nil || *u.Email != "sub-1@example.com" ||
		u.Role != domain.RoleMember || u.Disabled || !u.CreatedAt.Equal(t0) ||
		u.LastLoginAt == nil || !u.LastLoginAt.Equal(t0) || len(u.Groups) != 2 {
		t.Fatalf("user = %+v", u)
	}
	if u.CreatedAt.Location() != time.UTC {
		t.Fatal("times must be UTC")
	}

	byID := must(a.Users.FindByID(ctx, u.ID))
	bySub := must(a.Users.FindBySub(ctx, "sub-1"))
	if byID == nil || bySub == nil || byID.ID != u.ID || bySub.ID != u.ID {
		t.Fatalf("lookups: %+v %+v", byID, bySub)
	}
	if v := must(a.Users.FindByID(ctx, noSuchID)); v != nil {
		t.Fatal("unknown id must be nil")
	}
	if v := must(a.Users.FindBySub(ctx, "nope")); v != nil {
		t.Fatal("unknown sub must be nil")
	}

	// a malformed id is "not found" without a query: it works even on a closed pool
	pool2 := pgtest.StartMigrated(t)
	pool2.Close()
	closed := NewPg(pool2, kernel.SystemClock{})
	if v, err := closed.Users.FindByID(ctx, "not-a-uuid"); v != nil || err != nil {
		t.Fatalf("FindByID(bad) = %v, %v", v, err)
	}
	if ok, err := closed.Users.SetDisabled(ctx, "not-a-uuid", true, false, nil); ok || err != nil {
		t.Fatalf("SetDisabled(bad) = %v, %v", ok, err)
	}
	if err := closed.Users.TouchLastLogin(ctx, "../x", t0, false, nil); err != nil {
		t.Fatalf("TouchLastLogin(bad) = %v", err)
	}
	if v, err := closed.Tokens.FindByID(ctx, "zzz"); v != nil || err != nil {
		t.Fatalf("Tokens.FindByID(bad) = %v, %v", v, err)
	}
	// ... and a well-formed one does hit the database
	if _, err := closed.Users.FindByID(ctx, noSuchID); err == nil {
		t.Fatal("a well-formed id must reach the database")
	}

	// upsert refreshes everything but disabled; created_at stays
	if ok := must(a.Users.SetDisabled(ctx, u.ID, true, false, nil)); !ok {
		t.Fatal("SetDisabled existing = false")
	}
	later := t0.Add(time.Hour)
	upserted, err := a.Users.UpsertFromLogin(ctx, app.UpsertLogin{
		Claims: domain.OIDCClaims{Sub: "sub-1", Name: "Renamed", Email: nil, Groups: nil},
		Role:   domain.RoleAdmin, At: later,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if upserted.Inserted {
		t.Fatal("an upsert of a known sub reported an insert")
	}
	u2 := upserted.User
	if u2.ID != u.ID || u2.Name != "Renamed" || u2.Email != nil || u2.Groups == nil || len(u2.Groups) != 0 ||
		u2.Role != domain.RoleAdmin || !u2.Disabled || !u2.CreatedAt.Equal(t0) || !u2.LastLoginAt.Equal(later) {
		t.Fatalf("after upsert = %+v", u2)
	}
	if ok := must(a.Users.SetDisabled(ctx, u.ID, false, false, nil)); !ok {
		t.Fatal("re-enable")
	}
	if ok := must(a.Users.SetDisabled(ctx, noSuchID, true, false, nil)); ok {
		t.Fatal("SetDisabled unknown = true")
	}

	if err := a.Users.TouchLastLogin(ctx, u.ID, later.Add(time.Minute), false, nil); err != nil {
		t.Fatal(err)
	}
	got := must(a.Users.FindByID(ctx, u.ID))
	if !got.LastLoginAt.Equal(later.Add(time.Minute)) || got.Name != "Renamed" || got.Role != domain.RoleAdmin {
		t.Fatalf("touch changed more than last login: %+v", got)
	}

	// a suspension is set once (the first time stays) and lifted by either sign-in write
	if ok := must(a.Users.SuspendAccess(ctx, u.ID, later, nil)); !ok {
		t.Fatal("SuspendAccess = false for a person who was not suspended")
	}
	if ok := must(a.Users.SuspendAccess(ctx, u.ID, later.Add(time.Hour), nil)); ok {
		t.Fatal("SuspendAccess = true for a person already suspended")
	}
	if got := must(a.Users.FindByID(ctx, u.ID)); got.AccessSuspendedAt == nil || !got.AccessSuspendedAt.Equal(later) ||
		got.AccessSuspendedAt.Location() != time.UTC {
		t.Fatalf("accessSuspendedAt = %v, want the first time %v", got.AccessSuspendedAt, later)
	}
	if ok := must(a.Users.SuspendAccess(ctx, noSuchID, later, nil)); ok {
		t.Fatal("SuspendAccess unknown = true")
	}
	if ok, err := closed.Users.SuspendAccess(ctx, "not-a-uuid", later, nil); ok || err != nil {
		t.Fatalf("SuspendAccess(bad) = %v, %v", ok, err)
	}
	if _, err := closed.Users.SuspendAccess(ctx, noSuchID, later, nil); err == nil {
		t.Fatal("SuspendAccess on a closed pool must fail")
	}
	if _, err := a.Users.UpsertFromLogin(ctx, app.UpsertLogin{
		Claims: domain.OIDCClaims{Sub: "sub-1", Name: "Renamed", Groups: nil}, Role: domain.RoleAdmin, At: later,
	}, nil); err != nil {
		t.Fatal(err)
	}
	if got := must(a.Users.FindByID(ctx, u.ID)); got.AccessSuspendedAt != nil {
		t.Fatalf("UpsertFromLogin kept the suspension: %v", got.AccessSuspendedAt)
	}
	_ = must(a.Users.SuspendAccess(ctx, u.ID, later, nil))
	if err := a.Users.TouchLastLogin(ctx, u.ID, later.Add(2*time.Minute), false, nil); err != nil {
		t.Fatal(err)
	}
	if got := must(a.Users.FindByID(ctx, u.ID)); got.AccessSuspendedAt != nil || !got.LastLoginAt.Equal(later.Add(2*time.Minute)) {
		t.Fatalf("TouchLastLogin kept the suspension: %+v", got)
	}

	// list: creation time, then name
	b := newUserAt(t, a, "sub-b", "Bravo", t0.Add(time.Second))
	_ = newUserAt(t, a, "sub-a", "Alpha", t0.Add(time.Second))
	list := must(a.Users.List(ctx))
	var names []string
	for _, x := range list {
		names = append(names, x.Name)
	}
	if strings.Join(names, ",") != "Renamed,Alpha,Bravo" {
		t.Fatalf("order = %v", names)
	}
	_ = b
}

func TestServiceAccounts(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	owner := newUser(t, a, "owner")
	if owner.Kind != domain.KindPerson || owner.OwnerID != nil {
		t.Fatalf("person = %+v", owner)
	}
	at := t0.Add(time.Minute)
	svc, created, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{
		Sub: "svc-ci-bot", Name: "CI Bot", Groups: []string{"ops"}, OwnerID: &owner.ID, At: at,
	}, nil)
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	if svc.Kind != domain.KindService || svc.OwnerID == nil || *svc.OwnerID != owner.ID || svc.Role != domain.RoleMember ||
		svc.LastLoginAt != nil || svc.Email != nil || !svc.CreatedAt.Equal(at) || !reflect.DeepEqual(svc.Groups, []string{"ops"}) ||
		svc.Disabled || svc.AccessSuspendedAt != nil {
		t.Fatalf("service account = %+v", svc)
	}
	if got := must(a.Users.FindBySub(ctx, "svc-ci-bot")); got == nil || !reflect.DeepEqual(*got, svc) {
		t.Fatalf("read back = %+v, want %+v", got, svc)
	}
	// From the CLI: no owner.
	cli, created, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: "svc-deploy", Name: "deploy", Groups: []string{}, At: at}, nil)
	if err != nil || !created || cli.OwnerID != nil || cli.Groups == nil {
		t.Fatalf("cli = %+v, created %v, err %v", cli, created, err)
	}
	// A taken sub, by a service account or by a person: false, nothing written.
	for _, sub := range []string{"svc-ci-bot", "owner"} {
		_, created, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: sub, Name: "Other", At: at}, nil)
		if err != nil || created {
			t.Fatalf("%s: created = %v, err = %v", sub, created, err)
		}
	}
	if got := must(a.Users.FindBySub(ctx, "owner")); got.Kind != domain.KindPerson || got.Name != owner.Name {
		t.Fatalf("the person changed: %+v", got)
	}
	// A login upsert never turns a service account into a person.
	_, err = a.Users.UpsertFromLogin(ctx, app.UpsertLogin{
		Claims: domain.OIDCClaims{Sub: "svc-ci-bot", Name: "Mallory", Groups: []string{"admins"}}, Role: domain.RoleAdmin, At: at,
	}, nil)
	if e, ok := domain.AsError(err); !ok || e.Code != domain.CodeServiceAccount {
		t.Fatalf("upsert of a service account sub: %v", err)
	}
	if got := must(a.Users.FindBySub(ctx, "svc-ci-bot")); !reflect.DeepEqual(*got, svc) {
		t.Fatalf("the upsert changed the service account: %+v", got)
	}
	// SetGroups writes a service account's groups only; a person and an unknown id are not found.
	if found, err := a.Users.SetGroups(ctx, svc.ID, []string{"dev", "qa"}, nil); err != nil || !found {
		t.Fatalf("SetGroups: found %v, err %v", found, err)
	}
	if got := must(a.Users.FindByID(ctx, svc.ID)); !reflect.DeepEqual(got.Groups, []string{"dev", "qa"}) {
		t.Fatalf("groups = %v", got.Groups)
	}
	if found, err := a.Users.SetGroups(ctx, svc.ID, []string{}, nil); err != nil || !found {
		t.Fatalf("SetGroups to none: found %v, err %v", found, err)
	}
	if got := must(a.Users.FindByID(ctx, svc.ID)); got.Groups == nil || len(got.Groups) != 0 {
		t.Fatalf("groups = %#v", got.Groups)
	}
	ownerGroups := must(a.Users.FindByID(ctx, owner.ID)).Groups
	for _, id := range []string{owner.ID, "00000000-0000-4000-8000-999999999999", "not-a-uuid"} {
		if found, err := a.Users.SetGroups(ctx, id, []string{"x"}, nil); err != nil || found {
			t.Fatalf("SetGroups(%s): found %v, err %v", id, found, err)
		}
	}
	if got := must(a.Users.FindByID(ctx, owner.ID)); !reflect.DeepEqual(got.Groups, ownerGroups) {
		t.Fatalf("a person's groups changed: %v", got.Groups)
	}
	svc.Groups = []string{}
	// The kind is checked by the database; the owner is cleared when that row goes.
	if _, err := pool.Exec(ctx, `update identity.users set kind = 'robot' where id = $1`, svc.ID); err == nil {
		t.Fatal("kind 'robot' was accepted")
	}
	if _, err := pool.Exec(ctx, `delete from identity.users where id = $1`, owner.ID); err != nil {
		t.Fatal(err)
	}
	if got := must(a.Users.FindByID(ctx, svc.ID)); got.OwnerID != nil {
		t.Fatalf("owner_id after the owner was deleted = %v", *got.OwnerID)
	}
	if list := must(a.Users.List(ctx)); len(list) != 2 || list[0].Kind != domain.KindService {
		t.Fatalf("list = %+v", list)
	}
	pool.Close()
	if _, _, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: "svc-x", Name: "x", At: at}, nil); err == nil {
		t.Fatal("CreateServiceAccount on a closed pool must fail")
	}
	if _, err := a.Users.SetGroups(ctx, svc.ID, nil, nil); err == nil {
		t.Fatal("SetGroups on a closed pool must fail")
	}
}

func newUserAt(t *testing.T, a Adapters, sub, name string, at time.Time) domain.User {
	t.Helper()
	u, err := a.Users.UpsertFromLogin(context.Background(), app.UpsertLogin{
		Claims: domain.OIDCClaims{Sub: sub, Name: name, Groups: []string{}}, Role: domain.RoleMember, At: at,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return u.User
}

func TestTokens(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)
	u := newUser(t, a, "tok-user")
	other := newUser(t, a, "tok-other")
	h := func(c string) string { return strings.Repeat(c, 64) }

	t1 := must(a.Tokens.Insert(ctx, app.NewToken{UserID: u.ID, Name: "one", Prefix: "sk_abcdefg", Hash: h("a"), CreatedAt: t0, ExpiresAt: t0.Add(90 * 24 * time.Hour)}, nil))
	t2 := must(a.Tokens.Insert(ctx, app.NewToken{UserID: u.ID, Name: "two", Prefix: "sk_hijklmn", Hash: h("b"), CreatedAt: t0.Add(time.Second), ExpiresAt: t0.Add(90 * 24 * time.Hour)}, nil))
	t3 := must(a.Tokens.Insert(ctx, app.NewToken{UserID: other.ID, Name: "three", Prefix: "sk_x", Hash: h("c"), CreatedAt: t0, ExpiresAt: t0.Add(90 * 24 * time.Hour)}, nil))
	if t1.ID == "" || t1.UserID != u.ID || t1.Name != "one" || t1.Hash != h("a") || !t1.CreatedAt.Equal(t0) ||
		t1.LastUsedAt != nil || t1.RevokedAt != nil {
		t.Fatalf("inserted = %+v", t1)
	}
	if _, err := a.Tokens.Insert(ctx, app.NewToken{UserID: u.ID, Name: "dup", Prefix: "p", Hash: h("a"), CreatedAt: t0, ExpiresAt: t0.Add(90 * 24 * time.Hour)}, nil); err == nil {
		t.Fatal("duplicate hash must fail")
	}

	if g := must(a.Tokens.FindByHash(ctx, h("b"))); g == nil || g.ID != t2.ID || len(g.Hash) != 64 {
		t.Fatalf("FindByHash = %+v", g)
	}
	if g := must(a.Tokens.FindByHash(ctx, h("z"))); g != nil {
		t.Fatal("unknown hash")
	}
	if g := must(a.Tokens.FindByID(ctx, t1.ID)); g == nil || g.Name != "one" {
		t.Fatalf("FindByID = %+v", g)
	}
	if g := must(a.Tokens.FindByID(ctx, noSuchID)); g != nil {
		t.Fatal("unknown id")
	}

	list := must(a.Tokens.ListByUser(ctx, u.ID))
	if len(list) != 2 || list[0].ID != t2.ID || list[1].ID != t1.ID {
		t.Fatalf("list newest first: %+v", list)
	}
	if l := must(a.Tokens.ListByUser(ctx, noSuchID)); l == nil || len(l) != 0 {
		t.Fatalf("empty list = %#v", l)
	}

	if err := a.Tokens.Touch(ctx, t1.ID, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if g := must(a.Tokens.FindByID(ctx, t1.ID)); g.LastUsedAt == nil || !g.LastUsedAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("touch: %+v", g)
	}

	// revoke sets once; a second revoke keeps the first time
	if err := a.Tokens.Revoke(ctx, t1.ID, t0.Add(time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	if err := a.Tokens.Revoke(ctx, t1.ID, t0.Add(2*time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	if g := must(a.Tokens.FindByID(ctx, t1.ID)); g.RevokedAt == nil || !g.RevokedAt.Equal(t0.Add(time.Hour)) {
		t.Fatalf("revoke: %+v", g)
	}
	// revoke-all keeps earlier revocations and does not touch other people
	if err := a.Tokens.RevokeAllByUser(ctx, u.ID, t0.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if g := must(a.Tokens.FindByID(ctx, t1.ID)); !g.RevokedAt.Equal(t0.Add(time.Hour)) {
		t.Fatalf("earlier revocation overwritten: %+v", g)
	}
	if g := must(a.Tokens.FindByID(ctx, t2.ID)); g.RevokedAt == nil || !g.RevokedAt.Equal(t0.Add(3*time.Hour)) {
		t.Fatalf("t2: %+v", g)
	}
	if g := must(a.Tokens.FindByID(ctx, t3.ID)); g.RevokedAt != nil {
		t.Fatalf("other person's token revoked: %+v", g)
	}
}

func TestTokenRepositoryRoundTripsExpiry(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	u := newUser(t, a, "exp-user")
	// A local time with nanoseconds: stored in UTC, cut to microseconds.
	at := time.Date(2026, 3, 4, 5, 6, 7, 123456789, time.FixedZone("x", 3*3600))
	want := at.UTC().Truncate(time.Microsecond)
	ins := must(a.Tokens.Insert(ctx, app.NewToken{UserID: u.ID, Name: "e", Prefix: "sk_e", Hash: strings.Repeat("e", 64), CreatedAt: t0, ExpiresAt: at}, nil))
	if !ins.ExpiresAt.Equal(want) || ins.ExpiresAt.Location() != time.UTC || ins.RevokedReason != nil {
		t.Fatalf("inserted = %+v", ins)
	}
	got := must(a.Tokens.FindByHash(ctx, strings.Repeat("e", 64)))
	if got == nil || !got.ExpiresAt.Equal(want) || got.ExpiresAt.Location() != time.UTC || got.RevokedReason != nil {
		t.Fatalf("FindByHash = %+v", got)
	}
	if _, err := pool.Exec(ctx, `update identity.tokens set revoked_reason = 'upgrade', revoked_at = now() where id = $1`, ins.ID); err != nil {
		t.Fatal(err)
	}
	if g := must(a.Tokens.FindByID(ctx, ins.ID)); g.RevokedReason == nil || *g.RevokedReason != "upgrade" || g.RevokedAt == nil {
		t.Fatalf("FindByID = %+v", g)
	}
	if l := must(a.Tokens.ListByUser(ctx, u.ID)); len(l) != 1 || !l[0].ExpiresAt.Equal(want) {
		t.Fatalf("ListByUser = %+v", l)
	}
}

func TestSessions(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)
	u := newUser(t, a, "sess-user")
	o := newUser(t, a, "sess-other")
	h := func(c string) string { return strings.Repeat(c, 64) }
	rec := func(hash, uid string, created, seen, exp time.Time) app.SessionRecord {
		return app.SessionRecord{IDHash: hash, UserID: uid, CreatedAt: created, LastSeenAt: seen, ExpiresAt: exp}
	}
	s := rec(h("1"), u.ID, t0, t0, t0.Add(30*24*time.Hour))
	if err := a.Sessions.Insert(ctx, s, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.Sessions.Insert(ctx, s, nil); err == nil {
		t.Fatal("duplicate id must fail")
	}
	got := must(a.Sessions.FindByHash(ctx, h("1")))
	if got == nil || *got != s {
		t.Fatalf("got %+v want %+v", got, s)
	}
	if g := must(a.Sessions.FindByHash(ctx, h("9"))); g != nil {
		t.Fatal("unknown")
	}
	if err := a.Sessions.Touch(ctx, h("1"), t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if g := must(a.Sessions.FindByHash(ctx, h("1"))); !g.LastSeenAt.Equal(t0.Add(time.Minute)) || !g.CreatedAt.Equal(t0) {
		t.Fatalf("touch: %+v", g)
	}
	if err := a.Sessions.Delete(ctx, h("1"), nil); err != nil {
		t.Fatal(err)
	}
	if g := must(a.Sessions.FindByHash(ctx, h("1"))); g != nil {
		t.Fatal("deleted")
	}

	// LogoutAll: every session and sign-in link of the person, nobody else's
	for i, c := range []string{"2", "3"} {
		_ = i
		if err := a.Sessions.Insert(ctx, rec(h(c), u.ID, t0, t0, t0.Add(time.Hour)), nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Sessions.Insert(ctx, rec(h("4"), o.ID, t0, t0, t0.Add(time.Hour)), nil); err != nil {
		t.Fatal(err)
	}
	for _, l := range []app.LoginLinkRecord{
		{CodeHash: h("l"), UserID: u.ID, CreatedAt: t0, ExpiresAt: t0.Add(time.Hour)},
		{CodeHash: h("m"), UserID: o.ID, CreatedAt: t0, ExpiresAt: t0.Add(time.Hour)},
	} {
		if err := a.LoginLinks.Issue(ctx, l, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Sessions.LogoutAll(ctx, u.ID, nil); err != nil {
		t.Fatal(err)
	}
	if must(a.Sessions.FindByHash(ctx, h("2"))) != nil || must(a.Sessions.FindByHash(ctx, h("4"))) == nil {
		t.Fatal("LogoutAll scope (sessions)")
	}
	if must(a.LoginLinks.Consume(ctx, h("l"))) != nil || must(a.LoginLinks.Consume(ctx, h("m"))) == nil {
		t.Fatal("LogoutAll scope (links)")
	}

	// DeleteDead: expires_at <= cutoff or last_seen_at < cutoff
	now := t0.Add(100 * time.Hour)
	cut := domain.DefaultSessionPolicy.DeadCutoffs(now)
	alive := rec(h("a"), o.ID, now.Add(-time.Hour), now.Add(-time.Hour), now.Add(time.Hour))
	expiredExactly := rec(h("b"), o.ID, t0, now.Add(-time.Hour), now) // expires_at == cutoff: dead
	idleJustOver := rec(h("c"), o.ID, t0, cut.LastSeenBefore.Add(-time.Microsecond), now.Add(time.Hour))
	idleExactly := rec(h("d"), o.ID, t0, cut.LastSeenBefore, now.Add(time.Hour)) // last_seen == cutoff: alive
	for _, r := range []app.SessionRecord{alive, expiredExactly, idleJustOver, idleExactly} {
		if err := a.Sessions.Insert(ctx, r, nil); err != nil {
			t.Fatal(err)
		}
	}
	n, err := a.Sessions.DeleteDead(ctx, cut)
	if err != nil {
		t.Fatal(err)
	}
	// h("4") (expires t0+1h, well before now) is dead too
	if n != 3 {
		t.Fatalf("deleted %d, want 3", n)
	}
	for _, c := range []string{"a", "d"} {
		if must(a.Sessions.FindByHash(ctx, h(c))) == nil {
			t.Fatalf("%s must survive", c)
		}
	}
	for _, c := range []string{"b", "c", "4"} {
		if must(a.Sessions.FindByHash(ctx, h(c))) != nil {
			t.Fatalf("%s must be gone", c)
		}
	}
}

func TestPendingLogins(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	p := app.PendingLogin{State: kernel.NewSecret("st1"), CodeVerifier: kernel.NewSecret("cv"), Nonce: kernel.NewSecret("no"), ReturnTo: "/x?y=1", ExpiresAt: time.Now().Add(10 * time.Minute).UTC().Truncate(time.Microsecond)}
	if err := a.PendingLogins.Insert(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := a.PendingLogins.Insert(ctx, p); err == nil {
		t.Fatal("duplicate state must fail")
	}
	got := must(a.PendingLogins.Consume(ctx, "st1"))
	if got == nil || !reflect.DeepEqual(*got, p) {
		t.Fatalf("got %+v want %+v", got, p)
	}
	if must(a.PendingLogins.Consume(ctx, "st1")) != nil {
		t.Fatal("second consume must be nil")
	}

	// Insert removes rows expired for more than a minute (database clock) and nothing else.
	exec := func(sql string, args ...any) {
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`insert into identity.oidc_pending (state, code_verifier, nonce, return_to, expires_at) values
		('old','v','n','/', now() - interval '2 minutes'),
		('recent','v','n','/', now() - interval '30 seconds'),
		('live','v','n','/', now() + interval '5 minutes')`)
	if err := a.PendingLogins.Insert(ctx, app.PendingLogin{State: kernel.NewSecret("new"), CodeVerifier: kernel.NewSecret("v"), Nonce: kernel.NewSecret("n"), ReturnTo: "/", ExpiresAt: time.Now().Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	for state, want := range map[string]bool{"old": false, "recent": true, "live": true, "new": true} {
		if (must(a.PendingLogins.Consume(ctx, state)) != nil) != want {
			t.Fatalf("state %s present = %v, want %v", state, !want, want)
		}
	}
}

func TestLoginLinks(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)
	u := newUser(t, a, "link-user")
	o := newUser(t, a, "link-other")
	l := app.LoginLinkRecord{CodeHash: strings.Repeat("e", 64), UserID: u.ID, CreatedAt: t0, ExpiresAt: t0.Add(15 * time.Minute)}
	if err := a.LoginLinks.Issue(ctx, l, nil); err != nil {
		t.Fatal(err)
	}
	dup := l
	dup.UserID = o.ID
	if err := a.LoginLinks.Issue(ctx, dup, nil); err == nil {
		t.Fatal("duplicate must fail")
	}
	got := must(a.LoginLinks.Consume(ctx, l.CodeHash))
	if got == nil || *got != l {
		t.Fatalf("got %+v want %+v", got, l)
	}
	if must(a.LoginLinks.Consume(ctx, l.CodeHash)) != nil {
		t.Fatal("second consume")
	}

	mk := func(c string, uid string, exp time.Time) app.LoginLinkRecord {
		r := app.LoginLinkRecord{CodeHash: strings.Repeat(c, 64), UserID: uid, CreatedAt: t0, ExpiresAt: exp}
		if err := a.LoginLinks.Issue(ctx, r, nil); err != nil {
			t.Fatal(err)
		}
		return r
	}
	// Issue replaces the person's earlier link, nobody else's.
	mk("1", u.ID, t0.Add(time.Hour))
	mk("2", o.ID, t0.Add(time.Hour))
	mk("3", u.ID, t0.Add(time.Hour))
	if must(a.LoginLinks.Consume(ctx, strings.Repeat("1", 64))) != nil || must(a.LoginLinks.Consume(ctx, strings.Repeat("2", 64))) == nil ||
		must(a.LoginLinks.Consume(ctx, strings.Repeat("3", 64))) == nil {
		t.Fatal("Issue scope")
	}

	now := t0.Add(time.Hour)
	mk("3", u.ID, now)                                             // == now: deleted
	mk("4", newUser(t, a, "link-third").ID, now.Add(-time.Second)) // one live link per person: another one
	mk("5", o.ID, now.Add(time.Microsecond))                       // alive
	n, err := a.LoginLinks.DeleteExpired(ctx, now)
	if err != nil || n != 2 {
		t.Fatalf("DeleteExpired = %d, %v", n, err)
	}
	if must(a.LoginLinks.Consume(ctx, strings.Repeat("5", 64))) == nil {
		t.Fatal("live link removed")
	}
}

// race runs fn in n goroutines released together and returns how many got a non-nil result.
func race[T any](n int, fn func() (*T, error)) (winners int, err error) {
	gate := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			r, e := fn()
			mu.Lock()
			defer mu.Unlock()
			if e != nil && err == nil {
				err = e
			}
			if r != nil {
				winners++
			}
		}()
	}
	close(gate)
	wg.Wait()
	return winners, err
}

func TestConcurrentConsumeGivesTheRowToExactlyOne(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)
	u := newUser(t, a, "race-user")
	for round := 0; round < 10; round++ {
		hash := strings.Repeat(string(rune('a'+round)), 64)
		if err := a.LoginLinks.Issue(ctx, app.LoginLinkRecord{CodeHash: hash, UserID: u.ID, CreatedAt: t0, ExpiresAt: t0.Add(time.Hour)}, nil); err != nil {
			t.Fatal(err)
		}
		w, err := race(8, func() (*app.LoginLinkRecord, error) { return a.LoginLinks.Consume(ctx, hash) })
		if err != nil || w != 1 {
			t.Fatalf("link round %d: winners = %d, err = %v", round, w, err)
		}
		state := "state-" + hash[:4]
		if err := a.PendingLogins.Insert(ctx, app.PendingLogin{State: kernel.NewSecret(state), CodeVerifier: kernel.NewSecret("v"), Nonce: kernel.NewSecret("n"), ReturnTo: "/", ExpiresAt: time.Now().Add(time.Minute)}); err != nil {
			t.Fatal(err)
		}
		w, err = race(8, func() (*app.PendingLogin, error) { return a.PendingLogins.Consume(ctx, state) })
		if err != nil || w != 1 {
			t.Fatalf("pending round %d: winners = %d, err = %v", round, w, err)
		}
	}
}

// Rows in the shape the TypeScript server writes them (defaults, text[] groups, char(64) hashes).
func TestReadsRowsWrittenByTheTypeScriptServer(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	exec := func(sql string, args ...any) {
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`insert into identity.users (id, oidc_sub, name, email, groups, role, disabled, created_at, last_login_at)
		values ('AAAAAAAA-1111-4111-8111-AAAAAAAAAAAA', 'ts-sub', 'Ts User', null, '{}', 'admin', true, '2026-01-02T03:04:05.678Z', null),
		       ('bbbbbbbb-1111-4111-8111-bbbbbbbbbbbb', 'ts-sub2', 'Ts Two', 'a@b.c', '{"x y","z\"q","","a,b","ünï"}', 'member', false, '2026-01-02T03:04:05.678Z', '2026-01-03T00:00:00Z')`)
	hash := strings.Repeat("0123456789abcdef", 4)
	exec(`insert into identity.tokens (user_id, name, prefix, hash, expires_at) values ('bbbbbbbb-1111-4111-8111-bbbbbbbbbbbb', 'n', 'sk_1234567', $1, now() + interval '1 day')`, hash)
	exec(`insert into identity.sessions (id_hash, user_id, expires_at) values ($1, 'bbbbbbbb-1111-4111-8111-bbbbbbbbbbbb', now() + interval '1 day')`, hash)

	u := must(a.Users.FindBySub(ctx, "ts-sub"))
	if u == nil || u.ID != "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa" || u.Email != nil || u.Groups == nil || len(u.Groups) != 0 ||
		u.Role != domain.RoleAdmin || !u.Disabled || u.LastLoginAt != nil ||
		!u.CreatedAt.Equal(time.Date(2026, 1, 2, 3, 4, 5, 678000000, time.UTC)) {
		t.Fatalf("ts user = %+v", u)
	}
	// an upper-case id from outside finds the same row (uuid compare, like TypeScript)
	if v := must(a.Users.FindByID(ctx, "AAAAAAAA-1111-4111-8111-AAAAAAAAAAAA")); v == nil || v.ID != u.ID {
		t.Fatalf("upper-case id: %+v", v)
	}
	u2 := must(a.Users.FindBySub(ctx, "ts-sub2"))
	if strings.Join(u2.Groups, "|") != `x y|z"q||a,b|ünï` || u2.Email == nil || *u2.Email != "a@b.c" || u2.LastLoginAt == nil {
		t.Fatalf("ts user 2 = %+v", u2)
	}
	tok := must(a.Tokens.FindByHash(ctx, hash))
	if tok == nil || tok.Hash != hash || tok.UserID != u2.ID || tok.CreatedAt.IsZero() {
		t.Fatalf("ts token = %+v", tok)
	}
	s := must(a.Sessions.FindByHash(ctx, hash))
	if s == nil || s.IDHash != hash || s.UserID != u2.ID {
		t.Fatalf("ts session = %+v", s)
	}
}

// Where TypeScript has no id-shape guard a malformed id reaches the database and fails: a silent
// no-op would make "revoke everything of this person" succeed without revoking anything.
func TestMalformedIDsFailWhereTypeScriptHasNoGuard(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)
	const bad = "not-a-uuid"
	checks := map[string]func() error{
		"Tokens.Revoke":          func() error { return a.Tokens.Revoke(ctx, bad, t0, nil) },
		"Tokens.RevokeAllByUser": func() error { return a.Tokens.RevokeAllByUser(ctx, bad, t0) },
		"Tokens.Touch":           func() error { return a.Tokens.Touch(ctx, bad, t0) },
		"Tokens.ListByUser":      func() error { _, err := a.Tokens.ListByUser(ctx, bad); return err },
		"Sessions.LogoutAll":     func() error { return a.Sessions.LogoutAll(ctx, bad, nil) },
		"LoginLinks.Issue":       func() error { return a.LoginLinks.Issue(ctx, app.LoginLinkRecord{CodeHash: "x", UserID: bad}, nil) },
	}
	for name, fn := range checks {
		if fn() == nil {
			t.Errorf("%s accepted a malformed id", name)
		}
	}
}

func TestInsertRefusesADisabledOwner(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	u := newUser(t, a, "disabled-owner")
	if !must(a.Users.SetDisabled(ctx, u.ID, true, false, nil)) {
		t.Fatal("SetDisabled = false")
	}
	in := app.NewToken{UserID: u.ID, Name: "late", Prefix: "sk_late", Hash: strings.Repeat("d", 64), CreatedAt: t0, ExpiresAt: t0.Add(24 * time.Hour)}
	if got := must(a.Tokens.Insert(ctx, in, nil)); got != nil {
		t.Fatalf("Insert for a disabled owner = %+v", got)
	}
	in.UserID, in.Hash = "00000000-0000-4000-8000-000000000000", strings.Repeat("f", 64)
	if got, err := a.Tokens.Insert(ctx, in, nil); err != nil || got != nil {
		t.Fatalf("Insert for an unknown owner = %+v, %v", got, err)
	}
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from identity.tokens`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("rows = %d, want 0", n)
	}
	// Enabled again: the same insert writes the row.
	must(a.Users.SetDisabled(ctx, u.ID, false, false, nil))
	in.UserID, in.Hash = u.ID, strings.Repeat("d", 64)
	if got := must(a.Tokens.Insert(ctx, in, nil)); got == nil || got.UserID != u.ID || got.Name != "late" {
		t.Fatalf("Insert for an enabled owner = %+v", got)
	}
}

func countTokens(t *testing.T, pool *pgxpool.Pool, userID string, live bool) int {
	t.Helper()
	q := `select count(*) from identity.tokens where user_id = $1`
	if live {
		q += ` and revoked_at is null`
	}
	var n int
	if err := pool.QueryRow(context.Background(), q, userID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// waitForALockWait returns once a session of this database is blocked by another one's lock
// (pg_blocking_pids), the observable state the racing tests need before they commit the holder:
// a fixed pause would pass for a statement that never reached the lock (it ran slowly) and fail
// on a loaded host. Ten seconds without one fails the test.
func waitForALockWait(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var n int
		if err := pool.QueryRow(context.Background(), `select count(*) from pg_stat_activity
			where datname = current_database() and cardinality(pg_blocking_pids(pid)) > 0`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no statement is waiting for a lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A disable that has updated the owner row but not committed holds the insert back; once it
// commits, the insert sees the disabled owner and stores nothing.
func TestInsertWaitsForAnUncommittedDisable(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	u := newUser(t, a, "racing-disable")
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `update identity.users set disabled = true where id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	type result struct {
		rec *app.TokenRecord
		err error
	}
	done := make(chan result, 1)
	go func() {
		rec, err := a.Tokens.Insert(ctx, app.NewToken{UserID: u.ID, Name: "race", Prefix: "sk_race", Hash: strings.Repeat("r", 64), CreatedAt: t0, ExpiresAt: t0.Add(24 * time.Hour)}, nil)
		done <- result{rec, err}
	}()
	waitForALockWait(t, pool)
	select {
	case r := <-done:
		t.Fatalf("Insert returned before the disable committed: %+v, %v", r.rec, r.err)
	default:
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err != nil || r.rec != nil {
			t.Fatalf("Insert after the disable = %+v, %v; want nil", r.rec, r.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Insert still blocked after the disable committed")
	}
	if n := countTokens(t, pool, u.ID, false); n != 0 {
		t.Fatalf("token rows = %d, want 0", n)
	}
}

// An insert that locked the owner first holds a disable's update back until it commits, so the
// revoke statement that follows the update in the same transaction sees the new token.
func TestDisableWaitsForAnInsertThatLockedTheOwner(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	u := newUser(t, a, "insert-first")
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	got, err := one(scanToken(tx.QueryRow(ctx, insertTokenSQL, u.ID, "first", "sk_first", strings.Repeat("i", 64), us(t0), us(t0.Add(24*time.Hour)))))
	if err != nil || got == nil {
		t.Fatalf("insert in a transaction = %+v, %v", got, err)
	}
	done := make(chan error, 1)
	go func() {
		// The disable in one transaction, as DisableTx: the flag, then revoke every live token.
		dtx, err := pool.Begin(ctx)
		if err != nil {
			done <- err
			return
		}
		defer func() { _ = dtx.Rollback(ctx) }()
		if _, err := dtx.Exec(ctx, `update identity.users set disabled = true where id = $1`, u.ID); err != nil {
			done <- err
			return
		}
		if _, err := dtx.Exec(ctx, `update identity.tokens set revoked_at = now() where user_id = $1 and revoked_at is null`, u.ID); err != nil {
			done <- err
			return
		}
		done <- dtx.Commit(ctx)
	}()
	waitForALockWait(t, pool)
	select {
	case err := <-done:
		t.Fatalf("the disable finished while the insert held the owner: %v", err)
	default:
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the disable still blocked after the insert committed")
	}
	if all, live := countTokens(t, pool, u.ID, false), countTokens(t, pool, u.ID, true); all != 1 || live != 0 {
		t.Fatalf("tokens = %d, live = %d; want 1 revoked", all, live)
	}
}

// Rekey changes a person's sub in place (same id); a sub any row holds is ErrSubTaken from the
// write itself, a service account's row is never rekeyed, and an unknown sub is not found.
func TestRekey(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)
	p := newUser(t, a, "old")
	other := newUser(t, a, "other")
	svc, _, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: "svc-bot", Name: "Bot", At: t0}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := []kernel.AuditEntry{{Action: "user.rekey", Target: &p.ID}}
	if found, err := a.Users.Rekey(ctx, "old", "other", rec); !errors.Is(err, app.ErrSubTaken) || found {
		t.Fatalf("taken: %v %v", found, err)
	}
	if found, err := a.Users.Rekey(ctx, "old", "svc-bot", rec); !errors.Is(err, app.ErrSubTaken) || found {
		t.Fatalf("taken by a service account: %v %v", found, err)
	}
	if found, err := a.Users.Rekey(ctx, "svc-bot", "x", rec); err != nil || found {
		t.Fatalf("service account: %v %v", found, err)
	}
	if found, err := a.Users.Rekey(ctx, "ghost", "x", rec); err != nil || found {
		t.Fatalf("unknown: %v %v", found, err)
	}
	if found, err := a.Users.Rekey(ctx, "old", "new", rec); err != nil || !found {
		t.Fatalf("rekey: %v %v", found, err)
	}
	if got := must(a.Users.FindBySub(ctx, "new")); got == nil || got.ID != p.ID {
		t.Fatalf("after: %+v", got)
	}
	if must(a.Users.FindBySub(ctx, "old")) != nil || must(a.Users.FindBySub(ctx, "other")).ID != other.ID || must(a.Users.FindBySub(ctx, "svc-bot")).ID != svc.ID {
		t.Fatal("another row changed")
	}
}
