package http_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
)

func TestMoveReadsWhatWasSeen(t *testing.T) {
	const path = "/api/artifacts/skill/deploy/move"
	e := newEnv(t)
	for _, how := range []string{"session", "token"} {
		wantReply(t, e.do("POST", path, `{"folder":"team-a"}`, via, how), 204, "")
		if e.svc.move.Seen != nil {
			t.Fatalf("seen %+v without any", e.svc.move.Seen)
		}
		wantReply(t, e.do("POST", path, `{"folder":"team-a","seen":{"artifact":7,"from":3,"to":5}}`, via, how), 204, "")
		if s := e.svc.move.Seen; s == nil || *s != (artifacts.MoveSeen{Artifact: 7, From: 3, To: 5}) {
			t.Fatalf("seen %+v", s)
		}
	}
	e.svc.calls = nil
	for body, want := range map[string]string{
		`null`:                              "seen: invalid type",
		`[]`:                                "seen: invalid type",
		`{}`:                                "seen.artifact: is required",
		`{"artifact":7,"to":5}`:             "seen.from: is required",
		`{"artifact":7,"from":3}`:           "seen.to: is required",
		`{"artifact":0,"from":3,"to":5}`:    "seen.artifact: must be from 1 to 2147483647",
		`{"artifact":7,"from":1.5,"to":5}`:  "seen.from: must be an integer",
		`{"artifact":7,"from":3,"to":"5"}`:  "seen.to: invalid type",
		`{"artifact":7,"from":3,"to":3e10}`: "seen.to: must be from 1 to 2147483647",
	} {
		got := e.do("POST", path, `{"folder":"team-a","seen":`+body+`}`)
		if got.Status != 422 || !strings.Contains(got.Body, want) {
			t.Errorf("%s: %d %s, want %q", body, got.Status, got.Body, want)
		}
	}
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was reached: %v", e.svc.calls)
	}
	e.svc.err = kernel.NewDomainError("version_conflict", `folder "team-a" was changed meanwhile; reload it and try again`)
	wantCode(t, e.do("POST", path, `{"folder":"team-a","seen":{"artifact":7,"from":3,"to":5}}`), 409, "version_conflict")
}

func TestFolderPolicyReadsTheSeenRevision(t *testing.T) {
	const path = "/api/folders/team-a/policy"
	body := `{"visibility":{"kind":"all"},"publishers":{"kind":"all"},"review":"none"}`
	e := newEnv(t)
	e.svc.folder = reviewedFolder()
	for _, method := range []string{"PUT", "DELETE"} {
		for query, want := range map[string]int{"": 0, "?revision=5": 5} {
			if got := e.do(method, path+query, body, who, "admin"); got.Status != 200 || e.svc.policy.SeenRevision != want {
				t.Fatalf("%s%s: %d %s, revision %d", method, query, got.Status, got.Body, e.svc.policy.SeenRevision)
			}
		}
		e.svc.calls = nil
		for query, want := range map[string]string{
			"?revision=0": "revision: must be at least 1", "?revision=": "revision: must be at least 1", "?revision=x": "revision: must be a number",
			"?revision=1.5": "revision: must be an integer", "?revision=2147483648": "revision: must be at most 2147483647",
		} {
			if got := e.do(method, path+query, body, who, "admin"); got.Status != 422 || !strings.Contains(got.Body, want) {
				t.Errorf("%s%s: %d %s", method, query, got.Status, got.Body)
			}
		}
		if len(e.svc.calls) != 0 {
			t.Fatalf("the service was reached: %v", e.svc.calls)
		}
		e.svc.err = kernel.NewDomainError("version_conflict", `folder "team-a" was changed meanwhile; reload it and try again`)
		wantCode(t, e.do(method, path+"?revision=5", body, who, "admin"), 409, "version_conflict")
		e.svc.err = nil
	}
}

// The revision goes to whom the audience goes: those who may publish into the folder.
func TestRevisionsAreToldToPublishersOnly(t *testing.T) {
	e := newEnv(t)
	mine, other := sampleFolder(), reviewedFolder()
	mine.Revision, other.Revision = 5, 6
	e.svc.folders = []artifacts.FolderListing{mine, other}
	for _, how := range []string{"session", "token"} {
		got := e.do("GET", "/api/folders", nil, via, how)
		validList(t, "FolderView", got.Body)
		var items []map[string]any
		if err := json.Unmarshal([]byte(got.Body), &items); err != nil {
			t.Fatal(err)
		}
		if items[0]["revision"] != 5.0 {
			t.Fatalf("a publisher is not told the revision over a %s: %s", how, got.Body)
		}
		if r, ok := items[1]["revision"]; ok {
			t.Fatalf("who may not publish is told revision %v: %s", r, got.Body)
		}
	}

	e.svc.view = sampleView()
	e.svc.view.Revision = 7
	got := e.do("GET", "/api/artifacts/skill/deploy", nil)
	valid(t, "ArtifactView", got.Body)
	if !strings.Contains(got.Body, `"revision":7`) {
		t.Fatalf("body %s", got.Body)
	}
	e.svc.view.Revision = 0
	if got = e.do("GET", "/api/artifacts/skill/deploy", nil); strings.Contains(got.Body, "revision") {
		t.Fatalf("a revision that was not told: %s", got.Body)
	}
}
