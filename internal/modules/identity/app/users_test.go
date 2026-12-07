package app_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func adminPrincipal(id string) domain.Principal {
	return domain.Principal{UserID: id, Name: "root", Role: domain.RoleAdmin, Groups: []string{"mcp-admins"}, Via: domain.ViaSession}
}

// setDisabled is the admin root's POST /api/users/:id/disabled.
func setDisabled(t *testing.T, f *fixture, id string, disabled bool) {
	t.Helper()
	if err := app.SetDisabled(ctx, f.Deps, app.SetDisabledInput{Principal: adminPrincipal("root"), UserID: id, Disabled: disabled}); err != nil {
		t.Fatal(err)
	}
}

// wantAdminRecord checks the last write's one record: action by the admin root about id.
func wantAdminRecord(t *testing.T, f *fixture, id, action string) {
	t.Helper()
	w := f.lastWrite(t)
	if len(w.Audit) != 1 {
		t.Fatalf("records %+v", w.Audit)
	}
	e := w.Audit[0]
	if e.Action != action || e.ActorID == nil || *e.ActorID != "root" || e.Target == nil || *e.Target != id || e.Meta != nil {
		t.Fatalf("record %+v", e)
	}
}

// An admin's disable of a directory-managed person is a block the directory cannot lift, and an
// unblock lifts only the block (Review Focus 3).
func TestSetDisabledBlocksADirectoryManagedPerson(t *testing.T) {
	f := newFixture()
	f.linked("root", "mcp-admins")
	f.linked("m", "mcp-users")
	f.Store.tokens = append(f.Store.tokens, &app.TokenRecord{ID: "t", UserID: "m"})

	setDisabled(t, f, "m", true)
	m := f.Store.userByID("m")
	if !m.Blocked || !m.Disabled || !m.DirectoryActive || f.Store.tokens[0].RevokedAt == nil {
		t.Fatalf("blocked %+v", m)
	}
	if len(f.Store.disables) != 1 || f.Store.disables[0].by != "root" || f.Store.disables[0].userID != "m" {
		t.Fatalf("disables %+v", f.Store.disables)
	}
	wantAdminRecord(t, f, "m", "user.block")
	if slices.Contains(f.Store.calls, "users.disableTx") || slices.Contains(f.Store.calls, "users.setDisabled") {
		t.Fatalf("the plain disable ran: %v", f.Store.calls)
	}

	// The directory deactivates and activates again: the block holds.
	if err := app.SetDirectoryActive(ctx, f.Deps, "m", false); err != nil {
		t.Fatal(err)
	}
	if err := app.SetDirectoryActive(ctx, f.Deps, "m", true); err != nil {
		t.Fatal(err)
	}
	if m := f.Store.userByID("m"); !m.Disabled || !m.Blocked || !m.DirectoryActive {
		t.Fatalf("directory lifted the block: %+v", m)
	}

	// Deactivated by the directory, the unblock leaves them disabled.
	if err := app.SetDirectoryActive(ctx, f.Deps, "m", false); err != nil {
		t.Fatal(err)
	}
	setDisabled(t, f, "m", false)
	if m := f.Store.userByID("m"); !m.Disabled || m.Blocked || m.DirectoryActive {
		t.Fatalf("unblock while inactive: %+v", m)
	}
	wantAdminRecord(t, f, "m", "user.unblock")

	// Both lifted: enabled.
	if err := app.SetDirectoryActive(ctx, f.Deps, "m", true); err != nil {
		t.Fatal(err)
	}
	if m := f.Store.userByID("m"); m.Disabled || m.Blocked {
		t.Fatalf("both lifted: %+v", m)
	}

	// Blocking a person the directory already deactivated ends nothing more.
	if err := app.SetDirectoryActive(ctx, f.Deps, "m", false); err != nil {
		t.Fatal(err)
	}
	disables := len(f.Store.disables)
	setDisabled(t, f, "m", true)
	if m := f.Store.userByID("m"); !m.Blocked || !m.Disabled || len(f.Store.disables) != disables {
		t.Fatalf("block of an inactive person: %+v %d", m, len(f.Store.disables))
	}
	wantAdminRecord(t, f, "m", "user.block")
}

// An unlinked person is disabled and enabled exactly as before; refusals come before the read.
func TestSetDisabledOfAnUnlinkedPersonIsUnchanged(t *testing.T) {
	f := newFixture()
	f.seed(domain.User{ID: "p", OIDCSub: "p", Name: "p", Role: domain.RoleMember})
	setDisabled(t, f, "p", true)
	if p := f.Store.userByID("p"); !p.Disabled || p.Blocked || !slices.Contains(f.Store.calls, "users.disableTx") {
		t.Fatalf("%+v %v", p, f.Store.calls)
	}
	setDisabled(t, f, "p", false)
	if p := f.Store.userByID("p"); p.Disabled || !slices.Contains(f.Store.calls, "users.setDisabled") {
		t.Fatalf("%+v %v", p, f.Store.calls)
	}
	_ = wantCode(t, app.SetDisabled(ctx, f.Deps, app.SetDisabledInput{Principal: member("x"), UserID: "p", Disabled: true}), domain.CodeForbidden)
	_ = wantCode(t, app.SetDisabled(ctx, f.Deps, app.SetDisabledInput{Principal: adminPrincipal("root"), UserID: "nobody", Disabled: true}), domain.CodeNotFound)
}

// A block whose store reports no directory-managed row (gone meanwhile) is not_found; a store
// error is returned as it is.
func TestSetBlockedNotFoundAndFailure(t *testing.T) {
	f := newFixture()
	f.linked("m", "mcp-users")
	d := f.Deps
	d.Directory = goneDirectory{DirectoryRepository: d.Directory}
	_ = wantCode(t, app.SetDisabled(ctx, d, app.SetDisabledInput{Principal: adminPrincipal("root"), UserID: "m", Disabled: true}), domain.CodeNotFound)
	d.Directory = goneDirectory{DirectoryRepository: f.Deps.Directory, err: errBoom}
	if err := app.SetDisabled(ctx, d, app.SetDisabledInput{Principal: adminPrincipal("root"), UserID: "m", Disabled: true}); !errors.Is(err, errBoom) {
		t.Fatalf("err %v", err)
	}
}

// goneDirectory answers SetBlocked with found false, or with err.
type goneDirectory struct {
	app.DirectoryRepository
	err error
}

func (g goneDirectory) SetBlocked(_ context.Context, _ string, _ bool, _ string, _ time.Time, _ []kernel.AuditEntry) (bool, error) {
	return false, g.err
}

// create-user on a directory-managed sub: a role flag is refused, without one nothing the
// provider owns changes.
func TestProvisionUserOfADirectoryManagedPerson(t *testing.T) {
	f := newFixture()
	email := "[EMAIL_REDACTED]"
	m := f.linked("m", "mcp-users")
	f.Store.userByID("m").Email = &email
	for _, role := range []app.RoleChoice{app.RoleAdmin, app.RoleMember} {
		_, err := app.ProvisionUser(ctx, f.Deps, app.ProvisionInput{Sub: m.OIDCSub, Name: "Other", Role: role})
		e := wantCode(t, err, domain.CodeDirectoryManaged)
		if e.Message != "managed by the identity provider: change it there" {
			t.Fatalf("message %q", e.Message)
		}
	}
	if len(f.Store.writes) != 0 {
		t.Fatalf("writes %+v", f.Store.writes)
	}
	res, err := app.ProvisionUser(ctx, f.Deps, app.ProvisionInput{Sub: m.OIDCSub, Name: "Other", Role: app.RoleKeep})
	if err != nil || res.Created || res.Role != domain.RoleMember {
		t.Fatalf("%+v %v", res, err)
	}
	got := f.Store.userByID("m")
	if got.Name != "m" || *got.Email != email || !slices.Equal(got.Groups, []string{"mcp-users"}) || got.Role != domain.RoleMember {
		t.Fatalf("stored %+v", got)
	}
}

func TestUserSummaryCarriesTheDirectoryFlags(t *testing.T) {
	f := newFixture()
	f.linked("m", "mcp-users")
	f.Store.userByID("m").Blocked = true
	f.seed(domain.User{ID: "p", OIDCSub: "p", Name: "p", Role: domain.RoleMember})
	rows, err := app.ListUsers(ctx, f.Deps, adminPrincipal("root"))
	if err != nil || len(rows) != 2 {
		t.Fatalf("%+v %v", rows, err)
	}
	if !rows[0].DirectoryManaged || !rows[0].Blocked || rows[1].DirectoryManaged || rows[1].Blocked {
		t.Fatalf("%+v", rows)
	}
}

// create-user without a flag on a linked person: the role follows the stored groups under the
// current policy, and the directory's suspension is neither lifted nor recorded as lifted.
func TestProvisionUserOfADirectoryManagedPersonFollowsThePolicyAndKeepsTheSuspension(t *testing.T) {
	f := newFixture()
	at := f.Clock.Now().Add(-time.Hour)
	f.seed(domain.User{
		ID: "m", OIDCSub: "sub-m", Name: "m", Groups: []string{"mcp-users", "old-admins"}, Role: domain.RoleAdmin,
		DirectoryManaged: true, DirectoryActive: true, AccessSuspendedAt: &at,
	})
	res, err := app.ProvisionUser(ctx, f.Deps, app.ProvisionInput{Sub: "sub-m", Name: "Other", Role: app.RoleKeep})
	if err != nil || res.Role != domain.RoleMember {
		t.Fatalf("%+v %v", res, err)
	}
	// user.provision names the role the write stored, not the one read before it.
	if recs := f.lastWrite(t).Audit; len(recs) == 0 || recs[0].Action != "user.provision" || recs[0].Meta["role"] != "member" {
		t.Fatalf("records %+v", recs)
	}
	u := f.Store.userByID("m")
	if u.Role != domain.RoleMember || u.AccessSuspendedAt == nil || !u.AccessSuspendedAt.Equal(at) {
		t.Fatalf("stored %+v", u)
	}
	for _, e := range f.lastWrite(t).Audit {
		if e.Action == "auth.access_restored" {
			t.Fatalf("records %+v", f.lastWrite(t).Audit)
		}
	}
}

// A person suspended before the directory linked them, whose stored groups already give access:
// the directory's next set that gives access lifts it (and the same set again writes nothing).
func TestApplyDirectoryGroupsLiftsASuspensionFromBeforeTheLink(t *testing.T) {
	f := newFixture()
	at := f.Clock.Now().Add(-time.Hour)
	f.seed(domain.User{
		ID: "s", OIDCSub: "sub-s", Name: "s", Groups: []string{"mcp-users"}, Role: domain.RoleMember,
		DirectoryManaged: true, DirectoryActive: true, AccessSuspendedAt: &at,
	})
	if err := app.ApplyDirectoryGroups(ctx, f.Deps, []app.DirectoryGroups{{UserID: "s", Groups: []string{"mcp-users"}}}); err != nil {
		t.Fatal(err)
	}
	if f.Store.userByID("s").AccessSuspendedAt != nil {
		t.Fatal("still suspended")
	}
	wantSCIMRecords(t, f, "s", "auth.access_restored")
	writes := f.Store.directoryWrites()
	if err := app.ApplyDirectoryGroups(ctx, f.Deps, []app.DirectoryGroups{{UserID: "s", Groups: []string{"mcp-users"}}}); err != nil || f.Store.directoryWrites() != writes {
		t.Fatalf("repeat wrote: %v", err)
	}
}
