package app_test

import (
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestExpiringServiceTokensIsForAdmins(t *testing.T) {
	f := newFixture()
	mia, _ := signIn(t, f, "mia", []string{"mcp-users"})
	// Refused before anything is read.
	d := withFaults(f.Deps, faults{"tokens.ListOfServiceAccounts": true})
	_, err := app.ExpiringServiceTokens(ctx, d, mia)
	if e := wantCode(t, err, domain.CodeForbidden); e.Message != "admin only" {
		t.Fatalf("message %q", e.Message)
	}
}

// expiringIDs is the ids an administrator is shown now.
func expiringIDs(t *testing.T, f *fixture, root domain.Principal) []string {
	t.Helper()
	got, err := app.ExpiringServiceTokens(ctx, f.Deps, root)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("nil list")
	}
	ids := []string{}
	for _, g := range got {
		ids = append(ids, g.TokenID)
	}
	return ids
}

func wantIDs(t *testing.T, when string, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: got %v, want %v", when, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: got %v, want %v", when, got, want)
		}
	}
}

func TestExpiringServiceTokens(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	bot, off := serviceAccount(t, f, "CI Bot"), serviceAccount(t, f, "Old Bot")
	wantIDs(t, "without tokens", expiringIDs(t, f, root))
	if _, err := app.CreateToken(ctx, f.Deps, root, app.CreateTokenInput{Name: "mine", Days: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.CreateServiceAccountToken(ctx, f.Deps, root, off.ID, app.CreateTokenInput{Name: "ci", Days: 1}); err != nil {
		t.Fatal(err)
	}
	if err := app.SetDisabled(ctx, f.Deps, app.SetDisabledInput{Principal: root, UserID: off.ID, Disabled: true}); err != nil {
		t.Fatal(err)
	}
	tok, err := app.CreateServiceAccountToken(ctx, f.Deps, root, bot.ID, app.CreateTokenInput{Name: "ci", Days: 15})
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, "15 days left", expiringIDs(t, f, root))
	f.Clock.Advance(24 * time.Hour)
	wantIDs(t, "14 days left", expiringIDs(t, f, root), tok.ID)
	if _, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip"); err != nil {
		t.Fatal(err)
	}
	f.Clock.Advance(14 * 24 * time.Hour)
	wantIDs(t, "expired, used", expiringIDs(t, f, root), tok.ID)
	f.Clock.Advance(14 * 24 * time.Hour)
	wantIDs(t, "expired 14 days ago", expiringIDs(t, f, root), tok.ID)
	f.Clock.Advance(time.Nanosecond)
	wantIDs(t, "expired longer ago", expiringIDs(t, f, root))
}

// What a rotation leaves behind: the replaced token, used, cut to the grace window.
func TestExpiringServiceTokensAfterARotation(t *testing.T) {
	for _, grace := range []time.Duration{0, domain.DefaultRotationGrace} {
		t.Run(grace.String(), func(t *testing.T) {
			f := newFixture()
			root, _ := signIn(t, f, "root", []string{"mcp-admins"})
			bot := serviceAccount(t, f, "CI Bot")
			old, err := app.CreateServiceAccountToken(ctx, f.Deps, root, bot.ID, app.CreateTokenInput{Name: "ci", Days: 10})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.AuthenticateToken(ctx, f.Deps, old.Token.Reveal(), "ip"); err != nil {
				t.Fatal(err)
			}
			wantIDs(t, "before", expiringIDs(t, f, root), old.ID)
			f.Clock.Advance(time.Hour)
			next, err := app.RotateTokenByID(ctx, f.Deps, root, old.ID, app.RotateTokenInput{Days: 60, Grace: grace})
			if err != nil {
				t.Fatal(err)
			}
			wantIDs(t, "just rotated", expiringIDs(t, f, root))
			f.Clock.Advance(2 * 24 * time.Hour)
			wantIDs(t, "the grace window is over", expiringIDs(t, f, root))
			// Without its replacement the agent is left with an expired token.
			if err := app.RevokeToken(ctx, f.Deps, root, next.ID); err != nil {
				t.Fatal(err)
			}
			wantIDs(t, "the new one revoked", expiringIDs(t, f, root), old.ID)
		})
	}
}
