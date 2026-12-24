package app_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestAccessSubjects(t *testing.T) {
	f := newFixture()
	at := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	root := domain.Principal{UserID: "root", Role: domain.RoleAdmin}
	f.seed(domain.User{ID: "ann", Name: "Ann", Role: domain.RoleMember, Groups: []string{"dev"}, LocalGroups: []string{"local:ops"}, LastLoginAt: &at})
	f.seed(domain.User{ID: "scim", Name: "Sam", Groups: []string{"dev"}, LocalGroups: []string{"local:ops"}, DirectoryManaged: true, DirectoryActive: true})
	f.seed(domain.User{ID: "bot", Name: "Bot", Kind: domain.KindService, Disabled: true, AccessSuspendedAt: &at})
	f.seed(domain.User{ID: "out", Name: "Out", AccessSuspendedAt: &at})

	ids := []string{"ann", "scim", "bot", "out", "ghost"}
	got, err := app.AccessSubjects(ctx, f.Deps, root, ids)
	if err != nil || len(got) != 4 {
		t.Fatalf("got %+v %v", got, err)
	}
	ann := got["ann"]
	if !slices.Equal(ann.Principal.Groups, []string{"dev", "local:ops"}) || ann.Kind != domain.KindPerson || ann.Disabled || ann.Suspended || !ann.LastLoginAt.Equal(at) {
		t.Errorf("ann %+v", ann)
	}
	if ann.Principal.Via != "" {
		t.Errorf("a subject must not pass for a request: via %q", ann.Principal.Via)
	}
	if bot := got["bot"]; !bot.Disabled || bot.Suspended || bot.Kind != domain.KindService {
		t.Errorf("a service account is never suspended: %+v", bot)
	}
	if !got["out"].Suspended {
		t.Errorf("out %+v", got["out"])
	}
	if p := got["scim"].Principal; p.ProviderOwned || !slices.Contains(p.Groups, "local:ops") {
		t.Errorf("with the directory mode off: %+v", p)
	}
	f.directoryModeOn()
	got, _ = app.AccessSubjects(ctx, f.Deps, root, ids)
	if p := got["scim"].Principal; !p.ProviderOwned || !slices.Equal(p.Groups, []string{"dev"}) {
		t.Errorf("only the provider's groups count: %+v", p)
	}

	_, err = app.AccessSubjects(ctx, f.Deps, ann.Principal, ids)
	_ = wantCode(t, err, domain.CodeForbidden)
	f.Deps.Users = faultyUsers{f.Deps.Users, faults{"users.FindByIDs": true}}
	if got, err := app.AccessSubjects(ctx, f.Deps, root, nil); err != nil || len(got) != 0 {
		t.Errorf("no ids read nothing: %v %v", got, err)
	}
	if _, err := app.AccessSubjects(ctx, f.Deps, root, ids); !errors.Is(err, errBoom) {
		t.Errorf("failure: %v", err)
	}
}
