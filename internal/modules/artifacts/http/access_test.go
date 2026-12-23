package http_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
)

func (f *fakeService) ExplainAccess(_ context.Context, q artifacts.AccessQuery) (artifacts.ArtifactAccess, error) {
	f.calls = append(f.calls, "ExplainAccess")
	f.accessQuery = q
	return f.access, f.err
}

func (f *fakeService) CheckBaseline(_ context.Context, q artifacts.BaselineCheckQuery) (artifacts.BaselineCheck, error) {
	f.calls = append(f.calls, "CheckBaseline")
	f.checkQuery = q
	return f.check, f.err
}

func TestArtifactAccess(t *testing.T) {
	e := newEnv(t)
	folder := reviewedFolder().FolderView
	e.svc.access = artifacts.ArtifactAccess{
		Folder: folder, Status: artifacts.StatusActive, Published: true, Names: map[string]string{member.UserID: "Mia"},
	}
	got := e.do("GET", "/api/artifacts/subagent/deploy/access", nil, who, "admin")
	valid(t, "ArtifactAccess", got.Body)
	wantReply(t, got, 200, `{"status":"active","published":true,"folder":{"slug":"team-a","name":"General","status":"active",`+
		`"policy":{"visibility":{"kind":"groups","groups":["see-group-q7"],"users":["`+member.UserID+`"]},"publishers":{"kind":"groups","groups":["pub-group-q7"]},`+
		`"review":"required","reviewers":{"kind":"groups","groups":["rev-group-q7"]}},"ownPolicy":true},"baseline":null,"people":[{"id":"`+member.UserID+`","name":"Mia"}]}`)
	if q := e.svc.accessQuery; q.Kind != artifacts.KindSubagent || q.Slug != "deploy" || q.FolderSlug != "" || q.UserID != "" || q.Principal.UserID != admin.UserID {
		t.Fatalf("query %+v", q)
	}

	login := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	group := []kernel.AccessReason{{Kind: kernel.ReasonNamed}, {Kind: kernel.ReasonGroup, Group: "dev"}}
	e.svc.access.Baseline = &artifacts.BaselineAccess{
		Access: kernel.Access{Kind: kernel.AccessAll}, Mode: artifacts.BaselineRequired,
		Unreached: artifacts.Unreached{Everyone: true, Groups: []string{"qa"}, Users: []string{member.UserID}},
	}
	e.svc.access.Person = &artifacts.PersonAccess{
		ID: member.UserID, Name: "Mia", LastLoginAt: &login, Folder: group,
		Baseline: &artifacts.PersonBaseline{Mode: artifacts.BaselineRequired, Reasons: []kernel.AccessReason{{Kind: kernel.ReasonEveryone}}, Gets: true},
	}
	got = e.do("GET", "/api/artifacts/skill/deploy/access?folder=docs&user="+member.UserID, nil, who, "admin")
	valid(t, "ArtifactAccess", got.Body)
	for _, want := range []string{
		`"baseline":{"mode":"required","access":{"kind":"all"},"unreached":{"everyone":true,"groups":["qa"],"people":[{"id":"` + member.UserID + `","name":"Mia"}]}}`,
		`"person":{"id":"` + member.UserID + `","name":"Mia","kind":"person","managed":false,"lastLoginAt":"2026-12-20T09:00:00.000Z","sees":true,"denied":null,"reasons":[{"kind":"named"},{"kind":"group","group":"dev"}],"baseline":{"mode":"required","reasons":[{"kind":"everyone"}],"gets":true}}`,
	} {
		if !strings.Contains(got.Body, want) {
			t.Errorf("no %s in %s", want, got.Body)
		}
	}
	if q := e.svc.accessQuery; q.FolderSlug != "docs" || q.UserID != member.UserID {
		t.Fatalf("query %+v", q)
	}

	e.svc.access.Person = &artifacts.PersonAccess{ID: "b", Name: "Bot", Service: true, ProviderOwned: true, Denied: "folder"}
	got = e.do("GET", "/api/artifacts/skill/deploy/access?user=b", nil, who, "admin")
	valid(t, "ArtifactAccess", got.Body)
	if !strings.Contains(got.Body, `"kind":"service","managed":true,"lastLoginAt":null,"sees":false,"denied":"folder","reasons":[],"baseline":null`) {
		t.Errorf("a refused service account: %s", got.Body)
	}

	e.svc.calls = nil
	wantCode(t, e.do("GET", "/api/artifacts/skill/deploy/access?folder=a%00b", nil, who, "admin"), 404, "not_found")
	if len(e.svc.calls) != 0 {
		t.Fatal("a folder that is not a slug reached the service")
	}
	e.svc.err = kernel.NewDomainError(artifacts.CodeNotFound, "user not found")
	wantReply(t, e.do("GET", "/api/artifacts/skill/deploy/access?user=x", nil, who, "admin"), 404, errBody("not_found", "user not found"))
}

// A member gets one answer whatever they ask about, and so does a token, an admin's included: the
// refusal comes before anything is read, so it tells nothing of what exists.
func TestAccessIsForAdminsInASessionOnly(t *testing.T) {
	e := newEnv(t)
	for _, r := range []struct{ method, path string }{
		{"GET", "/api/artifacts/skill/deploy/access"},
		{"GET", "/api/artifacts/skill/missing/access?folder=secret&user=" + admin.UserID},
		{"GET", "/api/artifacts/rule/a%00b/access"},
		{"POST", "/api/baselines/deploy/check"},
		{"POST", "/api/baselines/a%00b/check"},
	} {
		wantReply(t, e.do(r.method, r.path, nil), 403, errBody("forbidden", "admin only"))
		for _, person := range []string{"member", "admin"} {
			wantReply(t, e.do(r.method, r.path, nil, who, person, via, "token"), 403, errBody("forbidden", "this action needs a signed-in session"))
		}
	}
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was reached: %v", e.svc.calls)
	}
}

func TestCheckBaseline(t *testing.T) {
	e := newEnv(t)
	e.svc.check = artifacts.BaselineCheck{FolderSlug: "ops", FolderName: "Ops", Unreached: artifacts.Unreached{Groups: []string{"qa"}}}
	got := e.do("POST", "/api/baselines/deploy/check", `{"access":{"kind":"groups","groups":["qa"]}}`, who, "admin")
	valid(t, "BaselineCheck", got.Body)
	wantReply(t, got, 200, `{"folder":{"slug":"ops","name":"Ops"},"unreached":{"everyone":false,"groups":["qa"],"people":[]}}`)
	if q := e.svc.checkQuery; q.Slug != "deploy" || len(q.Access.Groups) != 1 || q.UserID != admin.UserID {
		t.Fatalf("query %+v", q)
	}
	e.svc.calls = nil
	for _, body := range []string{`{}`, `{"access":{"kind":"some"}}`} {
		wantCode(t, e.do("POST", "/api/baselines/deploy/check", body, who, "admin"), 422, "invalid_request")
	}
	wantCode(t, e.do("POST", "/api/baselines/deploy/check", `{bad`, who, "admin"), 422, "invalid_request")
	if len(e.svc.calls) != 0 {
		t.Fatal("a refused body reached the service")
	}
	e.svc.err = kernel.NewDomainError(artifacts.CodeNotFound, `skill "deploy" not found`)
	wantCode(t, e.do("POST", "/api/baselines/deploy/check", `{"access":{"kind":"all"}}`, who, "admin"), 404, "not_found")
}
