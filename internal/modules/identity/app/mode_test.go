package app_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// The directory mode: with it off a linked person is treated as anyone; the mark stays.

func TestDirectoryModeIsOffUntilEnabledAndNilIsOff(t *testing.T) {
	var nilMode *app.DirectoryMode
	if nilMode.On() {
		t.Fatal("nil mode on")
	}
	m := &app.DirectoryMode{}
	if m.On() {
		t.Fatal("on by default")
	}
	m.Enable()
	if !m.On() {
		t.Fatal("not on after Enable")
	}
}

// Mode off: the claim decides a linked person's groups, role, name and email, and a sign-in lifts
// their suspension as anyone's.
func TestCompleteOIDCLoginOfALinkedPersonWithTheModeOff(t *testing.T) {
	f := newFixture()
	email := "directory@example.com"
	at := f.Clock.Now().Add(-time.Hour)
	f.seed(domain.User{
		ID: "m", OIDCSub: "sub-1", Name: "Directory Name", Email: &email, Groups: []string{"dev"},
		Role: domain.RoleMember, DirectoryManaged: true, DirectoryActive: true, AccessSuspendedAt: &at,
	})
	if _, _, err := oidcLogin(t, f, claims("mcp-admins"), "/"); err != nil {
		t.Fatal(err)
	}
	u := onlyUser(t, f)
	if u.Role != domain.RoleAdmin || !slices.Equal(u.Groups, []string{"mcp-admins"}) || u.Name == "Directory Name" ||
		u.AccessSuspendedAt != nil || !u.DirectoryManaged {
		t.Fatalf("stored %+v", u)
	}
	if len(f.Audit.Actions("user.groups_changed")) != 1 {
		t.Fatalf("audit %+v", f.Audit)
	}
}

// Mode off: a refused sign-in of a linked person suspends them, as anyone's.
func TestCompleteOIDCLoginRefusalSuspendsALinkedPersonWithTheModeOff(t *testing.T) {
	f := newFixture()
	f.seed(domain.User{
		ID: "m", OIDCSub: "sub-1", Name: "m", Groups: []string{"mcp-users"},
		Role: domain.RoleMember, DirectoryManaged: true, DirectoryActive: true,
	})
	_, _, err := oidcLogin(t, f, claims("dev"), "/")
	_ = wantCode(t, err, domain.CodeNotAllowed)
	if u := onlyUser(t, f); u.AccessSuspendedAt == nil {
		t.Fatalf("not suspended %+v", u)
	}
}

// Mode off: a link lifts a linked person's suspension.
func TestCompleteLinkLoginLiftsALinkedSuspensionWithTheModeOff(t *testing.T) {
	f := newFixture()
	user := person(t, f, "alice", false)
	link := issue(t, f, "alice")
	at := f.Clock.Now().Add(-time.Hour)
	u := f.Store.userByID(user.ID)
	u.DirectoryManaged, u.DirectoryActive, u.AccessSuspendedAt = true, true, &at
	if _, err := redeem(f, link.Code.Reveal(), "203.0.113.7"); err != nil {
		t.Fatal(err)
	}
	if f.Store.userByID(user.ID).AccessSuspendedAt != nil {
		t.Fatal("still suspended")
	}
	restored := f.lastWrite(t).Audit
	if len(restored) != 1 || restored[0].Action != "auth.access_restored" {
		t.Fatalf("records %+v", restored)
	}
}

// Mode off: create-user takes a role flag for a linked person and lifts the suspension.
func TestProvisionUserOfALinkedPersonWithTheModeOff(t *testing.T) {
	f := newFixture()
	at := f.Clock.Now().Add(-time.Hour)
	f.seed(domain.User{
		ID: "m", OIDCSub: "sub-m", Name: "m", Groups: []string{"mcp-users"}, Role: domain.RoleMember,
		DirectoryManaged: true, DirectoryActive: true, AccessSuspendedAt: &at,
	})
	res, err := app.ProvisionUser(ctx, f.Deps, app.ProvisionInput{Sub: "sub-m", Name: "Other", Role: app.RoleAdmin})
	if err != nil || res.Role != domain.RoleAdmin {
		t.Fatalf("%+v %v", res, err)
	}
	u := f.Store.userByID("m")
	if u.Name != "Other" || u.AccessSuspendedAt != nil || !u.DirectoryManaged {
		t.Fatalf("stored %+v", u)
	}
}

// Mode off: the admin disables and enables a linked person plainly (user.disable), and the enable
// clears the directory's deactivation; disabling keeps them blocked for when the mode is on again.
func TestSetDisabledOfALinkedPersonWithTheModeOff(t *testing.T) {
	f := newFixture()
	f.linked("m", "mcp-users")
	setDisabled(t, f, "m", true)
	if m := f.Store.userByID("m"); !m.Disabled || !m.Blocked || !slices.Contains(f.Store.calls, "users.disableTx") {
		t.Fatalf("disable %+v %v", m, f.Store.calls)
	}
	wantAdminRecordMeta(t, f, "m", "user.disable")
	f.Store.userByID("m").DirectoryActive = false
	setDisabled(t, f, "m", false)
	if m := f.Store.userByID("m"); m.Disabled || m.Blocked || !m.DirectoryActive || !m.DirectoryManaged {
		t.Fatalf("enable %+v", m)
	}
	wantAdminRecordMeta(t, f, "m", "user.disable")
	if slices.Contains(f.Store.calls, "directory.setBlocked") {
		t.Fatalf("blocked: %v", f.Store.calls)
	}
}

// wantAdminRecordMeta checks the last write's one record: action by root about id, with meta.
func wantAdminRecordMeta(t *testing.T, f *fixture, id, action string) {
	t.Helper()
	recs := f.lastWrite(t).Audit
	if len(recs) != 1 || recs[0].Action != action || recs[0].ActorID == nil || *recs[0].ActorID != "root" || *recs[0].Target != id {
		t.Fatalf("records %+v", recs)
	}
}

// The admin's list: directoryManaged is "the provider owns them now", linked the mark.
func TestUserSummaryFollowsTheMode(t *testing.T) {
	f := newFixture()
	f.linked("m", "mcp-users")
	rows, err := app.ListUsers(ctx, f.Deps, adminPrincipal("root"))
	if err != nil || len(rows) != 1 || rows[0].DirectoryManaged || !rows[0].Linked {
		t.Fatalf("mode off %+v %v", rows, err)
	}
	f.directoryModeOn()
	rows, _ = app.ListUsers(ctx, f.Deps, adminPrincipal("root"))
	if !rows[0].DirectoryManaged || !rows[0].Linked {
		t.Fatalf("mode on %+v", rows)
	}
}

// Unlink: admins only; unknown and unlinked people not_found; the mark, block and deactivation
// dropped in one write with user.directory_unlinked, disabled as it was; provisioning the subject
// links them again.
func TestUnlinkDirectoryPerson(t *testing.T) {
	for _, mode := range []bool{false, true} {
		f := newFixture()
		if mode {
			f.directoryModeOn()
		}
		m := f.linked("m", "mcp-users")
		u := f.Store.userByID("m")
		u.Blocked, u.DirectoryActive, u.Disabled = true, false, true
		f.seed(domain.User{ID: "p", OIDCSub: "p", Name: "p", Role: domain.RoleMember})

		_ = wantCode(t, app.UnlinkDirectoryPerson(ctx, f.Deps, ptrTo(member("x")), "m"), domain.CodeForbidden)
		e := wantCode(t, app.UnlinkDirectoryPerson(ctx, f.Deps, ptrTo(adminPrincipal("root")), "nobody"), domain.CodeNotFound)
		if e.Message != "user not found" {
			t.Fatalf("unknown %q", e.Message)
		}
		e = wantCode(t, app.UnlinkDirectoryPerson(ctx, f.Deps, ptrTo(adminPrincipal("root")), "p"), domain.CodeNotFound)
		if e.Message != "user is not linked to the identity provider" {
			t.Fatalf("unlinked %q", e.Message)
		}
		if len(f.Store.writes) != 0 {
			t.Fatalf("writes %+v", f.Store.writes)
		}

		if err := app.UnlinkDirectoryPerson(ctx, f.Deps, ptrTo(adminPrincipal("root")), "m"); err != nil {
			t.Fatal(err)
		}
		if u := f.Store.userByID("m"); u.DirectoryManaged || u.Blocked || !u.DirectoryActive || !u.Disabled {
			t.Fatalf("mode %v: %+v", mode, u)
		}
		recs := f.lastWrite(t).Audit
		if f.lastWrite(t).Op != "directory.unlink" || len(recs) != 1 || recs[0].Action != "user.directory_unlinked" ||
			*recs[0].ActorID != "root" || *recs[0].Target != "m" || recs[0].Meta["sub"] != m.OIDCSub || recs[0].Meta["via"] != nil {
			t.Fatalf("records %+v", recs)
		}

		// The directory provisions the same subject: linked again (the existing adopt path).
		res, err := app.ProvisionDirectoryPerson(ctx, f.Deps, app.DirectoryPerson{Sub: m.OIDCSub, Name: "m", Active: true})
		if err != nil || res.UserID != "m" || !f.Store.userByID("m").DirectoryManaged {
			t.Fatalf("relink %+v %v", res, err)
		}
	}
}

// The operator's unlink by sub: no actor, via cli; unknown and unlinked subs not_found.
func TestUnlinkDirectoryPersonBySub(t *testing.T) {
	f := newFixture()
	f.linked("m", "mcp-users")
	f.seed(domain.User{ID: "p", OIDCSub: "p", Name: "p", Role: domain.RoleMember})
	if e := wantCode(t, app.UnlinkDirectoryPersonBySub(ctx, f.Deps, "nobody"), domain.CodeNotFound); e.Message != "user not found" {
		t.Fatalf("unknown %q", e.Message)
	}
	if e := wantCode(t, app.UnlinkDirectoryPersonBySub(ctx, f.Deps, "p"), domain.CodeNotFound); e.Message != domain.NotLinkedMessage {
		t.Fatalf("unlinked %q", e.Message)
	}
	if err := app.UnlinkDirectoryPersonBySub(ctx, f.Deps, " sub-m "); err != nil {
		t.Fatal(err)
	}
	recs := f.lastWrite(t).Audit
	if len(recs) != 1 || recs[0].ActorID != nil || *recs[0].Target != "m" || recs[0].Meta["via"] != "cli" || recs[0].Meta["sub"] != "sub-m" {
		t.Fatalf("records %+v", recs)
	}
}

// A store that finds no linked row (unlinked meanwhile) is not_found; its errors and the reads'
// are returned as they are.
func TestUnlinkDirectoryPersonStoreOutcomes(t *testing.T) {
	f := newFixture()
	f.linked("m", "mcp-users")
	d := f.Deps
	d.Directory = goneDirectory{DirectoryRepository: f.Deps.Directory}
	if e := wantCode(t, app.UnlinkDirectoryPerson(ctx, d, ptrTo(adminPrincipal("root")), "m"), domain.CodeNotFound); e.Message != domain.NotLinkedMessage {
		t.Fatalf("gone %q", e.Message)
	}
	d.Directory = goneDirectory{DirectoryRepository: f.Deps.Directory, err: errBoom}
	if err := app.UnlinkDirectoryPerson(ctx, d, ptrTo(adminPrincipal("root")), "m"); !errors.Is(err, errBoom) {
		t.Fatalf("err %v", err)
	}
	d = f.Deps
	d.Users = faultyUsers{UserRepository: f.Deps.Users, f: faults{"users.FindByID": true, "users.FindBySub": true}}
	if err := app.UnlinkDirectoryPerson(ctx, d, ptrTo(adminPrincipal("root")), "m"); !errors.Is(err, errBoom) {
		t.Fatalf("read err %v", err)
	}
	if err := app.UnlinkDirectoryPersonBySub(ctx, d, "sub-m"); !errors.Is(err, errBoom) {
		t.Fatalf("read by sub err %v", err)
	}
}

func ptrTo[T any](v T) *T { return &v }
