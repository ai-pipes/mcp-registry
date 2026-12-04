package app_test

import (
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestLogoutAllEndsEverySession(t *testing.T) {
	f := newFixture()
	p, first := signIn(t, f, "a", []string{"mcp-users"})
	_, other := signIn(t, f, "b", []string{"mcp-users"})
	now := f.Clock.Now()
	if err := f.Deps.Sessions.Insert(ctx, app.SessionRecord{
		IDHash: f.Deps.Hasher.Hex("second"), UserID: p.UserID, CreatedAt: now, LastSeenAt: now,
		ExpiresAt: domain.DefaultSessionPolicy.Expiry(now),
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.LogoutAll(ctx, f.Deps, p); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first, "second"} {
		if got, _ := app.AuthenticateSession(ctx, f.Deps, id); got != nil {
			t.Fatalf("session %q survived", id)
		}
	}
	if got, _ := app.AuthenticateSession(ctx, f.Deps, other); got == nil {
		t.Fatal("another person's session was ended")
	}
	entries := f.Audit.Actions("auth.logout_all")
	if len(entries) != 1 || entries[0].ActorID == nil || *entries[0].ActorID != p.UserID {
		t.Fatalf("audit = %+v", entries)
	}
}

func TestConfiguredSessionPolicyIsUsed(t *testing.T) {
	f := newFixture()
	f.Deps.SessionPolicy = domain.SessionPolicy{Idle: time.Hour, Absolute: 48 * time.Hour}
	_, id := signIn(t, f, "a", []string{"mcp-users"})
	f.Clock.Advance(time.Hour + time.Second)
	if got, _ := app.AuthenticateSession(ctx, f.Deps, id); got != nil {
		t.Fatal("session alive past the configured idle time")
	}
}

func TestLogoutAllCancelsPendingLoginLinksBeforeEndingSessions(t *testing.T) {
	f := newFixture()
	person(t, f, "alice", false)
	link := issue(t, f, "alice")
	p, _ := signIn(t, f, "alice", []string{"mcp-users"})
	seq := f.record()
	if err := app.LogoutAll(ctx, f.Deps, p); err != nil {
		t.Fatal(err)
	}
	want := []string{"links.deleteByUser", "sessions.deleteByUser", "audit:auth.logout_all"}
	if !slices.Equal(seq.Calls, want) {
		t.Fatalf("calls = %v, want %v", seq.Calls, want)
	}
	if _, err := redeem(f, link.Code.Reveal(), "1.1.1.1"); err == nil {
		t.Fatal("a link issued before logout-all still opens a session")
	}
}

func TestIncompleteSessionPolicyFallsBackToTheDefault(t *testing.T) {
	for _, p := range []domain.SessionPolicy{{Idle: time.Hour}, {Absolute: time.Hour}} {
		f := newFixture()
		f.Deps.SessionPolicy = p
		_, id := signIn(t, f, "a", []string{"mcp-users"})
		f.Clock.Advance(11 * time.Hour)
		if got, _ := app.AuthenticateSession(ctx, f.Deps, id); got == nil {
			t.Fatalf("%+v: a half-set policy must act as the default (12 h idle)", p)
		}
	}
}
