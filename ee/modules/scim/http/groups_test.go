// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package http

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

const salesID = "5a1e5000-0000-4000-8000-000000000001"

// groupStore holds at most one Group (Sales) and writes through without a rollback.
type groupStore struct {
	rec *app.GroupRecord
	err error
}

func (s *groupStore) ByID(_ context.Context, id string) (*app.GroupRecord, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.rec != nil && s.rec.ID == id {
		c := *s.rec
		return &c, nil
	}
	return nil, nil
}

func (s *groupStore) List(_ context.Context, f *domain.Filter, offset, limit int, members bool) ([]app.GroupRecord, int, error) {
	if s.rec == nil || (f != nil && !strings.EqualFold(f.Value, s.rec.Resource.DisplayName)) {
		return []app.GroupRecord{}, 0, nil
	}
	if offset > 0 || limit == 0 {
		return []app.GroupRecord{}, 1, nil
	}
	c := *s.rec
	if !members {
		c.Resource.Members = nil
	}
	return []app.GroupRecord{c}, 1, nil
}

func (s *groupStore) Write(_ context.Context, fn func(tx app.GroupTx) error) error {
	return fn(s)
}

func (s *groupStore) Lock(ctx context.Context, id string) (*app.GroupRecord, error) {
	return s.ByID(ctx, id)
}

func (s *groupStore) put(g domain.GroupResource) *app.GroupRecord {
	g.Members = slices.Clone(g.Members)
	slices.Sort(g.Members)
	s.rec = &app.GroupRecord{
		ID: salesID, Resource: g,
		CreatedAt: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC), UpdatedAt: time.Date(2026, 12, 7, 11, 0, 0, 5e6, time.UTC),
	}
	c := *s.rec
	return &c
}

func (s *groupStore) Insert(_ context.Context, g domain.GroupResource) (*app.GroupRecord, error) {
	if s.rec != nil {
		return nil, nil
	}
	return s.put(g), nil
}

func (s *groupStore) Update(_ context.Context, _ string, g domain.GroupResource) (*app.GroupRecord, error) {
	return s.put(g), nil
}

func (s *groupStore) Delete(context.Context, string) error {
	s.rec = nil
	return nil
}

func (s *groupStore) LockUsers(_ context.Context, ids []string) ([]string, error) {
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id != aliceID }), nil
}

func (s *groupStore) GroupsOf(_ context.Context, ids []string) (map[string][]domain.GroupResource, error) {
	out := map[string][]domain.GroupResource{}
	if s.rec != nil && slices.Contains(ids, aliceID) && slices.Contains(s.rec.Resource.Members, aliceID) {
		out[aliceID] = []domain.GroupResource{s.rec.Resource}
	}
	return out, nil
}

type groupsFixture struct {
	people *people
	store  *groupStore
	audit  *audit
	logs   *strings.Builder
	h      http.Handler
}

func newGroupsFixture() *groupsFixture {
	f := &groupsFixture{
		people: &people{view: &identity.DirectoryView{UserID: aliceID, Sub: "alice-oid", Name: "Alice", Active: true, DirectoryManaged: true}},
		store:  &groupStore{}, audit: &audit{}, logs: &strings.Builder{},
	}
	d := app.Deps{People: f.people, Users: &userStore{rec: &app.UserRecord{UserID: aliceID, UserName: alice}}, Groups: f.store, Audit: f.audit}
	logger := slog.New(slog.NewJSONHandler(f.logs, nil))
	f.h = httpx.NewRouter(GroupRoutes(d, "https://gw.example.com/", logger), nil, http.NotFoundHandler())
	return f
}

func (f *groupsFixture) do(method, target, body string) (int, string, http.Header) {
	u := &usersFixture{h: f.h}
	w := u.do(method, target, ContentType, body)
	return w.Code, w.Body.String(), w.Header()
}

const salesBody = `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":"Sales","externalId":"s-1",
	"members":[{"value":"` + aliceID + `","display":"Alice"}]}`

const salesJSON = `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"id":"` + salesID + `","displayName":"Sales","externalId":"s-1",` +
	`"members":[{"value":"` + aliceID + `","$ref":"https://gw.example.com/scim/v2/Users/` + aliceID + `","type":"User"}],` +
	`"meta":{"resourceType":"Group","created":"2026-12-07T10:00:00.000Z","lastModified":"2026-12-07T11:00:00.005Z",` +
	`"location":"https://gw.example.com/scim/v2/Groups/` + salesID + `"}}`

func TestPostGroupAnswers201WithTheResource(t *testing.T) {
	f := newGroupsFixture()
	code, body, h := f.do(http.MethodPost, GroupsPath, salesBody)
	if code != 201 || body != salesJSON || h.Get("Location") != "https://gw.example.com/scim/v2/Groups/"+salesID || h.Get("Content-Type") != ContentType {
		t.Fatalf("%d %v\n%s\nwant\n%s", code, h, body, salesJSON)
	}
	if len(f.people.batches) != 1 || f.people.batches[0][0].UserID != aliceID || !slices.Equal(f.people.batches[0][0].Groups, []string{"Sales"}) {
		t.Fatalf("batches %+v", f.people.batches)
	}
	// The same displayName again.
	code, body, _ = f.do(http.MethodPost, GroupsPath, salesBody)
	if code != 409 || !strings.Contains(body, `"scimType":"uniqueness"`) {
		t.Fatalf("again: %d %s", code, body)
	}
}

func TestGroupRequestsItCannotRead(t *testing.T) {
	f := newGroupsFixture()
	for _, c := range []struct {
		method, target, body, want string
		status                     int
	}{
		{http.MethodPost, GroupsPath, `[]`, `"scimType":"invalidSyntax"`, 400},
		{http.MethodPost, GroupsPath, `{"displayName":"local:admins"}`, `"scimType":"invalidValue"`, 400},
		{http.MethodPost, GroupsPath, `{"displayName":"Sales","members":[{"value":"nobody"}]}`, `"detail":"unknown member"`, 400},
		{http.MethodPost, GroupsPath, `{"displayName":"Sales","members":[{"value":"g","type":"Group"}]}`, `"scimType":"invalidValue"`, 400},
		{http.MethodGet, GroupsPath + `?filter=userName+eq+"a"`, ``, `"scimType":"invalidFilter"`, 400},
		{http.MethodGet, GroupsPath + `?count=x`, ``, `"scimType":"invalidValue"`, 400},
		{http.MethodGet, GroupsPath + `?startIndex=x`, ``, `"scimType":"invalidValue"`, 400},
		{http.MethodGet, GroupsPath + "/" + salesID, ``, `"detail":"group not found"`, 404},
		{http.MethodPut, GroupsPath + "/" + salesID, `{"displayName":"x"}`, `"status":"404"`, 404},
		{http.MethodPut, GroupsPath + "/" + salesID, `{}`, `"scimType":"invalidValue"`, 400},
		{http.MethodPatch, GroupsPath + "/" + salesID, `{"Operations":[]}`, `"scimType":"invalidSyntax"`, 400},
		{http.MethodPatch, GroupsPath + "/" + salesID, `{"Operations":[{"op":"add","path":"members","value":[]}]}`, `"status":"404"`, 404},
		{http.MethodDelete, GroupsPath + "/nope", ``, `"status":"404"`, 404},
	} {
		code, body, _ := f.do(c.method, c.target, c.body)
		if code != c.status || !strings.Contains(body, c.want) {
			t.Errorf("%s %s: %d %s", c.method, c.target, code, body)
		}
	}
}

func TestGetListPutPatchDeleteGroup(t *testing.T) {
	f := newGroupsFixture()
	f.do(http.MethodPost, GroupsPath, salesBody)

	if code, body, _ := f.do(http.MethodGet, GroupsPath+"/"+strings.ToUpper(salesID), ""); code != 200 || body != salesJSON {
		t.Fatalf("get: %d %s", code, body)
	}
	code, body, _ := f.do(http.MethodGet, GroupsPath+"/"+salesID+"?excludedAttributes=displayName,MEMBERS", "")
	if code != 200 || strings.Contains(body, "members") || !strings.Contains(body, `"displayName":"Sales"`) {
		t.Fatalf("get without members: %d %s", code, body)
	}
	code, body, _ = f.do(http.MethodGet, GroupsPath+`?filter=displayName+eq+"sales"&excludedAttributes=urn:ietf:params:scim:schemas:core:2.0:Group:members`, "")
	if code != 200 || strings.Contains(body, "members") ||
		!strings.HasPrefix(body, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:ListResponse"],"totalResults":1,"startIndex":1,"itemsPerPage":1,"Resources":[{`) {
		t.Fatalf("list: %d %s", code, body)
	}
	code, body, _ = f.do(http.MethodGet, GroupsPath+"?startIndex=2&count=5", "")
	if code != 200 || body != `{"schemas":["urn:ietf:params:scim:api:messages:2.0:ListResponse"],"totalResults":1,"startIndex":2,"itemsPerPage":0,"Resources":[]}` {
		t.Fatalf("past the end: %d %s", code, body)
	}
	code, body, _ = f.do(http.MethodGet, GroupsPath, "")
	if code != 200 || !strings.Contains(body, `"members":[{"value":"`+aliceID) {
		t.Fatalf("list with members: %d %s", code, body)
	}

	// Entra ID removes a member by the members[value eq] path.
	code, body, _ = f.do(http.MethodPatch, GroupsPath+"/"+salesID,
		`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Remove","path":"members[value eq \"`+aliceID+`\"]"}]}`)
	if code != 200 || !strings.Contains(body, `"members":[]`) {
		t.Fatalf("patch: %d %s", code, body)
	}
	if last := f.people.batches[len(f.people.batches)-1]; len(last) != 1 || len(last[0].Groups) != 0 {
		t.Fatalf("batch %+v", last)
	}
	code, body, _ = f.do(http.MethodPut, GroupsPath+"/"+salesID, `{"displayName":"Sales EU","members":[{"value":"`+aliceID+`"}]}`)
	if code != 200 || !strings.Contains(body, `"displayName":"Sales EU"`) || strings.Contains(body, "externalId") {
		t.Fatalf("put: %d %s", code, body)
	}
	if code, body, _ := f.do(http.MethodDelete, GroupsPath+"/"+salesID, ""); code != 204 || body != "" {
		t.Fatalf("delete: %d %s", code, body)
	}
}

func TestTheLastAdminRefusalOfAGroup(t *testing.T) {
	f := newGroupsFixture()
	f.do(http.MethodPost, GroupsPath, salesBody)
	f.people.groupsErr = kernel.NewDomainError(identity.CodeLastAdmin, "no admin")
	code, body, _ := f.do(http.MethodDelete, GroupsPath+"/"+salesID, "")
	want := `{"detail":"the change would leave no active administrator; fix it in the identity provider","schemas":["urn:ietf:params:scim:api:messages:2.0:Error"],"status":"409"}`
	if code != 409 || body != want {
		t.Fatalf("%d %s", code, body)
	}
	if len(f.audit.entries) != 1 || *f.audit.entries[0].Target != salesID {
		t.Fatalf("audit %+v", f.audit.entries)
	}
}

func TestAnUnexpectedGroupFailureIsA500WithoutItsText(t *testing.T) {
	f := newGroupsFixture()
	f.store.err = errors.New("secret detail")
	code, body, _ := f.do(http.MethodGet, GroupsPath+"/"+salesID, "")
	if code != 500 || strings.Contains(body, "secret") || strings.Contains(f.logs.String(), "secret detail") {
		t.Fatalf("%d %s %s", code, body, f.logs.String())
	}
}
