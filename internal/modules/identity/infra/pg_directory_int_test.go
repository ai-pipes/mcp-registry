//go:build integration

package infra

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

var dirTestPolicy = domain.GroupPolicy{LoginGroup: "mcp-users", AdminGroup: "mcp-admins"}

func directoryDeps(a Adapters) app.Deps {
	mode := &app.DirectoryMode{}
	mode.Enable()
	return app.Deps{Users: a.Users, Directory: a.Directory, DirectoryMode: mode, Policy: dirTestPolicy, Clock: kernel.FixedClock{T: t0}}
}

// provisioned is a linked person with groups, through the use cases.
func provisioned(t *testing.T, d app.Deps, sub string, groups ...string) string {
	t.Helper()
	ctx := context.Background()
	res, err := app.ProvisionDirectoryPerson(ctx, d, app.DirectoryPerson{Sub: sub, Name: sub, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.ApplyDirectoryGroups(ctx, d, []app.DirectoryGroups{{UserID: res.UserID, Groups: groups}}); err != nil {
		t.Fatal(err)
	}
	return res.UserID
}

type scimAuditRow struct {
	Action string
	Actor  *string
	Target *string
	Via    *string
	Meta   map[string]any
}

func scimAudit(t *testing.T, f disableFixture, action string) []scimAuditRow {
	t.Helper()
	rows, err := f.pool.Query(context.Background(), `select action, actor_id::text, target, via, meta from platform.audit_log where action = $1 order by id`, action)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []scimAuditRow
	for rows.Next() {
		var r scimAuditRow
		if err := rows.Scan(&r.Action, &r.Actor, &r.Target, &r.Via, &r.Meta); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestDirectoryProvisionCreatesLinksAndRefuses(t *testing.T) {
	ctx := context.Background()
	f := newDisableFixture(t)
	d := directoryDeps(f.a)

	res, err := app.ProvisionDirectoryPerson(ctx, d, app.DirectoryPerson{Sub: "oid-new", Name: "New", Active: false})
	if err != nil || !res.Created {
		t.Fatalf("%+v %v", res, err)
	}
	u := must(f.a.Users.FindByID(ctx, res.UserID))
	if !u.DirectoryManaged || u.DirectoryActive || !u.Disabled || u.Kind != domain.KindPerson || u.Role != domain.RoleMember ||
		len(u.Groups) != 0 || u.LastLoginAt != nil || !u.CreatedAt.Equal(t0) {
		t.Fatalf("created %+v", u)
	}
	created := scimAudit(t, f, "user.create")
	if len(created) != 1 || created[0].Actor != nil || *created[0].Via != "scim" || *created[0].Target != res.UserID ||
		created[0].Meta["sub"] != "oid-new" || created[0].Meta["via"] != "scim" || created[0].Meta["active"] != false {
		t.Fatalf("user.create %+v", created)
	}

	// The existing person with that exact sub is linked; a disabled one becomes blocked.
	if _, err := f.a.Users.DisableTx(ctx, f.o.ID, "", t0, nil); err != nil {
		t.Fatal(err)
	}
	for _, p := range []domain.User{f.u, f.o} {
		res, err := app.ProvisionDirectoryPerson(ctx, d, app.DirectoryPerson{Sub: p.OIDCSub, Name: "X", Active: true})
		if err != nil || res.Created || res.UserID != p.ID {
			t.Fatalf("%+v %v", res, err)
		}
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); !u.DirectoryManaged || u.Blocked || u.Disabled || u.Name != f.u.Name {
		t.Fatalf("linked %+v", u)
	}
	if o := must(f.a.Users.FindByID(ctx, f.o.ID)); !o.DirectoryManaged || !o.Blocked || !o.Disabled {
		t.Fatalf("linked disabled %+v", o)
	}
	if linked := scimAudit(t, f, "user.directory_linked"); len(linked) != 2 || *linked[0].Via != "scim" || linked[0].Meta["sub"] != f.u.OIDCSub {
		t.Fatalf("user.directory_linked %+v", linked)
	}
	// Linked already: nothing more.
	if _, err := app.ProvisionDirectoryPerson(ctx, d, app.DirectoryPerson{Sub: f.u.OIDCSub, Name: "X", Active: true}); err != nil {
		t.Fatal(err)
	}
	if n := len(scimAudit(t, f, "user.directory_linked")); n != 2 {
		t.Fatalf("records %d", n)
	}

	// The break-glass person is never adopted: refused before any write.
	admin := newUser(t, f.a, app.LocalAdminSub)
	before := f.count(t, `select count(*) from platform.audit_log`)
	_, err = app.ProvisionDirectoryPerson(ctx, d, app.DirectoryPerson{Sub: app.LocalAdminSub, Name: "X", Active: true})
	if e, ok := domain.AsError(err); !ok || e.Code != domain.CodeInvalidInput || e.Message != "local-admin cannot be provisioned by the directory" {
		t.Fatalf("local-admin: %v", err)
	}
	if a := must(f.a.Users.FindByID(ctx, admin.ID)); a.DirectoryManaged || a.Disabled || a.Name != admin.Name {
		t.Fatalf("local-admin changed %+v", a)
	}
	if after := f.count(t, `select count(*) from platform.audit_log`); after != before {
		t.Fatalf("audit rows %d -> %d", before, after)
	}

	svc, _, err := f.a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: "svc-bot", Name: "bot", At: t0}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Past the use case's own check, the store refuses the sub too.
	_, err = f.a.Directory.Provision(ctx, app.NewDirectoryPerson{Sub: svc.OIDCSub, Name: "bot", Active: true, At: t0}, nil)
	if e, ok := domain.AsError(err); !ok || e.Code != domain.CodeServiceAccount {
		t.Fatalf("service account: %v", err)
	}
}

func TestDirectoryDeactivationIsTheWholeDisable(t *testing.T) {
	ctx := context.Background()
	f := newDisableFixture(t)
	d := directoryDeps(f.a)
	provisioned(t, d, "keeper", "mcp-admins")
	if _, err := app.ProvisionDirectoryPerson(ctx, d, app.DirectoryPerson{Sub: f.u.OIDCSub, Name: f.u.Name, Active: true}); err != nil {
		t.Fatal(err)
	}

	if err := app.SetDirectoryActive(ctx, d, f.u.ID, false); err != nil {
		t.Fatal(err)
	}
	if dis, s, l, tk := f.state(t, f.u.ID); !dis || s != 0 || l != 0 || tk != 0 {
		t.Fatalf("disabled %v, sessions %d, links %d, live tokens %d", dis, s, l, tk)
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); u.DirectoryActive || u.Blocked {
		t.Fatalf("flags %+v", u)
	}
	if dis, s, _, tk := f.state(t, f.o.ID); dis || s != 1 || tk != 1 {
		t.Fatal("the other person changed")
	}
	ev := f.events(t)
	if len(ev) != 1 || ev[0].Type != domain.EventUserDisabled || ev[0].Payload["userId"] != f.u.ID {
		t.Fatalf("outbox %+v", ev)
	}
	if _, present := ev[0].Payload["by"]; present {
		t.Fatalf("by in %v", ev[0].Payload)
	}
	if _, err := time.Parse(time.RFC3339Nano, ev[0].Payload["at"].(string)); err != nil {
		t.Fatal(err)
	}
	recs := scimAudit(t, f, "user.disable")
	if len(recs) != 1 || recs[0].Actor != nil || *recs[0].Via != "scim" || *recs[0].Target != f.u.ID || recs[0].Meta["via"] != "scim" {
		t.Fatalf("user.disable %+v", recs)
	}

	if err := app.SetDirectoryActive(ctx, d, f.u.ID, true); err != nil {
		t.Fatal(err)
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); u.Disabled || !u.DirectoryActive {
		t.Fatalf("enabled %+v", u)
	}
	if recs := scimAudit(t, f, "user.enable"); len(recs) != 1 || *recs[0].Via != "scim" {
		t.Fatalf("user.enable %+v", recs)
	}
}

func TestDirectoryGroupsAndProfile(t *testing.T) {
	ctx := context.Background()
	f := newDisableFixture(t)
	d := directoryDeps(f.a)
	m := provisioned(t, d, "member", "mcp-users", "dev")
	email := "ann@example.com"
	if err := app.UpdateDirectoryProfile(ctx, d, m, "Member", &email); err != nil {
		t.Fatal(err)
	}
	if err := app.ApplyDirectoryGroups(ctx, d, []app.DirectoryGroups{{UserID: m, Groups: []string{"dev"}}}); err != nil {
		t.Fatal(err)
	}
	u := must(f.a.Users.FindByID(ctx, m))
	if u.Name != "Member" || *u.Email != email || !slices.Equal(u.Groups, []string{"dev"}) || u.AccessSuspendedAt == nil {
		t.Fatalf("%+v", u)
	}
	if recs := scimAudit(t, f, "auth.access_suspended"); len(recs) != 1 || recs[0].Meta["reason"] != "scim" || *recs[0].Via != "scim" {
		t.Fatalf("suspended %+v", recs)
	}
	if recs := scimAudit(t, f, "user.profile_changed"); len(recs) != 1 {
		t.Fatalf("profile %+v", recs)
	}
	// Not a linked person: not found, nothing written.
	err := app.ApplyDirectoryGroups(ctx, d, []app.DirectoryGroups{{UserID: m, Groups: []string{"x"}}, {UserID: f.o.ID, Groups: []string{"x"}}})
	if e, ok := domain.AsError(err); !ok || e.Code != domain.CodeNotFound {
		t.Fatalf("unlinked: %v", err)
	}
	if !slices.Equal(must(f.a.Users.FindByID(ctx, m)).Groups, []string{"dev"}) {
		t.Fatal("the refused batch wrote")
	}
}

// Two concurrent batches, each demoting one of the last two admins: they serialise on the admins'
// row locks, so the second sees the first's result and is refused.
func TestDirectoryLastAdminUnderConcurrency(t *testing.T) {
	ctx := context.Background()
	f := newDisableFixture(t)
	d := directoryDeps(f.a)
	a := provisioned(t, d, "admin-a", "mcp-admins")
	b := provisioned(t, d, "admin-b", "mcp-admins")

	// Hold both admin rows so the two batches start before either can judge.
	hold, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Exec(ctx, `select id from identity.users where id = any($1::uuid[]) for update`, []string{a, b}); err != nil {
		t.Fatal(err)
	}
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, id := range []string{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = app.ApplyDirectoryGroups(ctx, d, []app.DirectoryGroups{{UserID: id, Groups: []string{"mcp-users"}}})
		}()
	}
	waitForLockWaiters(t, f, 2)
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()

	refused := 0
	for _, err := range errs {
		if err == nil {
			continue
		}
		if e, ok := domain.AsError(err); !ok || e.Code != domain.CodeLastAdmin {
			t.Fatalf("unexpected %v", err)
		}
		refused++
	}
	if refused != 1 {
		t.Fatalf("refused %d of 2: %v", refused, errs)
	}
	admins := 0
	for _, id := range []string{a, b} {
		if must(f.a.Users.FindByID(ctx, id)).Role == domain.RoleAdmin {
			admins++
		}
	}
	if admins != 1 {
		t.Fatalf("admins left %d", admins)
	}
	// Deactivating the one left is refused too.
	left := a
	if must(f.a.Users.FindByID(ctx, a)).Role != domain.RoleAdmin {
		left = b
	}
	if err := app.SetDirectoryActive(ctx, d, left, false); err == nil {
		t.Fatal("deactivated the last admin")
	}
}

// One batch that demotes the last two admins together is refused whole: groups, roles and audit
// stay as they were.
func TestDirectoryOneBatchDemotingTheLastAdminsIsRefusedWhole(t *testing.T) {
	ctx := context.Background()
	f := newDisableFixture(t)
	d := directoryDeps(f.a)
	a := provisioned(t, d, "batch-a", "mcp-admins")
	b := provisioned(t, d, "batch-b", "mcp-admins")
	m := provisioned(t, d, "batch-m", "mcp-users")
	auditBefore := f.count(t, `select count(*) from platform.audit_log`)

	err := app.ApplyDirectoryGroups(ctx, d, []app.DirectoryGroups{
		{UserID: m, Groups: []string{"mcp-users", "dev"}},
		{UserID: a, Groups: []string{"mcp-users"}},
		{UserID: b, Groups: []string{"mcp-users"}},
	})
	if e, ok := domain.AsError(err); !ok || e.Code != domain.CodeLastAdmin {
		t.Fatalf("batch: %v", err)
	}
	for _, c := range []struct {
		id     string
		role   domain.Role
		groups []string
	}{
		{a, domain.RoleAdmin, []string{"mcp-admins"}},
		{b, domain.RoleAdmin, []string{"mcp-admins"}},
		{m, domain.RoleMember, []string{"mcp-users"}},
	} {
		u := must(f.a.Users.FindByID(ctx, c.id))
		if u.Role != c.role || !slices.Equal(u.Groups, c.groups) {
			t.Fatalf("%s changed: %s %v", c.id, u.Role, u.Groups)
		}
	}
	if after := f.count(t, `select count(*) from platform.audit_log`); after != auditBefore {
		t.Fatalf("audit rows %d -> %d", auditBefore, after)
	}
}

// waitForLockWaiters waits until n other sessions wait on a lock.
func waitForLockWaiters(t *testing.T, f disableFixture, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if f.count(t, `select count(*) from pg_stat_activity where wait_event_type = 'Lock' and datname = current_database()`) >= n {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("fewer than %d sessions waiting on a lock", n)
}

// Linking an enabled person as inactive disables them in the same transaction: tokens, sessions
// and links ended, identity.user_disabled without by, user.disable via scim. The last active admin
// linked as inactive is refused and nothing changes.
func TestDirectoryLinkingAsInactiveDisables(t *testing.T) {
	ctx := context.Background()
	f := newDisableFixture(t)
	d := directoryDeps(f.a)
	keeper := provisioned(t, d, "keeper", "mcp-admins")

	res, err := app.ProvisionDirectoryPerson(ctx, d, app.DirectoryPerson{Sub: f.u.OIDCSub, Name: f.u.Name, Active: false})
	if err != nil || res.Created || res.UserID != f.u.ID {
		t.Fatalf("%+v %v", res, err)
	}
	if dis, s, l, tk := f.state(t, f.u.ID); !dis || s != 0 || l != 0 || tk != 0 {
		t.Fatalf("disabled %v, sessions %d, links %d, live tokens %d", dis, s, l, tk)
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); !u.DirectoryManaged || u.DirectoryActive || u.Blocked {
		t.Fatalf("flags %+v", u)
	}
	ev := f.events(t)
	if len(ev) != 1 || ev[0].Type != domain.EventUserDisabled || ev[0].Payload["userId"] != f.u.ID {
		t.Fatalf("outbox %+v", ev)
	}
	if _, present := ev[0].Payload["by"]; present {
		t.Fatalf("by in %v", ev[0].Payload)
	}
	if recs := scimAudit(t, f, "user.disable"); len(recs) != 1 || recs[0].Actor != nil || *recs[0].Via != "scim" || *recs[0].Target != f.u.ID {
		t.Fatalf("user.disable %+v", recs)
	}
	if recs := scimAudit(t, f, "user.directory_linked"); len(recs) != 1 {
		t.Fatalf("user.directory_linked %+v", recs)
	}

	// A person-admin who is the only active admin (the keeper demoted first).
	root := newUser(t, f.a, "root-admin")
	if _, err := f.pool.Exec(ctx, `update identity.users set role = 'admin' where id = $1`, root.ID); err != nil {
		t.Fatal(err)
	}
	if err := app.ApplyDirectoryGroups(ctx, d, []app.DirectoryGroups{{UserID: keeper, Groups: []string{"mcp-users"}}}); err != nil {
		t.Fatal(err)
	}
	_, err = app.ProvisionDirectoryPerson(ctx, d, app.DirectoryPerson{Sub: root.OIDCSub, Name: "Root", Active: false})
	if e, ok := domain.AsError(err); !ok || e.Code != domain.CodeLastAdmin {
		t.Fatalf("last admin: %v", err)
	}
	if u := must(f.a.Users.FindByID(ctx, root.ID)); u.Disabled || u.DirectoryManaged {
		t.Fatalf("root changed %+v", u)
	}
	if len(f.events(t)) != 1 {
		t.Fatal("an event for the refused link")
	}
}

// Unlink folds the directory's state into the ordinary flag in one write with its record: the mark,
// the block and the deactivation dropped, disabled as it was; the person is then the admin's to
// enable, and provisioning the same subject links them again.
func TestUnlinkDropsTheMarkAndProvisioningLinksAgain(t *testing.T) {
	ctx := context.Background()
	f, d, admin := linkedFixture(t)
	if err := app.SetDisabled(ctx, d, app.SetDisabledInput{Principal: admin, UserID: f.u.ID, Disabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := app.SetDirectoryActive(ctx, d, f.u.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := app.UnlinkDirectoryPerson(ctx, d, &admin, f.u.ID); err != nil {
		t.Fatal(err)
	}
	u := must(f.a.Users.FindByID(ctx, f.u.ID))
	if u.DirectoryManaged || u.Blocked || !u.DirectoryActive || !u.Disabled {
		t.Fatalf("unlinked %+v", u)
	}
	recs := scimAudit(t, f, "user.directory_unlinked")
	if len(recs) != 1 || recs[0].Actor == nil || *recs[0].Actor != admin.UserID || recs[0].Target == nil || *recs[0].Target != f.u.ID ||
		recs[0].Meta["sub"] != f.u.OIDCSub {
		t.Fatalf("records %+v", recs)
	}
	// Not linked any more: refused, nothing written.
	err := app.UnlinkDirectoryPerson(ctx, d, &admin, f.u.ID)
	if e, ok := domain.AsError(err); !ok || e.Code != domain.CodeNotFound || e.Message != domain.NotLinkedMessage {
		t.Fatalf("again: %v", err)
	}
	if found := must(f.a.Directory.Unlink(ctx, f.u.ID, nil)); found {
		t.Fatal("store unlinked an unlinked person")
	}
	if found := must(f.a.Directory.Unlink(ctx, "not-a-uuid", nil)); found {
		t.Fatal("bad id")
	}
	// The admin's to enable now (the plain enable, the mode on).
	if err := app.SetDisabled(ctx, d, app.SetDisabledInput{Principal: admin, UserID: f.u.ID, Disabled: false}); err != nil {
		t.Fatal(err)
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); u.Disabled {
		t.Fatalf("enabled %+v", u)
	}
	// The directory provisions the subject again: linked again.
	res, err := app.ProvisionDirectoryPerson(ctx, d, app.DirectoryPerson{Sub: f.u.OIDCSub, Name: f.u.Name, Active: true})
	if err != nil || res.UserID != f.u.ID {
		t.Fatalf("%+v %v", res, err)
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); !u.DirectoryManaged {
		t.Fatalf("not linked again %+v", u)
	}
}

// A failed record rolls the unlink back.
func TestUnlinkRollsBackOnAFailedRecord(t *testing.T) {
	ctx := context.Background()
	f, _, admin := linkedFixture(t)
	failAuditInserts(t, f.pool)
	if _, err := f.a.Directory.Unlink(ctx, f.u.ID, records(auditEntry(&admin.UserID, "user.directory_unlinked", f.u.ID))); err == nil {
		t.Fatal("no error")
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); !u.DirectoryManaged {
		t.Fatalf("unlinked anyway %+v", u)
	}
}

// signIn is the use case's sign-in write under the directory mode: the verdict of
// domain.SignInAccess on the row as read, then the upsert.
func signIn(t *testing.T, f disableFixture, d app.Deps, sub string, at time.Time, groups ...string) domain.User {
	t.Helper()
	ctx := context.Background()
	existing := must(f.a.Users.FindBySub(ctx, sub))
	role, ok := domain.SignInAccess(existing, groups, d.Policy, true)
	if !ok {
		t.Fatalf("sign-in of %s with %v refused", sub, groups)
	}
	return must(f.a.Users.UpsertFromLogin(ctx, app.UpsertLogin{
		Claims: domain.OIDCClaims{Sub: sub, Name: "Claim Name", Groups: groups}, Role: role,
		AdminGroup: d.Policy.AdminGroup, At: at, DirectoryMode: true,
	}, nil)).User
}

// An admin the directory adopts keeps following the sign-in claim until the directory sets their
// groups: a claim without the admin group demotes them and the sign-in lifts a suspension the
// claim set; from the first push on (also of the set they hold) the claim is ignored. A person the
// directory creates starts with the groups as the directory's; unlinking clears the marker and a
// re-link starts without it.
func TestAnAdoptedAdminFollowsTheClaimUntilTheFirstGroupPush(t *testing.T) {
	ctx := context.Background()
	f := newDisableFixture(t)
	d := directoryDeps(f.a)
	provisioned(t, d, "keeper", "mcp-admins")
	if keeper := must(f.a.Users.FindBySub(ctx, "keeper")); !keeper.DirectoryGroupsSet {
		t.Fatalf("created %+v", keeper)
	}
	// Ann signed in as an admin before the link.
	must(f.a.Users.UpsertFromLogin(ctx, app.UpsertLogin{
		Claims: domain.OIDCClaims{Sub: f.u.OIDCSub, Name: f.u.Name, Groups: []string{"mcp-admins"}},
		Role:   domain.RoleAdmin, AdminGroup: "mcp-admins", At: t0,
	}, nil))
	if _, err := app.ProvisionDirectoryPerson(ctx, d, app.DirectoryPerson{Sub: f.u.OIDCSub, Name: f.u.Name, Active: true}); err != nil {
		t.Fatal(err)
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); !u.DirectoryManaged || u.DirectoryGroupsSet || u.Role != domain.RoleAdmin {
		t.Fatalf("adopted %+v", u)
	}

	// Before any push: the claim without the admin group demotes, and lifts the suspension.
	must(f.a.Users.SuspendAccess(ctx, f.u.ID, t0, nil))
	u := signIn(t, f, d, f.u.OIDCSub, t0.Add(time.Hour), "mcp-users")
	if u.Role != domain.RoleMember || !slices.Equal(u.Groups, []string{"mcp-users"}) || u.AccessSuspendedAt != nil || u.Name != f.u.Name {
		t.Fatalf("before the push %+v", u)
	}
	// A link sign-in lifts a suspension too.
	must(f.a.Users.SuspendAccess(ctx, f.u.ID, t0, nil))
	if err := f.a.Users.TouchLastLogin(ctx, f.u.ID, t0.Add(2*time.Hour), true, nil); err != nil {
		t.Fatal(err)
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); u.AccessSuspendedAt != nil {
		t.Fatalf("link kept the suspension %+v", u)
	}

	// The first push of the set held, then the claim is ignored.
	if err := app.ApplyDirectoryGroups(ctx, d, []app.DirectoryGroups{{UserID: f.u.ID, Groups: []string{"mcp-users"}}}); err != nil {
		t.Fatal(err)
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); !u.DirectoryGroupsSet {
		t.Fatalf("unchanged push left the marker %+v", u)
	}
	if err := app.ApplyDirectoryGroups(ctx, d, []app.DirectoryGroups{{UserID: f.u.ID, Groups: []string{"mcp-admins"}}}); err != nil {
		t.Fatal(err)
	}
	u = signIn(t, f, d, f.u.OIDCSub, t0.Add(3*time.Hour), "mcp-users")
	if u.Role != domain.RoleAdmin || !slices.Equal(u.Groups, []string{"mcp-admins"}) {
		t.Fatalf("after the push %+v", u)
	}

	// Unlink clears the marker; a re-link starts without it.
	if err := app.UnlinkDirectoryPersonBySub(ctx, d, f.u.OIDCSub); err != nil {
		t.Fatal(err)
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); u.DirectoryGroupsSet {
		t.Fatalf("unlinked %+v", u)
	}
	if _, err := f.pool.Exec(ctx, `update identity.users set directory_groups_set = true where id = $1`, f.u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := app.ProvisionDirectoryPerson(ctx, d, app.DirectoryPerson{Sub: f.u.OIDCSub, Name: f.u.Name, Active: true}); err != nil {
		t.Fatal(err)
	}
	if u := must(f.a.Users.FindByID(ctx, f.u.ID)); !u.DirectoryManaged || u.DirectoryGroupsSet {
		t.Fatalf("re-linked %+v", u)
	}
}
