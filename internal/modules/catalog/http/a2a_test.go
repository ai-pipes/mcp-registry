package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
)

const agentUUID = "0198f0a2-7b1c-7c3e-9a10-2f4b5c6d7e8f"

type cardAt struct{ url string }

func (c *cardAt) AgentCard(context.Context, string) (app.AgentCardDocument, error) {
	card := fmt.Sprintf(`{"name":"X","supportedInterfaces":[{"url":%q,"protocolBinding":"JSONRPC","protocolVersion":"1.0"}],"skills":[{"id":"extract","name":"Extract"}]}`, c.url)
	return app.AgentCardDocument{Card: []byte(card), CardURL: "https://agent.example.com/card.json", AcceptsDelegated: true}, nil
}

// a2aEnv has an agent whose card is at the url the test sets.
func a2aEnv(t *testing.T) (*env, *cardAt) {
	t.Helper()
	e := newEnv(t)
	card := &cardAt{url: "https://agent.example.com/a2a"}
	e.deps.Agents = card
	e.rebuild()
	return e, card
}

func a2aBody() map[string]any {
	return map[string]any{
		"slug": "ext", "name": "Extractor", "description": "An agent", "kind": "a2a", "agentId": agentUUID,
		"access": map[string]any{"kind": "groups", "groups": []string{"dev"}},
	}
}

func view(t *testing.T, r reply, status int) map[string]any {
	t.Helper()
	if r.Status != status {
		t.Fatalf("status %d: %s", r.Status, r.Body)
	}
	out := map[string]any{}
	if err := json.Unmarshal([]byte(r.Body), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// No url and no auth: an a2a server has neither of its own.
func TestCreateServerA2ABody(t *testing.T) {
	e, _ := a2aEnv(t)
	got := view(t, e.admin("POST", "/api/servers", a2aBody()), 201)
	if got["kind"] != "a2a" || got["agentId"] != agentUUID || got["url"] != "https://agent.example.com/a2a" || got["toolCount"] != 1.0 || got["lastSyncError"] != nil {
		t.Fatalf("%v", got)
	}
	// The whole view sent back is an accepted edit.
	view(t, e.admin("PUT", "/api/servers/ext", got), 200)
	for name, mut := range map[string]func(map[string]any){
		"kind":    func(b map[string]any) { b["kind"] = 1 },
		"agentId": func(b map[string]any) { b["agentId"] = true },
		"url":     func(b map[string]any) { b["url"] = "https://typed.example.com/a2a" },
	} {
		body := a2aBody()
		body["slug"] = "other"
		mut(body)
		if r := e.admin("POST", "/api/servers", body); r.Status != 422 && r.Status != 400 || !strings.Contains(r.Body, name+": ") {
			t.Fatalf("%s: %d %s", name, r.Status, r.Body)
		}
	}
}

// A server the web contract cannot read is never stored: no agent, or one that is not a UUID.
func TestCreateServerA2AAgentID(t *testing.T) {
	e, _ := a2aEnv(t)
	for name, id := range map[string]any{"missing": nil, "empty": "", "text": "extractor", "no version": "11111111-1111-1111-1111-111111111111"} {
		body := a2aBody()
		delete(body, "agentId")
		if id != nil {
			body["agentId"] = id
		}
		r := e.admin("POST", "/api/servers", body)
		if r.Status != 422 || !strings.Contains(r.Body, `"invalid_server"`) || !strings.Contains(r.Body, "agent id must be a UUID") {
			t.Fatalf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	// An edit cannot put another agent in the place of the stored one.
	got := view(t, e.admin("POST", "/api/servers", a2aBody()), 201)
	got["agentId"] = "extractor"
	if r := e.admin("PUT", "/api/servers/ext", got); r.Status != 422 || !strings.Contains(r.Body, `"invalid_server"`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

// Only an a2a server shows kind and agentId: the view of an MCP server stays as it was.
func TestServerViewKind(t *testing.T) {
	e, _ := a2aEnv(t)
	e.addServer("gitea", nil)
	view(t, e.admin("POST", "/api/servers", a2aBody()), 201)
	mcp := view(t, e.admin("GET", "/api/servers/gitea", nil), 200)
	for _, key := range []string{"kind", "agentId", "reviewUrl"} {
		if _, ok := mcp[key]; ok {
			t.Fatalf("mcp view has %s", key)
		}
	}
	a2a := view(t, e.admin("GET", "/api/servers/ext", nil), 200)
	if _, ok := a2a["reviewUrl"]; ok || a2a["kind"] != "a2a" {
		t.Fatalf("%v", a2a)
	}
}

func TestApproveAgentAddressRoute(t *testing.T) {
	e, card := a2aEnv(t)
	view(t, e.admin("POST", "/api/servers", a2aBody()), 201)
	card.url = "https://elsewhere.example.org/a2a"
	e.admin("POST", "/api/servers/ext/sync", nil)
	held := view(t, e.admin("GET", "/api/servers/ext", nil), 200)
	if held["reviewUrl"] != card.url || held["url"] != "https://agent.example.com/a2a" {
		t.Fatalf("%v", held)
	}
	const path = "/api/servers/ext/agent-address/approve"
	body := map[string]any{"url": card.url}
	wantReply(t, e.do("", "POST", path, body), 401, unauthenticated)
	wantReply(t, e.do("admin", "POST", path, body, "Authorization", "Bearer sk_abcdef"), 401, bearerRefused)
	wantReply(t, e.do("member", "POST", path, body), 403, adminOnly)
	for _, broken := range []any{map[string]any{}, map[string]any{"url": 1}, "[]"} {
		if r := e.admin("POST", path, broken); r.Status != 422 && r.Status != 400 {
			t.Fatalf("%v: %d %s", broken, r.Status, r.Body)
		}
	}
	if r := e.admin("POST", path, map[string]any{"url": "https://other.example.org/"}); r.Status == 200 {
		t.Fatalf("approved another address: %s", r.Body)
	}
	got := view(t, e.admin("POST", path, body), 200)
	if got["url"] != card.url || got["reviewUrl"] != nil || got["lastSyncError"] != nil {
		t.Fatalf("%v", got)
	}
	if audit := strings.Join(e.audit.actions(), ","); !strings.Contains(audit, "server.agent_address_approve") {
		t.Fatalf("audit %s", audit)
	}
	wantReply(t, e.admin("POST", "/api/servers/a%00b/agent-address/approve", body), 404, errBody("not_found", "server not found"))
}
