// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"

	scimapp "github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	scimhttp "github.com/ai-pipes/mcp-registry/ee/modules/scim/http"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	iddomain "github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// scimUser POSTs a User and returns its id.
func (s *scimUsers) scimUser(t *testing.T, name string) string {
	t.Helper()
	code, u := s.do(t, http.MethodPost, scimhttp.UsersPath, userJSON(mail(name), name+"-oid", true))
	if code != 201 {
		t.Fatalf("create %s: %d %v", name, code, u)
	}
	return u["id"].(string)
}

func groupJSON(displayName, externalID string, members ...string) string {
	list := make([]any, 0, len(members))
	for _, m := range members {
		list = append(list, map[string]any{"value": m})
	}
	body := map[string]any{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:Group"}, "displayName": displayName, "members": list}
	if externalID != "" {
		body["externalId"] = externalID
	}
	b, _ := json.Marshal(body)
	return string(b)
}

func patchJSON(ops ...map[string]any) string {
	b, _ := json.Marshal(map[string]any{"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"}, "Operations": ops})
	return string(b)
}

func membersOp(op string, ids ...string) map[string]any {
	list := make([]any, 0, len(ids))
	for _, id := range ids {
		list = append(list, map[string]any{"value": id})
	}
	return map[string]any{"op": op, "path": "members", "value": list}
}

// person is a person's stored role and groups.
func (s *scimUsers) person(t *testing.T, id string) (string, []string) {
	t.Helper()
	var role string
	var groups []string
	if err := s.pool.QueryRow(context.Background(), `select role, groups from identity.users where id = $1`, id).Scan(&role, &groups); err != nil {
		t.Fatal(err)
	}
	slices.Sort(groups)
	return role, groups
}

func (s *scimUsers) wantPerson(t *testing.T, id, role string, groups ...string) {
	t.Helper()
	gotRole, got := s.person(t, id)
	if groups == nil {
		groups = []string{}
	}
	if gotRole != role || !slices.Equal(got, groups) {
		t.Errorf("person %s: %s %v, want %s %v", id, gotRole, got, role, groups)
	}
}

func (s *scimUsers) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := s.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSCIMGroupsOnPostgres(t *testing.T) {
	s := newSCIMUsers(t)
	a1, a2, m := s.scimUser(t, "a1"), s.scimUser(t, "a2"), s.scimUser(t, "m")
	outsider, _ := s.provision(t, "outsider", iddomain.ChooseMember)

	// POST applies the members' sets; the role follows OIDC_ADMIN_GROUP.
	code, admins := s.do(t, http.MethodPost, scimhttp.GroupsPath, groupJSON("admins", "", a1, a2))
	if code != 201 {
		t.Fatalf("create admins: %d %v", code, admins)
	}
	adminsID := admins["id"].(string)
	code, staff := s.do(t, http.MethodPost, scimhttp.GroupsPath, groupJSON("staff", "", m, a1))
	if code != 201 {
		t.Fatalf("create staff: %d %v", code, staff)
	}
	staffID := staff["id"].(string)
	s.wantPerson(t, a1, "admin", "admins", "staff")
	s.wantPerson(t, a2, "admin", "admins")
	s.wantPerson(t, m, "member", "staff")
	s.wantSCIMRecord(t, "user.role_changed", a1)

	// A member that is not a provisioned User, and a taken displayName.
	if code, e := s.do(t, http.MethodPost, scimhttp.GroupsPath, groupJSON("ops", "", outsider)); code != 400 || e["detail"] != "unknown member" {
		t.Fatalf("outsider: %d %v", code, e)
	}
	if code, e := s.do(t, http.MethodPost, scimhttp.GroupsPath, groupJSON("STAFF", "")); code != 409 || e["scimType"] != "uniqueness" {
		t.Fatalf("taken: %d %v", code, e)
	}

	// Removing both admins in one PATCH is refused whole: nothing written in identity or ee_scim,
	// one scim.change_refused.
	code, e := s.do(t, http.MethodPatch, scimhttp.GroupsPath+"/"+adminsID, patchJSON(membersOp("remove", a1, a2)))
	if code != 409 || e["detail"] != domain.LastAdminDetail {
		t.Fatalf("two admins: %d %v", code, e)
	}
	s.wantPerson(t, a1, "admin", "admins", "staff")
	s.wantPerson(t, a2, "admin", "admins")
	if n := s.count(t, `select count(*) from ee_scim.group_members where group_id = $1`, adminsID); n != 2 {
		t.Fatalf("admins members %d", n)
	}
	if n := s.count(t, `select count(*) from platform.audit_log where action = 'scim.change_refused' and target = $1
		and actor_id is null and via = 'scim' and meta = '{"reason":"last_admin"}'::jsonb`, adminsID); n != 1 {
		t.Fatalf("refusal records %d", n)
	}

	// Entra ID removes one admin by the members[value eq] path.
	code, g := s.do(t, http.MethodPatch, scimhttp.GroupsPath+"/"+adminsID,
		patchJSON(map[string]any{"op": "Remove", "path": `members[value eq "` + a2 + `"]`}))
	if code != 200 || len(g["members"].([]any)) != 1 {
		t.Fatalf("remove a2: %d %v", code, g)
	}
	s.wantPerson(t, a2, "member")

	// A rename (displayName source) rewrites every member's set.
	if code, g := s.do(t, http.MethodPatch, scimhttp.GroupsPath+"/"+staffID,
		patchJSON(map[string]any{"op": "Replace", "path": "displayName", "value": "staff-eu"})); code != 200 || g["displayName"] != "staff-eu" {
		t.Fatalf("rename: %d %v", code, g)
	}
	s.wantPerson(t, a1, "admin", "admins", "staff-eu")
	s.wantPerson(t, m, "member", "staff-eu")

	// The list by displayName, without members.
	code, l := s.do(t, http.MethodGet, scimhttp.GroupsPath+`?filter=displayName+eq+"ADMINS"&excludedAttributes=members`, "")
	res, _ := l["Resources"].([]any)
	if code != 200 || l["totalResults"] != float64(1) || len(res) != 1 {
		t.Fatalf("list: %d %v", code, l)
	}
	if _, has := res[0].(map[string]any)["members"]; has {
		t.Fatalf("members not excluded: %v", res[0])
	}

	// DELETE takes the name out of its members' sets, then the row.
	if code, _ := s.do(t, http.MethodDelete, scimhttp.GroupsPath+"/"+staffID, ""); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	s.wantPerson(t, a1, "admin", "admins")
	s.wantPerson(t, m, "member")
	if n := s.count(t, `select count(*) from ee_scim.group_members where group_id = $1`, staffID) +
		s.count(t, `select count(*) from ee_scim.groups where id = $1`, staffID); n != 0 {
		t.Fatalf("rows left %d", n)
	}
	if code, _ := s.do(t, http.MethodGet, scimhttp.GroupsPath+"/"+staffID, ""); code != 404 {
		t.Fatalf("get after delete: %d", code)
	}

	// PUT replaces the members whole.
	code, g = s.do(t, http.MethodPut, scimhttp.GroupsPath+"/"+adminsID, groupJSON("admins", "adm-1", a1, m))
	if code != 200 || g["externalId"] != "adm-1" || len(g["members"].([]any)) != 2 {
		t.Fatalf("put: %d %v", code, g)
	}
	s.wantPerson(t, m, "admin", "admins")
}

func TestSCIMGroupNamesFromExternalID(t *testing.T) {
	s := newSCIMUsers(t)
	s.d.GroupName = domain.GroupNameExternalID
	s.h = routes(s.d)
	u := s.scimUser(t, "u")
	if code, e := s.do(t, http.MethodPost, scimhttp.GroupsPath, groupJSON("Sales", "", u)); code != 400 || e["scimType"] != "invalidValue" {
		t.Fatalf("no externalId: %d %v", code, e)
	}
	code, g := s.do(t, http.MethodPost, scimhttp.GroupsPath, groupJSON("Sales", "0f3c", u))
	if code != 201 {
		t.Fatalf("create: %d %v", code, g)
	}
	s.wantPerson(t, u, "member", "0f3c")
	if code, _ := s.do(t, http.MethodPatch, scimhttp.GroupsPath+"/"+g["id"].(string),
		patchJSON(map[string]any{"op": "replace", "path": "displayName", "value": "Sales EU"})); code != 200 {
		t.Fatalf("rename: %d", code)
	}
	s.wantPerson(t, u, "member", "0f3c")
}

// Two PATCHes of different groups adding the same person at once: each recomputes the person's
// whole set under the person's ee_scim.users row lock, so the last one sees the other's member and
// the final set holds both names, every time.
func TestSCIMConcurrentPatchesOfTwoGroupsKeepBothNames(t *testing.T) {
	s := newSCIMUsers(t)
	p := s.scimUser(t, "p")
	for round := range 8 {
		ids := make([]string, 2)
		for i := range ids {
			code, g := s.do(t, http.MethodPost, scimhttp.GroupsPath, groupJSON(fmt.Sprintf("g%d-%d", round, i), ""))
			if code != 201 {
				t.Fatalf("create: %d %v", code, g)
			}
			ids[i] = g["id"].(string)
		}
		var wg sync.WaitGroup
		codes := make([]int, 2)
		start := make(chan struct{})
		for i, id := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				codes[i], _ = s.do(t, http.MethodPatch, scimhttp.GroupsPath+"/"+id, patchJSON(membersOp("add", p)))
			}()
		}
		close(start)
		wg.Wait()
		if codes[0] != 200 || codes[1] != 200 {
			t.Fatalf("round %d: %v", round, codes)
		}
		_, groups := s.person(t, p)
		for i := range ids {
			if name := fmt.Sprintf("g%d-%d", round, i); !slices.Contains(groups, name) {
				t.Fatalf("round %d: %v lacks %s", round, groups, name)
			}
		}
	}
}

// cancelAfterGroups is identity's directory whose ApplyDirectoryGroups cancels the request once
// identity answered: the identity provider hanging up right after identity committed.
type cancelAfterGroups struct {
	scimapp.People
	cancel context.CancelFunc
}

func (c cancelAfterGroups) ApplyDirectoryGroups(ctx context.Context, batch []identity.DirectoryGroups) error {
	err := c.People.ApplyDirectoryGroups(ctx, batch)
	c.cancel()
	return err
}

// Once identity has accepted the batch, the ee_scim transaction commits even when the request's
// context ends: the two sides stay in step without waiting for the provider's retry.
func TestSCIMGroupWriteCommitsAfterIdentityAnsweredThoughTheRequestEnds(t *testing.T) {
	s := newSCIMUsers(t)
	u := s.scimUser(t, "u")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.d.People = cancelAfterGroups{People: s.d.People, cancel: cancel}
	s.h = routes(s.d)
	code, g := s.doCtx(ctx, t, http.MethodPost, scimhttp.GroupsPath, groupJSON("late", "", u))
	if ctx.Err() == nil {
		t.Fatal("the request was not cancelled")
	}
	s.wantPerson(t, u, "member", "late")
	if n := s.count(t, `select count(*) from ee_scim.groups g join ee_scim.group_members m on m.group_id = g.id
		where g.display_name = 'late' and m.user_id = $1`, u); n != 1 || code != 201 {
		t.Fatalf("ee_scim rows %d, answer %d %v", n, code, g)
	}
}

// A User's record removed takes its memberships with it, and a membership whose User has no
// record (a row left from before) is not answered.
func TestSCIMGroupsAnswerNoMemberWithoutARecord(t *testing.T) {
	s := newSCIMUsers(t)
	ctx := context.Background()
	u, v, w := s.scimUser(t, "u"), s.scimUser(t, "v"), s.scimUser(t, "w")
	code, g := s.do(t, http.MethodPost, scimhttp.GroupsPath, groupJSON("team", "", u, v, w))
	if code != 201 {
		t.Fatalf("create: %d %v", code, g)
	}
	id := g["id"].(string)
	if err := s.d.Users.Delete(ctx, u); err != nil {
		t.Fatal(err)
	}
	if n := s.count(t, `select count(*) from ee_scim.group_members where user_id = $1`, u); n != 0 {
		t.Errorf("memberships of a deleted record: %d", n)
	}
	if _, err := s.pool.Exec(ctx, `delete from ee_scim.users where user_id = $1`, v); err != nil {
		t.Fatal(err)
	}
	code, g = s.do(t, http.MethodGet, scimhttp.GroupsPath+"/"+id, "")
	if code != 200 || len(g["members"].([]any)) != 1 || g["members"].([]any)[0].(map[string]any)["value"] != w {
		t.Fatalf("get: %d %v", code, g)
	}
	code, l := s.do(t, http.MethodGet, scimhttp.GroupsPath, "")
	if code != 200 || len(l["Resources"].([]any)[0].(map[string]any)["members"].([]any)) != 1 {
		t.Fatalf("list: %d %v", code, l)
	}
}

// Two creates of one displayName at once: the unique index decides, one 201 and one 409.
func TestSCIMConcurrentCreatesOfOneDisplayName(t *testing.T) {
	s := newSCIMUsers(t)
	for round := range 6 {
		var wg sync.WaitGroup
		codes := make([]int, 2)
		start := make(chan struct{})
		for i := range codes {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				codes[i], _ = s.do(t, http.MethodPost, scimhttp.GroupsPath, groupJSON(fmt.Sprintf("Dup-%d", round), ""))
			}()
		}
		close(start)
		wg.Wait()
		slices.Sort(codes)
		if !slices.Equal(codes, []int{201, 409}) {
			t.Fatalf("round %d: %v", round, codes)
		}
	}
}

// externalId is unique without case among the groups that have one.
func TestSCIMGroupExternalIDIsUnique(t *testing.T) {
	s := newSCIMUsers(t)
	if code, g := s.do(t, http.MethodPost, scimhttp.GroupsPath, groupJSON("A", "x1")); code != 201 {
		t.Fatalf("create: %d %v", code, g)
	}
	if code, g := s.do(t, http.MethodPost, scimhttp.GroupsPath, groupJSON("B", "")); code != 201 {
		t.Fatalf("create without: %d %v", code, g)
	}
	if code, g := s.do(t, http.MethodPost, scimhttp.GroupsPath, groupJSON("C", "")); code != 201 {
		t.Fatalf("create another without: %d %v", code, g)
	}
	if code, e := s.do(t, http.MethodPost, scimhttp.GroupsPath, groupJSON("D", "X1")); code != 409 || e["scimType"] != "uniqueness" {
		t.Fatalf("taken externalId: %d %v", code, e)
	}
}

// The last-admin guard across the two writers: a Users PATCH deactivating admin A and a Groups
// PATCH taking admin B out of the admin group, at once, with A and B the only admins. Both lock
// the people they change and every active admin in id order, so the second judges what the first
// left: exactly one succeeds, the other is a 409, and an active admin remains, every time.
func TestSCIMLastAdminTwoWriters(t *testing.T) {
	s := newSCIMUsers(t)
	a, b := s.scimUser(t, "a"), s.scimUser(t, "b")
	code, g := s.do(t, http.MethodPost, scimhttp.GroupsPath, groupJSON("admins", "", a, b))
	if code != 201 {
		t.Fatalf("create admins: %d %v", code, g)
	}
	adminsID := g["id"].(string)
	activeAdmins := `select count(*) from identity.users where role = 'admin' and not disabled and not blocked and access_suspended_at is null`
	for round := range 8 {
		if n := s.count(t, activeAdmins); n != 2 {
			t.Fatalf("round %d: %d active admins before", round, n)
		}
		var wg sync.WaitGroup
		codes := make([]int, 2)
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			codes[0], _ = s.do(t, http.MethodPatch, scimhttp.UsersPath+"/"+a,
				patchJSON(map[string]any{"op": "Replace", "path": "active", "value": "False"}))
		}()
		go func() {
			defer wg.Done()
			<-start
			codes[1], _ = s.do(t, http.MethodPatch, scimhttp.GroupsPath+"/"+adminsID, patchJSON(membersOp("remove", b)))
		}()
		close(start)
		wg.Wait()
		ok, refused := 0, 0
		for _, c := range codes {
			switch c {
			case 200:
				ok++
			case 409:
				refused++
			}
		}
		if ok != 1 || refused != 1 {
			t.Fatalf("round %d: codes %v", round, codes)
		}
		if n := s.count(t, activeAdmins); n != 1 {
			t.Fatalf("round %d: %d active admins after", round, n)
		}
		// Back to two active admins for the next round.
		if code, _ := s.do(t, http.MethodPatch, scimhttp.UsersPath+"/"+a, patchJSON(map[string]any{"op": "Replace", "path": "active", "value": true})); code != 200 {
			t.Fatalf("round %d: reactivate: %d", round, code)
		}
		if code, _ := s.do(t, http.MethodPatch, scimhttp.GroupsPath+"/"+adminsID, patchJSON(membersOp("add", b))); code != 200 {
			t.Fatalf("round %d: re-add: %d", round, code)
		}
	}
}
