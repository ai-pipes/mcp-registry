package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	arthttp "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/http"
	gwhttp "github.com/ai-pipes/mcp-registry/internal/modules/gateway/http"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// The artifacts extension satisfies the gateway's contract (artifacts/http may not import the
// gateway, so the composition checks it).
var _ gwhttp.MCPExtension = (*arthttp.MCP)(nil)

// skillsOnly is the artifacts root as the MCP extension sees it: one published skill, deploy, in
// general, with its SKILL.md.
type skillsOnly struct{}

const skillsOnlyMD = "# deploy\n"

func (skillsOnly) view() *artifacts.ArtifactView {
	return &artifacts.ArtifactView{
		Kind: artifacts.KindSkill, Slug: "deploy", FolderSlug: "general", Status: artifacts.StatusActive,
		Current: &artifacts.VersionView{
			Number: 1, State: artifacts.StatePublished, Name: "deploy", Description: "Deploys.",
			Fields: map[string]any{"name": "deploy", "description": "Deploys."},
			Files:  []artifacts.ManifestEntry{{Path: "SKILL.md", SHA256: strings.Repeat("ab", 32), Size: int64(len(skillsOnlyMD))}},
		},
	}
}

func (skillsOnly) SearchArtifacts(context.Context, artifacts.SearchQuery) (artifacts.SearchResult, error) {
	return artifacts.SearchResult{}, nil
}

func (s skillsOnly) ServedSkill(_ context.Context, _ artifacts.Principal, slug string) (*artifacts.ArtifactView, error) {
	if slug != "deploy" {
		return nil, nil
	}
	return s.view(), nil
}

func (skillsOnly) ListFolders(context.Context, artifacts.Principal, string) ([]artifacts.FolderListing, error) {
	return nil, nil
}

func (s skillsOnly) GetFile(_ context.Context, _ artifacts.Principal, _ artifacts.Kind, _ string, _ int, _ string) ([]byte, artifacts.ManifestEntry, error) {
	return []byte(skillsOnlyMD), s.view().Current.Files[0], nil
}

func (skillsOnly) SkillSetFor(context.Context, artifacts.Principal) ([]artifacts.SkillSetEntry, error) {
	return nil, nil
}

type skillsPrincipalKey struct{}

// skillsMCP is /mcp with the artifacts extension over skillsOnly, behind a bearer guard that lets
// every request in as alice.
func skillsMCP(t *testing.T) http.Handler {
	t.Helper()
	bearer := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := identity.Principal{UserID: "alice", Name: "alice", Role: identity.RoleMember, Groups: []string{}, Via: identity.ViaToken}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), skillsPrincipalKey{}, p)))
		})
	}
	principal := func(r *http.Request) (identity.Principal, bool) {
		p, ok := r.Context().Value(skillsPrincipalKey{}).(identity.Principal)
		return p, ok
	}
	return gwhttp.MCPHandler(
		gwhttp.Guards{Bearer: httpx.Middleware(bearer), Principal: principal},
		gwhttp.Deps{Extensions: []gwhttp.MCPExtension{arthttp.NewMCP(skillsOnly{}, discardLogger())}},
		gwhttp.Options{PublicURL: "http://localhost", Version: "3.0.0", Logger: discardLogger()},
	)
}

// rpcAnswer is one JSON-RPC answer of /mcp and its HTTP status.
type rpcAnswer struct {
	status int
	Result map[string]json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func postMCP(t *testing.T, h http.Handler, method string, params map[string]any, modern bool, headers ...string) rpcAnswer {
	t.Helper()
	if modern {
		params["_meta"] = map[string]any{
			"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
			"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "x", "version": "1"},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		}
		headers = append([]string{"MCP-Protocol-Version: 2026-07-28", "Mcp-Method: " + method}, headers...)
	}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req := httptest.NewRequest(http.MethodPost, "http://localhost/mcp", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for _, hdr := range headers {
		k, v, _ := strings.Cut(hdr, ": ")
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	raw := rec.Body.String()
	if strings.HasPrefix(rec.Header().Get("Content-Type"), "text/event-stream") {
		for _, line := range strings.Split(raw, "\n") {
			if data, ok := strings.CutPrefix(line, "data:"); ok && strings.TrimSpace(data) != "" {
				raw = strings.TrimSpace(data)
			}
		}
	}
	a := rpcAnswer{status: rec.Code}
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		t.Fatalf("%s: %d %q", method, rec.Code, rec.Body.String())
	}
	return a
}

// End to end through the gateway: the skills extension's methods, the capabilities it declares and
// the 2026-07-28 rule that the Mcp-Name header of resources/read names params.uri.
func TestTheSkillsExtensionIsServedOnMCP(t *testing.T) {
	h := skillsMCP(t)
	const uri = "skill://general/deploy/SKILL.md"

	init := postMCP(t, h, "initialize", map[string]any{
		"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "x", "version": "1"},
	}, false)
	if caps := string(init.Result["capabilities"]); !strings.Contains(caps, `"resources":{"listChanged":false}`) || !strings.Contains(caps, `"extensions":{"io.modelcontextprotocol/skills":{}}`) {
		t.Fatalf("capabilities %s", caps)
	}

	read := map[string]any{"uri": uri}
	ok := postMCP(t, h, "resources/read", read, true, "Mcp-Name: "+uri)
	if ok.status != http.StatusOK || ok.Error != nil || !strings.Contains(string(ok.Result["contents"]), `"text":"# deploy\n"`) || string(ok.Result["resultType"]) != `"complete"` {
		t.Fatalf("resources/read %+v", ok)
	}
	// MCP 2026-07-28: a complete resources/read result carries the cache hints.
	if string(ok.Result["ttlMs"]) != `0` || string(ok.Result["cacheScope"]) != `"private"` {
		t.Fatalf("resources/read cache hints %+v", ok)
	}
	for _, c := range []struct {
		name string
		hdr  []string
	}{
		{"another uri", []string{"Mcp-Name: skill://general/other/SKILL.md"}},
		{"no Mcp-Name", nil},
	} {
		got := postMCP(t, h, "resources/read", map[string]any{"uri": uri}, true, c.hdr...)
		if got.status != http.StatusBadRequest || got.Error == nil || got.Error.Code != -32020 {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
	const hidden = "skill://general/hidden/SKILL.md"
	missing := postMCP(t, h, "resources/read", map[string]any{"uri": hidden}, true, "Mcp-Name: "+hidden)
	if missing.Error == nil || missing.Error.Code != -32602 || missing.Error.Message != "Resource not found" {
		t.Fatalf("hidden resource %+v", missing)
	}
	// Classic clients send no Mcp-Name.
	if got := postMCP(t, h, "resources/read", map[string]any{"uri": uri}, false); got.Error != nil || !strings.Contains(string(got.Result["contents"]), uri) || got.Result["ttlMs"] != nil {
		t.Fatalf("classic resources/read %+v", got)
	}

	list := postMCP(t, h, "skills/list", map[string]any{}, true)
	if list.Error != nil || string(list.Result["skills"]) != `[]` || string(list.Result["ttlMs"]) != `0` || string(list.Result["cacheScope"]) != `"private"` {
		t.Fatalf("skills/list %+v", list)
	}
	get := postMCP(t, h, "skills/get", map[string]any{"uri": uri}, false)
	if get.Error != nil || !strings.Contains(string(get.Result["skill"]), `"digest":"sha256:`+strings.Repeat("ab", 32)+`"`) {
		t.Fatalf("skills/get %+v", get)
	}
	unknown := postMCP(t, h, "skills/get", map[string]any{"uri": hidden}, true)
	if unknown.Error == nil || unknown.Error.Code != -32602 || unknown.Error.Message != "Unknown skill" {
		t.Fatalf("unknown skill %+v", unknown)
	}
}
