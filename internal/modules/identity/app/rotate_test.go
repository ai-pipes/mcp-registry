package app_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestRotateTokenByName(t *testing.T) {
	f := newFixture()
	alice, _ := signIn(t, f, "alice", []string{"mcp-users"})
	old, err := app.CreateToken(ctx, f.Deps, alice, app.CreateTokenInput{Name: "ci"})
	if err != nil {
		t.Fatal(err)
	}
	f.Clock.Advance(time.Hour)
	now := f.Clock.Now()
	f.Audit.Entries = nil
	got, err := app.RotateTokenByName(ctx, f.Deps, alice, app.RotateTokenInput{Name: "ci", Days: 7, Grace: 2 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if got.Replaced != 1 || !got.OldUntil.Equal(now.Add(2*time.Hour)) || got.ID == old.ID ||
		!strings.HasPrefix(got.Token.Reveal(), "sk_") || !got.ExpiresAt.Equal(now.AddDate(0, 0, 7)) {
		t.Fatalf("rotation = %+v", got)
	}
	rec := f.Store.tokens[len(f.Store.tokens)-1]
	if rec.ID != got.ID || rec.Name != "ci" || rec.UserID != alice.UserID {
		t.Fatalf("stored = %+v", rec)
	}
	a := f.Audit.Actions("token.rotate")
	if len(a) != 1 || len(f.Audit.Entries) != 1 || *a[0].ActorID != alice.UserID || *a[0].Target != got.ID ||
		a[0].Meta["name"] != "ci" || a[0].Meta["prefix"] != got.Prefix || a[0].Meta["replaced"] != 1 || a[0].Meta["graceHours"] != 2 {
		t.Fatalf("audit = %+v", f.Audit.Entries)
	}
	// The old token works within the window and is refused as expired after it.
	if _, err := app.AuthenticateToken(ctx, f.Deps, old.Token.Reveal(), "ip"); err != nil {
		t.Fatalf("old token within the window: %v", err)
	}
	f.Clock.Advance(2 * time.Hour)
	if _, err := app.AuthenticateToken(ctx, f.Deps, old.Token.Reveal(), "ip"); err == nil {
		t.Fatal("old token works after the window")
	}
	if _, err := app.AuthenticateToken(ctx, f.Deps, got.Token.Reveal(), "ip"); err != nil {
		t.Fatalf("new token: %v", err)
	}
}

func TestRotateTokenByNameWithoutALiveToken(t *testing.T) {
	f := newFixture()
	alice, _ := signIn(t, f, "alice", []string{"mcp-users"})
	dead, _ := app.CreateToken(ctx, f.Deps, alice, app.CreateTokenInput{Name: "ci"})
	if err := app.RevokeToken(ctx, f.Deps, alice, dead.ID); err != nil {
		t.Fatal(err)
	}
	_, _ = app.CreateToken(ctx, f.Deps, alice, app.CreateTokenInput{Name: "expired", Days: 1})
	f.Clock.Advance(48 * time.Hour)
	n := len(f.Store.tokens)
	f.Audit.Entries = nil
	for _, name := range []string{"ci", "expired", "never"} {
		_, err := app.RotateTokenByName(ctx, f.Deps, alice, app.RotateTokenInput{Name: name, Grace: time.Hour})
		if e := wantCode(t, err, domain.CodeNotFound); e.Message != `no live token named "`+name+`"` {
			t.Fatalf("message %q", e.Message)
		}
	}
	if len(f.Store.tokens) != n || len(f.Audit.Entries) != 0 {
		t.Fatal("a refused rotation stored or audited something")
	}
}

func TestRotateTokenRefusesABadInput(t *testing.T) {
	f := newFixture()
	alice, _ := signIn(t, f, "alice", []string{"mcp-users"})
	tok, _ := app.CreateToken(ctx, f.Deps, alice, app.CreateTokenInput{Name: "ci"})
	n := len(f.Store.tokens)
	_, err := app.RotateTokenByName(ctx, f.Deps, alice, app.RotateTokenInput{Name: "ci", Grace: 721 * time.Hour})
	if e := wantCode(t, err, domain.CodeInvalidInput); e.Message != "graceHours must be from 0 to 720" {
		t.Fatalf("message %q", e.Message)
	}
	_, err = app.RotateTokenByID(ctx, f.Deps, alice, tok.ID, app.RotateTokenInput{Grace: -time.Hour})
	_ = wantCode(t, err, domain.CodeInvalidInput)
	_, err = app.RotateTokenByName(ctx, f.Deps, alice, app.RotateTokenInput{Name: "ci", Days: 91})
	_ = wantCode(t, err, domain.CodeInvalidInput)
	if len(f.Store.tokens) != n {
		t.Fatal("a refused rotation stored a token")
	}
}

func TestRotateNeverExtendsAnOldTokenInTheUseCase(t *testing.T) {
	f := newFixture()
	alice, _ := signIn(t, f, "alice", []string{"mcp-users"})
	short, _ := app.CreateToken(ctx, f.Deps, alice, app.CreateTokenInput{Name: "ci", Days: 1})
	got, err := app.RotateTokenByName(ctx, f.Deps, alice, app.RotateTokenInput{Name: "ci", Grace: 72 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if !got.OldUntil.Equal(short.ExpiresAt) || !got.ExpiresAt.Equal(f.Clock.Now().AddDate(0, 0, domain.DefaultTokenMaxDays)) {
		t.Fatalf("rotation = %+v, old expiry %v", got, short.ExpiresAt)
	}
}

func TestRotateByIDOfOwnToken(t *testing.T) {
	f := newFixture()
	alice, _ := signIn(t, f, "alice", []string{"mcp-users"})
	tok, _ := app.CreateToken(ctx, f.Deps, alice, app.CreateTokenInput{Name: "laptop"})
	got, err := app.RotateTokenByID(ctx, f.Deps, alice, tok.ID, app.RotateTokenInput{Grace: 0})
	if err != nil {
		t.Fatal(err)
	}
	rec := f.Store.tokens[len(f.Store.tokens)-1]
	if got.Replaced != 1 || rec.Name != "laptop" || rec.UserID != alice.UserID || !got.OldUntil.Equal(f.Clock.Now()) {
		t.Fatalf("rotation = %+v, stored %+v", got, rec)
	}
	if _, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip"); err == nil {
		t.Fatal("grace 0: the old token still works")
	}
	// The old token is no longer live: rotating it by its id is refused, and the new token named
	// like it is left alone.
	n := len(f.Store.tokens)
	_, err = app.RotateTokenByID(ctx, f.Deps, alice, tok.ID, app.RotateTokenInput{Grace: 0})
	if e := wantCode(t, err, domain.CodeNotFound); e.Message != "token is revoked or expired" {
		t.Fatalf("message %q", e.Message)
	}
	if len(f.Store.tokens) != n || !rec.ExpiresAt.Equal(got.ExpiresAt) {
		t.Fatal("rotating a dead token changed the live one")
	}
}

func TestRotateByIDOfAServiceAccountByAdmin(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	svc := serviceAccount(t, f, "CI Bot")
	tok, err := app.CreateServiceAccountToken(ctx, f.Deps, root, svc.ID, app.CreateTokenInput{Name: "ci"})
	if err != nil {
		t.Fatal(err)
	}
	f.Audit.Entries = nil
	got, err := app.RotateTokenByID(ctx, f.Deps, root, tok.ID, app.RotateTokenInput{Grace: domain.DefaultRotationGrace})
	if err != nil {
		t.Fatal(err)
	}
	rec := f.Store.tokens[len(f.Store.tokens)-1]
	if rec.UserID != svc.ID || rec.Name != "ci" || rec.ID != got.ID {
		t.Fatalf("stored = %+v", rec)
	}
	a := f.Audit.Actions("token.rotate")
	if len(a) != 1 || *a[0].ActorID != root.UserID || a[0].Meta["graceHours"] != 24 {
		t.Fatalf("audit = %+v", a)
	}
	p, err := app.AuthenticateToken(ctx, f.Deps, got.Token.Reveal(), "ip")
	if err != nil || p.UserID != svc.ID {
		t.Fatalf("new token opens /mcp as %+v, %v", p, err)
	}
}

func TestRotateByIDOfAnotherPersonIsNotFound(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	alice, _ := signIn(t, f, "alice", []string{"mcp-users"})
	bob, _ := signIn(t, f, "bob", []string{"mcp-users"})
	svc := serviceAccount(t, f, "CI Bot")
	aliceTok, _ := app.CreateToken(ctx, f.Deps, alice, app.CreateTokenInput{Name: "ci"})
	svcTok, _ := app.CreateServiceAccountToken(ctx, f.Deps, root, svc.ID, app.CreateTokenInput{Name: "ci"})
	n := len(f.Store.tokens)
	for _, c := range []struct {
		who string
		p   domain.Principal
		id  string
	}{
		{"a member, another person's token", bob, aliceTok.ID},
		{"a member, a service account's token", bob, svcTok.ID},
		{"an admin, a person's token", root, aliceTok.ID},
		{"an unknown id", alice, "00000000-0000-4000-8000-999999999999"},
	} {
		_, err := app.RotateTokenByID(ctx, f.Deps, c.p, c.id, app.RotateTokenInput{Grace: time.Hour})
		if e := wantCode(t, err, domain.CodeNotFound); e.Message != "token not found" {
			t.Fatalf("%s: message %q", c.who, e.Message)
		}
	}
	if len(f.Store.tokens) != n {
		t.Fatal("a refused rotation stored a token")
	}
}

func TestRotateTokenStoreFailures(t *testing.T) {
	f := newFixture()
	alice, _ := signIn(t, f, "alice", []string{"mcp-users"})
	tok, _ := app.CreateToken(ctx, f.Deps, alice, app.CreateTokenInput{Name: "ci"})
	in := app.RotateTokenInput{Name: "ci", Grace: time.Hour}
	if _, err := app.RotateTokenByName(ctx, withFaults(f.Deps, faults{"tokens.Rotate": true}), alice, in); !errors.Is(err, errBoom) {
		t.Fatalf("store: %v", err)
	}
	f.Random.Fail = errBoom
	if _, err := app.RotateTokenByName(ctx, f.Deps, alice, in); !errors.Is(err, errBoom) {
		t.Fatalf("random: %v", err)
	}
	f.Random.Fail = nil
	for _, fault := range []string{"tokens.FindByID", "users.FindByID", "tokens.Rotate"} {
		d := withFaults(f.Deps, faults{fault: true})
		if _, err := app.RotateTokenByID(ctx, d, alice, tok.ID, in); !errors.Is(err, errBoom) {
			t.Fatalf("%s: %v", fault, err)
		}
	}
	d := f.Deps
	d.Audit = failingAction{f.Audit, "token.rotate"}
	if _, err := app.RotateTokenByName(ctx, d, alice, in); !errors.Is(err, errBoom) {
		t.Fatalf("audit: %v", err)
	}
}
