//go:build integration

package infra

import (
	"cmp"
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestTokensOfServiceAccounts(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)
	bot := func(sub, name string) domain.User {
		t.Helper()
		u, created, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: sub, Name: name, Groups: []string{}, At: t0}, nil)
		if err != nil || !created {
			t.Fatalf("%s: created %v, err %v", sub, created, err)
		}
		return u
	}
	hashes := 0
	token := func(userID, name string, expires time.Time) string {
		t.Helper()
		hashes++
		return must(a.Tokens.Insert(ctx, app.NewToken{
			UserID: userID, Name: name, Prefix: "sk_x", Hash: fmt.Sprintf("%064d", hashes),
			CreatedAt: t0, ExpiresAt: expires,
		}, nil)).ID
	}
	day := 24 * time.Hour
	person := newUser(t, a, "person")
	one, two, off := bot("svc-one", "One"), bot("svc-two", "Two"), bot("svc-off", "Off")
	token(person.ID, "ci", t0.Add(day))
	token(off.ID, "ci", t0.Add(day))
	live, revoked := token(one.ID, "ci", t0.Add(day)), token(one.ID, "gone", t0.Add(2*day))
	token(one.ID, "long ago", t0.Add(-14*day-time.Microsecond))
	edge := token(two.ID, "ci", t0.Add(-14*day))
	used, revokedAt := t0.Add(time.Minute), t0.Add(time.Hour)
	if err := a.Tokens.Touch(ctx, live, used); err != nil {
		t.Fatal(err)
	}
	if err := a.Tokens.Revoke(ctx, revoked, revokedAt, nil); err != nil {
		t.Fatal(err)
	}
	if ok := must(a.Users.SetDisabled(ctx, off.ID, true, false, nil)); !ok {
		t.Fatal("not disabled")
	}

	// since has nanoseconds, the column has not: the border stays in.
	got := must(a.Tokens.ListOfServiceAccounts(ctx, t0.Add(-14*day+500*time.Nanosecond)))
	slices.SortFunc(got, func(x, y domain.ServiceToken) int { return cmp.Compare(x.ExpiresAt.Unix(), y.ExpiresAt.Unix()) })
	want := []domain.ServiceToken{
		{TokenID: edge, UserID: two.ID, UserName: "Two", Name: "ci", CreatedAt: t0, ExpiresAt: t0.Add(-14 * day)},
		{TokenID: live, UserID: one.ID, UserName: "One", Name: "ci", CreatedAt: t0, ExpiresAt: t0.Add(day), LastUsedAt: &used},
		{TokenID: revoked, UserID: one.ID, UserName: "One", Name: "gone", CreatedAt: t0, ExpiresAt: t0.Add(2 * day), RevokedAt: &revokedAt},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}
