package app_test

import (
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
