// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

type groupsSetup struct {
	*usersSetup
	groups *fakeGroups
}

func newGroupsSetup() *groupsSetup {
	u := newUsersSetup()
	g := newGroups(u.users)
	u.d.Groups = g
	return &groupsSetup{usersSetup: u, groups: g}
}

// member provisions a User (a linked person with a record) and returns its id.
func (s *groupsSetup) member(t *testing.T, name string) string {
	t.Helper()
	return mustCreate(t, s.usersSetup, user(mail(name), name+"-oid", true)).ID
}

func (s *groupsSetup) groupsOf(id string) []string { return s.people.people[id].view.Groups }

func (s *groupsSetup) mustCreateGroup(t *testing.T, g domain.GroupResource) GroupView {
	t.Helper()
	v, err := CreateGroup(s.ctx, s.d, g)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	return v
}

func (s *groupsSetup) mustPatchGroup(t *testing.T, id string, ops []domain.PatchOp) GroupView {
	t.Helper()
	v, err := PatchGroup(s.ctx, s.d, id, ops)
	if err != nil {
		t.Fatalf("PatchGroup: %v", err)
	}
	return v
}

func memberOp(op string, ids ...string) domain.PatchOp {
	list := make([]any, 0, len(ids))
	for _, id := range ids {
		list = append(list, map[string]any{"value": id})
	}
	return domain.PatchOp{Op: op, Path: "members", Value: list}
}

func sorted(ids ...string) []string { return slices.Sorted(slices.Values(ids)) }

func TestCreateGroupAppliesTheMembersSetsInOneBatch(t *testing.T) {
	s := newGroupsSetup()
	ann, bob := s.member(t, "ann"), s.member(t, "bob")
	v := s.mustCreateGroup(t, domain.GroupResource{DisplayName: " Sales ", ExternalID: " s-1 ", Members: []string{strings.ToUpper(bob), ann, bob}})
	if v.DisplayName != "Sales" || v.ExternalID != "s-1" || !reflect.DeepEqual(v.Members, sorted(ann, bob)) || v.ID == "" || v.Created.IsZero() {
		t.Fatalf("view %+v", v)
	}
	if len(s.people.batches) != 1 || len(s.people.batches[0]) != 2 {
		t.Fatalf("batches %+v", s.people.batches)
	}
	for _, id := range []string{ann, bob} {
		if got := s.groupsOf(id); !reflect.DeepEqual(got, []string{"Sales"}) {
			t.Errorf("%s groups %v", id, got)
		}
	}
	if !reflect.DeepEqual(s.groups.locked, [][]string{sorted(ann, bob)}) {
		t.Fatalf("locked %v, want the members in id order", s.groups.locked)
	}
	got, err := GetGroup(s.ctx, s.d, strings.ToUpper(v.ID), true)
	if err != nil || !reflect.DeepEqual(got, v) {
		t.Fatalf("GetGroup %+v, %v; want %+v", got, err, v)
	}
}

func TestAGroupWithoutMembersCallsNoIdentity(t *testing.T) {
	s := newGroupsSetup()
	v := s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Empty"})
	if v.Members != nil || len(s.people.batches) != 0 || s.groups.writes != 1 {
		t.Fatalf("view %+v batches %v writes %d", v, s.people.batches, s.groups.writes)
	}
}

func TestMembersMustBeProvisionedUsers(t *testing.T) {
	s := newGroupsSetup()
	ann := s.member(t, "ann")
	unlinked := s.people.add("carl", "Carl", false, false)
	noRecord := s.member(t, "dora")
	delete(s.users.rows, noRecord)
	stale := s.member(t, "eve")
	s.people.people[stale].view.DirectoryManaged = false
	for name, id := range map[string]string{
		"not a resource id":           "carl",
		"unknown":                     "0b8f9c1e-1d2a-4c3b-9e8f-7a6b5c4d3e2f",
		"a person never provisioned":  unlinked,
		"a linked person, no record":  noRecord,
		"a record of an unlinked one": stale,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := CreateGroup(s.ctx, s.d, domain.GroupResource{DisplayName: "Sales", Members: []string{ann, id}})
			if d := wantErr(t, err, 400, domain.ScimTypeInvalidValue); d != "unknown member" {
				t.Fatalf("detail %q", d)
			}
			if s.groups.writes != 0 || len(s.people.batches) != 0 || len(s.groups.rows) != 0 {
				t.Fatalf("something was written: writes %d batches %v", s.groups.writes, s.people.batches)
			}
		})
	}
}

func TestATakenDisplayNameIsAConflictWithNothingApplied(t *testing.T) {
	s := newGroupsSetup()
	ann := s.member(t, "ann")
	s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Sales"})
	_, err := CreateGroup(s.ctx, s.d, domain.GroupResource{DisplayName: "SALES", Members: []string{ann}})
	wantErr(t, err, 409, domain.ScimTypeUniqueness)
	other := s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Ops", Members: []string{ann}})
	batches := len(s.people.batches)
	_, err = PatchGroup(s.ctx, s.d, other.ID, []domain.PatchOp{{Op: "replace", Path: "displayName", Value: "sales"}})
	wantErr(t, err, 409, domain.ScimTypeUniqueness)
	if len(s.people.batches) != batches || !reflect.DeepEqual(s.groupsOf(ann), []string{"Ops"}) {
		t.Fatalf("identity was asked: %v", s.people.batches)
	}
}

func TestTheGroupNameSourceExternalID(t *testing.T) {
	s := newGroupsSetup()
	s.d.GroupName = domain.GroupNameExternalID
	ann := s.member(t, "ann")
	_, err := CreateGroup(s.ctx, s.d, domain.GroupResource{DisplayName: "Sales", Members: []string{ann}})
	wantErr(t, err, 400, domain.ScimTypeInvalidValue)
	v := s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Sales", ExternalID: "0f3c", Members: []string{ann}})
	if !reflect.DeepEqual(s.groupsOf(ann), []string{"0f3c"}) {
		t.Fatalf("groups %v", s.groupsOf(ann))
	}
	// A rename of the displayName changes no stored name: identity is not asked.
	batches := len(s.people.batches)
	s.mustPatchGroup(t, v.ID, []domain.PatchOp{{Op: "Replace", Path: "displayName", Value: "Sales EU"}})
	if len(s.people.batches) != batches {
		t.Fatalf("a rename of the displayName sent %v", s.people.batches[batches:])
	}
	// Removing the externalId is refused.
	_, err = PatchGroup(s.ctx, s.d, v.ID, []domain.PatchOp{{Op: "remove", Path: "externalId"}})
	wantErr(t, err, 400, domain.ScimTypeInvalidValue)
}

func TestPatchGroupSendsTheWholeSetOfOnlyTheAffectedPeople(t *testing.T) {
	s := newGroupsSetup()
	ann, bob, cid := s.member(t, "ann"), s.member(t, "bob"), s.member(t, "cid")
	s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Ops", Members: []string{ann}})
	sales := s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Sales", Members: []string{bob}})
	s.people.batches = nil
	v := s.mustPatchGroup(t, sales.ID, []domain.PatchOp{memberOp("Add", ann, strings.ToUpper(cid))})
	if !reflect.DeepEqual(v.Members, sorted(ann, bob, cid)) {
		t.Fatalf("members %v", v.Members)
	}
	want := map[string][]string{ann: {"Ops", "Sales"}, cid: {"Sales"}}
	if len(s.people.batches) != 1 || len(s.people.batches[0]) != 2 {
		t.Fatalf("batches %+v", s.people.batches)
	}
	for _, b := range s.people.batches[0] {
		if !reflect.DeepEqual(b.Groups, want[b.UserID]) {
			t.Errorf("%s got %v, want %v", b.UserID, b.Groups, want[b.UserID])
		}
	}
	// Entra ID's remove of one member by the members[value eq] path.
	s.mustPatchGroup(t, sales.ID, []domain.PatchOp{{Op: "Remove", Path: `members[value eq "` + ann + `"]`}})
	if !reflect.DeepEqual(s.groupsOf(ann), []string{"Ops"}) || !reflect.DeepEqual(s.groupsOf(bob), []string{"Sales"}) {
		t.Fatalf("ann %v bob %v", s.groupsOf(ann), s.groupsOf(bob))
	}
	// The last group gone: an empty set, not nil.
	s.mustPatchGroup(t, sales.ID, []domain.PatchOp{{Op: "remove", Path: "members"}})
	if g := s.groupsOf(bob); g == nil || len(g) != 0 {
		t.Fatalf("bob %#v", g)
	}
	// A change of an attribute that is no name writes the group and asks identity nothing.
	n := len(s.people.batches)
	s.mustPatchGroup(t, sales.ID, []domain.PatchOp{{Op: "replace", Path: "externalId", Value: "s-9"}})
	if len(s.people.batches) != n {
		t.Fatalf("identity asked for no change")
	}
}

func TestRemovingSeveralAdminsIsRefusedWhole(t *testing.T) {
	s := newGroupsSetup()
	a1, a2, m := s.member(t, "a1"), s.member(t, "a2"), s.member(t, "m")
	admins := s.mustCreateGroup(t, domain.GroupResource{DisplayName: adminGroup, Members: []string{a1, a2}})
	stored := *cloneRecord(s.groups.rows[admins.ID])
	writes := s.groups.writes

	_, err := PatchGroup(s.ctx, s.d, strings.ToUpper(admins.ID), []domain.PatchOp{memberOp("remove", a1, a2)})
	if d := wantErr(t, err, 409, ""); d != domain.LastAdminDetail {
		t.Fatalf("detail %q", d)
	}
	if s.groups.writes != writes || !reflect.DeepEqual(*s.groups.rows[admins.ID], stored) {
		t.Fatalf("the group was written: %+v", s.groups.rows[admins.ID])
	}
	for _, id := range []string{a1, a2} {
		if !reflect.DeepEqual(s.groupsOf(id), []string{adminGroup}) {
			t.Fatalf("%s groups %v", id, s.groupsOf(id))
		}
	}
	if len(s.audit.entries) != 1 {
		t.Fatalf("audit %+v", s.audit.entries)
	}
	e := s.audit.entries[0]
	if e.Action != ActionChangeRefused || e.Target == nil || *e.Target != admins.ID || e.ActorID != nil ||
		!reflect.DeepEqual(e.Meta, map[string]any{"reason": domain.ReasonLastAdmin}) {
		t.Fatalf("record %+v", e)
	}

	// Deleting the group is the same refusal.
	wantErr(t, DeleteGroup(s.ctx, s.d, admins.ID), 409, "")
	if s.groups.rows[admins.ID] == nil || s.groups.writes != writes {
		t.Fatal("the group was deleted")
	}
	// Removing one of the two leaves an admin: accepted.
	s.mustPatchGroup(t, admins.ID, []domain.PatchOp{memberOp("remove", a1)})
	if len(s.groupsOf(a1)) != 0 || !reflect.DeepEqual(s.groupsOf(a2), []string{adminGroup}) || len(s.groupsOf(m)) != 0 {
		t.Fatalf("a1 %v a2 %v", s.groupsOf(a1), s.groupsOf(a2))
	}
}

func TestALastAdminRefusalOfACreateHasNoTarget(t *testing.T) {
	s := newGroupsSetup()
	a := s.member(t, "a")
	s.people.people[a].view.Groups = []string{adminGroup}
	// identity refuses the batch (as it would for any change leaving no active admin).
	s.people.failOn, s.people.failWith = "groups", kernel.NewDomainError(identity.CodeLastAdmin, "no admin")
	_, err := CreateGroup(s.ctx, s.d, domain.GroupResource{DisplayName: "x", Members: []string{a}})
	wantErr(t, err, 409, "")
	if len(s.audit.entries) != 1 || s.audit.entries[0].Target != nil || len(s.groups.rows) != 0 {
		t.Fatalf("audit %+v rows %d", s.audit.entries, len(s.groups.rows))
	}
	s.audit.err = errDown
	_, err = CreateGroup(s.ctx, s.d, domain.GroupResource{DisplayName: "x", Members: []string{a}})
	if !errors.Is(err, errDown) {
		t.Fatalf("a failed record: %v", err)
	}
}

func TestIdentityRefusalsOfAGroupWrite(t *testing.T) {
	s := newGroupsSetup()
	a := s.member(t, "a")
	for _, c := range []struct {
		name     string
		err      error
		status   int
		scimType string
	}{
		{"a member unlinked meanwhile", kernel.NewDomainError("not_found", "user not found"), 400, domain.ScimTypeInvalidValue},
		{"invalid input", kernel.NewDomainError("invalid_input", "groups: local groups are managed in the gateway, not by the directory"), 400, domain.ScimTypeInvalidValue},
	} {
		t.Run(c.name, func(t *testing.T) {
			s.people.failOn, s.people.failWith = "groups", c.err
			_, err := CreateGroup(s.ctx, s.d, domain.GroupResource{DisplayName: "x", Members: []string{a}})
			wantErr(t, err, c.status, c.scimType)
			if len(s.groups.rows) != 0 {
				t.Fatal("written")
			}
		})
	}
	s.people.failWith = errDown
	if _, err := CreateGroup(s.ctx, s.d, domain.GroupResource{DisplayName: "x", Members: []string{a}}); !errors.Is(err, errDown) {
		t.Fatalf("got %v", err)
	}
}

func TestRenameRewritesEveryMembersSet(t *testing.T) {
	s := newGroupsSetup()
	ann, bob := s.member(t, "ann"), s.member(t, "bob")
	s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Ops", Members: []string{ann}})
	sales := s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Sales", Members: []string{ann, bob}})
	s.people.batches = nil
	v := s.mustPatchGroup(t, sales.ID, []domain.PatchOp{{Op: "Replace", Path: "displayName", Value: "Sales EU"}})
	if v.DisplayName != "Sales EU" || len(s.people.batches) != 1 || len(s.people.batches[0]) != 2 {
		t.Fatalf("view %+v batches %+v", v, s.people.batches)
	}
	if !reflect.DeepEqual(s.groupsOf(ann), []string{"Ops", "Sales EU"}) || !reflect.DeepEqual(s.groupsOf(bob), []string{"Sales EU"}) {
		t.Fatalf("ann %v bob %v", s.groupsOf(ann), s.groupsOf(bob))
	}
}

func TestAStaleMemberIsLeftOutOfTheBatch(t *testing.T) {
	s := newGroupsSetup()
	ann, bob := s.member(t, "ann"), s.member(t, "bob")
	sales := s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Sales", Members: []string{ann, bob}})
	s.people.people[bob].view.DirectoryManaged = false // an admin unlinked bob
	s.people.batches = nil
	v := s.mustPatchGroup(t, sales.ID, []domain.PatchOp{{Op: "replace", Path: "displayName", Value: "Sales EU"}, memberOp("remove", bob)})
	if !reflect.DeepEqual(v.Members, []string{ann}) {
		t.Fatalf("members %v", v.Members)
	}
	if len(s.people.batches) != 1 || len(s.people.batches[0]) != 1 || s.people.batches[0][0].UserID != ann {
		t.Fatalf("batches %+v", s.people.batches)
	}
	// Added again, an unlinked person is an unknown member.
	_, err := PatchGroup(s.ctx, s.d, sales.ID, []domain.PatchOp{memberOp("add", bob)})
	wantErr(t, err, 400, domain.ScimTypeInvalidValue)
}

func TestReplaceGroupIsAWholeReplace(t *testing.T) {
	s := newGroupsSetup()
	ann, bob := s.member(t, "ann"), s.member(t, "bob")
	sales := s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Sales", ExternalID: "s-1", Members: []string{ann}})
	v, err := ReplaceGroup(s.ctx, s.d, sales.ID, domain.GroupResource{DisplayName: "Sales", Members: []string{bob}})
	if err != nil || v.ExternalID != "" || !reflect.DeepEqual(v.Members, []string{bob}) || v.Created != sales.Created || !v.LastModified.After(sales.LastModified) {
		t.Fatalf("view %+v, %v", v, err)
	}
	if g := s.groupsOf(ann); len(g) != 0 || !reflect.DeepEqual(s.groupsOf(bob), []string{"Sales"}) {
		t.Fatalf("ann %v bob %v", g, s.groupsOf(bob))
	}
	_, err = ReplaceGroup(s.ctx, s.d, "0b8f9c1e-1d2a-4c3b-9e8f-7a6b5c4d3e2f", domain.GroupResource{DisplayName: "x"})
	wantErr(t, err, 404, "")
}

func TestDeleteGroupRemovesTheNameFromItsMembers(t *testing.T) {
	s := newGroupsSetup()
	ann, bob := s.member(t, "ann"), s.member(t, "bob")
	s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Ops", Members: []string{ann}})
	sales := s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Sales", Members: []string{ann, bob}})
	s.people.batches = nil
	if err := DeleteGroup(s.ctx, s.d, sales.ID); err != nil {
		t.Fatal(err)
	}
	if len(s.people.batches) != 1 || !reflect.DeepEqual(s.groupsOf(ann), []string{"Ops"}) || len(s.groupsOf(bob)) != 0 {
		t.Fatalf("batches %+v ann %v bob %v", s.people.batches, s.groupsOf(ann), s.groupsOf(bob))
	}
	_, err := GetGroup(s.ctx, s.d, sales.ID, true)
	wantErr(t, err, 404, "")
	wantErr(t, DeleteGroup(s.ctx, s.d, sales.ID), 404, "")
	wantErr(t, DeleteGroup(s.ctx, s.d, "sales"), 404, "")
}

func TestGetAndListGroups(t *testing.T) {
	s := newGroupsSetup()
	ann := s.member(t, "ann")
	ops := s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Ops", Members: []string{ann}})
	s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Sales"})
	s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Eng"})

	got, err := GetGroup(s.ctx, s.d, ops.ID, false)
	if err != nil || got.Members != nil || got.DisplayName != "Ops" {
		t.Fatalf("without members %+v, %v", got, err)
	}
	for _, id := range []string{"ops", "0b8f9c1e-1d2a-4c3b-9e8f-7a6b5c4d3e2f"} {
		_, err := GetGroup(s.ctx, s.d, id, true)
		wantErr(t, err, 404, "")
	}

	l, err := ListGroups(s.ctx, s.d, `displayName eq "OPS"`, domain.Page{StartIndex: 1, Count: 10}, true)
	if err != nil || l.Total != 1 || len(l.Groups) != 1 || !reflect.DeepEqual(l.Groups[0].Members, []string{ann}) {
		t.Fatalf("filtered %+v, %v", l, err)
	}
	l, err = ListGroups(s.ctx, s.d, "", domain.Page{StartIndex: 2, Count: 1}, false)
	if err != nil || l.Total != 3 || l.StartIndex != 2 || len(l.Groups) != 1 || l.Groups[0].DisplayName != "Sales" || l.Groups[0].Members != nil {
		t.Fatalf("window %+v, %v", l, err)
	}
	_, err = ListGroups(s.ctx, s.d, `userName eq "x"`, domain.Page{StartIndex: 1, Count: 10}, true)
	wantErr(t, err, 400, domain.ScimTypeInvalidFilter)
}

func TestGroupStoreFailuresAreReturned(t *testing.T) {
	for _, step := range []string{"write", "lock", "insert", "update", "delete", "lockUsers", "groupsOf", "commit", "byID", "list"} {
		t.Run(step, func(t *testing.T) {
			s := newGroupsSetup()
			ann := s.member(t, "ann")
			g := s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Ops", Members: []string{ann}})
			s.groups.failOn = step
			var errs []error
			_, err := CreateGroup(s.ctx, s.d, domain.GroupResource{DisplayName: "Sales", Members: []string{ann}})
			errs = append(errs, err)
			_, err = PatchGroup(s.ctx, s.d, g.ID, []domain.PatchOp{memberOp("remove", ann)})
			errs = append(errs, err)
			_, err = GetGroup(s.ctx, s.d, g.ID, true)
			errs = append(errs, err)
			_, err = ListGroups(s.ctx, s.d, "", domain.Page{StartIndex: 1, Count: 10}, true)
			errs = append(errs, err)
			errs = append(errs, DeleteGroup(s.ctx, s.d, g.ID))
			n := 0
			for _, err := range errs {
				if errors.Is(err, errDown) {
					n++
				} else if err != nil {
					t.Errorf("unexpected %v", err)
				}
			}
			if n == 0 {
				t.Fatalf("no call failed at %s", step)
			}
		})
	}
}

func TestPeopleFailuresWhileCheckingMembersAreReturned(t *testing.T) {
	s := newGroupsSetup()
	ann := s.member(t, "ann")
	s.people.failOn, s.people.failWith = "people", errDown
	if _, err := CreateGroup(s.ctx, s.d, domain.GroupResource{DisplayName: "x", Members: []string{ann}}); !errors.Is(err, errDown) {
		t.Fatalf("got %v", err)
	}
}

func TestPatchGroupRefusesABadPatchAndAnUnknownGroup(t *testing.T) {
	s := newGroupsSetup()
	g := s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Ops"})
	_, err := PatchGroup(s.ctx, s.d, g.ID, []domain.PatchOp{{Op: "remove", Path: "displayName"}})
	wantErr(t, err, 400, domain.ScimTypeInvalidValue)
	_, err = PatchGroup(s.ctx, s.d, "0b8f9c1e-1d2a-4c3b-9e8f-7a6b5c4d3e2f", []domain.PatchOp{memberOp("add")})
	wantErr(t, err, 404, "")
	_, err = PatchGroup(s.ctx, s.d, "nope", nil)
	wantErr(t, err, 404, "")
	_, err = ReplaceGroup(s.ctx, s.d, g.ID, domain.GroupResource{DisplayName: "local:x"})
	wantErr(t, err, 400, domain.ScimTypeInvalidValue)
	_, err = CreateGroup(s.ctx, s.d, domain.GroupResource{DisplayName: " "})
	wantErr(t, err, 400, domain.ScimTypeInvalidValue)
}

// The members' identity state is read in one batch before the ee_scim transaction opens: no
// per-member read, and nothing of identity is read while the transaction holds its connection
// unless the group changed meanwhile.
func TestAGroupWriteReadsTheMembersInOneBatchBeforeItsTransaction(t *testing.T) {
	s := newGroupsSetup()
	ann, bob := s.member(t, "ann"), s.member(t, "bob")
	sales := s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Sales", Members: []string{ann}})
	s.people.calls = nil
	var atWrite []string
	s.groups.beforeWrite = func() { atWrite = slices.Clone(s.people.calls) }
	s.mustPatchGroup(t, sales.ID, []domain.PatchOp{{Op: "replace", Path: "displayName", Value: "Sales EU"}, memberOp("add", bob)})
	if !reflect.DeepEqual(atWrite, []string{"people"}) || !reflect.DeepEqual(s.people.calls, []string{"people", "groups"}) {
		t.Fatalf("before the transaction %v, in all %v", atWrite, s.people.calls)
	}
	if !reflect.DeepEqual(s.groupsOf(ann), []string{"Sales EU"}) || !reflect.DeepEqual(s.groupsOf(bob), []string{"Sales EU"}) {
		t.Fatalf("ann %v bob %v", s.groupsOf(ann), s.groupsOf(bob))
	}
	// A create reads the members it names, a bad patch or an unknown group reads nobody.
	s.people.calls = nil
	s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Ops", Members: []string{ann}})
	if !reflect.DeepEqual(s.people.calls, []string{"people", "groups"}) {
		t.Fatalf("create %v", s.people.calls)
	}
	s.people.calls = nil
	if _, err := PatchGroup(s.ctx, s.d, sales.ID, []domain.PatchOp{{Op: "remove", Path: "displayName"}}); err == nil {
		t.Fatal("a bad patch was accepted")
	}
	_, err := PatchGroup(s.ctx, s.d, "0b8f9c1e-1d2a-4c3b-9e8f-7a6b5c4d3e2f", []domain.PatchOp{memberOp("add", ann)})
	wantErr(t, err, 404, "")
	if len(s.people.calls) != 0 {
		t.Fatalf("read %v", s.people.calls)
	}
}

// A member the batch before the transaction did not know (another write added them meanwhile) is
// read in the transaction, again in one batch.
func TestAMemberAddedMeanwhileIsReadInTheTransaction(t *testing.T) {
	s := newGroupsSetup()
	ann, bob := s.member(t, "ann"), s.member(t, "bob")
	sales := s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Sales", Members: []string{ann}})
	s.people.calls = nil
	s.groups.beforeWrite = func() { s.groups.rows[sales.ID].Resource.Members = sorted(ann, bob) }
	s.mustPatchGroup(t, sales.ID, []domain.PatchOp{{Op: "replace", Path: "displayName", Value: "Sales EU"}})
	if !reflect.DeepEqual(s.people.calls, []string{"people", "people", "groups"}) || !reflect.DeepEqual(s.groupsOf(bob), []string{"Sales EU"}) {
		t.Fatalf("calls %v bob %v", s.people.calls, s.groupsOf(bob))
	}
	// That read failing is the error, nothing written.
	s.groups.rows[sales.ID].Resource.Members = sorted(ann)
	s.groups.beforeWrite = func() {
		s.groups.rows[sales.ID].Resource.Members = sorted(ann, bob)
		s.people.failOn, s.people.failWith = "people", errDown
	}
	writes := s.groups.writes
	if _, err := PatchGroup(s.ctx, s.d, sales.ID, []domain.PatchOp{{Op: "replace", Path: "displayName", Value: "Sales DE"}}); !errors.Is(err, errDown) || s.groups.writes != writes {
		t.Fatalf("got %v, writes %d", err, s.groups.writes-writes)
	}
}

// A group without a name under the source (a row stored before the check) refuses the write of
// any group its members are in; identity is not asked.
func TestAMemberOfANamelessGroupIsRefused(t *testing.T) {
	s := newGroupsSetup()
	ann := s.member(t, "ann")
	ops := s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Ops", Members: []string{ann}})
	s.groups.rows[ops.ID].Resource.DisplayName = " "
	batches := len(s.people.batches)
	_, err := CreateGroup(s.ctx, s.d, domain.GroupResource{DisplayName: "Sales", Members: []string{ann}})
	wantErr(t, err, 400, domain.ScimTypeInvalidValue)
	if len(s.people.batches) != batches {
		t.Fatal("identity was asked")
	}
}

// A Group named ar:... stored before the prefix was reserved gives its members nothing, and never
// stands in the way of a removal from another group.
func TestAStoredEcosystemGroupDoesNotBlockARemoval(t *testing.T) {
	s := newGroupsSetup()
	ann, bob := s.member(t, "ann"), s.member(t, "bob")
	admins := s.mustCreateGroup(t, domain.GroupResource{DisplayName: adminGroup, Members: []string{ann, bob}})
	old := "6a000000-0000-4000-8000-999999999999"
	s.groups.rows[old] = &GroupRecord{ID: old, Resource: domain.GroupResource{DisplayName: "ar:ops", Members: []string{ann}}}
	s.mustPatchGroup(t, admins.ID, []domain.PatchOp{memberOp("remove", ann)})
	if got := s.groupsOf(ann); !reflect.DeepEqual(got, []string{}) {
		t.Fatalf("ann groups %#v", got)
	}
	if got := s.groupsOf(bob); !reflect.DeepEqual(got, []string{adminGroup}) {
		t.Fatalf("bob groups %v", got)
	}
}

// Groups holding an ar: displayName or externalId from before the prefix was reserved still take
// writes that keep it, so a member can be removed through them.
func TestAStoredEcosystemNameDoesNotBlockMemberChanges(t *testing.T) {
	cases := []struct {
		name   string
		stored domain.GroupResource
	}{
		{"an ar: externalId", domain.GroupResource{DisplayName: adminGroup, ExternalID: "ar:x"}},
		{"an ar: displayName", domain.GroupResource{DisplayName: "ar:ops"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newGroupsSetup()
			ann, bob := s.member(t, "ann"), s.member(t, "bob")
			id := "6a000000-0000-4000-8000-999999999999"
			stored := c.stored
			stored.Members = []string{ann, bob}
			s.groups.rows[id] = &GroupRecord{ID: id, Resource: stored}
			// Another group brings identity up to date with what the stored one gives.
			s.mustCreateGroup(t, domain.GroupResource{DisplayName: "Ops", Members: []string{ann, bob}})
			if got := slices.Contains(s.groupsOf(ann), adminGroup); got != (c.stored.DisplayName == adminGroup) {
				t.Fatalf("ann groups before %#v", s.groupsOf(ann))
			}

			s.mustPatchGroup(t, id, []domain.PatchOp{memberOp("remove", ann)})
			if got := s.groupsOf(ann); !reflect.DeepEqual(got, []string{"Ops"}) {
				t.Fatalf("ann groups after PATCH %#v", got)
			}

			// PUT with the stored names, in another case and padded, is no new name either.
			put := c.stored
			put.Members = []string{ann}
			for _, name := range []*string{&put.DisplayName, &put.ExternalID} {
				if strings.HasPrefix(*name, "ar:") {
					*name = " " + strings.ToUpper(*name)
				}
			}
			if _, err := ReplaceGroup(s.ctx, s.d, id, put); err != nil {
				t.Fatalf("PUT: %v", err)
			}
			if got := s.groupsOf(bob); !reflect.DeepEqual(got, []string{"Ops"}) {
				t.Fatalf("bob groups after PUT %#v", got)
			}
		})
	}
}

func TestAWriteThatBringsInAnEcosystemNameIsRefused(t *testing.T) {
	s := newGroupsSetup()
	ann := s.member(t, "ann")
	for _, g := range []domain.GroupResource{{DisplayName: "ar:ops"}, {DisplayName: "Ops", ExternalID: "ar:ops"}} {
		_, err := CreateGroup(s.ctx, s.d, g)
		wantErr(t, err, 400, domain.ScimTypeInvalidValue)
	}
	id := "6a000000-0000-4000-8000-999999999999"
	s.groups.rows[id] = &GroupRecord{ID: id, Resource: domain.GroupResource{DisplayName: "Sales", ExternalID: "ar:x", Members: []string{ann}}}
	for _, g := range []domain.GroupResource{
		{DisplayName: "ar:ops", ExternalID: "ar:x"},
		{DisplayName: "Sales", ExternalID: "ar:y"},
		{DisplayName: "ar:x", ExternalID: "ar:x"},
	} {
		_, err := ReplaceGroup(s.ctx, s.d, id, g)
		wantErr(t, err, 400, domain.ScimTypeInvalidValue)
		_, err = PatchGroup(s.ctx, s.d, id, []domain.PatchOp{
			{Op: "replace", Value: map[string]any{"displayName": g.DisplayName, "externalId": g.ExternalID}},
		})
		wantErr(t, err, 400, domain.ScimTypeInvalidValue)
	}
}
