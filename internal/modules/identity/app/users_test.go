package app_test

import (
	"context"
	"errors"
	"maps"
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
	f := newFixture().directoryModeOn()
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
	f := newFixture().directoryModeOn()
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
	f := newFixture().directoryModeOn()
	email := "directory@example.com"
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
	f := newFixture().directoryModeOn()
	f.linked("m", "mcp-users")
	f.Store.userByID("m").Blocked = true
	f.seed(domain.User{ID: "p", OIDCSub: "p", Name: "p", Role: domain.RoleMember})
	rows, err := app.ListUsers(ctx, f.Deps, adminPrincipal("root"))
	if err != nil || len(rows) != 2 || !rows[0].Linked || rows[1].Linked {
		t.Fatalf("%+v %v", rows, err)
	}
	if !rows[0].DirectoryManaged || !rows[0].Blocked || rows[1].DirectoryManaged || rows[1].Blocked {
		t.Fatalf("%+v", rows)
	}
}

// create-user without a flag on a linked person: the role follows the stored groups under the
// current policy, and the directory's suspension is neither lifted nor recorded as lifted.
func TestProvisionUserOfADirectoryManagedPersonFollowsThePolicyAndKeepsTheSuspension(t *testing.T) {
	f := newFixture().directoryModeOn()
	at := f.Clock.Now().Add(-time.Hour)
	f.seed(domain.User{
		ID: "m", OIDCSub: "sub-m", Name: "m", Groups: []string{"mcp-users", "old-admins"}, Role: domain.RoleAdmin,
		DirectoryManaged: true, DirectoryActive: true, DirectoryGroupsSet: true, AccessSuspendedAt: &at,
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

func rekeyAs(f *fixture, from, to string) error { return app.RekeyUser(ctx, f.Deps, from, to) }

func TestRekeyUserChangesTheSubAndKeepsTheRow(t *testing.T) {
	f := newFixture()
	f.seed(domain.User{ID: "p", OIDCSub: "old", Name: "P", Role: domain.RoleMember})
	if err := rekeyAs(f, "  old ", " new "); err != nil {
		t.Fatal(err)
	}
	if u := f.Store.userByID("p"); u.OIDCSub != "new" {
		t.Fatalf("sub %q", u.OIDCSub)
	}
	w := f.lastWrite(t)
	if len(w.Audit) != 1 || w.Audit[0].Action != "user.rekey" || *w.Audit[0].Target != "p" ||
		w.Audit[0].Meta["from"] != "old" || w.Audit[0].Meta["to"] != "new" || w.Audit[0].Meta["via"] != "cli" {
		t.Fatalf("audit %+v", w.Audit)
	}
}

func TestRekeyUserRefusals(t *testing.T) {
	f := newFixture()
	f.seed(domain.User{ID: "p", OIDCSub: "old", Name: "P", Role: domain.RoleMember})
	f.seed(domain.User{ID: "q", OIDCSub: "taken", Name: "Q", Role: domain.RoleMember})
	f.seed(domain.User{ID: "s", OIDCSub: "svc-bot", Name: "Bot", Role: domain.RoleMember, Kind: domain.KindService})
	cases := []struct{ from, to, code, msg string }{
		{"old", "taken", domain.CodeSubTaken, "the sub taken is already in use"},
		{"old", "svc-bot", domain.CodeSubTaken, "the sub svc-bot is already in use"},
		{"nobody", "x", domain.CodeNotFound, "user not found"},
		{"svc-bot", "x", domain.CodeServiceAccount, ""},
		{"old", "old", domain.CodeInvalidInput, "from and to must differ"},
		{"old", " ", domain.CodeInvalidInput, ""},
	}
	for _, c := range cases {
		e := wantCode(t, rekeyAs(f, c.from, c.to), c.code)
		if c.msg != "" && e.Message != c.msg {
			t.Fatalf("%v: message %q", c, e.Message)
		}
	}
	if len(f.Store.writes) != 0 || f.Store.userByID("p").OIDCSub != "old" {
		t.Fatalf("a refusal wrote: %+v", f.Store.writes)
	}
}

func TestRekeyUserAllowsADirectoryManagedPersonAndPassesStoreFailures(t *testing.T) {
	f := newFixture()
	m := f.linked("m", "mcp-users")
	if err := rekeyAs(f, m.OIDCSub, "oid-1"); err != nil || f.Store.userByID("m").OIDCSub != "oid-1" {
		t.Fatalf("%v", err)
	}
	for _, at := range []string{"users.FindBySub", "users.Rekey"} {
		g := newFixture()
		g.seed(domain.User{ID: "p", OIDCSub: "old", Name: "P", Role: domain.RoleMember})
		g.Deps.Users = faultyRekey{faultyUsers{g.Deps.Users, faults{at: true}}, faults{at: true}}
		if err := rekeyAs(g, "old", "new"); !errors.Is(err, errBoom) {
			t.Fatalf("%s: %v", at, err)
		}
	}
}

type faultyRekey struct {
	faultyUsers
	f faults
}

func (r faultyRekey) Rekey(c context.Context, from, to string, a []kernel.AuditEntry) (bool, error) {
	if err := r.f.at("users.Rekey"); err != nil {
		return false, err
	}
	return r.UserRepository.Rekey(c, from, to, a)
}

// A store that finds no row at the write (the person went between the read and the write) is not found.
func TestRekeyUserLostRaceIsNotFound(t *testing.T) {
	f := newFixture()
	f.seed(domain.User{ID: "p", OIDCSub: "old", Name: "P", Role: domain.RoleMember})
	f.Deps.Users = vanishing{f.Deps.Users}
	_ = wantCode(t, rekeyAs(f, "old", "new"), domain.CodeNotFound)
}

type vanishing struct{ app.UserRepository }

func (vanishing) Rekey(context.Context, string, string, []kernel.AuditEntry) (bool, error) {
	return false, nil
}

// The row id does not change, so a token made before the rekey still authenticates the same person.
func TestRekeyUserKeepsTheTokensWorking(t *testing.T) {
	f := newFixture()
	p, _ := signIn(t, f, "anna", []string{"mcp-users"})
	tok, err := app.CreateToken(ctx, f.Deps, p, app.CreateTokenInput{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if err := rekeyAs(f, f.Store.userByID(p.UserID).OIDCSub, "anna-oid"); err != nil {
		t.Fatal(err)
	}
	got, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip")
	if err != nil || got.UserID != p.UserID {
		t.Fatalf("%+v %v", got, err)
	}
}

func (g goneDirectory) Unlink(context.Context, string, []kernel.AuditEntry) (bool, error) {
	return false, g.err
}

// UserNames maps the ids of stored people and service accounts (disabled ones too) to their names;
// unknown ids are absent, and no ids read nothing.
func TestUserNames(t *testing.T) {
	f := newFixture()
	f.seed(domain.User{ID: "ann", Name: "Ann"})
	f.seed(domain.User{ID: "bot", Name: "Build bot", Kind: domain.KindService, Disabled: true})
	got, err := app.UserNames(ctx, f.Deps, []string{"ann", "ghost", "bot"})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"ann": "Ann", "bot": "Build bot"}; !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	f.Deps.Users = faultyUsers{f.Deps.Users, faults{"users.FindByIDs": true}}
	if got, err := app.UserNames(ctx, f.Deps, nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no ids: %v %v", got, err)
	}
	if _, err := app.UserNames(ctx, f.Deps, []string{"ann"}); !errors.Is(err, errBoom) {
		t.Fatalf("failure: %v", err)
	}
}

// A managed account is shown with the agents registry's groups; a reserved ar: name among its own
// stored groups (written before the rule) gives no access and is not listed, so the UI never sends
// it back.
func TestUserSummaryOfAManagedAccount(t *testing.T) {
	f := newFixture()
	f.seed(domain.User{
		ID: "s", OIDCSub: "svc-agent-x", Name: "agent-x", Kind: domain.KindService, Role: domain.RoleMember,
		Groups: []string{"ct-ops", "AR:old", "local:x"}, EcosystemManaged: true, EcosystemGroups: []string{"ar:ops"},
	})
	f.seed(domain.User{ID: "p", OIDCSub: "p", Name: "p", Role: domain.RoleMember})
	rows, err := app.ListUsers(ctx, f.Deps, adminPrincipal("root"))
	if err != nil || len(rows) != 2 {
		t.Fatalf("%+v %v", rows, err)
	}
	if !rows[0].EcosystemManaged || !slices.Equal(rows[0].EcosystemGroups, []string{"ar:ops"}) {
		t.Fatalf("managed = %+v", rows[0])
	}
	if !slices.Equal(rows[0].Groups, []string{"ct-ops", "local:x"}) {
		t.Fatalf("groups = %v", rows[0].Groups)
	}
	if rows[1].EcosystemManaged || rows[1].EcosystemGroups == nil || len(rows[1].EcosystemGroups) != 0 {
		t.Fatalf("other = %+v", rows[1])
	}
	if got := f.Store.userByID("s").Groups; len(got) != 3 {
		t.Fatalf("stored groups changed: %v", got)
	}
}

// The agent's state from the events feed is part of the admin's view; an account the feed said
// nothing about has none.
func TestUserSummaryCarriesTheAgentsState(t *testing.T) {
	f := newFixture()
	f.seed(domain.User{
		ID: "s", OIDCSub: "svc-agent-x", Name: "agent-x", Kind: domain.KindService, Role: domain.RoleMember,
		EcosystemManaged: true, EcosystemState: domain.AgentSuspended,
	})
	f.seed(domain.User{ID: "p", OIDCSub: "p", Name: "p", Role: domain.RoleMember})
	rows, err := app.ListUsers(ctx, f.Deps, adminPrincipal("root"))
	if err != nil || len(rows) != 2 {
		t.Fatalf("%+v %v", rows, err)
	}
	if rows[0].EcosystemState != domain.AgentSuspended || rows[1].EcosystemState != "" {
		t.Fatalf("states = %q, %q", rows[0].EcosystemState, rows[1].EcosystemState)
	}
}
