//go:build integration

package infra

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
)

const day = 24 * time.Hour

// insertToken stores a token of userID named name expiring at exp; hashSeed makes its hash unique.
func insertToken(t *testing.T, a Adapters, userID, name, hashSeed string, exp time.Time) *app.TokenRecord {
	t.Helper()
	rec := must(a.Tokens.Insert(context.Background(), app.NewToken{
		UserID: userID, Name: name, Prefix: "sk_" + hashSeed, Hash: strings.Repeat(hashSeed, 64), CreatedAt: t0, ExpiresAt: exp,
	}, nil))
	if rec == nil {
		t.Fatal("insert stored nothing")
	}
	return rec
}

func rotation(userID, name, hashSeed string, now time.Time, grace time.Duration) app.RotateTokens {
	return app.RotateTokens{
		New: app.NewToken{
			UserID: userID, Name: name, Prefix: "sk_" + hashSeed, Hash: strings.Repeat(hashSeed, 64),
			CreatedAt: now, ExpiresAt: now.Add(90 * day),
		},
		Now: now, Grace: grace,
	}
}

func TestRotateTouchesOnlyThisOwnersTokensOfThisName(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)
	owner := newUser(t, a, "rot-owner")
	stranger := newUser(t, a, "rot-stranger")
	exp := t0.Add(90 * day)
	ci := insertToken(t, a, owner.ID, "ci", "a", exp)
	other := insertToken(t, a, owner.ID, "other", "b", exp)
	strangers := insertToken(t, a, stranger.ID, "ci", "c", exp)
	revoked := insertToken(t, a, owner.ID, "ci", "d", exp)
	if err := a.Tokens.Revoke(ctx, revoked.ID, t0, nil); err != nil {
		t.Fatal(err)
	}
	expired := insertToken(t, a, owner.ID, "ci", "e", t0.Add(time.Minute))

	now := t0.Add(time.Hour)
	got, err := a.Tokens.Rotate(ctx, rotation(owner.ID, "ci", "f", now, 2*time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Record == nil || got.Replaced != 1 || !got.OldUntil.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("rotation = %+v", got)
	}
	if r := got.Record; r.UserID != owner.ID || r.Name != "ci" || !r.ExpiresAt.Equal(now.Add(90*day)) || r.RevokedAt != nil {
		t.Fatalf("new token = %+v (it must have its full lifetime)", r)
	}
	want := map[string]time.Time{
		ci.ID: now.Add(2 * time.Hour), other.ID: exp, strangers.ID: exp, revoked.ID: exp, expired.ID: t0.Add(time.Minute),
	}
	for id, w := range want {
		if g := must(a.Tokens.FindByID(ctx, id)); !g.ExpiresAt.Equal(w) {
			t.Errorf("token %s expires at %v, want %v", id, g.ExpiresAt, w)
		}
	}
	if g := must(a.Tokens.FindByID(ctx, revoked.ID)); g.RevokedAt == nil || !g.RevokedAt.Equal(t0) {
		t.Fatalf("the revoked token changed: %+v", g)
	}
}

func TestRotateNeverExtendsAnOldToken(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)
	owner := newUser(t, a, "rot-short")
	now := t0.Add(time.Hour)
	soon := insertToken(t, a, owner.ID, "ci", "a", now.Add(30*time.Minute))
	late := insertToken(t, a, owner.ID, "ci", "b", now.Add(10*day))
	got, err := a.Tokens.Rotate(ctx, rotation(owner.ID, "ci", "c", now, 24*time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Replaced != 2 || !got.OldUntil.Equal(now.Add(24*time.Hour)) {
		t.Fatalf("rotation = %+v", got)
	}
	if g := must(a.Tokens.FindByID(ctx, soon.ID)); !g.ExpiresAt.Equal(now.Add(30 * time.Minute)) {
		t.Fatalf("a token expiring within the window was extended: %v", g.ExpiresAt)
	}
	if g := must(a.Tokens.FindByID(ctx, late.ID)); !g.ExpiresAt.Equal(now.Add(24 * time.Hour)) {
		t.Fatalf("a later expiry was not cut: %v", g.ExpiresAt)
	}
	// Window 0: a second rotation stops the earlier ones at once and leaves the latest stop time now.
	got, err = a.Tokens.Rotate(ctx, rotation(owner.ID, "ci", "d", now, 0), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Replaced != 3 || !got.OldUntil.Equal(now) {
		t.Fatalf("second rotation = %+v", got)
	}
}

func TestRotateWithoutALiveTokenInsertsNothing(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	owner := newUser(t, a, "rot-none")
	expired := insertToken(t, a, owner.ID, "ci", "a", t0.Add(time.Minute))
	revoked := insertToken(t, a, owner.ID, "ci", "b", t0.Add(day))
	if err := a.Tokens.Revoke(ctx, revoked.ID, t0, nil); err != nil {
		t.Fatal(err)
	}
	now := t0.Add(time.Hour)
	for _, name := range []string{"ci", "unknown"} {
		got, err := a.Tokens.Rotate(ctx, rotation(owner.ID, name, "c", now, time.Hour), nil)
		if err != nil || got.Record != nil || got.Replaced != 0 {
			t.Fatalf("%s: %+v, %v", name, got, err)
		}
	}
	if n := countTokens(t, pool, owner.ID, false); n != 2 {
		t.Fatalf("rows = %d, want 2", n)
	}
	if g := must(a.Tokens.FindByID(ctx, expired.ID)); !g.ExpiresAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("the expired token changed: %+v", g)
	}
	// A disabled owner (whose tokens DisableTx revoked; here only the flag is set) stores nothing.
	live := insertToken(t, a, owner.ID, "live", "d", t0.Add(day))
	must(a.Users.SetDisabled(ctx, owner.ID, true, false, nil))
	got, err := a.Tokens.Rotate(ctx, rotation(owner.ID, "live", "e", now, time.Hour), nil)
	if err != nil || got.Record != nil {
		t.Fatalf("disabled owner: %+v, %v", got, err)
	}
	if g := must(a.Tokens.FindByID(ctx, live.ID)); !g.ExpiresAt.Equal(t0.Add(day)) {
		t.Fatalf("the disabled owner's token changed: %+v", g)
	}
	got, err = a.Tokens.Rotate(ctx, rotation(noSuchID, "ci", "f", now, time.Hour), nil)
	if err != nil || got.Record != nil {
		t.Fatalf("unknown owner: %+v, %v", got, err)
	}
}

func TestRotateFailingInsertChangesNothing(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)
	owner := newUser(t, a, "rot-fail")
	old := insertToken(t, a, owner.ID, "ci", "a", t0.Add(day))
	// The new token's hash collides with the old one's: the insert fails, the cut is rolled back.
	if _, err := a.Tokens.Rotate(ctx, rotation(owner.ID, "ci", "a", t0, 0), nil); err == nil {
		t.Fatal("a duplicate hash must fail")
	}
	if g := must(a.Tokens.FindByID(ctx, old.ID)); !g.ExpiresAt.Equal(t0.Add(day)) {
		t.Fatalf("the old token's cut survived a failed rotation: %+v", g)
	}
}
