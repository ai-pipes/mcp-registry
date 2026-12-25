package app_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// seed stores u as it is and returns it.
func (f *fixture) seed(u domain.User) domain.User {
	if u.Kind == "" {
		u.Kind = domain.KindPerson
	}
	if u.Groups == nil {
		u.Groups = []string{}
	}
	f.Store.users = append(f.Store.users, &u)
	return u
}

// linked is a directory-managed person whose groups the directory has set (role by the fixture's
// policy).
func (f *fixture) linked(id string, groups ...string) domain.User {
	role, ok := domain.AccessFor(groups, f.Deps.Policy)
	if !ok {
		role = domain.RoleMember
	}
	return f.seed(domain.User{ID: id, OIDCSub: "sub-" + id, Name: id, Groups: groups, Role: role, DirectoryManaged: true, DirectoryActive: true, DirectoryGroupsSet: true})
}

// wantSCIMRecords checks that every record of the last write is the directory's: no actor, via scim,
// target id, the actions in order.
func wantSCIMRecords(t *testing.T, f *fixture, id string, actions ...string) []kernel.AuditEntry {
	t.Helper()
	w := f.lastWrite(t)
	got := []string{}
	for _, e := range w.Audit {
		if e.ActorID != nil || e.Via != kernel.AuditViaSCIM || e.Target == nil || *e.Target != id {
			t.Fatalf("record %+v", e)
		}
		got = append(got, e.Action)
	}
	if !slices.Equal(got, actions) {
		t.Fatalf("actions %v, want %v", got, actions)
	}
	return w.Audit
}

func TestProvisionDirectoryPersonCreates(t *testing.T) {
	ctx := context.Background()
	f := newFixture()
	email := " ann@example.com "
	res, err := app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: " oid-1 ", Name: " Ann ", Email: &email, Active: true})
	if err != nil || !res.Created || res.UserID == "" {
		t.Fatalf("%+v %v", res, err)
	}
	u := f.Store.userByID(res.UserID)
	if u.OIDCSub != "oid-1" || u.Name != "Ann" || *u.Email != "ann@example.com" || u.Role != domain.RoleMember ||
		len(u.Groups) != 0 || u.LastLoginAt != nil || !u.DirectoryManaged || !u.DirectoryActive || u.Disabled ||
		u.AccessSuspendedAt != nil {
		t.Fatalf("stored %+v", u)
	}
	recs := wantSCIMRecords(t, f, res.UserID, "user.create")
	if !reflect.DeepEqual(recs[0].Meta, map[string]any{"sub": "oid-1", "via": "scim", "active": true}) {
		t.Fatalf("meta %v", recs[0].Meta)
	}

	// Inactive from the start: stored disabled.
	res, err = app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: "oid-2", Name: "Bob"})
	if err != nil || !f.Store.userByID(res.UserID).Disabled || f.Store.userByID(res.UserID).DirectoryActive {
		t.Fatalf("inactive: %+v %v", f.Store.userByID(res.UserID), err)
	}

	// A repeat returns the person and writes nothing.
	writes := len(f.Store.writes)
	again, err := app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: "oid-1", Name: "Ann", Active: true})
	if err != nil || again.Created || again.UserID != u.ID || len(f.Store.writes) != writes {
		t.Fatalf("repeat %+v %v", again, err)
	}
}

func TestProvisionDirectoryPersonAdoptsByExactSub(t *testing.T) {
	ctx := context.Background()
	f := newFixture()
	email := "ann@example.com"
	ann := f.seed(domain.User{ID: "ann", OIDCSub: "oid-ann", Name: "Ann", Email: &email, Role: domain.RoleAdmin, Groups: []string{"mcp-admins"}, DirectoryActive: true})
	// Same email, another subject: never adopted, a new person.
	other, err := app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: "oid-x", Name: "Ann", Email: &email, Active: true})
	if err != nil || !other.Created || other.UserID == ann.ID {
		t.Fatalf("by email: %+v %v", other, err)
	}
	res, err := app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: "oid-ann", Name: "Ann", Active: true})
	if err != nil || res.Created || res.UserID != ann.ID {
		t.Fatalf("%+v %v", res, err)
	}
	u := f.Store.userByID(ann.ID)
	if !u.DirectoryManaged || u.Role != domain.RoleAdmin || !slices.Equal(u.Groups, []string{"mcp-admins"}) || u.Blocked {
		t.Fatalf("adopted %+v", u)
	}
	recs := wantSCIMRecords(t, f, ann.ID, "user.directory_linked")
	if !reflect.DeepEqual(recs[0].Meta, map[string]any{"sub": "oid-ann"}) {
		t.Fatalf("meta %v", recs[0].Meta)
	}

	// An admin had disabled Bob: linking keeps that as a block the directory cannot lift.
	f.seed(domain.User{ID: "bob", OIDCSub: "oid-bob", Name: "Bob", Disabled: true, DirectoryActive: true})
	if _, err := app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: "oid-bob", Name: "Bob", Active: true}); err != nil {
		t.Fatal(err)
	}
	if b := f.Store.userByID("bob"); !b.Blocked || !b.Disabled {
		t.Fatalf("bob %+v", b)
	}
	if err := app.SetDirectoryActive(ctx, f.Deps, "bob", true); err != nil || !f.Store.userByID("bob").Disabled {
		t.Fatalf("block lifted: %v", err)
	}
}

func TestProvisionDirectoryPersonRefusals(t *testing.T) {
	ctx := context.Background()
	f := newFixture()
	f.seed(domain.User{ID: "svc", OIDCSub: "svc-bot", Name: "bot", Kind: domain.KindService})
	_, err := app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: "svc-bot", Name: "Bot", Active: true})
	_ = wantCode(t, err, domain.CodeServiceAccount)
	_, err = app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: " local-admin ", Name: "Admin", Active: true})
	if de := wantCode(t, err, domain.CodeInvalidInput); de.Message != "local-admin cannot be provisioned by the directory" {
		t.Fatalf("message %q", de.Message)
	}
	_, err = app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: " ", Name: "Bot"})
	_ = wantCode(t, err, domain.CodeInvalidInput)
	_, err = app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: "s", Name: " "})
	_ = wantCode(t, err, domain.CodeInvalidInput)
	if len(f.Store.writes) != 0 {
		t.Fatalf("writes %v", f.Store.writes)
	}
	f.Audit.Fail = errBoom
	if _, err := app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: "s", Name: "S"}); !errors.Is(err, errBoom) {
		t.Fatalf("audit failure: %v", err)
	}
	if u, _ := f.Deps.Users.FindBySub(ctx, "s"); u != nil {
		t.Fatal("stored despite the failed audit")
	}
}

func TestApplyDirectoryGroupsRefusesToRemoveTheLastAdmins(t *testing.T) {
	ctx := context.Background()
	f := newFixture()
	f.linked("a", "mcp-admins")
	f.linked("b", "mcp-admins")
	f.linked("m", "mcp-users")
	err := app.ApplyDirectoryGroups(ctx, f.Deps, []app.DirectoryGroups{
		{UserID: "m", Groups: []string{"mcp-users", "dev"}},
		{UserID: "a", Groups: []string{"mcp-users"}},
		{UserID: "b", Groups: []string{"mcp-users"}},
	})
	if de := wantCode(t, err, domain.CodeLastAdmin); de.Message != "the change would leave no active admin" {
		t.Fatalf("message %q", de.Message)
	}
	if f.Store.directoryWrites() != 0 || f.Store.userByID("a").Role != domain.RoleAdmin || len(f.Store.userByID("m").Groups) != 1 {
		t.Fatal("the refused batch wrote")
	}
	// One of the two may go.
	if err := app.ApplyDirectoryGroups(ctx, f.Deps, []app.DirectoryGroups{{UserID: "a", Groups: []string{"mcp-users"}}}); err != nil {
		t.Fatal(err)
	}
	if f.Store.userByID("a").Role != domain.RoleMember {
		t.Fatal("not demoted")
	}
	recs := wantSCIMRecords(t, f, "a", "user.role_changed", "user.groups_changed")
	if !reflect.DeepEqual(recs[0].Meta, map[string]any{"from": "admin", "to": "member"}) {
		t.Fatalf("role meta %v", recs[0].Meta)
	}
	// An admin outside the directory keeps the gateway running: the last linked one may go.
	f.seed(domain.User{ID: "z", Role: domain.RoleAdmin, DirectoryActive: true})
	if err := app.ApplyDirectoryGroups(ctx, f.Deps, []app.DirectoryGroups{{UserID: "b", Groups: []string{}}}); err != nil {
		t.Fatal(err)
	}
}

func TestApplyDirectoryGroupsSuspendsAndLifts(t *testing.T) {
	ctx := context.Background()
	f := newFixture()
	f.linked("a", "mcp-admins")
	f.linked("m", "mcp-users", "dev")
	if err := app.ApplyDirectoryGroups(ctx, f.Deps, []app.DirectoryGroups{{UserID: "m", Groups: []string{"dev"}}}); err != nil {
		t.Fatal(err)
	}
	m := f.Store.userByID("m")
	if m.AccessSuspendedAt == nil || !m.AccessSuspendedAt.Equal(f.Clock.Now()) || !slices.Equal(m.Groups, []string{"dev"}) {
		t.Fatalf("suspended %+v", m)
	}
	recs := wantSCIMRecords(t, f, "m", "user.groups_changed", "auth.access_suspended")
	if !reflect.DeepEqual(recs[1].Meta, map[string]any{"reason": "scim"}) {
		t.Fatalf("meta %v", recs[1].Meta)
	}
	if suspended, err := app.IsAccessSuspended(ctx, f.Deps, "m"); err != nil || !suspended {
		t.Fatalf("IsAccessSuspended %v %v", suspended, err)
	}
	if err := app.ApplyDirectoryGroups(ctx, f.Deps, []app.DirectoryGroups{{UserID: "m", Groups: []string{"dev", "mcp-users"}}}); err != nil {
		t.Fatal(err)
	}
	if f.Store.userByID("m").AccessSuspendedAt != nil {
		t.Fatal("not lifted")
	}
	recs = wantSCIMRecords(t, f, "m", "user.groups_changed", "auth.access_restored")
	if !reflect.DeepEqual(recs[1].Meta, map[string]any{"via": "scim"}) {
		t.Fatalf("meta %v", recs[1].Meta)
	}
	// The same set again writes nothing.
	writes := f.Store.directoryWrites()
	if err := app.ApplyDirectoryGroups(ctx, f.Deps, []app.DirectoryGroups{{UserID: "m", Groups: []string{"mcp-users", "dev"}}}); err != nil || f.Store.directoryWrites() != writes {
		t.Fatalf("repeat: %v", err)
	}
}

func TestApplyDirectoryGroupsRefusals(t *testing.T) {
	ctx := context.Background()
	f := newFixture()
	f.linked("m", "mcp-users")
	f.seed(domain.User{ID: "plain", Groups: []string{"mcp-users"}, Role: domain.RoleMember, DirectoryActive: true})
	f.seed(domain.User{ID: "svc", Kind: domain.KindService, DirectoryManaged: true})
	_ = wantCode(t, app.ApplyDirectoryGroups(ctx, f.Deps, []app.DirectoryGroups{{UserID: "m", Groups: []string{"local:ops"}}}), domain.CodeInvalidInput)
	_ = wantCode(t, app.ApplyDirectoryGroups(ctx, f.Deps, []app.DirectoryGroups{{UserID: "m"}, {UserID: "m"}}), domain.CodeInvalidInput)
	for _, id := range []string{"plain", "svc", "nobody"} {
		_ = wantCode(t, app.ApplyDirectoryGroups(ctx, f.Deps, []app.DirectoryGroups{{UserID: "m", Groups: []string{"x"}}, {UserID: id}}), domain.CodeNotFound)
	}
	if f.Store.directoryWrites() != 0 {
		t.Fatal("wrote")
	}
	if err := app.ApplyDirectoryGroups(ctx, f.Deps, nil); err != nil {
		t.Fatal(err)
	}
	f.Audit.Fail = errBoom
	if err := app.ApplyDirectoryGroups(ctx, f.Deps, []app.DirectoryGroups{{UserID: "m", Groups: []string{"x"}}}); !errors.Is(err, errBoom) {
		t.Fatalf("audit failure: %v", err)
	}
	if !slices.Equal(f.Store.userByID("m").Groups, []string{"mcp-users"}) {
		t.Fatal("applied despite the failed audit")
	}
}

func TestUpdateDirectoryProfile(t *testing.T) {
	ctx := context.Background()
	f := newFixture()
	f.linked("m")
	f.seed(domain.User{ID: "plain", Name: "P"})
	email := "ann@example.com"
	if err := app.UpdateDirectoryProfile(ctx, f.Deps, "m", " Max ", &email); err != nil {
		t.Fatal(err)
	}
	if u := f.Store.userByID("m"); u.Name != "Max" || *u.Email != email {
		t.Fatalf("%+v", u)
	}
	recs := wantSCIMRecords(t, f, "m", "user.profile_changed")
	if !reflect.DeepEqual(recs[0].Meta, map[string]any{"fields": []string{"name", "email"}}) {
		t.Fatalf("meta %v", recs[0].Meta)
	}
	writes := f.Store.directoryWrites()
	if err := app.UpdateDirectoryProfile(ctx, f.Deps, "m", "Max", &email); err != nil || f.Store.directoryWrites() != writes {
		t.Fatalf("repeat: %v", err)
	}
	_ = wantCode(t, app.UpdateDirectoryProfile(ctx, f.Deps, "plain", "X", nil), domain.CodeNotFound)
	_ = wantCode(t, app.UpdateDirectoryProfile(ctx, f.Deps, "m", "", nil), domain.CodeInvalidInput)
}

func TestSetDirectoryActive(t *testing.T) {
	ctx := context.Background()
	f := newFixture()
	f.linked("a", "mcp-admins")
	f.linked("m", "mcp-users")
	f.Store.tokens = append(f.Store.tokens, &app.TokenRecord{ID: "t", UserID: "m"})
	if err := app.SetDirectoryActive(ctx, f.Deps, "m", false); err != nil {
		t.Fatal(err)
	}
	m := f.Store.userByID("m")
	if !m.Disabled || m.DirectoryActive || f.Store.tokens[0].RevokedAt == nil ||
		len(f.Store.disables) != 1 || f.Store.disables[0].by != "" {
		t.Fatalf("disabled %+v %+v", m, f.Store.disables)
	}
	recs := wantSCIMRecords(t, f, "m", "user.disable")
	if !reflect.DeepEqual(recs[0].Meta, map[string]any{"via": "scim"}) {
		t.Fatalf("meta %v", recs[0].Meta)
	}
	writes := f.Store.directoryWrites()
	if err := app.SetDirectoryActive(ctx, f.Deps, "m", false); err != nil || f.Store.directoryWrites() != writes {
		t.Fatalf("repeat: %v", err)
	}
	if err := app.SetDirectoryActive(ctx, f.Deps, "m", true); err != nil || f.Store.userByID("m").Disabled {
		t.Fatalf("enable: %v", err)
	}
	wantSCIMRecords(t, f, "m", "user.enable")

	// The last admin cannot be deactivated.
	_ = wantCode(t, app.SetDirectoryActive(ctx, f.Deps, "a", false), domain.CodeLastAdmin)
	if f.Store.userByID("a").Disabled {
		t.Fatal("disabled the last admin")
	}
	_ = wantCode(t, app.SetDirectoryActive(ctx, f.Deps, "nobody", false), domain.CodeNotFound)
}

// DirectoryPeopleOf reads several people at once: persons only, by id; service accounts and unknown
// ids are left out.
func TestDirectoryPeopleOfReadsPersonsOnly(t *testing.T) {
	ctx := context.Background()
	f := newFixture()
	f.linked("m", "mcp-users")
	f.seed(domain.User{ID: "p", OIDCSub: "sub-p", Name: "P", Role: domain.RoleMember, DirectoryActive: true})
	f.seed(domain.User{ID: "svc", OIDCSub: "svc-x", Kind: domain.KindService})
	got, err := app.DirectoryPeopleOf(ctx, f.Deps, []string{"m", "svc", "nobody", "p"})
	if err != nil || len(got) != 2 || !got["m"].DirectoryManaged || got["m"].Sub != "sub-m" || got["p"].DirectoryManaged || got["p"].UserID != "p" {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := app.DirectoryPeopleOf(ctx, f.Deps, nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("none: %#v %v", got, err)
	}
	failing := withFaults(f.Deps, faults{"users.FindByIDs": true})
	if _, err := app.DirectoryPeopleOf(ctx, failing, []string{"m"}); !errors.Is(err, errBoom) {
		t.Fatalf("store failure: %v", err)
	}
}

func TestDirectoryReads(t *testing.T) {
	ctx := context.Background()
	f := newFixture()
	f.linked("m", "mcp-users")
	f.seed(domain.User{ID: "svc", OIDCSub: "svc-x", Kind: domain.KindService})
	v, err := app.DirectoryPersonOf(ctx, f.Deps, "m")
	if err != nil || v.UserID != "m" || v.Sub != "sub-m" || !v.Active || !v.DirectoryManaged || !slices.Equal(v.Groups, []string{"mcp-users"}) {
		t.Fatalf("%+v %v", v, err)
	}
	_, err = app.DirectoryPersonOf(ctx, f.Deps, "svc")
	_ = wantCode(t, err, domain.CodeNotFound)
	_, err = app.DirectoryPersonOf(ctx, f.Deps, "nobody")
	_ = wantCode(t, err, domain.CodeNotFound)
	if p, err := app.DirectoryPersonBySub(ctx, f.Deps, "sub-m"); err != nil || p == nil || p.UserID != "m" {
		t.Fatalf("%+v %v", p, err)
	}
	for _, sub := range []string{"svc-x", "none"} {
		if p, err := app.DirectoryPersonBySub(ctx, f.Deps, sub); err != nil || p != nil {
			t.Fatalf("%s: %+v %v", sub, p, err)
		}
	}
}

// The directory links an enabled person as inactive: they are disabled in the same write.
func TestProvisionDirectoryPersonLinksAnInactivePersonDisabled(t *testing.T) {
	ctx := context.Background()
	f := newFixture()
	f.seed(domain.User{ID: "root", OIDCSub: "oid-root", Name: "Root", Role: domain.RoleAdmin, DirectoryActive: true})
	f.seed(domain.User{ID: "ann", OIDCSub: "oid-ann", Name: "Ann", Role: domain.RoleMember, DirectoryActive: true})
	f.Store.tokens = append(f.Store.tokens, &app.TokenRecord{ID: "t", UserID: "ann"})
	res, err := app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: "oid-ann", Name: "Ann", Active: false})
	if err != nil || res.Created || res.UserID != "ann" {
		t.Fatalf("%+v %v", res, err)
	}
	ann := f.Store.userByID("ann")
	if !ann.Disabled || ann.DirectoryActive || ann.Blocked || !ann.DirectoryManaged || f.Store.tokens[0].RevokedAt == nil ||
		len(f.Store.disables) != 1 || f.Store.disables[0].by != "" {
		t.Fatalf("ann %+v, disables %+v", ann, f.Store.disables)
	}
	recs := wantSCIMRecords(t, f, "ann", "user.directory_linked", "user.disable")
	if !reflect.DeepEqual(recs[1].Meta, map[string]any{"via": "scim"}) {
		t.Fatalf("meta %v", recs[1].Meta)
	}
	// The last active admin linked as inactive is refused, nothing written.
	writes := len(f.Store.writes)
	_, err = app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: "oid-root", Name: "Root", Active: false})
	_ = wantCode(t, err, domain.CodeLastAdmin)
	if root := f.Store.userByID("root"); root.Disabled || root.DirectoryManaged || len(f.Store.writes) != writes {
		t.Fatalf("root %+v", root)
	}
}

// An adopted person (an admin who signed in before the link) follows the sign-in claim until the
// directory sets their groups: a claim without the admin group demotes them and a claim outside
// the login group suspends them; from the first group push on the claim is ignored. The name and
// email are the directory's from the link on.
func TestAnAdoptedPersonFollowsTheClaimUntilTheFirstGroupPush(t *testing.T) {
	f := newFixture().directoryModeOn()
	f.linked("root", "mcp-admins")
	f.seed(domain.User{ID: "ann", OIDCSub: "sub-1", Name: "Ann", Role: domain.RoleAdmin, Groups: []string{"mcp-admins"}, DirectoryActive: true})
	if _, err := app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: "sub-1", Name: "Ann", Active: true}); err != nil {
		t.Fatal(err)
	}
	if u := f.Store.userByID("ann"); !u.DirectoryManaged || u.DirectoryGroupsSet {
		t.Fatalf("adopted %+v", u)
	}

	// Refused by the claim: suspended as anyone (the sign-in's suspension) ...
	_, _, err := oidcLogin(t, f, claims("dev"), "/")
	_ = wantCode(t, err, domain.CodeNotAllowed)
	if u := f.Store.userByID("ann"); u.AccessSuspendedAt == nil {
		t.Fatalf("not suspended %+v", u)
	}
	// ... and the next sign-in with access lifts it; the claim without the admin group demotes.
	if _, _, err := oidcLogin(t, f, claims("mcp-users"), "/"); err != nil {
		t.Fatal(err)
	}
	u := f.Store.userByID("ann")
	if u.Role != domain.RoleMember || !slices.Equal(u.Groups, []string{"mcp-users"}) || u.AccessSuspendedAt != nil || u.Name != "Ann" {
		t.Fatalf("after the claim %+v", u)
	}
	if n := len(f.Audit.Actions("auth.access_restored")); n != 1 {
		t.Fatalf("access_restored %d", n)
	}

	// The first push, also of the set the person holds, marks the groups the directory's.
	if err := app.ApplyDirectoryGroups(ctx, f.Deps, []app.DirectoryGroups{{UserID: "ann", Groups: []string{"mcp-admins"}}}); err != nil {
		t.Fatal(err)
	}
	if u := f.Store.userByID("ann"); !u.DirectoryGroupsSet || u.Role != domain.RoleAdmin {
		t.Fatalf("after the push %+v", u)
	}
	if _, _, err := oidcLogin(t, f, claims("mcp-users"), "/"); err != nil {
		t.Fatal(err)
	}
	if u := f.Store.userByID("ann"); u.Role != domain.RoleAdmin || !slices.Equal(u.Groups, []string{"mcp-admins"}) {
		t.Fatalf("claim not ignored %+v", u)
	}
}

// The first push of the groups a person already holds (also of none) still writes the marker,
// with no record; the same push again writes nothing.
func TestApplyDirectoryGroupsMarksAnUnchangedSet(t *testing.T) {
	f := newFixture()
	f.seed(domain.User{ID: "m", OIDCSub: "sub-m", Name: "m", Role: domain.RoleMember, Groups: []string{}, DirectoryManaged: true, DirectoryActive: true})
	writes := f.Store.directoryWrites()
	if err := app.ApplyDirectoryGroups(ctx, f.Deps, []app.DirectoryGroups{{UserID: "m", Groups: nil}}); err != nil {
		t.Fatal(err)
	}
	if !f.Store.userByID("m").DirectoryGroupsSet || f.Store.directoryWrites() != writes+1 || len(f.lastWrite(t).Audit) != 0 {
		t.Fatalf("marker %+v, writes %d", f.Store.userByID("m"), f.Store.directoryWrites()-writes)
	}
	if err := app.ApplyDirectoryGroups(ctx, f.Deps, []app.DirectoryGroups{{UserID: "m", Groups: nil}}); err != nil || f.Store.directoryWrites() != writes+1 {
		t.Fatalf("repeat wrote: %v", err)
	}
}

// A person the directory creates starts with the groups marked as the directory's; unlinking
// clears the marker, so a later re-link starts from the sign-in again.
func TestTheGroupMarkerOnCreateAndUnlink(t *testing.T) {
	f := newFixture().directoryModeOn()
	res, err := app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: "oid-new", Name: "New", Active: true})
	if err != nil || !f.Store.userByID(res.UserID).DirectoryGroupsSet {
		t.Fatalf("created %+v %v", f.Store.userByID(res.UserID), err)
	}
	if err := app.UnlinkDirectoryPersonBySub(ctx, f.Deps, "oid-new"); err != nil {
		t.Fatal(err)
	}
	if f.Store.userByID(res.UserID).DirectoryGroupsSet {
		t.Fatal("unlink kept the marker")
	}
	if _, err := app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: "oid-new", Name: "New", Active: true}); err != nil ||
		f.Store.userByID(res.UserID).DirectoryGroupsSet {
		t.Fatalf("relink %+v %v", f.Store.userByID(res.UserID), err)
	}
}

// An ar: name in a person's set is left out; the rest, a removal from the admin group included,
// applies to the whole batch.
func TestApplyDirectoryGroupsDropsEcosystemNamesAndAppliesTheRest(t *testing.T) {
	ctx := context.Background()
	f := newFixture()
	f.linked("a", "mcp-admins")
	f.linked("b", "mcp-admins", "mcp-users")
	f.linked("m", "mcp-users")
	log := &fakeWarnLog{}
	f.Deps.Logger = log
	if err := app.ApplyDirectoryGroups(ctx, f.Deps, []app.DirectoryGroups{
		{UserID: "b", Groups: []string{"ar:ops", "mcp-users"}},
		{UserID: "m", Groups: []string{"mcp-users", "dev"}},
	}); err != nil {
		t.Fatal(err)
	}
	if b := f.Store.userByID("b"); b.Role != domain.RoleMember || !slices.Equal(b.Groups, []string{"mcp-users"}) {
		t.Fatalf("b %+v", b)
	}
	if m := f.Store.userByID("m"); !slices.Equal(m.Groups, []string{"mcp-users", "dev"}) {
		t.Fatalf("m %+v", m)
	}
	if len(log.records) != 1 {
		t.Fatalf("warns %v", log.records)
	}
}
