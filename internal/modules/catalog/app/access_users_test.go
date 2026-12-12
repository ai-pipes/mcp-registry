package app_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

const (
	alice = "0b9f7c1e-2d4a-4c6b-9e8f-1a2b3c4d5e6f"
	bob   = "7d3e5f60-1a2b-4c3d-8e4f-5a6b7c8d9e0f"
	ghost = "11111111-2222-4333-8444-555555555555"
)

func people(groups []string, users ...string) domain.Access {
	return domain.Access{Kind: domain.AccessGroups, Groups: groups, Users: users}
}

func person(id string, groups ...string) identity.Principal {
	if groups == nil {
		groups = []string{}
	}
	return identity.Principal{UserID: id, Role: identity.RoleMember, Groups: groups}
}

// A server granted to a named person is theirs to see and use, and nobody else's (bar admins).
func TestAServerGrantedToAPersonIsTheirs(t *testing.T) {
	h := newHarness()
	h.people.known[alice] = true
	v, err := app.CreateServer(ctx, h.deps, createCmd("gitea", nil, func(f *app.ServerFields) { f.Access = people([]string{}, alice) }))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(v.Access, people([]string{}, alice)) {
		t.Fatalf("view access: %+v", v.Access)
	}
	if !reflect.DeepEqual(h.people.asked, [][]string{{alice}}) {
		t.Fatalf("asked: %v", h.people.asked)
	}
	see := func(p identity.Principal) bool {
		list, err := app.ListServersFor(ctx, h.deps, p)
		if err != nil {
			t.Fatal(err)
		}
		return len(list) == 1
	}
	if !see(person(alice)) {
		t.Error("the named person does not see the server")
	}
	if see(person(bob)) {
		t.Error("another person sees the server")
	}
	if !see(admin) {
		t.Error("an admin does not see the server")
	}
	if _, err := app.GetServerForUpstream(ctx, h.deps, "gitea"); err != nil {
		t.Fatal(err)
	}
	catalog, err := app.ListCatalogFor(ctx, h.deps, person(alice))
	if err != nil || len(catalog) != 1 {
		t.Fatalf("catalog: %v %v", catalog, err)
	}
}

// Owner decision of 2026-12-12: a person the identity provider owns is matched by groups only, so a
// grant by name does not open a server to them; their groups still do.
func TestAGrantByNameDoesNotApplyToAPersonTheProviderOwns(t *testing.T) {
	h := newHarness()
	h.people.known[alice] = true
	if _, err := app.CreateServer(ctx, h.deps, createCmd("gitea", nil, func(f *app.ServerFields) { f.Access = people([]string{"eng"}, alice) })); err != nil {
		t.Fatal(err)
	}
	see := func(p identity.Principal) bool {
		list, err := app.ListServersFor(ctx, h.deps, p)
		if err != nil {
			t.Fatal(err)
		}
		return len(list) == 1
	}
	owned := person(alice)
	owned.ProviderOwned = true
	if see(owned) {
		t.Error("a provider-owned person sees a server granted to them by name")
	}
	if !see(person(alice)) {
		t.Error("the same person, not provider-owned, does not see it")
	}
	owned.Groups = []string{"eng"}
	if !see(owned) {
		t.Error("a provider-owned person does not see a server open to their group")
	}
}

func TestUpdateServerRefusesAnUnknownPerson(t *testing.T) {
	h := newHarness()
	h.people.known[alice] = true
	h.mustCreate(t, "gitea", nil)
	h.clean()
	_, err := app.UpdateServer(ctx, h.deps, app.UpdateServerCommand{Principal: admin, Slug: "gitea", Fields: fields(func(f *app.ServerFields) {
		f.Access = people([]string{"dev"}, alice, ghost)
	})})
	wantError(t, err, "invalid_access", "unknown user "+ghost)
	if len(h.servers.writes) != 0 || len(*h.outbox) != 0 || len(h.audit.entries) != 0 {
		t.Fatal("a refused update changed something")
	}
	// The same on create: nothing is written.
	_, err = app.CreateServer(ctx, h.deps, createCmd("other", nil, func(f *app.ServerFields) { f.Access = people(nil, ghost) }))
	wantError(t, err, "invalid_access", "unknown user "+ghost)
	if _, ok := h.servers.rows["other"]; ok {
		t.Fatal("a refused create stored the server")
	}
}

// Only people the edit adds are looked up: one already granted stays even if the lookup no longer
// knows them, and an access without people asks nothing.
func TestUpdateServerLooksUpOnlyAddedPeople(t *testing.T) {
	h := newHarness()
	h.people.known[alice] = true
	h.people.known[bob] = true
	h.mustCreate(t, "gitea", nil, func(f *app.ServerFields) { f.Access = people(nil, alice) })
	h.people.asked = nil
	delete(h.people.known, alice)
	v, err := app.UpdateServer(ctx, h.deps, app.UpdateServerCommand{Principal: admin, Slug: "gitea", Fields: fields(func(f *app.ServerFields) {
		f.Access = people(nil, alice, bob)
	})})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(v.Access.Users, []string{alice, bob}) {
		t.Fatalf("users: %v", v.Access.Users)
	}
	if !reflect.DeepEqual(h.people.asked, [][]string{{bob}}) {
		t.Fatalf("asked: %v", h.people.asked)
	}
	h.people.asked = nil
	if _, err := app.UpdateServer(ctx, h.deps, app.UpdateServerCommand{Principal: admin, Slug: "gitea", Fields: fields()}); err != nil {
		t.Fatal(err)
	}
	if len(h.people.asked) != 0 {
		t.Fatalf("asked for an access without people: %v", h.people.asked)
	}
}

func TestPeopleLookupFailureIsTheError(t *testing.T) {
	h := newHarness()
	boom := errors.New("boom")
	h.people.err = boom
	_, err := app.CreateServer(ctx, h.deps, createCmd("gitea", nil, func(f *app.ServerFields) { f.Access = people(nil, alice) }))
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v", err)
	}
	if len(h.servers.rows) != 0 {
		t.Fatal("stored despite the failed lookup")
	}
}

// The contract's limits of access.users: UUIDs, at most 100; people alone are enough, and an
// access with neither is the reference's groups issue.
func TestAccessUsersContract(t *testing.T) {
	many := make([]string, 101)
	for i := range many {
		many[i] = fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
	}
	cases := []struct {
		name   string
		access domain.Access
		want   string
	}{
		{"people alone", people([]string{}, alice), ""},
		{"neither", people([]string{}), "access.groups: must have 1-100 items"},
		{"not a uuid", people(nil, alice, "bob"), "access.users.1: must be a UUID"},
		{"too many", people(nil, many...), "access.users: must have at most 100 items"},
		{"101 groups with people", people(numbered(101), alice), "access.groups: must have at most 100 items"},
	}
	for _, c := range cases {
		issues := app.ValidateServerFields(fields(func(f *app.ServerFields) { f.Access = c.access }))
		got := ""
		if len(issues) > 0 {
			got = issues[0].Path + ": " + issues[0].Message
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// Upper-case ids are accepted and stored in lower case.
	h := newHarness()
	h.people.known[alice] = true
	v, err := app.CreateServer(ctx, h.deps, createCmd("gitea", nil, func(f *app.ServerFields) { f.Access = people(nil, strings.ToUpper(alice)) }))
	if err != nil || !reflect.DeepEqual(v.Access.Users, []string{alice}) {
		t.Fatalf("upper case: %+v %v", v.Access, err)
	}
}
