//go:build integration

package infra

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

func groupRecord(action string) app.AuditFor[app.LocalGroup] {
	return func(g app.LocalGroup) []kernel.AuditEntry {
		return records(auditEntry(nil, action, g.ID))
	}
}

func membersRecord() app.AuditFor[app.MembersReplaced] {
	return func(r app.MembersReplaced) []kernel.AuditEntry {
		e := auditEntry(nil, "group.members", "")
		e.Meta = map[string]any{"name": r.Name, "added": r.Added, "removed": r.Removed}
		return records(e)
	}
}

func newGroup(t *testing.T, a Adapters, name string) app.LocalGroup {
	t.Helper()
	g, created, err := a.Groups.Create(context.Background(), name, t0, groupRecord("group.create"))
	if err != nil || !created {
		t.Fatalf("create %s: %v %v", name, created, err)
	}
	return g
}

func TestLocalGroups(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	g := newGroup(t, a, "local:ops")
	if len(g.ID) != 36 || g.Name != "local:ops" || !g.CreatedAt.Equal(t0) || g.Members == nil {
		t.Fatalf("group = %+v", g)
	}
	if _, created, err := a.Groups.Create(ctx, "local:ops", t0, groupRecord("group.create")); err != nil || created {
		t.Fatalf("a taken name: created %v, %v", created, err)
	}
	if got := auditActions(t, pool); !slices.Equal(got, []string{"group.create"}) {
		t.Fatalf("audit = %v (a refused create wrote a record)", got)
	}

	ann, bob := newUser(t, a, "ann"), newUser(t, a, "bob")
	svc, _, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: "svc-bot", Name: "Bot", At: t0}, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Groups.SetMembers(ctx, g.ID, []string{strings.ToUpper(ann.ID), svc.ID}, membersRecord())
	if err != nil {
		t.Fatal(err)
	}
	wantAdded := []string{ann.ID, svc.ID}
	slices.Sort(wantAdded)
	if res.Name != "local:ops" || !slices.Equal(res.Added, wantAdded) || len(res.Removed) != 0 {
		t.Fatalf("set members = %+v", res)
	}
	res, err = a.Groups.SetMembers(ctx, g.ID, []string{bob.ID, ann.ID}, membersRecord())
	if err != nil || !slices.Equal(res.Added, []string{bob.ID}) || !slices.Equal(res.Removed, []string{svc.ID}) {
		t.Fatalf("replace = %+v, %v", res, err)
	}

	// Refusals write nothing: an unknown user, an unknown group.
	before := len(auditRows(t, pool))
	if _, err := a.Groups.SetMembers(ctx, g.ID, []string{bob.ID, noSuchID}, membersRecord()); errCode(err) != "invalid_input|members: unknown user "+noSuchID {
		t.Fatalf("unknown user: %v", err)
	}
	if _, err := a.Groups.SetMembers(ctx, g.ID, []string{"nope"}, membersRecord()); errCode(err) != "invalid_input|members: unknown user nope" {
		t.Fatalf("malformed user: %v", err)
	}
	if _, err := a.Groups.SetMembers(ctx, noSuchID, nil, membersRecord()); errCode(err) != "not_found|group not found" {
		t.Fatalf("unknown group: %v", err)
	}
	if _, err := a.Groups.SetMembers(ctx, "nope", nil, membersRecord()); errCode(err) != "not_found|group not found" {
		t.Fatalf("malformed group: %v", err)
	}
	if n := len(auditRows(t, pool)); n != before {
		t.Fatalf("a refused replacement wrote %d records", n-before)
	}

	list := must(a.Groups.List(ctx))
	if len(list) != 1 || len(list[0].Members) != 2 || list[0].Members[0].Name != "N ann" || list[0].Members[1].Name != "N bob" ||
		list[0].Members[0].Kind != domain.KindPerson {
		t.Fatalf("list = %+v", list)
	}
	newGroup(t, a, "local:dev")
	list = must(a.Groups.List(ctx))
	if len(list) != 2 || list[0].Name != "local:dev" || list[0].Members == nil || len(list[0].Members) != 0 {
		t.Fatalf("list = %+v", list)
	}
}

// TestUserReadCarriesLocalGroups: FindByID, FindBySub, List and the row UpsertFromLogin returns
// carry the user's local groups, sorted, read in the same statement.
func TestUserReadCarriesLocalGroups(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)
	ann := newUser(t, a, "ann")
	if ann.LocalGroups == nil || len(ann.LocalGroups) != 0 {
		t.Fatalf("no membership: %#v", ann.LocalGroups)
	}
	for _, name := range []string{"local:zeta", "local:alpha"} {
		if _, err := a.Groups.AddMember(ctx, name, ann.ID, t0, nil); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"local:alpha", "local:zeta"}
	byID := must(a.Users.FindByID(ctx, ann.ID))
	bySub := must(a.Users.FindBySub(ctx, "ann"))
	if !slices.Equal(byID.LocalGroups, want) || !slices.Equal(bySub.LocalGroups, want) {
		t.Fatalf("by id %v, by sub %v", byID.LocalGroups, bySub.LocalGroups)
	}
	all := must(a.Users.List(ctx))
	if len(all) != 1 || !slices.Equal(all[0].LocalGroups, want) {
		t.Fatalf("list %+v", all)
	}
	again := newUser(t, a, "ann")
	if !slices.Equal(again.LocalGroups, want) {
		t.Fatalf("upserted row %v", again.LocalGroups)
	}
	p := domain.PrincipalOf(*byID, domain.ViaSession, "")
	if !slices.Equal(p.Groups, []string{"g1", "g2", "local:alpha", "local:zeta"}) {
		t.Fatalf("principal groups %v", p.Groups)
	}
}

func TestAddMemberCreatesTheGroupAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	ann := newUser(t, a, "ann")
	rec := func(r app.MemberAdded) []kernel.AuditEntry {
		var out []kernel.AuditEntry
		if r.Created {
			out = append(out, auditEntry(nil, "group.create", r.GroupID))
		}
		if r.Added {
			out = append(out, auditEntry(nil, "group.members", r.GroupID))
		}
		return out
	}
	first, err := a.Groups.AddMember(ctx, "local:ops", ann.ID, t0, rec)
	if err != nil || !first.Created || !first.Added || first.Name != "local:ops" || len(first.GroupID) != 36 {
		t.Fatalf("first = %+v, %v", first, err)
	}
	second, err := a.Groups.AddMember(ctx, "local:ops", ann.ID, t0, rec)
	if err != nil || second.Created || second.Added || second.GroupID != first.GroupID {
		t.Fatalf("second = %+v, %v", second, err)
	}
	if got := auditActions(t, pool); !slices.Equal(got, []string{"group.create", "group.members"}) {
		t.Fatalf("audit = %v", got)
	}
	if n := countRows(t, pool, `select count(*) from identity.local_group_members`); n != 1 {
		t.Fatalf("%d memberships", n)
	}
}

func TestDeletingAGroupDropsItFromPrincipals(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	ann := newUser(t, a, "ann")
	r := must(a.Groups.AddMember(ctx, "local:ops", ann.ID, t0, nil))
	found, err := a.Groups.Delete(ctx, r.GroupID, groupRecord("group.delete"))
	if err != nil || !found {
		t.Fatalf("delete: %v %v", found, err)
	}
	if u := must(a.Users.FindByID(ctx, ann.ID)); len(u.LocalGroups) != 0 || slices.Contains(domain.PrincipalOf(*u, domain.ViaSession, "").Groups, "local:ops") {
		t.Fatalf("after delete: %+v", u)
	}
	if n := countRows(t, pool, `select count(*) from identity.local_group_members`); n != 0 {
		t.Fatalf("%d memberships left", n)
	}
	rows := auditRows(t, pool)
	if len(rows) != 1 || rows[0].Action != "group.delete" || rows[0].Target == nil || *rows[0].Target != r.GroupID {
		t.Fatalf("audit = %+v", rows)
	}
	for _, id := range []string{r.GroupID, "nope"} {
		if found, err := a.Groups.Delete(ctx, id, groupRecord("group.delete")); err != nil || found {
			t.Fatalf("delete %s again: %v %v", id, found, err)
		}
	}
	if n := len(auditRows(t, pool)); n != 1 {
		t.Fatalf("a delete of nothing wrote a record (%d)", n)
	}
}

func TestDeletingAUserDropsMembership(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	ann := newUser(t, a, "ann")
	must(a.Groups.AddMember(ctx, "local:ops", ann.ID, t0, nil))
	sqlExec(t, pool, `delete from identity.users where id = $1`, ann.ID)
	if n := countRows(t, pool, `select count(*) from identity.local_group_members`); n != 0 {
		t.Fatalf("%d memberships left", n)
	}
	if list := must(a.Groups.List(ctx)); len(list) != 1 || len(list[0].Members) != 0 {
		t.Fatalf("list = %+v", list)
	}
}

func TestKnownGroupsReadsLocalAndEnabledUsersGroups(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	ann := newUser(t, a, "ann") // g1, g2
	gone := newUser(t, a, "gone")
	sqlExec(t, pool, `update identity.users set groups = '{secret,g1}', disabled = true where id = $1`, gone.ID)
	sqlExec(t, pool, `update identity.users set groups = '{g2,Zed,"local:forged"," LOCAL:x"}' where id = $1`, ann.ID)
	newGroup(t, a, "local:ops")
	got := must(a.Groups.KnownGroups(ctx, 1000))
	if want := []string{"Zed", "g2", "local:ops"}; !slices.Equal(got, want) {
		t.Fatalf("known = %v, want %v", got, want)
	}
	if got := must(a.Groups.KnownGroups(ctx, 2)); !slices.Equal(got, []string{"Zed", "g2"}) {
		t.Fatalf("limited = %v", got)
	}
}

// Every group write writes its record on its own transaction: on a pool of one connection each
// finishes within the bound.
func TestGroupWritesAuditInTheSameTransaction(t *testing.T) {
	pool, setupA := setup(t)
	a := singleConnection(t, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ann := newUser(t, setupA, "ann")
	g, _, err := a.Groups.Create(ctx, "local:ops", t0, groupRecord("group.create"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Groups.SetMembers(ctx, g.ID, []string{ann.ID}, membersRecord()); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Groups.AddMember(ctx, "local:dev", ann.ID, t0, func(r app.MemberAdded) []kernel.AuditEntry {
		return records(auditEntry(nil, "group.members", r.GroupID))
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Groups.Delete(ctx, g.ID, groupRecord("group.delete")); err != nil {
		t.Fatal(err)
	}
	if got := auditActions(t, pool); !slices.Equal(got, []string{"group.create", "group.members", "group.members", "group.delete"}) {
		t.Fatalf("audit = %v", got)
	}

	// A failed audit insert rolls each write back.
	failAuditInserts(t, pool)
	if _, _, err := a.Groups.Create(ctx, "local:qa", t0, groupRecord("group.create")); err == nil {
		t.Fatal("create with a failing audit succeeded")
	}
	if _, err := a.Groups.AddMember(ctx, "local:qa", ann.ID, t0, func(r app.MemberAdded) []kernel.AuditEntry {
		return records(auditEntry(nil, "group.members", r.GroupID))
	}); err == nil {
		t.Fatal("add member with a failing audit succeeded")
	}
	if n := countRows(t, pool, `select count(*) from identity.local_groups where name = 'local:qa'`); n != 0 {
		t.Fatalf("%d groups stored by failed writes", n)
	}
}

func errCode(err error) string {
	e, ok := domain.AsError(err)
	if !ok {
		return ""
	}
	return e.Code + "|" + e.Message
}

func countRows(t *testing.T, pool *pgxpool.Pool, q string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// An ar: name stored for a user before the prefix was reserved is not a group to grant.
func TestKnownGroupsSkipsStoredEcosystemNames(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	ann := newUser(t, a, "ann")
	sqlExec(t, pool, `update identity.users set groups = '{ar:ops,dev}' where id = $1`, ann.ID)
	got := must(a.Groups.KnownGroups(ctx, 1000))
	if want := []string{"dev"}; !slices.Equal(got, want) {
		t.Fatalf("known = %v, want %v", got, want)
	}
}

func TestKnownGroupsListsEcosystemGroups(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	ann := newUser(t, a, "ann") // g1, g2
	on := newUser(t, a, "on")
	off := newUser(t, a, "off")
	unmanaged := newUser(t, a, "unmanaged")
	sqlExec(t, pool, `update identity.users set kind = 'service', groups = '{}', ecosystem_managed = true, ecosystem_groups = '{ar:ops}' where id = $1`, on.ID)
	sqlExec(t, pool, `update identity.users set kind = 'service', groups = '{}', ecosystem_managed = true, ecosystem_groups = '{ar:gone}', disabled = true where id = $1`, off.ID)
	sqlExec(t, pool, `update identity.users set kind = 'service', groups = '{}', ecosystem_groups = '{ar:stray}' where id = $1`, unmanaged.ID)
	sqlExec(t, pool, `update identity.users set groups = '{g1}' where id = $1`, ann.ID)
	got := must(a.Groups.KnownGroups(ctx, 1000))
	if want := []string{"ar:ops", "g1"}; !slices.Equal(got, want) {
		t.Fatalf("known = %v, want %v", got, want)
	}
}
