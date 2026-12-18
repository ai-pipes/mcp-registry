package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx/schematest"
)

// memGroups is app.GroupRepository in memory for the HTTP tests.
type memGroups struct {
	s      *store
	groups []*app.LocalGroup
}

func (m *memGroups) find(id string) *app.LocalGroup {
	for _, g := range m.groups {
		if g.ID == id {
			return g
		}
	}
	return nil
}

func (m *memGroups) Create(_ context.Context, name string, at time.Time, audit app.AuditFor[app.LocalGroup]) (app.LocalGroup, bool, error) {
	for _, g := range m.groups {
		if g.Name == name {
			return app.LocalGroup{}, false, nil
		}
	}
	g := &app.LocalGroup{ID: fmt.Sprintf("aaaaaaaa-0000-4000-8000-%012d", len(m.groups)), Name: name, CreatedAt: at, Members: []app.GroupMember{}}
	if err := m.s.commit(auditOf(audit, *g)); err != nil {
		return app.LocalGroup{}, false, err
	}
	m.groups = append(m.groups, g)
	return *g, true, nil
}

func (m *memGroups) Delete(_ context.Context, id string, audit app.AuditFor[app.LocalGroup]) (bool, error) {
	g := m.find(id)
	if g == nil {
		return false, nil
	}
	if err := m.s.commit(auditOf(audit, *g)); err != nil {
		return false, err
	}
	m.groups = slices.DeleteFunc(m.groups, func(x *app.LocalGroup) bool { return x == g })
	return true, nil
}

func (m *memGroups) List(context.Context) ([]app.LocalGroup, error) {
	out := []app.LocalGroup{}
	for _, g := range m.groups {
		out = append(out, *g)
	}
	return out, nil
}

func (m *memGroups) SetMembers(_ context.Context, id string, userIDs []string, audit app.AuditFor[app.MembersReplaced]) (app.MembersReplaced, error) {
	g := m.find(id)
	if g == nil {
		return app.MembersReplaced{}, domain.Err(domain.CodeNotFound, "group not found")
	}
	members := []app.GroupMember{}
	for _, id := range userIDs {
		u := m.s.userByID(id)
		if u == nil {
			return app.MembersReplaced{}, domain.Err(domain.CodeInvalidInput, "members: unknown user "+id)
		}
		members = append(members, app.GroupMember{ID: u.ID, Name: u.Name, Kind: u.Kind})
	}
	var before []string
	for _, mem := range g.Members {
		before = append(before, mem.ID)
	}
	added, removed := domain.MembershipChange(before, userIDs)
	r := app.MembersReplaced{Name: g.Name, Added: added, Removed: removed}
	if err := m.s.commit(auditOf(audit, r)); err != nil {
		return app.MembersReplaced{}, err
	}
	g.Members = members
	return r, nil
}

func (m *memGroups) AddMember(context.Context, string, string, time.Time, app.AuditFor[app.MemberAdded]) (app.MemberAdded, error) {
	return app.MemberAdded{}, nil
}

func (m *memGroups) KnownGroups(_ context.Context, limit int) ([]string, error) {
	out := []string{"eng"}
	for _, g := range m.groups {
		out = append(out, g.Name)
	}
	return out[:min(limit, len(out))], nil
}

func groupsEnv(t *testing.T) (*env, *memGroups) {
	e := newEnv(t, false, true)
	g := &memGroups{s: e.f.Store}
	e.f.Deps.Groups = g
	e.rebuild(false, true)
	return e, g
}

func TestGroupRoutes(t *testing.T) {
	e, mem := groupsEnv(t)
	admin, adminUser := e.signIn("root", true)
	_, mia := e.signIn("mia", false)
	svc := e.serviceAccount("CI Bot")

	r := e.do("POST", "/api/groups", `{"name":" LOCAL:Ops "}`, withCookie(admin))
	b := bodyOf(t, r)
	if r.StatusCode != 201 {
		t.Fatalf("create: %d %s", r.StatusCode, b)
	}
	schematest.Valid(t, "LocalGroup", b)
	var created struct {
		ID, Name, CreatedAt string
		Members             []any
	}
	if err := json.Unmarshal([]byte(b), &created); err != nil {
		t.Fatal(err)
	}
	if created.Name != "local:ops" || created.ID == "" || created.CreatedAt != "2026-01-01T00:00:00.000Z" || created.Members == nil {
		t.Fatalf("created = %s", b)
	}
	if a := e.f.Audit.Actions("group.create"); len(a) != 1 || a[0].ActorID == nil || *a[0].ActorID != adminUser.ID {
		t.Fatalf("audit = %+v", a)
	}
	wantError(t, e.do("POST", "/api/groups", `{"name":"local:ops"}`, withCookie(admin)), 409, "group_exists", `a group named "local:ops" already exists`)

	r = e.do("PUT", "/api/groups/"+created.ID+"/members", `{"userIds":["`+mia.ID+`","`+svc.ID+`"]}`, withCookie(admin))
	if r.StatusCode != 204 {
		t.Fatalf("members: %d %s", r.StatusCode, bodyOf(t, r))
	}
	r = e.do("GET", "/api/groups", "", withCookie(admin))
	b = bodyOf(t, r)
	if r.StatusCode != 200 {
		t.Fatalf("list: %d %s", r.StatusCode, b)
	}
	schematest.Valid(t, "LocalGroupList", b)
	if !strings.Contains(b, `"members":[{"id":"`+mia.ID+`","name":"mia","kind":"person"},{"id":"`+svc.ID+`","name":"CI Bot","kind":"service"}]`) {
		t.Fatalf("list = %s", b)
	}
	r = e.do("GET", "/api/groups/known", "", withCookie(admin))
	b = bodyOf(t, r)
	if r.StatusCode != 200 || b != `["eng","local:ops"]` {
		t.Fatalf("known: %d %s", r.StatusCode, b)
	}
	schematest.Valid(t, "KnownGroups", b)

	wantError(t, e.do("PUT", "/api/groups/"+created.ID+"/members", `{"userIds":["`+domainNoSuchID+`"]}`, withCookie(admin)),
		422, "invalid_input", "members: unknown user "+domainNoSuchID)
	wantError(t, e.do("PUT", "/api/groups/"+domainNoSuchID+"/members", `{"userIds":[]}`, withCookie(admin)), 404, "not_found", "group not found")
	wantError(t, e.do("PUT", "/api/groups/not-a-uuid/members", `{"userIds":[]}`, withCookie(admin)), 404, "not_found", "group not found")

	if r := e.do("DELETE", "/api/groups/"+created.ID, "", withCookie(admin)); r.StatusCode != 204 {
		t.Fatalf("delete: %d %s", r.StatusCode, bodyOf(t, r))
	}
	if len(mem.groups) != 0 {
		t.Fatalf("groups left: %+v", mem.groups)
	}
	wantError(t, e.do("DELETE", "/api/groups/"+created.ID, "", withCookie(admin)), 404, "not_found", "group not found")
	wantError(t, e.do("DELETE", "/api/groups/known", "", withCookie(admin)), 404, "not_found", "group not found")
}

func TestGroupRoutesValidation(t *testing.T) {
	e, _ := groupsEnv(t)
	admin, _ := e.signIn("root", true)
	for _, c := range []struct{ body, msg string }{
		{`{}`, "name: is required"},
		{`{"name":"  "}`, "name: is required"},
		{`{"name":"local:` + strings.Repeat("a", 100) + `"}`, "name: must be at most 100 characters"},
	} {
		wantError(t, e.do("POST", "/api/groups", c.body, withCookie(admin)), 422, "invalid_request", c.msg)
	}
	for _, name := range []string{"ops", "local:Ops Team", "local:"} {
		r := e.do("POST", "/api/groups", `{"name":"`+name+`"}`, withCookie(admin))
		if b := bodyOf(t, r); r.StatusCode != 422 || b != `{"error":{"code":"invalid_input","message":"group name must be local:<lowercase-words-with-dashes>"}}` {
			t.Fatalf("%q: %d %s", name, r.StatusCode, b)
		}
	}
	r := e.do("POST", "/api/groups", `{"name":"local:ops"}`, withCookie(admin))
	var g struct{ ID string }
	_ = json.Unmarshal([]byte(bodyOf(t, r)), &g)
	tooMany := `["` + strings.Repeat(`x","`, 1000) + `x"]`
	for _, c := range []struct{ body, msg string }{
		{`{}`, "userIds: is required"},
		{`{"userIds":` + tooMany + `}`, "userIds: must have at most 1000 items"},
	} {
		wantError(t, e.do("PUT", "/api/groups/"+g.ID+"/members", c.body, withCookie(admin)), 422, "invalid_request", c.msg)
	}
}

// A member is refused before the body is read, on every route and on unknown paths under the prefix.
func TestGroupRoutesAreForAdmins(t *testing.T) {
	e, mem := groupsEnv(t)
	member, _ := e.signIn("mia", false)
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/groups", ""},
		{"POST", "/api/groups", `not json`},
		{"DELETE", "/api/groups/" + domainNoSuchID, ""},
		{"PUT", "/api/groups/" + domainNoSuchID + "/members", `not json`},
		{"GET", "/api/groups/known", ""},
		{"GET", "/api/groups/no/such/path", ""},
	} {
		wantError(t, e.do(c.method, c.path, c.body, withCookie(member)), 403, "forbidden", "admin only")
	}
	wantError(t, e.do("GET", "/api/groups", ""), 401, "unauthenticated", "sign in required")
	if len(mem.groups) != 0 {
		t.Fatal("a refused request stored a group")
	}
}

// A service account's groups cannot name a local group: membership is kept under /api/groups.
func TestServiceAccountGroupsRefuseLocalNames(t *testing.T) {
	e := newEnv(t, false, true)
	admin, _ := e.signIn("root", true)
	svc := e.serviceAccount("CI Bot")
	for _, path := range []string{"/api/users/" + svc.ID + "/groups"} {
		wantError(t, e.do("PUT", path, `{"groups":["ops"," LOCAL:ops"]}`, withCookie(admin)),
			422, "invalid_request", "groups: local groups are managed under /admin/groups")
	}
	wantError(t, e.do("POST", "/api/users/service-accounts", `{"name":"Bot","groups":["local:x"]}`, withCookie(admin)),
		422, "invalid_request", "groups: local groups are managed under /admin/groups")
	if got := e.f.Store.userByID(svc.ID).Groups; len(got) != 0 {
		t.Fatalf("groups = %v", got)
	}
}

const domainNoSuchID = "00000000-0000-4000-8000-000000000000"
