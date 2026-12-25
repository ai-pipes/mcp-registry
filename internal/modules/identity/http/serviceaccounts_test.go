package http_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx/schematest"
)

func TestServiceAccountCreate(t *testing.T) {
	e := newEnv(t, false, true)
	admin, adminUser := e.signIn("root", true)
	r := e.do("POST", "/api/users/service-accounts", `{"name":" CI Bot ","groups":["ops"]}`, withCookie(admin))
	b := bodyOf(t, r)
	if r.StatusCode != 201 {
		t.Fatalf("%d %s", r.StatusCode, b)
	}
	schematest.Valid(t, "UserSummary", b)
	var got struct {
		ID     string   `json:"id"`
		Sub    string   `json:"sub"`
		Name   string   `json:"name"`
		Kind   string   `json:"kind"`
		Role   string   `json:"role"`
		Groups []string `json:"groups"`
	}
	if err := json.Unmarshal([]byte(b), &got); err != nil {
		t.Fatal(err)
	}
	if got.Kind != "service" || got.Sub != "svc-ci-bot" || got.Name != "CI Bot" || got.Role != "member" || !slices.Equal(got.Groups, []string{"ops"}) {
		t.Fatalf("created = %s", b)
	}
	stored := e.f.Store.userByID(got.ID)
	if stored == nil || stored.OwnerID == nil || *stored.OwnerID != adminUser.ID {
		t.Fatalf("owner of the stored row = %+v", stored)
	}
	wantError(t, e.do("POST", "/api/users/service-accounts", `{"name":"ci bot","groups":[]}`, withCookie(admin)),
		409, "service_account_exists", `a service account named "ci bot" already exists`)
}

func TestServiceAccountCreateValidation(t *testing.T) {
	e := newEnv(t, false, true)
	admin, _ := e.signIn("root", true)
	tooMany := `["` + strings.Repeat(`g","`, 50) + `g"]`
	for _, c := range []struct{ body, msg string }{
		{`{"groups":[]}`, "name: is required"},
		{`{"name":"   ","groups":[]}`, "name: is required"},
		{`{"name":"` + strings.Repeat("a", 101) + `","groups":[]}`, "name: must be at most 100 characters"},
		{`{"name":"x"}`, "groups: is required"},
		{`{"name":"x","groups":` + tooMany + `}`, "groups: must have at most 50 items"},
	} {
		wantError(t, e.do("POST", "/api/users/service-accounts", c.body, withCookie(admin)), 422, "invalid_request", c.msg)
	}
	wantError(t, e.do("POST", "/api/users/service-accounts", `{"name":"!!!","groups":[]}`, withCookie(admin)),
		422, "invalid_input", "service account name must contain a letter or digit")
}

func TestServiceAccountGroups(t *testing.T) {
	e := newEnv(t, false, true)
	admin, _ := e.signIn("root", true)
	_, person := e.signIn("mia", false)
	svc := e.serviceAccount("CI Bot")
	r := e.do("PUT", "/api/users/"+svc.ID+"/groups", `{"groups":["dev"," qa "]}`, withCookie(admin))
	if r.StatusCode != 204 {
		t.Fatalf("%d %s", r.StatusCode, bodyOf(t, r))
	}
	if got := e.f.Store.userByID(svc.ID).Groups; !slices.Equal(got, []string{"dev", "qa"}) {
		t.Fatalf("groups = %v", got)
	}
	wantError(t, e.do("PUT", "/api/users/"+person.ID+"/groups", `{"groups":["x"]}`, withCookie(admin)), 404, "not_found", "service account not found")
	wantError(t, e.do("PUT", "/api/users/not-a-uuid/groups", `{"groups":["x"]}`, withCookie(admin)), 404, "not_found", "service account not found")
	wantError(t, e.do("PUT", "/api/users/"+svc.ID+"/groups", `{}`, withCookie(admin)), 422, "invalid_request", "groups: is required")
	if got := e.f.Store.userByID(person.ID).Groups; !slices.Equal(got, []string{"mcp-users"}) {
		t.Fatalf("a person's groups changed: %v", got)
	}
}

func TestServiceAccountToken(t *testing.T) {
	e := newEnv(t, false, true)
	admin, adminUser := e.signIn("root", true)
	_, person := e.signIn("mia", false)
	svc := e.serviceAccount("CI Bot")
	r := e.do("POST", "/api/users/"+svc.ID+"/tokens", `{"name":"ci","days":30}`, withCookie(admin))
	b := bodyOf(t, r)
	if r.StatusCode != 201 {
		t.Fatalf("%d %s", r.StatusCode, b)
	}
	schematest.Valid(t, "CreateTokenResponse", b)
	if !strings.Contains(b, `"token":"sk_`) {
		t.Fatalf("body = %s", b)
	}
	tokens := e.f.Store.tokens
	if len(tokens) != 1 || tokens[0].UserID != svc.ID || tokens[0].Name != "ci" {
		t.Fatalf("tokens = %+v", tokens)
	}
	if a := e.f.Audit.Actions("token.create"); len(a) != 1 || *a[0].ActorID != adminUser.ID || a[0].Meta["for"] != svc.ID {
		t.Fatalf("audit = %+v", a)
	}
	wantError(t, e.do("POST", "/api/users/"+person.ID+"/tokens", `{"name":"x"}`, withCookie(admin)), 404, "not_found", "service account not found")
	wantError(t, e.do("POST", "/api/users/not-a-uuid/tokens", `{"name":"x"}`, withCookie(admin)), 404, "not_found", "service account not found")
	wantError(t, e.do("POST", "/api/users/"+svc.ID+"/tokens", `{"name":"x","days":0}`, withCookie(admin)), 422, "invalid_request", "days: must be from 1 to 90")
	wantError(t, e.do("POST", "/api/users/"+svc.ID+"/tokens", `{}`, withCookie(admin)), 422, "invalid_request", "name: is required")
	if len(e.f.Store.tokens) != 1 {
		t.Fatalf("a refused request stored a token: %+v", e.f.Store.tokens)
	}
}

func TestServiceAccountRoutesAreForAdmins(t *testing.T) {
	e := newEnv(t, false, true)
	member, _ := e.signIn("mia", false)
	svc := e.serviceAccount("CI Bot")
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/api/users/service-accounts", `{"name":"x","groups":[]}`},
		{"PUT", "/api/users/" + svc.ID + "/groups", `{"groups":[]}`},
		{"POST", "/api/users/" + svc.ID + "/tokens", `{"name":"x"}`},
	} {
		wantError(t, e.do(c.method, c.path, c.body, withCookie(member)), 403, "forbidden", "admin only")
		wantError(t, e.do(c.method, c.path, c.body), 401, "unauthenticated", "sign in required")
	}
	if len(e.f.Store.tokens) != 0 || len(e.f.Store.users) != 2 {
		t.Fatalf("a refused request wrote: users %d, tokens %d", len(e.f.Store.users), len(e.f.Store.tokens))
	}
}

// A body that is not JSON (or not an object) is refused before any use case runs: for a member
// the admin guard answers first, for an admin the decoder.
func TestServiceAccountRoutesRefuseABrokenBody(t *testing.T) {
	e := newEnv(t, false, true)
	admin, _ := e.signIn("root", true)
	member, _ := e.signIn("mia", false)
	svc := e.serviceAccount("CI Bot")
	e.f.Audit.Entries = nil
	for _, path := range []struct{ method, path string }{
		{"POST", "/api/users/service-accounts"},
		{"PUT", "/api/users/" + svc.ID + "/groups"},
		{"POST", "/api/users/" + svc.ID + "/tokens"},
	} {
		for _, c := range []struct{ body, msg string }{
			{`{`, "body is not valid JSON"},
			{`{"name":`, "body is not valid JSON"},
			{`[]`, "invalid type"},
			{`"x"`, "invalid type"},
		} {
			wantError(t, e.do(path.method, path.path, c.body, withCookie(member)), 403, "forbidden", "admin only")
			wantError(t, e.do(path.method, path.path, c.body, withCookie(admin)), 422, "invalid_request", c.msg)
		}
	}
	if len(e.f.Store.tokens) != 0 || len(e.f.Store.users) != 3 || len(e.f.Audit.Entries) != 0 ||
		len(e.f.Store.userByID(svc.ID).Groups) != 0 {
		t.Fatalf("a broken body wrote: users %d, tokens %d, audit %+v", len(e.f.Store.users), len(e.f.Store.tokens), e.f.Audit.Entries)
	}
}

// serviceAccount creates a service account as the CLI does.
func (e *env) serviceAccount(name string) domain.User {
	e.t.Helper()
	u, err := app.CreateServiceAccount(context.Background(), e.f.Deps, app.CreateServiceAccountInput{Name: name})
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

func TestServiceAccountRefusesEcosystemGroups(t *testing.T) {
	e := newEnv(t, false, true)
	admin, _ := e.signIn("root", true)
	const msg = "groups: ar: groups come from the agents registry"
	wantError(t, e.do("POST", "/api/users/service-accounts", `{"name":"Bot","groups":["ar:ops"]}`, withCookie(admin)),
		422, "invalid_request", msg)
	r := e.do("POST", "/api/users/service-accounts", `{"name":"Bot","groups":[]}`, withCookie(admin))
	b := bodyOf(t, r)
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(b), &created); err != nil || r.StatusCode != 201 {
		t.Fatalf("%d %s %v", r.StatusCode, b, err)
	}
	wantError(t, e.do("PUT", "/api/users/"+created.ID+"/groups", `{"groups":["ops"," AR:x"]}`, withCookie(admin)),
		422, "invalid_request", msg)
}

func TestListUsersShowsAccountsOfTheAgentsRegistry(t *testing.T) {
	e := newEnv(t, false, true)
	admin, _ := e.signIn("root", true)
	svc := e.serviceAccount("Bot")
	stored := e.f.Store.userByID(svc.ID)
	stored.Groups = []string{"ops", "ar:old"}
	stored.EcosystemManaged, stored.EcosystemGroups = true, []string{"ar:ops"}
	stored.EcosystemState = domain.AgentRetired

	r := e.do("GET", "/api/users", "", withCookie(admin))
	b := bodyOf(t, r)
	if r.StatusCode != 200 {
		t.Fatalf("%d %s", r.StatusCode, b)
	}
	schematest.ValidList(t, "UserSummary", b)
	for _, want := range []string{
		`"ecosystemManaged":true,"ecosystemGroups":["ar:ops"]`,
		`"ecosystemManaged":false,"ecosystemGroups":[]`,
		`"groups":["ops"]`,
		`"ecosystemState":"retired"`,
	} {
		if !strings.Contains(b, want) {
			t.Errorf("no %s in %s", want, b)
		}
	}
	// Only the account the feed spoke of has a state.
	if n := strings.Count(b, `"ecosystemState"`); n != 1 {
		t.Errorf("%d states in %s", n, b)
	}
	// What the list shows can be saved back unchanged.
	if r := e.do("PUT", "/api/users/"+svc.ID+"/groups", `{"groups":["ops"]}`, withCookie(admin)); r.StatusCode != 204 {
		t.Fatalf("%d %s", r.StatusCode, bodyOf(t, r))
	}
}
