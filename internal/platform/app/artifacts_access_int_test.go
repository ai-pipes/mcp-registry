//go:build integration

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	artapp "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	iddomain "github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

// The access explanation over the composed server: identity's groups and names reach it, it agrees
// with what the person's own request gets, and neither a member's session nor any token learns from
// it whether a skill, a folder or a person exists.
func TestArtifactAccessOverREST(t *testing.T) {
	ctx := context.Background()
	url := pgtest.StartURL(t)
	var ws wirings
	rs := startRealWith(t, url, newKey(t), remoteEmbedder(newFakeEmbeddingServer(t)), func(rt Runtime) []Module {
		mods, w := buildModules(rt, nil)
		ws = w
		return mods
	})
	admin := person{s: rs, cookie: rs.person("root", idapp.RoleAdmin)}
	ann := person{s: rs, cookie: rs.person("ann", idapp.RoleMember)}
	bob := person{s: rs, cookie: rs.person("bob", idapp.RoleMember)}
	rootID, annID, bobID := adminID(t, rs, "root"), adminID(t, rs, "ann"), adminID(t, rs, "bob")
	token := func(id string, role iddomain.Role) string {
		created, err := idapp.CreateToken(ctx, rs.deps, iddomain.Principal{UserID: id, Role: role, Groups: []string{}, Via: iddomain.ViaSession}, idapp.CreateTokenInput{Name: "cli"})
		if err != nil {
			t.Fatal(err)
		}
		return "Bearer " + created.Token.Reveal()
	}
	ok := func(p person, method, path string, body any) string {
		t.Helper()
		status, _, raw := p.do(method, path, body)
		if status >= 300 {
			t.Fatalf("%s %s: %d %s", method, path, status, raw)
		}
		return raw
	}

	const group = "local:secret-team"
	var made struct{ ID string }
	if err := json.Unmarshal([]byte(ok(admin, "POST", "/api/groups", map[string]any{"name": group})), &made); err != nil {
		t.Fatal(err)
	}
	ok(admin, "PUT", "/api/groups/"+made.ID+"/members", map[string]any{"userIds": []string{annID}})
	ok(admin, "POST", "/api/folders", map[string]any{"slug": "closed", "name": "Closed", "description": "d"})
	ok(admin, "PUT", "/api/folders/closed/policy", map[string]any{
		"visibility": map[string]any{"kind": "groups", "groups": []string{group}},
		"publishers": map[string]any{"kind": "all"}, "review": "none",
	})
	if _, err := ws.art.service.CreateArtifact(ctx, artapp.CreateArtifactCommand{
		Principal: identity.Principal{UserID: rootID, Role: identity.RoleAdmin, Groups: []string{}},
		Kind:      artifacts.KindSkill, Slug: "notes", FolderSlug: "closed",
		Files: []artapp.FileInput{{Path: "SKILL.md", Bytes: []byte("---\nname: notes\ndescription: takes notes\n---\nbody")}},
	}); err != nil {
		t.Fatal(err)
	}

	const access = "/api/artifacts/skill/notes/access"
	for _, c := range []struct {
		who  person
		id   string
		want string
	}{
		{ann, annID, `"sees":true,"denied":null,"reasons":[{"kind":"group","group":"` + group + `"}]`},
		{bob, bobID, `"sees":false,"denied":"folder","reasons":[]`},
	} {
		raw := ok(admin, "GET", access+"?user="+c.id, nil)
		schemaCheck(t, "ArtifactAccess", []byte(raw))
		if !strings.Contains(raw, c.want) {
			t.Errorf("no %s in %s", c.want, raw)
		}
		status, _, _ := c.who.do("GET", "/api/artifacts/skill/notes", nil)
		if (status == http.StatusOK) != strings.Contains(raw, `"sees":true`) {
			t.Errorf("the explanation %s disagrees with the person's own request: %d", raw, status)
		}
	}
	if raw := ok(admin, "GET", access+"?folder=general&user="+bobID, nil); !strings.Contains(raw, `"sees":true`) {
		t.Errorf("as if moved to general: %s", raw)
	}
	check := ok(admin, "POST", "/api/baselines/notes/check", map[string]any{"access": map[string]any{"kind": "groups", "groups": []string{group, "qa"}, "users": []string{annID, bobID}}})
	schemaCheck(t, "BaselineCheck", []byte(check))
	if !strings.Contains(check, `"unreached":{"everyone":false,"groups":["qa"],"people":[{"id":"`+bobID+`","name":"bob"}]}`) {
		t.Errorf("check: %s", check)
	}

	// The same refusal for what exists and what does not, for the member who sees the folder and the
	// one who does not, and for tokens, the administrator's included.
	annToken, rootToken := token(annID, iddomain.RoleMember), token(rootID, iddomain.RoleAdmin)
	for _, r := range []struct{ method, path string }{
		{"GET", access},
		{"GET", access + "?folder=closed&user=" + annID},
		{"GET", "/api/artifacts/skill/missing/access?folder=missing"},
		{"POST", "/api/baselines/notes/check"},
		{"POST", "/api/baselines/missing/check"},
	} {
		var body any
		if r.method == "POST" {
			body = map[string]any{"access": map[string]any{"kind": "all"}}
		}
		for _, p := range []person{ann, bob} {
			if status, _, raw := p.do(r.method, r.path, body); status != 403 || !strings.Contains(raw, `"admin only"`) {
				t.Errorf("a member's %s %s: %d %s", r.method, r.path, status, raw)
			}
		}
		for _, bearer := range []string{annToken, rootToken} {
			status, raw, _ := call(t, r.method, rs.base+r.path, "", body, "Authorization", bearer)
			if status != 403 || !strings.Contains(string(raw), "this action needs a signed-in session") {
				t.Errorf("a token's %s %s: %d %s", r.method, r.path, status, raw)
			}
		}
	}

	// Ann may publish into the closed folder: she learns that it is restricted, not to whom. Bob does
	// not learn that it exists.
	_, tokenFolders, _ := call(t, "GET", rs.base+"/api/folders", "", nil, "Authorization", annToken)
	for how, raw := range map[string]string{"session": ok(ann, "GET", "/api/folders", nil), "token": string(tokenFolders)} {
		if !strings.Contains(raw, `"audience":"restricted"`) || !strings.Contains(raw, `"audience":"everyone"`) || strings.Contains(raw, "secret-team") {
			t.Errorf("ann's folders over a %s: %s", how, raw)
		}
	}
	if raw := ok(bob, "GET", "/api/folders", nil); strings.Contains(raw, "closed") || strings.Contains(raw, "restricted") {
		t.Errorf("bob's folders: %s", raw)
	}

	// The revision an answer carries is what a change may name as seen; once the folder has changed,
	// the change is refused and nothing is written.
	revision := func(raw, slug string) string {
		t.Helper()
		var folders []struct {
			Slug     string
			Revision int
		}
		if err := json.Unmarshal([]byte(raw), &folders); err != nil {
			t.Fatal(err)
		}
		for _, f := range folders {
			if f.Slug == slug && f.Revision > 0 {
				return strconv.Itoa(f.Revision)
			}
		}
		t.Fatalf("no revision of %s in %s", slug, raw)
		return ""
	}
	var note struct{ Revision int }
	if err := json.Unmarshal([]byte(ok(ann, "GET", "/api/artifacts/skill/notes", nil)), &note); err != nil || note.Revision < 1 {
		t.Fatalf("the skill's revision: %+v, %v", note, err)
	}
	mine := ok(ann, "GET", "/api/folders", nil)
	from, to := revision(mine, "closed"), revision(mine, "general")
	open := map[string]any{"visibility": map[string]any{"kind": "all"}, "publishers": map[string]any{"kind": "all"}, "review": "none"}
	ok(admin, "PUT", "/api/folders/closed/policy?revision="+from, open)
	move := json.RawMessage(`{"folder":"general","seen":{"artifact":` + strconv.Itoa(note.Revision) + `,"from":` + from + `,"to":` + to + `}}`)
	for _, late := range []struct {
		who          person
		method, path string
		body         any
	}{
		{admin, "PUT", "/api/folders/closed/policy?revision=" + from, open},
		{admin, "DELETE", "/api/folders/closed/policy?revision=" + from, nil},
		{ann, "POST", "/api/artifacts/skill/notes/move", move},
	} {
		if status, _, raw := late.who.do(late.method, late.path, late.body); status != 409 || !strings.Contains(raw, `"version_conflict"`) {
			t.Errorf("%s %s on what is no longer there: %d %s", late.method, late.path, status, raw)
		}
	}
	if raw := ok(ann, "GET", "/api/artifacts/skill/notes", nil); !strings.Contains(raw, `"folder":{"slug":"closed"`) {
		t.Errorf("a refused move moved: %s", raw)
	}
}
