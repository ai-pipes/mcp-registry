//go:build integration

package infra

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// linkedFixture is the disable fixture with an active admin "keeper" and f.u linked to the directory.
func linkedFixture(t *testing.T) (disableFixture, app.Deps, domain.Principal) {
	t.Helper()
	f := newDisableFixture(t)
	d := directoryDeps(f.a)
	keeper := provisioned(t, d, "keeper", "mcp-admins")
	if _, err := app.ProvisionDirectoryPerson(context.Background(), d, app.DirectoryPerson{Sub: f.u.OIDCSub, Name: f.u.Name, Active: true}); err != nil {
		t.Fatal(err)
	}
	return f, d, domain.Principal{UserID: keeper, Role: domain.RoleAdmin, Groups: []string{"mcp-admins"}, Via: domain.ViaSession}
}

// An admin's block of a linked person is the whole disable, by the admin, that the directory cannot
// lift; the unblock lifts only the block (Review Focus 3).
func TestAdminBlockOfALinkedPerson(t *testing.T) {
	ctx := context.Background()
	f, d, admin := linkedFixture(t)
	set := func(disabled bool) {
		t.Helper()
		if err := app.SetDisabled(ctx, d, app.SetDisabledInput{Principal: admin, UserID: f.u.ID, Disabled: disabled}); err != nil {
			t.Fatal(err)
		}
	}
	active := func(on bool) {
		t.Helper()
		if err := app.SetDirectoryActive(ctx, d, f.u.ID, on); err != nil {
			t.Fatal(err)
		}
	}
	flags := func() *domain.User { t.Helper(); return must(f.a.Users.FindByID(ctx, f.u.ID)) }

	set(true)
	if dis, s, l, tk := f.state(t, f.u.ID); !dis || s != 0 || l != 0 || tk != 0 {
		t.Fatalf("disabled %v, sessions %d, links %d, live tokens %d", dis, s, l, tk)
	}
	if u := flags(); !u.Blocked || !u.DirectoryActive {
		t.Fatalf("flags %+v", u)
	}
	ev := f.events(t)
	if len(ev) != 1 || ev[0].Payload["userId"] != f.u.ID || ev[0].Payload["by"] != admin.UserID {
		t.Fatalf("outbox %+v", ev)
	}
	recs := scimAudit(t, f, "user.block")
	if len(recs) != 1 || recs[0].Actor == nil || *recs[0].Actor != admin.UserID || *recs[0].Target != f.u.ID || recs[0].Via != nil {
		t.Fatalf("user.block %+v", recs)
	}
	if n := len(scimAudit(t, f, "user.disable")); n != 0 {
		t.Fatalf("user.disable records %d", n)
	}

	// The directory deactivates and activates again: still disabled.
	active(false)
	active(true)
	if u := flags(); !u.Disabled || !u.Blocked {
		t.Fatalf("directory lifted the block: %+v", u)
	}
	// Unblocked while the directory has them inactive: still disabled.
	active(false)
	set(false)
	if u := flags(); !u.Disabled || u.Blocked || u.DirectoryActive {
		t.Fatalf("unblock while inactive: %+v", u)
	}
	if recs := scimAudit(t, f, "user.unblock"); len(recs) != 1 || *recs[0].Actor != admin.UserID {
		t.Fatalf("user.unblock %+v", recs)
	}
	// Both lifted: enabled.
	active(true)
	if u := flags(); u.Disabled || u.Blocked {
		t.Fatalf("both lifted: %+v", u)
	}
	// Blocking a person the directory deactivated adds no second event.
	active(false)
	events := len(f.events(t))
	set(true)
	if u := flags(); !u.Disabled || !u.Blocked || len(f.events(t)) != events {
		t.Fatalf("block of an inactive person: %+v, events %d -> %d", u, events, len(f.events(t)))
	}
	// Not a linked person: nothing written.
	if found, err := f.a.Directory.SetBlocked(ctx, f.o.ID, true, admin.UserID, t0, nil); found || err != nil {
		t.Fatalf("unlinked: %v %v", found, err)
	}
	if found, err := f.a.Directory.SetBlocked(ctx, "not-a-uuid", true, admin.UserID, t0, nil); found || err != nil {
		t.Fatalf("bad id: %v %v", found, err)
	}
}

// The plain disable and enable reaching a person the directory linked after the caller read them
// set the block, so the directory never lifts what an admin did; an unlinked person's block stays
// false.
func TestThePlainDisableOfALinkedPersonIsABlock(t *testing.T) {
	ctx := context.Background()
	f, d, admin := linkedFixture(t)
	if found := must(f.a.Users.DisableTx(ctx, f.u.ID, admin.UserID, t0, nil)); !found {
		t.Fatal("not found")
	}
	if err := app.SetDirectoryActive(ctx, d, f.u.ID, true); err != nil {
		t.Fatal(err)
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); !u.Disabled || !u.Blocked {
		t.Fatalf("lifted by the directory: %+v", u)
	}
	if err := app.SetDirectoryActive(ctx, d, f.u.ID, false); err != nil {
		t.Fatal(err)
	}
	must(f.a.Users.SetDisabled(ctx, f.u.ID, false, true, nil))
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); !u.Disabled || u.Blocked {
		t.Fatalf("enable while inactive: %+v", u)
	}

	must(f.a.Users.DisableTx(ctx, f.o.ID, admin.UserID, t0, nil))
	if u := must(f.a.Users.FindByID(ctx, f.o.ID)); !u.Disabled || u.Blocked {
		t.Fatalf("unlinked disable: %+v", u)
	}
	must(f.a.Users.SetDisabled(ctx, f.o.ID, false, true, nil))
	if u := must(f.a.Users.FindByID(ctx, f.o.ID)); u.Disabled || u.Blocked {
		t.Fatalf("unlinked enable: %+v", u)
	}
}

// With the directory mode off the admin's enable of a linked person the directory deactivated
// clears the deactivation too, in the same statement; the mark stays. An unlinked person's
// directory_active is left alone.
func TestTheEnableWithTheModeOffClearsTheDirectorysDeactivation(t *testing.T) {
	ctx := context.Background()
	f, d, _ := linkedFixture(t)
	if err := app.SetDirectoryActive(ctx, d, f.u.ID, false); err != nil {
		t.Fatal(err)
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); !u.Disabled || u.DirectoryActive {
		t.Fatalf("deactivated %+v", u)
	}
	if !must(f.a.Users.SetDisabled(ctx, f.u.ID, false, false, nil)) {
		t.Fatal("not found")
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); u.Disabled || u.Blocked || !u.DirectoryActive || !u.DirectoryManaged {
		t.Fatalf("enabled with the mode off: %+v", u)
	}
	if _, err := f.pool.Exec(ctx, `update identity.users set directory_active = false, disabled = true where id = $1`, f.o.ID); err != nil {
		t.Fatal(err)
	}
	must(f.a.Users.SetDisabled(ctx, f.o.ID, false, false, nil))
	if u := must(f.a.Users.FindByID(ctx, f.o.ID)); u.Disabled || u.DirectoryActive {
		t.Fatalf("unlinked %+v", u)
	}
}

// A linked person's sign-in keeps the directory's name, email, groups and suspension; the sign-in
// time and the role the use case gives are written.
func TestUpsertFromLoginKeepsWhatTheDirectoryOwns(t *testing.T) {
	ctx := context.Background()
	f, d, _ := linkedFixture(t)
	email := "directory@example.com"
	if err := app.UpdateDirectoryProfile(ctx, d, f.u.ID, "Directory Name", &email); err != nil {
		t.Fatal(err)
	}
	if err := app.ApplyDirectoryGroups(ctx, d, []app.DirectoryGroups{{UserID: f.u.ID, Groups: []string{"mcp-users", "dev"}}}); err != nil {
		t.Fatal(err)
	}
	other := "claim@example.com"
	at := t0.Add(time.Hour)
	suspended := t0.Add(time.Minute)
	for _, id := range []string{f.u.ID, f.o.ID} {
		must(f.a.Users.SuspendAccess(ctx, id, suspended, nil))
	}
	// The role comes from the row's stored groups under the given admin group, whatever role the
	// caller computed from an earlier read (a concurrent directory change may have removed the admin
	// group); the directory's suspension stays.
	got := must(f.a.Users.UpsertFromLogin(ctx, app.UpsertLogin{
		Claims: domain.OIDCClaims{Sub: f.u.OIDCSub, Name: "Claim Name", Email: &other, Groups: []string{"mcp-admins"}},
		Role:   domain.RoleAdmin, AdminGroup: "mcp-admins", At: at, DirectoryMode: true,
	}, nil))
	u := got.User
	if got.Inserted || u.Name != "Directory Name" || *u.Email != email || !slices.Equal(u.Groups, []string{"mcp-users", "dev"}) ||
		u.Role != domain.RoleMember || u.LastLoginAt == nil || !u.LastLoginAt.Equal(at) ||
		u.AccessSuspendedAt == nil || !u.AccessSuspendedAt.Equal(suspended) {
		t.Fatalf("stored %+v", u)
	}
	// Stored groups with the admin group: admin, whatever the caller said.
	if err := app.ApplyDirectoryGroups(ctx, d, []app.DirectoryGroups{{UserID: f.u.ID, Groups: []string{"mcp-admins"}}}); err != nil {
		t.Fatal(err)
	}
	u = must(f.a.Users.UpsertFromLogin(ctx, app.UpsertLogin{
		Claims: domain.OIDCClaims{Sub: f.u.OIDCSub, Name: "Claim Name"}, Role: domain.RoleMember, AdminGroup: "mcp-admins", At: at,
		DirectoryMode: true,
	}, nil)).User
	if u.Role != domain.RoleAdmin {
		t.Fatalf("admin group stored: %+v", u)
	}
	// With the mode off the linked person is refreshed from the claim and lifted, as anyone.
	must(f.a.Users.SuspendAccess(ctx, f.u.ID, suspended, nil))
	u = must(f.a.Users.UpsertFromLogin(ctx, app.UpsertLogin{
		Claims: domain.OIDCClaims{Sub: f.u.OIDCSub, Name: "Claim Name", Email: &other, Groups: []string{"dev"}},
		Role:   domain.RoleMember, AdminGroup: "mcp-admins", At: at,
	}, nil)).User
	if u.Name != "Claim Name" || *u.Email != other || u.Role != domain.RoleMember || !slices.Equal(u.Groups, []string{"dev"}) ||
		u.AccessSuspendedAt != nil || !u.DirectoryManaged {
		t.Fatalf("mode off %+v", u)
	}
	// An unlinked person is refreshed from the claim and lifted as before.
	u = must(f.a.Users.UpsertFromLogin(ctx, app.UpsertLogin{
		Claims: domain.OIDCClaims{Sub: f.o.OIDCSub, Name: "Claim Name", Email: &other, Groups: []string{"mcp-admins"}},
		Role:   domain.RoleAdmin, At: at,
	}, nil)).User
	if u.Name != "Claim Name" || *u.Email != other || u.Role != domain.RoleAdmin || !slices.Equal(u.Groups, []string{"mcp-admins"}) ||
		u.AccessSuspendedAt != nil {
		t.Fatalf("unlinked %+v", u)
	}
}

// The directory's lock (for no key update) does not hold back an insert that only references the
// person (a session: key share), while it still serialises another directory change.
func TestDirectoryLockLetsReferencingInsertsThrough(t *testing.T) {
	ctx := context.Background()
	f, _, admin := linkedFixture(t)
	hold, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	if _, err := lockDirectoryRows(ctx, hold, []string{f.u.ID}, true); err != nil {
		t.Fatal(err)
	}
	quick, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for i, id := range []string{f.u.ID, admin.UserID} {
		if err := f.a.Sessions.Insert(quick, app.SessionRecord{
			IDHash: strings.Repeat(string(rune('d'+i)), 64), UserID: id, CreatedAt: t0, LastSeenAt: t0, ExpiresAt: t0.Add(time.Hour),
		}, nil); err != nil {
			t.Fatalf("session insert under the directory lock: %v", err)
		}
	}
	blocked, cancelBlock := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancelBlock()
	if _, err := f.a.Directory.SetBlocked(blocked, f.u.ID, true, admin.UserID, t0, nil); err == nil {
		t.Fatal("a second directory change did not wait for the lock")
	}
}

// TouchLastLogin (a link sign-in) keeps a directory-managed person's suspension with the mode on
// and lifts an unlinked person's; with the mode off it lifts the linked person's too.
func TestTouchLastLoginKeepsTheDirectorysSuspension(t *testing.T) {
	ctx := context.Background()
	f, d, _ := linkedFixture(t)
	// The directory has set the linked person's groups: their suspension is the directory's.
	if err := app.ApplyDirectoryGroups(ctx, d, []app.DirectoryGroups{{UserID: f.u.ID, Groups: []string{"mcp-users"}}}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{f.u.ID, f.o.ID} {
		must(f.a.Users.SuspendAccess(ctx, id, t0, nil))
		if err := f.a.Users.TouchLastLogin(ctx, id, t0.Add(time.Hour), true, nil); err != nil {
			t.Fatal(err)
		}
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); u.AccessSuspendedAt == nil || !u.LastLoginAt.Equal(t0.Add(time.Hour)) {
		t.Fatalf("linked %+v", u)
	}
	if u := must(f.a.Users.FindByID(ctx, f.o.ID)); u.AccessSuspendedAt != nil {
		t.Fatalf("unlinked %+v", u)
	}
	if err := f.a.Users.TouchLastLogin(ctx, f.u.ID, t0.Add(2*time.Hour), false, nil); err != nil {
		t.Fatal(err)
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); u.AccessSuspendedAt != nil {
		t.Fatalf("mode off %+v", u)
	}
}

const agentSub = "svc-agent-0b6f3c1a-5d0e-4c55-9b57-2f1a9d3c7e10"

// Two first call tokens of one agent at once store one account, with one audit record.
func TestCreateManagedAgentInsertsOnce(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	in := app.NewManagedAgent{Sub: agentSub, Name: "agent", Groups: []string{"ar:ops"}, At: t0}

	var wg sync.WaitGroup
	var users [2]domain.User
	var created [2]bool
	var errs [2]error
	for i := range 2 {
		wg.Go(func() { users[i], created[i], errs[i] = a.Users.CreateManagedAgent(ctx, in, userRecord("user.create")) })
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || created[0] == created[1] {
		t.Fatalf("created %v, errors %v", created, errs)
	}
	u := users[0]
	if created[1] {
		u = users[1]
	}
	if u.OIDCSub != agentSub || u.Name != "agent" || u.Kind != domain.KindService || u.Role != domain.RoleMember ||
		!u.EcosystemManaged || !slices.Equal(u.EcosystemGroups, []string{"ar:ops"}) || u.Groups == nil || len(u.Groups) != 0 ||
		u.OwnerID != nil || u.LastLoginAt != nil || !u.CreatedAt.Equal(t0) {
		t.Fatalf("user = %+v", u)
	}
	if n := countRows(t, pool, `select count(*) from identity.users`); n != 1 {
		t.Fatalf("%d rows", n)
	}
	if got := auditActions(t, pool); !slices.Equal(got, []string{"user.create"}) {
		t.Fatalf("audit = %v", got)
	}
}

func TestCreateManagedAgentLeavesAnExistingAccount(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	manual, _, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: agentSub, Name: "manual", Groups: []string{"ct-ops"}, At: t0}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if manual.EcosystemManaged || manual.EcosystemGroups == nil || len(manual.EcosystemGroups) != 0 {
		t.Fatalf("manual = %+v", manual)
	}
	_, created, err := a.Users.CreateManagedAgent(ctx, app.NewManagedAgent{Sub: agentSub, Name: "agent", Groups: []string{"ar:ops"}, At: t0}, userRecord("user.create"))
	if err != nil || created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	if got := must(a.Users.FindBySub(ctx, agentSub)); !reflect.DeepEqual(*got, manual) {
		t.Fatalf("the account changed: %+v", got)
	}
	if got := auditActions(t, pool); len(got) != 0 {
		t.Fatalf("audit = %v", got)
	}
}

func TestSetEcosystemGroupsSkipsADisabledAccount(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	svc, _, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: agentSub, Name: "manual", Groups: []string{"ct-ops"}, At: t0}, nil)
	if err != nil {
		t.Fatal(err)
	}
	person := newUser(t, a, "ann")
	record := records(auditEntry(nil, "user.ecosystem", svc.ID))
	set := func(id string) *domain.User {
		t.Helper()
		u, err := a.Users.SetEcosystemGroups(ctx, id, []string{"ar:dev", "ar:ops"}, record)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}

	sqlExec(t, pool, `update identity.users set disabled = true where id = $1`, svc.ID)
	for _, id := range []string{svc.ID, person.ID, noSuchID, "not-a-uuid"} {
		if u := set(id); u != nil {
			t.Fatalf("%s: %+v", id, u)
		}
	}
	for _, id := range []string{svc.ID, person.ID} {
		if u := must(a.Users.FindByID(ctx, id)); u.EcosystemManaged || len(u.EcosystemGroups) != 0 {
			t.Fatalf("written: %+v", u)
		}
	}
	if got := auditActions(t, pool); len(got) != 0 {
		t.Fatalf("audit = %v", got)
	}

	sqlExec(t, pool, `update identity.users set disabled = false where id = $1`, svc.ID)
	u := set(svc.ID)
	if u == nil || !u.EcosystemManaged || !slices.Equal(u.EcosystemGroups, []string{"ar:dev", "ar:ops"}) || !slices.Equal(u.Groups, []string{"ct-ops"}) {
		t.Fatalf("user = %+v", u)
	}
	if got := must(a.Users.FindByID(ctx, svc.ID)); !reflect.DeepEqual(got, u) {
		t.Fatalf("stored %+v, returned %+v", got, u)
	}
	if got := auditActions(t, pool); !slices.Equal(got, []string{"user.ecosystem"}) {
		t.Fatalf("audit = %v", got)
	}
}

func TestSetEcosystemGroupsWritesOnlyAChange(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	svc, _, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: agentSub, Name: "manual", At: t0}, nil)
	if err != nil {
		t.Fatal(err)
	}
	record := records(auditEntry(nil, "user.ecosystem", svc.ID))
	set := func(groups ...string) *domain.User {
		t.Helper()
		u, err := a.Users.SetEcosystemGroups(ctx, svc.ID, groups, record)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	// Adoption writes even with no groups; the same again writes nothing; new groups write.
	if u := set(); u == nil || !u.EcosystemManaged {
		t.Fatalf("adopt = %+v", u)
	}
	if u := set(); u != nil {
		t.Fatalf("unchanged = %+v", u)
	}
	if u := set("ar:ops"); u == nil || !slices.Equal(u.EcosystemGroups, []string{"ar:ops"}) {
		t.Fatalf("regroup = %+v", u)
	}
	if u := set("ar:ops"); u != nil {
		t.Fatalf("unchanged = %+v", u)
	}
	if got := auditActions(t, pool); !slices.Equal(got, []string{"user.ecosystem", "user.ecosystem"}) {
		t.Fatalf("audit = %v", got)
	}
}

// The list carries the feed's state of the agent a service account is named after, joined by the
// domain's sub prefix; a person, another account and a single read carry none.
func TestListJoinsTheAgentsState(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	const agentID = "0b6f3c1a-5d0e-4c55-9b57-2f1a9d3c7e10"
	agent, _, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: domain.CallTokenSubPrefix + agentID, Name: "agent", At: t0}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: "svc-bot", Name: "bot", At: t0.Add(time.Second)}, nil); err != nil {
		t.Fatal(err)
	}
	states := func() []domain.AgentState {
		rows, err := a.Users.List(ctx)
		if err != nil || len(rows) != 2 {
			t.Fatalf("%+v %v", rows, err)
		}
		return []domain.AgentState{rows[0].EcosystemState, rows[1].EcosystemState}
	}
	if got := states(); !slices.Equal(got, []domain.AgentState{"", ""}) {
		t.Fatalf("before the feed: %v", got)
	}
	exec(t, pool, `insert into identity.ecosystem_agents (agent_id, state) values ($1, 'suspended')`, agentID)
	if got := states(); !slices.Equal(got, []domain.AgentState{domain.AgentSuspended, ""}) {
		t.Fatalf("after the feed: %v", got)
	}
	u, err := a.Users.FindByID(ctx, agent.ID)
	if err != nil || u == nil || u.EcosystemState != "" {
		t.Fatalf("single read: %+v %v", u, err)
	}
}

// Disabling a person ends what the bridge keeps of them, however they are disabled.
func TestDisableUserDeletesBridgeRows(t *testing.T) {
	ctx := context.Background()
	f := newDisableFixture(t)
	fillBridgeRows(t, f.a, f.u.ID)
	fillBridgeRows(t, f.a, f.o.ID)
	if found, err := f.a.Users.DisableTx(ctx, f.u.ID, f.o.ID, f.dbNow(t), badAudit()); err == nil || found || bridgeRows(t, f.pool, f.u.ID) != [3]int{1, 1, 1} {
		t.Fatalf("a failed audit must keep the rows: %v, %v", found, err)
	}
	if found, err := f.a.Users.DisableTx(ctx, f.u.ID, f.o.ID, f.dbNow(t), nil); err != nil || !found {
		t.Fatalf("disable: %v, %v", found, err)
	}
	if got := bridgeRows(t, f.pool, f.u.ID); got != [3]int{} {
		t.Fatalf("rows of the disabled person: %v", got)
	}
	if got := bridgeRows(t, f.pool, f.o.ID); got != [3]int{1, 1, 1} {
		t.Fatalf("rows of the other: %v", got)
	}
}
