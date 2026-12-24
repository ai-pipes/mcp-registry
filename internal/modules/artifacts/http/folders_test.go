package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	arthttp "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/http"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

func (f *fakeService) CreateFolder(ctx context.Context, cmd artifacts.CreateFolderCommand) (artifacts.FolderListing, error) {
	f.written(ctx, "CreateFolder")
	f.createFolder = cmd
	return f.folder, f.err
}

func (f *fakeService) EditFolder(ctx context.Context, cmd artifacts.EditFolderCommand) (artifacts.FolderListing, error) {
	f.written(ctx, "EditFolder")
	f.editFolder = cmd
	return f.folder, f.err
}

func (f *fakeService) SetFolderPolicy(ctx context.Context, cmd artifacts.SetFolderPolicyCommand) (artifacts.FolderListing, error) {
	f.written(ctx, "SetFolderPolicy")
	f.policy = cmd
	return f.folder, f.err
}

func (f *fakeService) ArchiveFolder(ctx context.Context, cmd artifacts.FolderCommand) (artifacts.FolderListing, error) {
	f.written(ctx, "ArchiveFolder")
	f.folderCmd = cmd
	return f.folder, f.err
}

func (f *fakeService) UnarchiveFolder(ctx context.Context, cmd artifacts.FolderCommand) (artifacts.FolderListing, error) {
	f.written(ctx, "UnarchiveFolder")
	f.folderCmd = cmd
	return f.folder, f.err
}

func (f *fakeService) ListFolders(_ context.Context, p artifacts.Principal, status string) ([]artifacts.FolderListing, error) {
	f.calls = append(f.calls, "ListFolders")
	f.asked, f.folderStatus = p, status
	return f.folders, f.err
}

func sampleFolder() artifacts.FolderListing {
	return artifacts.FolderListing{
		FolderView: artifacts.FolderView{Slug: "general", Name: "General", Description: "Everything", Status: artifacts.FolderActive, Policy: artifacts.Policy{
			Visibility: kernel.Access{Kind: kernel.AccessAll}, Publishers: kernel.Access{Kind: kernel.AccessAll}, Review: artifacts.ReviewNone,
		}},
		Counts:     map[artifacts.Kind]artifacts.FolderCounts{artifacts.KindSkill: {Active: 2, Archived: 1}, artifacts.KindSubagent: {}},
		CanPublish: true,
	}
}

// reviewedFolder has its own policy: groups and a person, review required.
func reviewedFolder() artifacts.FolderListing {
	f := sampleFolder()
	f.Slug, f.OwnPolicy, f.CanPublish, f.CanReview = "team-a", true, false, true
	f.Policy = artifacts.Policy{
		Visibility: kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"see-group-q7"}, Users: []string{member.UserID}},
		Publishers: kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"pub-group-q7"}},
		Review:     artifacts.ReviewRequired,
		Reviewers:  kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"rev-group-q7"}},
	}
	return f
}

func TestFolderViewsHidePolicyFromMembers(t *testing.T) {
	e := newEnv(t)
	e.svc.folders = []artifacts.FolderListing{sampleFolder(), reviewedFolder()}

	got := e.do("GET", "/api/folders", nil)
	if got.Status != 200 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	validList(t, "FolderView", got.Body)
	if e.svc.folderStatus != "active" || e.svc.asked.UserID != member.UserID {
		t.Fatalf("asked %q as %+v", e.svc.folderStatus, e.svc.asked)
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(got.Body), &items); err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if _, ok := it["policy"]; ok {
			t.Fatalf("a member sees a policy: %s", got.Body)
		}
		if _, ok := it["ownPolicy"]; ok {
			t.Fatalf("a member sees ownPolicy: %s", got.Body)
		}
	}
	// Whether everyone sees a folder is told only where the member may publish.
	if items[0]["audience"] != "everyone" {
		t.Fatalf("a publisher is not told the folder is open: %s", got.Body)
	}
	if a, ok := items[1]["audience"]; ok {
		t.Fatalf("a member who may not publish is told the audience %v: %s", a, got.Body)
	}
	for _, secret := range []string{"see-group-q7", "pub-group-q7", "rev-group-q7", member.UserID} {
		if strings.Contains(got.Body, secret) {
			t.Fatalf("%s leaks to a member: %s", secret, got.Body)
		}
	}
	if !strings.Contains(got.Body, `"counts":{"skill":{"active":2,"archived":1},"subagent":{"active":0,"archived":0}}`) ||
		!strings.Contains(got.Body, `"review":"required","canPublish":false,"canReview":true`) {
		t.Fatalf("body %s", got.Body)
	}

	got = e.do("GET", "/api/folders?status=all", nil, who, "admin")
	if got.Status != 200 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	validList(t, "FolderView", got.Body)
	if e.svc.folderStatus != "all" || e.svc.asked.UserID != admin.UserID {
		t.Fatalf("asked %q as %+v", e.svc.folderStatus, e.svc.asked)
	}
	var adminItems []struct {
		Policy *struct {
			Visibility map[string]any  `json:"visibility"`
			Reviewers  *map[string]any `json:"reviewers"`
		} `json:"policy"`
		OwnPolicy *bool `json:"ownPolicy"`
	}
	if err := json.Unmarshal([]byte(got.Body), &adminItems); err != nil {
		t.Fatal(err)
	}
	general := adminItems[0]
	if general.Policy == nil || general.Policy.Visibility["kind"] != "all" || general.OwnPolicy == nil || *general.OwnPolicy || general.Policy.Reviewers != nil {
		t.Fatalf("admin body %s", got.Body)
	}
	if !strings.Contains(got.Body, `"visibility":{"kind":"groups","groups":["see-group-q7"],"users":["`+member.UserID+`"]}`) ||
		!strings.Contains(got.Body, `"publishers":{"kind":"groups","groups":["pub-group-q7"]}`) || !strings.Contains(got.Body, `"reviewers":{"kind":"groups","groups":["rev-group-q7"]}`) ||
		!strings.Contains(got.Body, `"ownPolicy":true`) {
		t.Fatalf("admin body %s", got.Body)
	}

	e.do("GET", "/api/folders?status=archived", nil)
	if e.svc.folderStatus != "archived" {
		t.Fatalf("status %q", e.svc.folderStatus)
	}
	e.svc.folders = nil
	wantReply(t, e.do("GET", "/api/folders", nil), 200, `[]`)
	e.svc.calls = nil
	wantCode(t, e.do("GET", "/api/folders?status=gone", nil), 422, "invalid_request")
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was reached: %v", e.svc.calls)
	}
}

// A publisher of a restricted folder learns that it is restricted and nothing about who sees it, over
// a session and over an sk_ token alike.
func TestAPublisherLearnsOnlyThatAFolderIsRestricted(t *testing.T) {
	e := newEnv(t)
	f := reviewedFolder()
	f.CanPublish = true
	e.svc.folders = []artifacts.FolderListing{f}
	for _, how := range []string{"session", "token"} {
		got := e.do("GET", "/api/folders", nil, who, "member", via, how)
		validList(t, "FolderView", got.Body)
		if !strings.Contains(got.Body, `"audience":"restricted"`) || strings.Contains(got.Body, "policy") ||
			strings.Contains(got.Body, "Policy") || strings.Contains(got.Body, "group-q7") || strings.Contains(got.Body, member.UserID) {
			t.Fatalf("over a %s: %s", how, got.Body)
		}
	}
}

// TestFolderAdminRoutesRefuseMembersFirst: the Admin guard answers a member before the body or
// the slug is looked at.
func TestFolderAdminRoutesRefuseMembersFirst(t *testing.T) {
	e := newEnv(t)
	for _, r := range []struct{ method, path string }{
		{"POST", "/api/folders"},
		{"PUT", "/api/folders/team-a"},
		{"PUT", "/api/folders/team-a/policy"},
		{"DELETE", "/api/folders/team-a/policy"},
		{"POST", "/api/folders/team-a/archive"},
		{"POST", "/api/folders/team-a/unarchive"},
		{"PUT", "/api/folders/Bad%00/policy"},
		{"GET", "/api/baselines"},
		{"PUT", "/api/baselines/deploy"},
		{"POST", "/api/baselines/deploy/check"},
		{"GET", "/api/artifacts/skill/deploy/access"},
		{"DELETE", "/api/baselines/deploy"},
	} {
		wantReply(t, e.do(r.method, r.path, `{"slug":1}`), 403, errBody("forbidden", "admin only"))
	}
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was reached: %v", e.svc.calls)
	}
}

// Least privilege: an sk_ token never reaches the administration or review routes, even an
// admin's; they need a signed-in session. The token is refused before the body or slug is read.
func TestTokensCannotReachAdministrationOrReview(t *testing.T) {
	e := newEnv(t)
	routes := []struct{ method, path string }{
		{"POST", "/api/folders"},
		{"PUT", "/api/folders/team-a"},
		{"PUT", "/api/folders/team-a/policy"},
		{"DELETE", "/api/folders/team-a/policy"},
		{"POST", "/api/folders/team-a/archive"},
		{"POST", "/api/folders/team-a/unarchive"},
		{"GET", "/api/baselines"},
		{"PUT", "/api/baselines/deploy"},
		{"POST", "/api/baselines/deploy/check"},
		{"GET", "/api/artifacts/skill/deploy/access"},
		{"DELETE", "/api/baselines/deploy"},
		{"POST", "/api/artifacts/skill/deploy/approve"},
		{"POST", "/api/artifacts/skill/deploy/reject"},
	}
	for _, r := range routes {
		for _, person := range []string{"admin", "member"} {
			got := e.do(r.method, r.path, `{"slug":1}`, who, person, via, "token")
			if got.Status != 403 || got.Body != errBody("forbidden", "this action needs a signed-in session") {
				t.Errorf("%s %s with a token of the %s: %d %s", r.method, r.path, person, got.Status, got.Body)
			}
		}
	}
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was reached: %v", e.svc.calls)
	}
	// A session admin still gets past the guards (to the body checks).
	for _, r := range routes {
		if got := e.do(r.method, r.path, `{bad`, who, "admin"); got.Status == 403 || got.Status == 401 {
			t.Errorf("%s %s as a session admin: %d %s", r.method, r.path, got.Status, got.Body)
		}
	}
	// Tokens keep the rest: reads, the skill set, publishing.
	for _, r := range []struct{ method, path string }{
		{"GET", "/api/folders"},
		{"GET", "/api/reviews"},
		{"GET", "/api/skill-set"},
		{"POST", "/api/artifacts/skill/deploy/archive"},
	} {
		if got := e.do(r.method, r.path, nil, who, "member", via, "token"); got.Status == 403 || got.Status == 401 {
			t.Errorf("%s %s with a token: %d %s", r.method, r.path, got.Status, got.Body)
		}
	}
}

func TestFolderAdminRoutes(t *testing.T) {
	e := newEnv(t)
	e.svc.folder = reviewedFolder()
	asAdmin := func(method, path string, body any) reply {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		e.svc.onWrite = cancel // the client goes away while the write runs
		got := e.send(newRequest(t, method, path, body, who, "admin").WithContext(ctx))
		if e.svc.writeCtxErr != nil {
			t.Fatalf("%s %s: the write saw %v", method, path, e.svc.writeCtxErr)
		}
		return got
	}

	got := asAdmin("POST", "/api/folders", map[string]any{"slug": "team-a", "name": "Team A", "description": "A's"})
	if got.Status != 201 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	valid(t, "FolderView", got.Body)
	if c := e.svc.createFolder; c.UserID != admin.UserID || c.Slug != "team-a" || c.Name != "Team A" || c.Description != "A's" {
		t.Fatalf("command %+v", c)
	}
	if !strings.Contains(got.Body, `"ownPolicy":true`) {
		t.Fatalf("an admin's answer carries the policy: %s", got.Body)
	}

	got = asAdmin("PUT", "/api/folders/team-a", map[string]any{"name": "Team A2", "description": "d"})
	if got.Status != 200 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	valid(t, "FolderView", got.Body)
	if c := e.svc.editFolder; c.UserID != admin.UserID || c.Slug != "team-a" || c.Name != "Team A2" || c.Description != "d" {
		t.Fatalf("command %+v", c)
	}

	for _, tc := range []struct{ path, call string }{{"/api/folders/team-a/archive", "ArchiveFolder"}, {"/api/folders/team-a/unarchive", "UnarchiveFolder"}} {
		got := asAdmin("POST", tc.path, nil)
		if got.Status != 200 {
			t.Fatalf("got %d %s", got.Status, got.Body)
		}
		valid(t, "FolderView", got.Body)
		if c := e.svc.folderCmd; c.UserID != admin.UserID || c.Slug != "team-a" || e.svc.calls[len(e.svc.calls)-1] != tc.call {
			t.Fatalf("command %+v (%v)", c, e.svc.calls)
		}
	}

	got = asAdmin("DELETE", "/api/folders/team-a/policy", nil)
	if got.Status != 200 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	valid(t, "FolderView", got.Body)
	if c := e.svc.policy; c.UserID != admin.UserID || c.Slug != "team-a" || c.Policy != nil {
		t.Fatalf("command %+v", c)
	}

	got = asAdmin("PUT", "/api/folders/team-a/policy", map[string]any{
		"visibility": map[string]any{"kind": "groups", "groups": []string{"dev"}, "users": []string{member.UserID}},
		"publishers": map[string]any{"kind": "all"},
		"review":     "required",
		"reviewers":  map[string]any{"kind": "groups", "groups": []string{"leads"}},
	})
	if got.Status != 200 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	valid(t, "FolderView", got.Body)
	want := artifacts.Policy{
		Visibility: kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev"}, Users: []string{member.UserID}},
		Publishers: kernel.Access{Kind: kernel.AccessAll},
		Review:     artifacts.ReviewRequired,
		Reviewers:  kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"leads"}},
	}
	if c := e.svc.policy; c.Slug != "team-a" || c.Policy == nil || !reflect.DeepEqual(*c.Policy, want) {
		t.Fatalf("command %+v", c)
	}
	asAdmin("PUT", "/api/folders/team-a/policy", map[string]any{"visibility": map[string]any{"kind": "all"}, "publishers": map[string]any{"kind": "all"}, "review": "none"})
	if c := e.svc.policy; c.Policy == nil || c.Policy.Reviewers.Kind != "" || c.Policy.Review != artifacts.ReviewNone {
		t.Fatalf("command %+v", c)
	}

	e.svc.onWrite, e.svc.calls = nil, nil
	t.Run("bad bodies", func(t *testing.T) {
		admin := func(method, path string, body any) reply { return e.do(method, path, body, who, "admin") }
		wantReply(t, admin("POST", "/api/folders", map[string]any{"name": "n", "description": "d"}), 422, errBody("invalid_request", "slug: is required"))
		wantCode(t, admin("POST", "/api/folders", map[string]any{"slug": "Team A", "name": "n", "description": "d"}), 422, "invalid_request")
		wantReply(t, admin("POST", "/api/folders", map[string]any{"slug": "a", "name": strings.Repeat("n", 101), "description": "d"}), 422,
			errBody("invalid_request", "name: must be at most 100 characters"))
		wantReply(t, admin("POST", "/api/folders", map[string]any{"slug": "a", "name": "n"}), 422, errBody("invalid_request", "description: is required"))
		wantReply(t, admin("PUT", "/api/folders/team-a", map[string]any{"name": "n", "description": strings.Repeat("d", 1001)}), 422,
			errBody("invalid_request", "description: must be at most 1000 characters"))
		wantReply(t, admin("PUT", "/api/folders/team-a", map[string]any{"description": "d"}), 422, errBody("invalid_request", "name: is required"))
		wantCode(t, admin("PUT", "/api/folders/team-a", `{bad`), 422, "invalid_request")
	})
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was reached: %v", e.svc.calls)
	}
	t.Run("a slug that is none answers like a missing folder", func(t *testing.T) {
		wantReply(t, e.do("POST", "/api/folders/Team-A/archive", nil, who, "admin"), 404, errBody("not_found", `folder "Team-A" not found`))
		e.svc.err = kernel.NewDomainError("not_found", `folder "team-b" not found`)
		defer func() { e.svc.err = nil }()
		wantReply(t, e.do("POST", "/api/folders/team-b/archive", nil, who, "admin"), 404, errBody("not_found", `folder "team-b" not found`))
	})
}

func TestSetPolicyAccessShape(t *testing.T) {
	e := newEnv(t)
	e.svc.folder = sampleFolder()
	put := func(body string) reply { return e.do("PUT", "/api/folders/team-a/policy", body, who, "admin") }
	const all = `{"kind":"all"}`
	for _, tc := range []struct{ name, body, message string }{
		{"nobody named", `{"visibility":{"kind":"groups","groups":[]},"publishers":` + all + `,"review":"none"}`, "visibility.groups: must have 1-100 items"},
		{"nobody named, empty people", `{"visibility":` + all + `,"publishers":{"kind":"groups","groups":[],"users":[]},"review":"none"}`, "publishers.groups: must have 1-100 items"},
		{"groups missing", `{"visibility":{"kind":"groups"},"publishers":` + all + `,"review":"none"}`, "visibility.groups: is required"},
		{"a blank group", `{"visibility":` + all + `,"publishers":` + all + `,"review":"required","reviewers":{"kind":"groups","groups":["dev",""]}}`, "reviewers.groups.1: must be 1-200 characters"},
		{"not a UUID", `{"visibility":{"kind":"groups","groups":["dev"],"users":["bob"]},"publishers":` + all + `,"review":"none"}`, "visibility.users.0: must be a UUID"},
		{"unknown access kind", `{"visibility":{"kind":"some"},"publishers":` + all + `,"review":"none"}`, "visibility.kind: must be one of all, groups"},
		{"access kind missing", `{"visibility":{},"publishers":` + all + `,"review":"none"}`, "visibility.kind: is required"},
		{"visibility missing", `{"publishers":` + all + `,"review":"none"}`, "visibility: is required"},
		{"publishers missing", `{"visibility":` + all + `,"review":"none"}`, "publishers: is required"},
		{"review missing", `{"visibility":` + all + `,"publishers":` + all + `}`, "review: is required"},
		{"unknown review", `{"visibility":` + all + `,"publishers":` + all + `,"review":"maybe"}`, "review: must be one of none, required"},
		{"groups of the wrong type", `{"visibility":{"kind":"groups","groups":"dev"},"publishers":` + all + `,"review":"none"}`, "visibility.groups: invalid type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantReply(t, put(tc.body), 422, errBody("invalid_request", tc.message))
		})
	}
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was reached: %v", e.svc.calls)
	}
	t.Run("an unknown person is the use case's invalid_access", func(t *testing.T) {
		e.svc.err = kernel.NewDomainError("invalid_access", "unknown user "+admin.UserID)
		defer func() { e.svc.err = nil }()
		wantReply(t, put(`{"visibility":{"kind":"groups","groups":[],"users":["`+admin.UserID+`"]},"publishers":`+all+`,"review":"none"}`), 422,
			errBody("invalid_access", "unknown user "+admin.UserID))
		if p := e.svc.policy.Policy; p == nil || !reflect.DeepEqual(p.Visibility, kernel.Access{Kind: kernel.AccessGroups, Groups: []string{}, Users: []string{admin.UserID}}) {
			t.Fatalf("command %+v", e.svc.policy)
		}
	})
}

// SessionOnly refuses a request without a principal itself: 401 unauthenticated, as the routes do,
// and the handler is not reached.
func TestSessionOnlyRefusesARequestWithoutAPrincipal(t *testing.T) {
	reached := false
	h := arthttp.SessionOnly(func(*http.Request) (identity.Principal, bool) { return identity.Principal{}, false })(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/folders", nil))
	if reached || rec.Code != http.StatusUnauthorized || rec.Body.String() != `{"error":{"code":"unauthenticated","message":"sign in required"}}` {
		t.Fatalf("reached %v, %d %s", reached, rec.Code, rec.Body.String())
	}
}
