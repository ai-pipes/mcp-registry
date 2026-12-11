// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

type usersSetup struct {
	d      Deps
	people *fakePeople
	users  *fakeUsers
	audit  *fakeAudit
	ctx    context.Context
}

func newUsersSetup() *usersSetup {
	s := &usersSetup{people: newPeople(), users: newUsers(), audit: &fakeAudit{}, ctx: context.Background()}
	s.d = Deps{People: s.people, Users: s.users, Audit: s.audit}
	return s
}

func user(userName, externalID string, active bool) domain.UserResource {
	return domain.UserResource{
		UserName: userName, ExternalID: externalID, DisplayName: "Name of " + userName, Active: active,
		Emails: []domain.Email{{Value: "other@example.com"}, {Value: userName, Primary: true}},
	}
}

// wantErr checks err is a SCIM error of that status and scimType and returns its detail.
func wantErr(t *testing.T, err error, status int, scimType string) string {
	t.Helper()
	var e domain.Error
	if !errors.As(err, &e) {
		t.Fatalf("not a SCIM error: %v", err)
	}
	if e.Status != status || e.ScimType != scimType {
		t.Fatalf("error %+v, want %d %q", e, status, scimType)
	}
	return e.Detail
}

// mail is an address at the example domain.
func mail(local string) string { return local + "@" + "example.com" }

func mustCreate(t *testing.T, s *usersSetup, u domain.UserResource) UserView {
	t.Helper()
	v, err := CreateUser(s.ctx, s.d, u)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	return v
}

func mustList(t *testing.T, s *usersSetup, filter string, page domain.Page) UserList {
	t.Helper()
	l, err := ListUsers(s.ctx, s.d, filter, page)
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	return l
}

func mustPatch(t *testing.T, s *usersSetup, id string, ops []domain.PatchOp) UserView {
	t.Helper()
	v, err := PatchUser(s.ctx, s.d, id, ops)
	if err != nil {
		t.Fatalf("PatchUser: %v", err)
	}
	return v
}

func TestCreateUserCreatesThePersonAndTheRecord(t *testing.T) {
	s := newUsersSetup()
	v, err := CreateUser(s.ctx, s.d, user("alice@example.com", " alice-oid ", true))
	if err != nil {
		t.Fatal(err)
	}
	p := s.people.people[v.ID]
	if p == nil || p.view.Sub != "alice-oid" || p.view.Name != "Name of alice@example.com" || *p.view.Email != "alice@example.com" || !p.view.Active || !p.view.DirectoryManaged {
		t.Fatalf("person %+v", p)
	}
	rec := s.users.rows[v.ID]
	if rec == nil || rec.UserName != "alice@example.com" || rec.ExternalID != "alice-oid" {
		t.Fatalf("record %+v", rec)
	}
	if v.UserName != "alice@example.com" || v.ExternalID != "alice-oid" || v.DisplayName != "Name of alice@example.com" || v.Email != "alice@example.com" || !v.Active || v.Created.IsZero() {
		t.Errorf("view %+v", v)
	}
}

func TestCreateUserWithoutExternalIDTakesTheUserNameAsSubject(t *testing.T) {
	s := newUsersSetup()
	u := user("bob@example.com", "", false)
	u.Emails = nil
	v, err := CreateUser(s.ctx, s.d, u)
	if err != nil {
		t.Fatal(err)
	}
	if p := s.people.people[v.ID]; p.view.Sub != "bob@example.com" || p.view.Active || p.view.Email != nil {
		t.Fatalf("person %+v", p.view)
	}
	if v.Email != "" || v.Active {
		t.Errorf("view %+v", v)
	}
}

func TestCreateUserAdoptsAnUnlinkedPersonBySubject(t *testing.T) {
	s := newUsersSetup()
	id := s.people.add("carol-sub", "Carol", false, false)
	v, err := CreateUser(s.ctx, s.d, user("carol@example.com", "carol-sub", true))
	if err != nil {
		t.Fatal(err)
	}
	if v.ID != id || !s.people.people[id].view.DirectoryManaged || v.DisplayName != "Name of carol@example.com" {
		t.Fatalf("adopted %+v", v)
	}
}

func TestCreateUserUniqueness(t *testing.T) {
	s := newUsersSetup()
	first, err := CreateUser(s.ctx, s.d, user("alice@example.com", "alice-oid", true))
	if err != nil {
		t.Fatal(err)
	}
	n := len(s.people.people)
	// The same userName (any case) for another subject.
	_, err = CreateUser(s.ctx, s.d, user("ALICE@example.com", "other-oid", true))
	wantErr(t, err, 409, domain.ScimTypeUniqueness)
	// The same subject under another userName, while the User is active.
	_, err = CreateUser(s.ctx, s.d, user("alice2@example.com", "alice-oid", true))
	if detail := wantErr(t, err, 409, domain.ScimTypeUniqueness); !strings.Contains(detail, "subject") {
		t.Errorf("detail %q", detail)
	}
	if len(s.people.people) != n || s.people.people[first.ID].view.Name != "Name of alice@example.com" {
		t.Error("a refused POST wrote")
	}
	// A service account's subject.
	s.people.add("svc-ci", "ci", false, true)
	_, err = CreateUser(s.ctx, s.d, user("ci@example.com", "svc-ci", true))
	wantErr(t, err, 409, domain.ScimTypeUniqueness)
	// local-admin.
	_, err = CreateUser(s.ctx, s.d, user("root@example.com", "local-admin", true))
	if detail := wantErr(t, err, 400, domain.ScimTypeInvalidValue); !strings.Contains(detail, "local-admin") {
		t.Errorf("detail %q", detail)
	}
}

func TestCreateUserLosesARaceOnTheIndex(t *testing.T) {
	s := newUsersSetup()
	s.users.taken = true
	_, err := CreateUser(s.ctx, s.d, user("alice@example.com", "alice-oid", true))
	wantErr(t, err, 409, domain.ScimTypeUniqueness)
}

func TestCreateUserRepairsAMissingRecordAndReactivatesADeletedUser(t *testing.T) {
	s := newUsersSetup()
	v, err := CreateUser(s.ctx, s.d, user("alice@example.com", "alice-oid", true))
	if err != nil {
		t.Fatal(err)
	}
	// The record never got written (the identity write went through, the second did not).
	delete(s.users.rows, v.ID)
	again, err := CreateUser(s.ctx, s.d, user("alice@example.com", "alice-oid", true))
	if err != nil || again.ID != v.ID || s.users.rows[v.ID] == nil {
		t.Fatalf("repair: %+v %v", again, err)
	}
	// Deleted (deactivated), then posted again: active again.
	if err := DeleteUser(s.ctx, s.d, v.ID); err != nil {
		t.Fatal(err)
	}
	if s.people.people[v.ID].view.Active {
		t.Fatal("DELETE left the person active")
	}
	again, err = CreateUser(s.ctx, s.d, user("alice@example.com", "alice-oid", true))
	if err != nil || again.ID != v.ID || !again.Active || !s.people.people[v.ID].view.Active {
		t.Fatalf("re-activation: %+v %v", again, err)
	}
}

func TestCreateUserTakesBackAnUnlinkedPersonsRecord(t *testing.T) {
	s := newUsersSetup()
	v := mustCreate(t, s, user("alice@example.com", "alice-oid", true))
	s.people.people[v.ID].view.DirectoryManaged = false // an admin unlinked her
	if _, err := GetUser(s.ctx, s.d, v.ID); err == nil {
		t.Fatal("an unlinked person is still a User")
	}
	again, err := CreateUser(s.ctx, s.d, user("alice@example.com", "alice-oid", true))
	if err != nil || again.ID != v.ID || !s.people.people[v.ID].view.DirectoryManaged {
		t.Fatalf("relink: %+v %v", again, err)
	}
}

func TestLastAdminRefusalIsAuditedAndA409(t *testing.T) {
	s := newUsersSetup()
	admin := s.people.add("admin-sub", "Admin", true, false)
	// Adopting the only admin as inactive.
	_, err := CreateUser(s.ctx, s.d, user("admin@example.com", "admin-sub", false))
	if detail := wantErr(t, err, 409, ""); detail != domain.LastAdminDetail {
		t.Errorf("detail %q", detail)
	}
	if len(s.audit.entries) != 1 {
		t.Fatalf("audit %+v", s.audit.entries)
	}
	a := s.audit.entries[0]
	if a.Action != "scim.change_refused" || a.Target == nil || *a.Target != admin || fmt.Sprint(a.Meta) != "map[reason:last_admin]" || a.ActorID != nil {
		t.Errorf("record %+v", a)
	}
	// Linked, then deactivated by PATCH and by DELETE: refused the same way.
	v, err := CreateUser(s.ctx, s.d, user("admin@example.com", "admin-sub", true))
	if err != nil {
		t.Fatal(err)
	}
	_, err = PatchUser(s.ctx, s.d, v.ID, []domain.PatchOp{{Op: "Replace", Path: "active", Value: "False"}})
	wantErr(t, err, 409, "")
	wantErr(t, DeleteUser(s.ctx, s.d, v.ID), 409, "")
	if len(s.audit.entries) != 3 || !s.people.people[admin].view.Active {
		t.Errorf("audit %d, active %v", len(s.audit.entries), s.people.people[admin].view.Active)
	}
	// A refusal for a person not yet known has no target; a failed record is the answer.
	s.people.failOn, s.people.failWith = "provision", kernel.NewDomainError("conflict", "x")
	_, err = CreateUser(s.ctx, s.d, user("new@example.com", "new-sub", true))
	wantErr(t, err, 409, "")
	if s.audit.entries[3].Target != nil {
		t.Errorf("target %v", *s.audit.entries[3].Target)
	}
	s.audit.err = errDown
	if _, err := CreateUser(s.ctx, s.d, user("new@example.com", "new-sub", true)); !errors.Is(err, errDown) {
		t.Errorf("failed record: %v", err)
	}
}

func TestOtherIdentityFailuresPassThrough(t *testing.T) {
	s := newUsersSetup()
	s.people.failOn, s.people.failWith = "provision", errDown
	if _, err := CreateUser(s.ctx, s.d, user("a@example.com", "a", true)); !errors.Is(err, errDown) {
		t.Errorf("provision: %v", err)
	}
	s.people.failWith = kernel.NewDomainError("something_else", "x")
	if _, err := CreateUser(s.ctx, s.d, user("a@example.com", "a", true)); err == nil {
		t.Error("an unknown refusal was swallowed")
	} else if _, ok := kernel.AsDomainError(err); !ok {
		t.Errorf("unknown refusal: %v", err)
	}
	// A new person's active flag goes with the provision, so a failing flag write is met on a
	// change of it.
	s = newUsersSetup()
	v := mustCreate(t, s, user(mail("a"), "a", true))
	s.people.failOn, s.people.failWith = "active", errDown
	if _, err := ReplaceUser(s.ctx, s.d, v.ID, user(mail("a"), "a", false)); !errors.Is(err, errDown) {
		t.Errorf("active: %v", err)
	}
	for _, step := range []string{"bySub", "profile", "of"} {
		s := newUsersSetup()
		s.people.failOn, s.people.failWith = step, errDown
		if _, err := CreateUser(s.ctx, s.d, user("a@example.com", "a", true)); !errors.Is(err, errDown) {
			t.Errorf("%s: %v", step, err)
		}
	}
	s = newUsersSetup()
	s.users.err = errDown
	if _, err := CreateUser(s.ctx, s.d, user("a@example.com", "a", true)); !errors.Is(err, errDown) {
		t.Errorf("store: %v", err)
	}
}

func TestCreateUserStoreFailuresAfterTheLookup(t *testing.T) {
	// ByID of an existing person's record fails.
	s := newUsersSetup()
	s.people.add("p-sub", "P", false, false)
	s.users.err = errDown
	if _, err := CreateUser(s.ctx, s.d, user("p@example.com", "p-sub", true)); !errors.Is(err, errDown) {
		t.Errorf("ByID: %v", err)
	}
	// Put fails after the identity writes.
	s = newUsersSetup()
	s.d.Users = putFails{s.users}
	if _, err := CreateUser(s.ctx, s.d, user("p@example.com", "p-sub", true)); !errors.Is(err, errDown) {
		t.Errorf("Put: %v", err)
	}
}

type putFails struct{ *fakeUsers }

func (putFails) Put(context.Context, UserRecord) (*UserRecord, error) { return nil, errDown }

func TestGetUser(t *testing.T) {
	s := newUsersSetup()
	v := mustCreate(t, s, user("alice@example.com", "alice-oid", true))
	got, err := GetUser(s.ctx, s.d, strings.ToUpper(v.ID))
	if err != nil || got.ID != v.ID || got.UserName != "alice@example.com" {
		t.Fatalf("GetUser = %+v, %v", got, err)
	}
	for _, id := range []string{"nope", "00000000-0000-4000-8000-000000000099"} {
		_, err := GetUser(s.ctx, s.d, id)
		wantErr(t, err, 404, "")
	}
	// A linked person without a record is not a User yet.
	delete(s.users.rows, v.ID)
	_, err = GetUser(s.ctx, s.d, v.ID)
	wantErr(t, err, 404, "")
	s.people.err = errDown
	if _, err := GetUser(s.ctx, s.d, v.ID); !errors.Is(err, errDown) {
		t.Errorf("people: %v", err)
	}
	s.people.err = nil
	s.users.err = errDown
	if _, err := GetUser(s.ctx, s.d, v.ID); !errors.Is(err, errDown) {
		t.Errorf("store: %v", err)
	}
}

func TestListUsers(t *testing.T) {
	s := newUsersSetup()
	var ids []string
	for _, n := range []string{"a", "b", "c"} {
		v, err := CreateUser(s.ctx, s.d, user(n+"@example.com", n+"-oid", true))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, v.ID)
	}
	all, err := ListUsers(s.ctx, s.d, "", domain.PageOf(nil, nil))
	if err != nil || all.Total != 3 || all.StartIndex != 1 || len(all.Users) != 3 || all.Users[0].ID != ids[0] {
		t.Fatalf("all: %+v %v", all, err)
	}
	two, three := 2, 1
	page := mustList(t, s, "", domain.PageOf(&two, &three))
	if page.Total != 3 || page.StartIndex != 2 || len(page.Users) != 1 || page.Users[0].ID != ids[1] {
		t.Errorf("page: %+v", page)
	}
	byName := mustList(t, s, `userName eq "B@EXAMPLE.COM"`, domain.PageOf(nil, nil))
	byExt := mustList(t, s, `externalId eq "c-oid"`, domain.PageOf(nil, nil))
	none := mustList(t, s, `externalId eq "C-OID"`, domain.PageOf(nil, nil))
	if byName.Total != 1 || byName.Users[0].ID != ids[1] || byExt.Total != 1 || byExt.Users[0].ID != ids[2] || none.Total != 0 || none.Users == nil {
		t.Errorf("filters: %+v %+v %+v", byName, byExt, none)
	}
	for _, f := range []string{`displayName eq "x"`, `userName sw "a"`} {
		_, err := ListUsers(s.ctx, s.d, f, domain.PageOf(nil, nil))
		wantErr(t, err, 400, domain.ScimTypeInvalidFilter)
	}
	// An unlinked person is left out of the window.
	s.people.people[ids[0]].view.DirectoryManaged = false
	if got := mustList(t, s, "", domain.PageOf(nil, nil)); len(got.Users) != 2 {
		t.Errorf("unlinked listed: %+v", got)
	}
	s.people.err = errDown
	if _, err := ListUsers(s.ctx, s.d, "", domain.PageOf(nil, nil)); !errors.Is(err, errDown) {
		t.Errorf("people: %v", err)
	}
	s.people.err = nil
	s.users.err = errDown
	if _, err := ListUsers(s.ctx, s.d, "", domain.PageOf(nil, nil)); !errors.Is(err, errDown) {
		t.Errorf("store: %v", err)
	}
}

func TestReplaceUser(t *testing.T) {
	s := newUsersSetup()
	v := mustCreate(t, s, user("alice@example.com", "alice-oid", true))
	other := mustCreate(t, s, user("bob@example.com", "bob-oid", true))
	u := user("alice.new@example.com", "alice-oid", false)
	u.DisplayName = "Alice New"
	got, err := ReplaceUser(s.ctx, s.d, v.ID, u)
	if err != nil {
		t.Fatal(err)
	}
	p := s.people.people[v.ID].view
	if got.UserName != "alice.new@example.com" || got.DisplayName != "Alice New" || got.Active || p.Active || *p.Email != "alice.new@example.com" {
		t.Errorf("replaced %+v / %+v", got, p)
	}
	// Another User's userName; another subject.
	_, err = ReplaceUser(s.ctx, s.d, v.ID, user("BOB@example.com", "alice-oid", true))
	wantErr(t, err, 409, domain.ScimTypeUniqueness)
	_, err = ReplaceUser(s.ctx, s.d, v.ID, user("alice@example.com", "", true))
	wantErr(t, err, 400, domain.ScimTypeMutability)
	_, err = ReplaceUser(s.ctx, s.d, "nope", u)
	wantErr(t, err, 404, "")
	// Its own userName in another case is fine.
	if _, err := ReplaceUser(s.ctx, s.d, other.ID, user("BOB@example.com", "bob-oid", true)); err != nil {
		t.Errorf("own userName: %v", err)
	}
	// A linked person without a record gets one (the repair of an interrupted POST).
	delete(s.users.rows, v.ID)
	if _, err := ReplaceUser(s.ctx, s.d, v.ID, u); err != nil || s.users.rows[v.ID] == nil {
		t.Errorf("repair: %v", err)
	}
	s.users.err = errDown
	if _, err := ReplaceUser(s.ctx, s.d, v.ID, u); !errors.Is(err, errDown) {
		t.Errorf("store: %v", err)
	}
}

func TestPatchUserTheEntraDeactivation(t *testing.T) {
	s := newUsersSetup()
	v := mustCreate(t, s, user("alice@example.com", "alice-oid", true))
	got, err := PatchUser(s.ctx, s.d, v.ID, []domain.PatchOp{{Op: "Replace", Path: "active", Value: "False"}})
	if err != nil || got.Active || s.people.people[v.ID].view.Active {
		t.Fatalf("deactivate: %+v %v", got, err)
	}
	if got.DisplayName != "Name of alice@example.com" || got.Email != "alice@example.com" || got.UserName != "alice@example.com" {
		t.Errorf("a PATCH of active changed more: %+v", got)
	}
}

func TestPatchUserNames(t *testing.T) {
	s := newUsersSetup()
	v := mustCreate(t, s, user("alice@example.com", "alice-oid", true))
	got, err := PatchUser(s.ctx, s.d, v.ID, []domain.PatchOp{{Op: "replace", Path: "name.formatted", Value: "Alice Formatted"}})
	if err != nil || got.DisplayName != "Alice Formatted" {
		t.Fatalf("name.formatted: %+v %v", got, err)
	}
	got = mustPatch(t, s, v.ID, []domain.PatchOp{{Op: "replace", Value: map[string]any{"displayName": "Alice D", "name": map[string]any{"formatted": "ignored"}}}})
	if got.DisplayName != "Alice D" {
		t.Errorf("displayName wins: %+v", got)
	}
	got = mustPatch(t, s, v.ID, []domain.PatchOp{{Op: "replace", Path: `emails[type eq "work"].value`, Value: mail("alice.new")}})
	if got.Email != mail("alice.new") || *s.people.people[v.ID].view.Email != mail("alice.new") {
		t.Errorf("email: %+v, stored %v", got, *s.people.people[v.ID].view.Email)
	}
	got = mustPatch(t, s, v.ID, []domain.PatchOp{{Op: "remove", Path: "emails"}})
	if got.Email != "" || s.people.people[v.ID].view.Email != nil {
		t.Errorf("emails removed: %+v", got)
	}
}

func TestPatchUserRefusals(t *testing.T) {
	s := newUsersSetup()
	v := mustCreate(t, s, user("alice@example.com", "alice-oid", true))
	_, err := PatchUser(s.ctx, s.d, v.ID, []domain.PatchOp{{Op: "move", Path: "active", Value: true}})
	wantErr(t, err, 400, domain.ScimTypeInvalidValue)
	_, err = PatchUser(s.ctx, s.d, v.ID, []domain.PatchOp{{Op: "replace", Path: "externalId", Value: "other"}})
	wantErr(t, err, 400, domain.ScimTypeMutability)
	_, err = PatchUser(s.ctx, s.d, "nope", nil)
	wantErr(t, err, 404, "")
	delete(s.users.rows, v.ID)
	_, err = PatchUser(s.ctx, s.d, v.ID, []domain.PatchOp{{Op: "replace", Path: "active", Value: true}})
	wantErr(t, err, 404, "")
}

func TestDeleteUser(t *testing.T) {
	s := newUsersSetup()
	v := mustCreate(t, s, user("alice@example.com", "alice-oid", true))
	if err := DeleteUser(s.ctx, s.d, v.ID); err != nil {
		t.Fatal(err)
	}
	if s.people.people[v.ID].view.Active || s.users.rows[v.ID] == nil {
		t.Error("DELETE must deactivate and keep the record")
	}
	got, err := GetUser(s.ctx, s.d, v.ID)
	if err != nil || got.Active {
		t.Errorf("after DELETE: %+v %v", got, err)
	}
	wantErr(t, DeleteUser(s.ctx, s.d, "nope"), 404, "")
	s.people.failOn, s.people.failWith = "active", errDown
	if err := DeleteUser(s.ctx, s.d, v.ID); !errors.Is(err, errDown) {
		t.Errorf("failure: %v", err)
	}
}

// Fix round 1.

// The guarded write (the directory's active flag) goes first: a PATCH that renames the only admin
// and deactivates them is refused whole.
func TestAPatchRefusedForTheLastAdminChangesNothing(t *testing.T) {
	s := newUsersSetup()
	admin := s.people.add("admin-sub", "Admin", true, false)
	v := mustCreate(t, s, user(mail("admin"), "admin-sub", true))
	if v.ID != admin {
		t.Fatalf("adopted %s, want %s", v.ID, admin)
	}
	name := s.people.people[admin].view.Name
	_, err := PatchUser(s.ctx, s.d, admin, []domain.PatchOp{
		{Op: "replace", Path: "displayName", Value: "Renamed"},
		{Op: "Replace", Path: "active", Value: "False"},
	})
	wantErr(t, err, 409, "")
	if len(s.audit.entries) != 1 || s.audit.entries[0].Action != ActionChangeRefused {
		t.Errorf("audit %+v", s.audit.entries)
	}
	if p := s.people.people[admin].view; p.Name != name || !p.Active {
		t.Errorf("the refused PATCH changed the person: %+v", p)
	}
	// PUT likewise.
	u := user(mail("admin"), "admin-sub", false)
	u.DisplayName = "Renamed"
	_, err = ReplaceUser(s.ctx, s.d, admin, u)
	wantErr(t, err, 409, "")
	if p := s.people.people[admin].view; p.Name != name {
		t.Errorf("the refused PUT renamed: %+v", p)
	}
}

// Entra changes the work email by its type: the stored email is replaced, not joined by another.
func TestAPatchOfTheWorkEmailReplacesIt(t *testing.T) {
	s := newUsersSetup()
	u := user(mail("alice"), "alice-oid", true)
	u.Emails = []domain.Email{{Value: mail("alice"), Type: "work", Primary: true}}
	v := mustCreate(t, s, u)
	got := mustPatch(t, s, v.ID, []domain.PatchOp{{Op: "Replace", Path: `emails[type eq "work"].value`, Value: mail("alice.new")}})
	if got.Email != mail("alice.new") || *s.people.people[v.ID].view.Email != mail("alice.new") {
		t.Errorf("email %q, stored %q", got.Email, *s.people.people[v.ID].view.Email)
	}
}

// A record whose person an admin unlinked is treated as absent and removed on sight.
func TestAStaleRecordIsAbsent(t *testing.T) {
	s := newUsersSetup()
	old := mustCreate(t, s, user(mail("alice"), "alice-oid", true))
	s.people.people[old.ID].view.DirectoryManaged = false // an admin unlinked her
	// Listed: neither in the window nor in the total, and the record is gone.
	if l := mustList(t, s, "", domain.PageOf(nil, nil)); l.Total != 0 || len(l.Users) != 0 {
		t.Errorf("list %+v", l)
	}
	if s.users.rows[old.ID] != nil {
		t.Error("the stale record was kept by the list")
	}

	// POST of another subject with the stale holder's userName: the holder is dropped.
	s = newUsersSetup()
	old = mustCreate(t, s, user(mail("alice"), "alice-oid", true))
	s.people.people[old.ID].view.DirectoryManaged = false
	v := mustCreate(t, s, user(mail("alice"), "alice-new-oid", true))
	if v.ID == old.ID || s.users.rows[old.ID] != nil || s.users.rows[v.ID] == nil {
		t.Errorf("new %s old %s rows %v", v.ID, old.ID, s.users.rows)
	}

	// PUT taking a stale holder's userName.
	s = newUsersSetup()
	old = mustCreate(t, s, user(mail("alice"), "alice-oid", true))
	bob := mustCreate(t, s, user(mail("bob"), "bob-oid", true))
	s.people.people[old.ID].view.DirectoryManaged = false
	u := user(mail("alice"), "bob-oid", true)
	got, err := ReplaceUser(s.ctx, s.d, bob.ID, u)
	if err != nil || got.UserName != mail("alice") || s.users.rows[old.ID] != nil {
		t.Errorf("put: %+v %v", got, err)
	}

	// A failed delete is the answer.
	s = newUsersSetup()
	old = mustCreate(t, s, user(mail("alice"), "alice-oid", true))
	s.people.people[old.ID].view.DirectoryManaged = false
	s.users.deleteErr = errDown
	if _, err := CreateUser(s.ctx, s.d, user(mail("alice"), "alice-new-oid", true)); !errors.Is(err, errDown) {
		t.Errorf("post: %v", err)
	}
	if _, err := ListUsers(s.ctx, s.d, "", domain.PageOf(nil, nil)); !errors.Is(err, errDown) {
		t.Errorf("list: %v", err)
	}
}

// A linked person without a record is not a User: DELETE is a 404 like GET and PATCH.
func TestDeleteWithoutARecordIsNotFound(t *testing.T) {
	s := newUsersSetup()
	v := mustCreate(t, s, user(mail("alice"), "alice-oid", true))
	delete(s.users.rows, v.ID)
	wantErr(t, DeleteUser(s.ctx, s.d, v.ID), 404, "")
	if !s.people.people[v.ID].view.Active {
		t.Error("DELETE without a record deactivated")
	}
}

// count is how many times the fake identity saw a call of that name.
func (f *fakePeople) count(name string) int {
	n := 0
	for _, c := range f.calls {
		if c == name {
			n++
		}
	}
	return n
}

// A list reads the people of a window in one read, never one by one.
func TestListUsersReadsThePeopleOncePerWindow(t *testing.T) {
	s := newUsersSetup()
	for _, n := range []string{"a", "b", "c"} {
		mustCreate(t, s, user(n+"@example.com", n+"-oid", true))
	}
	s.people.calls = nil
	if got := mustList(t, s, "", domain.PageOf(nil, nil)); len(got.Users) != 3 {
		t.Fatalf("listed %+v", got)
	}
	if s.people.count("of") != 0 || s.people.count("people") != 1 {
		t.Errorf("calls %v", s.people.calls)
	}
}

// A profile-only PUT or PATCH never sets the active flag (no admin rows locked); a change of it
// still goes first, before the profile.
func TestAProfileOnlyWriteLeavesTheActiveFlagAlone(t *testing.T) {
	s := newUsersSetup()
	v := mustCreate(t, s, user(mail("alice"), "alice-oid", true))
	s.people.calls = nil
	mustPatch(t, s, v.ID, []domain.PatchOp{{Op: "replace", Path: "displayName", Value: "Alice D"}})
	u := user(mail("alice"), "alice-oid", true)
	if _, err := ReplaceUser(s.ctx, s.d, v.ID, u); err != nil {
		t.Fatal(err)
	}
	if n := s.people.count("active"); n != 0 {
		t.Errorf("active set on profile-only writes: %v", s.people.calls)
	}
	s.people.calls = nil
	mustPatch(t, s, v.ID, []domain.PatchOp{{Op: "replace", Path: "active", Value: false}})
	if i, j := indexOf(s.people.calls, "active"), indexOf(s.people.calls, "profile"); i < 0 || j < 0 || i > j {
		t.Errorf("active not first: %v", s.people.calls)
	}
	// A new person: the provision applied the flag already.
	s.people.calls = nil
	mustCreate(t, s, user(mail("bob"), "bob-oid", false))
	if n := s.people.count("active"); n != 0 {
		t.Errorf("active set after the provision: %v", s.people.calls)
	}
}

func indexOf(calls []string, name string) int {
	for i, c := range calls {
		if c == name {
			return i
		}
	}
	return -1
}

// A PATCH of the family name alone keeps the stored name (its given part cannot be told apart).
func TestPatchUserOfOneNamePartKeepsTheName(t *testing.T) {
	s := newUsersSetup()
	u := user(mail("ann"), "ann-oid", true)
	u.DisplayName = "Ann Lee"
	v := mustCreate(t, s, u)
	if got := mustPatch(t, s, v.ID, []domain.PatchOp{{Op: "replace", Path: "name.familyName", Value: "Smith"}}); got.DisplayName != "Ann Lee" {
		t.Errorf("name %q", got.DisplayName)
	}
}

// wantDetachedRecord checks the last record ran on a context the caller's cancellation does not
// reach, bounded at 5 seconds.
func wantDetachedRecord(t *testing.T, a *fakeAudit) {
	t.Helper()
	if !a.called || a.lastErr != nil {
		t.Fatalf("record context: called %v, err %v", a.called, a.lastErr)
	}
	if a.lastDeadline == nil || time.Until(*a.lastDeadline) > 5*time.Second {
		t.Errorf("record deadline %v", a.lastDeadline)
	}
}

// A client that hung up still gets its refusal recorded and answered as a 409, never a 500.
func TestTheRefusalRecordOutlivesTheRequest(t *testing.T) {
	s := newUsersSetup()
	s.people.add("admin-sub", "Admin", true, false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := CreateUser(ctx, s.d, user(mail("admin"), "admin-sub", false))
	wantErr(t, err, 409, "")
	if len(s.audit.entries) != 1 || s.audit.entries[0].Action != ActionChangeRefused {
		t.Fatalf("audit %+v", s.audit.entries)
	}
	wantDetachedRecord(t, s.audit)
}
