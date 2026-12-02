package app_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestLocalAdminEnabled(t *testing.T) {
	f := newFixture()
	if on, err := app.LocalAdminEnabled(ctx, f.Deps); err != nil || on {
		t.Fatalf("no people: on = %v err = %v", on, err)
	}
	person(t, f, "alice", true)
	if on, err := app.LocalAdminEnabled(ctx, f.Deps); err != nil || on {
		t.Fatalf("other person: on = %v err = %v", on, err)
	}
	person(t, f, app.LocalAdminSub, true)
	if on, err := app.LocalAdminEnabled(ctx, f.Deps); err != nil || !on {
		t.Fatalf("enabled: on = %v err = %v", on, err)
	}
	for i := range f.Store.users {
		if f.Store.users[i].OIDCSub == app.LocalAdminSub {
			f.Store.users[i].Disabled = true
		}
	}
	if on, err := app.LocalAdminEnabled(ctx, f.Deps); err != nil || on {
		t.Fatalf("disabled: on = %v err = %v", on, err)
	}
}

type failingFind struct {
	app.UserRepository
	err error
}

func (r *failingFind) FindBySub(context.Context, string) (*domain.User, error) { return nil, r.err }

func TestLocalAdminEnabledReturnsTheStoreError(t *testing.T) {
	f := newFixture()
	boom := errors.New("boom")
	f.Deps.Users = &failingFind{UserRepository: f.Deps.Users, err: boom}
	if _, err := app.LocalAdminEnabled(ctx, f.Deps); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}
