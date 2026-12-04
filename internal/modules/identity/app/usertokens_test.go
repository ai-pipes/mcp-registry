package app_test

import (
	"fmt"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestListUserTokensIsForAdmins(t *testing.T) {
	f := newFixture()
	alice, _ := signIn(t, f, "alice", []string{"mcp-users"})
	bob, _ := signIn(t, f, "bob", []string{"mcp-users"})
	_, _ = app.CreateToken(ctx, f.Deps, alice, app.CreateTokenInput{Name: "x"})
	_, err := app.ListUserTokens(ctx, f.Deps, bob, alice.UserID)
	if e := wantCode(t, err, domain.CodeForbidden); e.Message != "admin only" {
		t.Fatalf("message %q", e.Message)
	}
}

func TestListUserTokensOfAnUnknownPerson(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	_, err := app.ListUserTokens(ctx, f.Deps, root, "00000000-0000-4000-8000-999999999999")
	if e := wantCode(t, err, domain.CodeNotFound); e.Message != "user not found" {
		t.Fatalf("message %q", e.Message)
	}
}

func TestListUserTokensListsWithoutValues(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	alice, _ := signIn(t, f, "alice", []string{"mcp-users"})
	first, _ := app.CreateToken(ctx, f.Deps, alice, app.CreateTokenInput{Name: "first"})
	second, _ := app.CreateToken(ctx, f.Deps, alice, app.CreateTokenInput{Name: "second"})
	_, _ = app.CreateToken(ctx, f.Deps, root, app.CreateTokenInput{Name: "mine"})
	got, err := app.ListUserTokens(ctx, f.Deps, root, alice.UserID)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := app.ListTokens(ctx, f.Deps, alice)
	if len(got) != 2 || got[0].ID != second.ID || got[1].ID != first.ID || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}
