//go:build integration

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"testing"

	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/jackc/pgx/v5"
)

// deliveryEnv is the composed server of the artifacts delivery scenario: REST with sessions and
// sk_ tokens, /mcp with sk_ tokens.
type deliveryEnv struct {
	t    *testing.T
	rs   *realServer
	url  string
	base string
}

// send is one request as the CLI sends it: no Origin and no cookie unless header names them.
func (e *deliveryEnv) send(method, path string, body io.Reader, header ...string) (int, string) {
	e.t.Helper()
	req, err := http.NewRequest(method, e.base+path, body)
	if err != nil {
		e.t.Fatal(err)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

// upload is a multipart body of the text fields and the files (path, content), in order.
func upload(t *testing.T, fields map[string]string, files ...[2]string) (io.Reader, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, k := range sortedKeys(fields) {
		if err := mw.WriteField(k, fields[k]); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files {
		w, err := mw.CreateFormFile(f[0], f[0])
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(f[1]))
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, mw.FormDataContentType()
}

// tokenUpload sends a multipart body with an sk_ token and nothing else, as the CLI does.
func (e *deliveryEnv) tokenUpload(method, path, token string, fields map[string]string, files ...[2]string) (int, map[string]any, string) {
	e.t.Helper()
	body, ct := upload(e.t, fields, files...)
	status, raw := e.send(method, path, body, "Authorization", "Bearer "+token, "Content-Type", ct)
	return status, decodeObject(raw), raw
}

// session sends a request with a session cookie and the Origin the CSRF check wants.
func (e *deliveryEnv) session(cookie, method, path string, body any) (int, any, string) {
	e.t.Helper()
	return person{e.rs, cookie}.do(method, path, body)
}

func decodeObject(raw string) map[string]any {
	var v map[string]any
	_ = json.Unmarshal([]byte(raw), &v)
	return v
}

// rpc sends one classic JSON-RPC request to /mcp with the token and returns the answer's result
// and error (one of them nil).
func (e *deliveryEnv) rpc(token, method string, params any) (map[string]any, map[string]any) {
	e.t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	status, raw, _ := mcpPost(e.t, e.base, token, string(body))
	if status != http.StatusOK {
		e.t.Fatalf("%s: %d %s", method, status, raw)
	}
	var env struct {
		Result map[string]any `json:"result"`
		Error  map[string]any `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		e.t.Fatalf("%s: %s", method, raw)
	}
	return env.Result, env.Error
}

// tool calls one artifacts meta-tool and returns its result.
func (e *deliveryEnv) tool(token, name string, args map[string]any) map[string]any {
	e.t.Helper()
	res, rpcErr := e.rpc(token, "tools/call", map[string]any{"name": name, "arguments": args})
	if rpcErr != nil {
		e.t.Fatalf("%s: %v", name, rpcErr)
	}
	return res
}

// searchSlugs are the slugs of a search_skills result.
func searchSlugs(t *testing.T, res map[string]any) []string {
	t.Helper()
	sc, ok := res["structuredContent"].(map[string]any)
	if !ok || res["isError"] == true {
		t.Fatalf("search_skills %v", res)
	}
	var out []string
	for _, r := range sc["results"].([]any) {
		out = append(out, r.(map[string]any)["slug"].(string))
	}
	return out
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// skillURIs are the uri of each skill of a skills/list result.
func skillURIs(res map[string]any) []string {
	var out []string
	for _, s := range res["skills"].([]any) {
		out = append(out, s.(map[string]any)["uri"].(string))
	}
	return out
}

// digests maps each resource uri of a skills/list or skills/get entry to its digest.
func digests(skill map[string]any) map[string]string {
	out := map[string]string{}
	for _, r := range skill["resources"].([]any) {
		m := r.(map[string]any)
		out[m["uri"].(string)] = m["digest"].(string)
	}
	return out
}

func rpcCode(err map[string]any) float64 {
	if err == nil {
		return 0
	}
	c, _ := err["code"].(float64)
	return c
}

func auditActions(t *testing.T, url string) []string {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	rows, err := c.Query(ctx, `select distinct action from platform.audit_log order by action`)
	if err != nil {
		t.Fatal(err)
	}
	actions, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return actions
}

const (
	deployMD   = "---\nname: deploy-docker\ndescription: Deploy a service with Docker compose\nupdated: 2026-01-02\nrevision: 3\n---\n# Deploy with Docker\n\nRun run.sh.\n"
	deployMD2  = "---\nname: deploy-docker\ndescription: Deploy a service with Docker compose\n---\n# Deploy with Docker\n\nRun run.sh, then check the logs.\n"
	deployRun  = "#!/bin/sh\ndocker compose up -d\n"
	teamMD     = "---\nname: secret-skill\ndescription: The team's secret recipe\n---\n# Secret\n"
	teamMD2    = "---\nname: secret-skill\ndescription: The team's secret recipe\n---\n# Secret, revised\n"
	devGroup   = "local:dev"
	deployURI  = "skill://general/deploy-docker/SKILL.md"
	runURI     = "skill://general/deploy-docker/run.sh"
	teamURI    = "skill://team/secret-skill/SKILL.md"
	pendingURI = "skill://open/pending-only/SKILL.md"
	oldURI     = "skill://general/old-skill/SKILL.md"
)

func skillMD(slug string) string {
	return "---\nname: " + slug + "\ndescription: About " + slug + "\n---\n# " + slug + "\n"
}

// Plan 03 end to end on the composed server (real Postgres, the fake embedding server): the CLI's
// sk_ token on the artifact API, CSRF everywhere else, review in a folder only a group sees, the
// agent's skill tools and the SEP-2640 skill set, and what is never served (hidden, pending,
// archived).
func TestArtifactsAreDeliveredOverRESTAndMCP(t *testing.T) {
	ctx := context.Background()
	f := newFakeEmbeddingServer(t)
	url := pgtest.StartURL(t)
	rs := startRealWith(t, url, newKey(t), remoteEmbedder(f), func(rt Runtime) []Module { return modules(rt) })
	e := &deliveryEnv{t: t, rs: rs, url: url, base: rs.base}

	adm := rs.person("adm", idapp.RoleAdmin)
	if _, err := idapp.ProvisionUser(ctx, rs.deps, idapp.ProvisionInput{Sub: "ann", Name: "ann", Role: idapp.RoleMember, LocalGroups: []string{devGroup}}); err != nil {
		t.Fatal(err)
	}
	annCookie := rs.person("ann", idapp.RoleMember)
	rs.person("bob", idapp.RoleMember)
	token := func(sub string) string {
		created, err := idapp.CreateToken(ctx, rs.deps, domain.Principal{UserID: adminID(t, rs, sub), Role: domain.RoleMember, Groups: []string{}, Via: domain.ViaSession}, idapp.CreateTokenInput{Name: "cli"})
		if err != nil {
			t.Fatal(err)
		}
		return created.Token.Reveal()
	}
	ann, bob := token("ann"), token("bob")
	admToken := func() string {
		created, err := idapp.CreateToken(ctx, rs.deps, domain.Principal{UserID: adminID(t, rs, "adm"), Role: domain.RoleAdmin, Groups: []string{}, Via: domain.ViaSession}, idapp.CreateTokenInput{Name: "cli"})
		if err != nil {
			t.Fatal(err)
		}
		return created.Token.Reveal()
	}()

	// 1. Ann's sk_ token, no Origin, no cookie: the upload is created and published (general has
	// no review).
	status, created, raw := e.tokenUpload("POST", "/api/artifacts/skill", ann, map[string]string{"slug": "deploy-docker"}, [2]string{"SKILL.md", deployMD}, [2]string{"run.sh", deployRun})
	if status != http.StatusCreated || created["version"].(map[string]any)["number"] != float64(1) {
		t.Fatalf("token upload: %d %s", status, raw)
	}

	// 2. The token opens nothing else: without Origin CSRF refuses it, with Origin the guard does.
	if status, raw := e.send("POST", "/api/servers", strings.NewReader("{}"), "Authorization", "Bearer "+ann, "Content-Type", "application/json"); status != http.StatusForbidden || !strings.Contains(raw, `"csrf"`) {
		t.Fatalf("token POST /api/servers without Origin: %d %s", status, raw)
	}
	if status, raw := e.send("POST", "/api/servers", strings.NewReader("{}"), "Authorization", "Bearer "+ann, "Content-Type", "application/json", "Origin", publicOrigin); status != http.StatusUnauthorized {
		t.Fatalf("token POST /api/servers with Origin: %d %s", status, raw)
	}
	// A session keeps the Origin check on the artifact API.
	body, ct := upload(t, map[string]string{"slug": "by-cookie"}, [2]string{"SKILL.md", skillMD("by-cookie")})
	if status, raw := e.send("POST", "/api/artifacts/skill", body, "Cookie", sessionCookie+"="+annCookie, "Content-Type", ct); status != http.StatusForbidden || !strings.Contains(raw, `"csrf"`) {
		t.Fatalf("session upload without Origin: %d %s", status, raw)
	}

	// 3. A folder only dev sees, with review by dev; Ann's skill there waits for review.
	reviewedBy := func(visibility map[string]any) map[string]any {
		return map[string]any{
			"visibility": visibility, "publishers": map[string]any{"kind": "all"}, "review": "required",
			"reviewers": map[string]any{"kind": "groups", "groups": []string{devGroup}},
		}
	}
	dev := map[string]any{"kind": "groups", "groups": []string{devGroup}}
	// Administration needs a signed-in session: even an admin's sk_ token is refused.
	folderBody := `{"slug":"team","name":"team","description":"d"}`
	if status, raw := e.send("POST", "/api/folders", strings.NewReader(folderBody), "Authorization", "Bearer "+admToken, "Content-Type", "application/json"); status != http.StatusForbidden || !strings.Contains(raw, "this action needs a signed-in session") {
		t.Fatalf("admin token POST /api/folders: %d %s", status, raw)
	}
	for _, folder := range []struct {
		slug       string
		visibility map[string]any
	}{{"team", dev}, {"open", map[string]any{"kind": "all"}}} {
		if status, _, raw := e.session(adm, "POST", "/api/folders", map[string]any{"slug": folder.slug, "name": folder.slug, "description": "d"}); status != http.StatusCreated {
			t.Fatalf("create folder %s: %d %s", folder.slug, status, raw)
		}
		if status, _, raw := e.session(adm, "PUT", "/api/folders/"+folder.slug+"/policy", reviewedBy(folder.visibility)); status != http.StatusOK {
			t.Fatalf("policy of %s: %d %s", folder.slug, status, raw)
		}
	}
	// A move into a folder that requires review is review-equivalent: an admin's token is refused.
	if status, raw := e.send("POST", "/api/artifacts/skill/deploy-docker/move", strings.NewReader(`{"folder":"open"}`), "Authorization", "Bearer "+admToken, "Content-Type", "application/json"); status != http.StatusForbidden || !strings.Contains(raw, "this action needs a signed-in session") {
		t.Fatalf("admin token move into a review folder: %d %s", status, raw)
	}
	status, pending, raw := e.tokenUpload("POST", "/api/artifacts/skill", ann, map[string]string{"slug": "secret-skill", "folder": "team"}, [2]string{"SKILL.md", teamMD})
	if status != http.StatusCreated || pending["version"].(map[string]any)["state"] != "pending" {
		t.Fatalf("secret-skill: %d %s", status, raw)
	}
	status, reviews, raw := e.session(adm, "GET", "/api/reviews", nil)
	var versionID string
	for _, item := range reviews.([]any) {
		m := item.(map[string]any)
		if m["artifact"].(map[string]any)["slug"] == "secret-skill" {
			versionID, _ = m["pending"].(map[string]any)["id"].(string)
		}
	}
	if status != http.StatusOK || versionID == "" {
		t.Fatalf("reviews: %d %s", status, raw)
	}
	status, approved, raw := e.session(adm, "POST", "/api/artifacts/skill/secret-skill/approve", map[string]any{"versionId": versionID})
	if v, _ := approved.(map[string]any)["version"].(map[string]any); status != http.StatusOK || v["state"] != "published" || v["number"] != float64(1) {
		t.Fatalf("approve: %d %s", status, raw)
	}
	// A required baseline that has only a pending version, and one that is archived: never served.
	if status, _, raw := e.tokenUpload("POST", "/api/artifacts/skill", ann, map[string]string{"slug": "pending-only", "folder": "open"}, [2]string{"SKILL.md", skillMD("pending-only")}); status != http.StatusCreated {
		t.Fatalf("pending-only: %d %s", status, raw)
	}
	body, ct = upload(t, map[string]string{"slug": "old-skill"}, [2]string{"SKILL.md", skillMD("old-skill")})
	if status, raw, _ := call(t, "POST", e.base+"/api/artifacts/skill", adm, readAll(t, body), "Content-Type", ct); status != http.StatusCreated {
		t.Fatalf("old-skill: %d %s", status, raw)
	}
	everyone := map[string]any{"access": map[string]any{"kind": "all"}, "mode": "required"}
	for _, slug := range []string{"deploy-docker", "pending-only", "old-skill"} {
		if status, _, raw := e.session(adm, "PUT", "/api/baselines/"+slug, everyone); status != http.StatusNoContent {
			t.Fatalf("baseline %s: %d %s", slug, status, raw)
		}
	}
	if status, _, raw := e.session(adm, "PUT", "/api/baselines/secret-skill", map[string]any{"access": dev, "mode": "default"}); status != http.StatusNoContent {
		t.Fatalf("baseline secret-skill: %d %s", status, raw)
	}
	if status, _, raw := e.session(adm, "POST", "/api/artifacts/skill/old-skill/archive", nil); status != http.StatusNoContent {
		t.Fatalf("archive old-skill: %d %s", status, raw)
	}

	// 4. Once the outbox drained, the agent's tools find what Bob may see and nothing else.
	waitCount(t, url, 0, unprocessed)
	if got := searchSlugs(t, e.tool(bob, "search_skills", map[string]any{"query": "docker"})); !slices.Contains(got, "deploy-docker") {
		t.Fatalf("search docker as bob: %v", got)
	}
	for _, q := range []string{"secret", "recipe", "pending", "old"} {
		if got := searchSlugs(t, e.tool(bob, "search_skills", map[string]any{"query": q})); slices.ContainsFunc(got, func(s string) bool { return s != "deploy-docker" }) {
			t.Fatalf("search %q as bob: %v", q, got)
		}
	}
	notFound := e.tool(bob, "get_skill", map[string]any{"slug": "secret-skill"})
	if text := notFound["content"].([]any)[0].(map[string]any)["text"]; notFound["isError"] != true || text != `Skill "secret-skill" not found.` {
		t.Fatalf("get_skill secret-skill as bob: %v", notFound)
	}

	// 5. Bob's skill set is the required baseline he may be served: one skill with two files.
	list, rpcErr := e.rpc(bob, "skills/list", map[string]any{})
	if rpcErr != nil || !slices.Equal(skillURIs(list), []string{deployURI}) {
		t.Fatalf("skills/list as bob: %v %v", list, rpcErr)
	}
	// The frontmatter is served decoded: a YAML date comes back as the text it was written as (not
	// a JSON date, which JSON has not), a number as a number (MCP.md, "Frontmatter, for authors").
	if fm, _ := list["skills"].([]any)[0].(map[string]any)["frontmatter"].(map[string]any); fm["updated"] != "2026-01-02" || fm["revision"] != float64(3) || fm["name"] != "deploy-docker" {
		t.Fatalf("deploy-docker frontmatter: %v", fm)
	}
	files := digests(list["skills"].([]any)[0].(map[string]any))
	if len(files) != 2 || files[deployURI] != "sha256:"+sha256Hex(deployMD) || files[runURI] != "sha256:"+sha256Hex(deployRun) {
		t.Fatalf("deploy-docker resources: %v", files)
	}
	resources, rpcErr := e.rpc(bob, "resources/list", map[string]any{})
	if rpcErr != nil || len(resources["resources"].([]any)) != 1 || resources["resources"].([]any)[0].(map[string]any)["uri"] != deployURI {
		t.Fatalf("resources/list as bob: %v %v", resources, rpcErr)
	}
	read, rpcErr := e.rpc(bob, "resources/read", map[string]any{"uri": runURI})
	text, _ := read["contents"].([]any)[0].(map[string]any)["text"].(string)
	if rpcErr != nil || "sha256:"+sha256Hex(text) != files[runURI] {
		t.Fatalf("resources/read run.sh as bob: %v %v", read, rpcErr)
	}
	for _, uri := range []string{teamURI, pendingURI, oldURI} {
		if _, rpcErr := e.rpc(bob, "skills/get", map[string]any{"uri": uri}); rpcCode(rpcErr) != -32602 {
			t.Errorf("skills/get %s as bob: %v", uri, rpcErr)
		}
	}
	for _, uri := range []string{pendingURI, oldURI} {
		if _, rpcErr := e.rpc(ann, "skills/get", map[string]any{"uri": uri}); rpcCode(rpcErr) != -32602 {
			t.Errorf("skills/get %s as ann: %v", uri, rpcErr)
		}
	}
	got, rpcErr := e.rpc(ann, "skills/get", map[string]any{"uri": teamURI})
	if rpcErr != nil || got["skill"].(map[string]any)["uri"] != teamURI {
		t.Fatalf("skills/get secret-skill as ann: %v %v", got, rpcErr)
	}

	// A published skill with a newer pending version is served at the published one.
	if status, _, raw := e.tokenUpload("PUT", "/api/artifacts/skill/secret-skill", ann, map[string]string{"baseVersion": "1"}, [2]string{"SKILL.md", teamMD2}); status != http.StatusOK || !strings.Contains(raw, `"state":"pending"`) {
		t.Fatalf("secret-skill v2: %d %s", status, raw)
	}
	annList, rpcErr := e.rpc(ann, "skills/list", map[string]any{})
	if rpcErr != nil || !slices.Equal(skillURIs(annList), []string{deployURI, teamURI}) {
		t.Fatalf("skills/list as ann: %v %v", annList, rpcErr)
	}
	if d := digests(annList["skills"].([]any)[1].(map[string]any)); d[teamURI] != "sha256:"+sha256Hex(teamMD) {
		t.Fatalf("listed secret-skill digests: %v", d)
	}
	got, _ = e.rpc(ann, "skills/get", map[string]any{"uri": teamURI})
	if d := digests(got["skill"].(map[string]any)); d[teamURI] != "sha256:"+sha256Hex(teamMD) {
		t.Fatalf("skills/get secret-skill digests: %v", d)
	}
	read, _ = e.rpc(ann, "resources/read", map[string]any{"uri": teamURI})
	if text, _ := read["contents"].([]any)[0].(map[string]any)["text"].(string); text != teamMD {
		t.Fatalf("resources/read secret-skill: %v", read)
	}

	// 6. Two publishes on the same base: the second is a conflict.
	keep := map[string]string{"baseVersion": "1", "keep": `["run.sh"]`}
	if status, v, raw := e.tokenUpload("PUT", "/api/artifacts/skill/deploy-docker", ann, keep, [2]string{"SKILL.md", deployMD2}); status != http.StatusOK || v["version"].(map[string]any)["number"] != float64(2) {
		t.Fatalf("first publish: %d %s", status, raw)
	}
	if status, _, raw := e.tokenUpload("PUT", "/api/artifacts/skill/deploy-docker", ann, keep, [2]string{"SKILL.md", deployMD2 + "again\n"}); status != http.StatusConflict || !strings.Contains(raw, `"version_conflict"`) {
		t.Fatalf("second publish: %d %s", status, raw)
	}

	// 7. The diff of the two versions.
	status, raw = e.send("GET", "/api/artifacts/skill/deploy-docker/diff?from=1&to=2", nil, "Authorization", "Bearer "+ann)
	var diffs []map[string]any
	_ = json.Unmarshal([]byte(raw), &diffs)
	i := slices.IndexFunc(diffs, func(d map[string]any) bool { return d["path"] == "SKILL.md" })
	if status != http.StatusOK || i < 0 || diffs[i]["status"] != "modified" || !strings.Contains(diffs[i]["patch"].(string), "+Run run.sh, then check the logs.") {
		t.Fatalf("diff: %d %s", status, raw)
	}

	// 8. general cannot be archived.
	if status, _, raw := e.session(adm, "POST", "/api/folders/general/archive", nil); status != http.StatusUnprocessableEntity || !strings.Contains(raw, `"invalid_folder"`) {
		t.Fatalf("archive general: %d %s", status, raw)
	}

	// 9. The changes are audited.
	actions := auditActions(t, url)
	for _, want := range []string{"artifact.create", "artifact.publish", "artifact.approve", "folder.create", "folder.policy_set", "skillset.baseline_set"} {
		if !slices.Contains(actions, want) {
			t.Errorf("audit log lacks %s: %v", want, actions)
		}
	}
}

func readAll(t *testing.T, r io.Reader) string {
	t.Helper()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
