//go:build integration

package infra

import (
	"context"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
)

// The SQL count is domain.IsActivePerson: enabled people who signed in; service accounts (enabled or disabled) and
// disabled people are left out.
func TestCountEnabledPeopleCountsEnabledPeopleOnly(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	count := func() int {
		t.Helper()
		return must(a.Users.CountEnabledPeople(ctx))
	}
	if n := count(); n != 0 {
		t.Fatalf("empty: %d", n)
	}
	ann := newUser(t, a, "ann")
	newUser(t, a, "bob")
	bot, _, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: "svc-bot", Name: "bot", At: t0}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 2 {
		t.Fatalf("two people and a service account: %d", n)
	}
	if _, err := a.Users.SetDisabled(ctx, ann.ID, true, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Users.SetDisabled(ctx, bot.ID, true, false, nil); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 1 {
		t.Fatalf("ann disabled: %d", n)
	}
	// A person who never signed in (pre-provisioned by a directory) is not counted.
	cy := newUser(t, a, "cy")
	if _, err := pool.Exec(ctx, `update identity.users set last_login_at = null where id = $1`, cy.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 1 {
		t.Fatalf("cy never signed in: %d", n)
	}
}
