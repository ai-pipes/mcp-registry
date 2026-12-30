//go:build integration

package infra

import (
	"context"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

const agentUUID = "0198f0a2-7b1c-7c3e-9a10-2f4b5c6d7e8f"

func a2aParams(p *domain.NewServerParams) {
	p.Kind, p.AgentID, p.URL, p.Auth = domain.KindA2A, agentUUID, "", domain.AuthMode{Kind: domain.AuthNone}
}

func apply(t *testing.T, s *domain.Server, url, protocol string) {
	t.Helper()
	mustOK(t, s.ApplyAgentCard(url, protocol, "https://agent.example.com/card.json", kernel.AgentHosts{}, t1))
}

func TestServersStoreKindAndAgent(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	create(t, r, newServer(t, "ext", a2aParams))
	create(t, r, newServer(t, "gitea"))

	s := load(t, r, "ext")
	if s.Kind() != domain.KindA2A || s.AgentID() != agentUUID || s.URL() != "" || s.NeedsReview() || s.ProtocolVersion() != nil {
		t.Fatalf("%s %q %q", s.Kind(), s.AgentID(), s.URL())
	}
	if m := load(t, r, "gitea"); m.Kind() != domain.KindMCP || m.AgentID() != "" {
		t.Fatalf("%s %q", m.Kind(), m.AgentID())
	}
	// The address of the card: url and protocol_version go with the edit.
	apply(t, s, "https://agent.example.com/a2a", "1.0")
	mustOK(t, save(t, r, s))
	s = load(t, r, "ext")
	if s.URL() != "https://agent.example.com/a2a" || s.ProtocolVersion() == nil || *s.ProtocolVersion() != "1.0" {
		t.Fatalf("%q %v", s.URL(), s.ProtocolVersion())
	}
	// A held one: stored beside the address in effect.
	apply(t, s, "https://elsewhere.example.org/a2a", "0.3")
	mustOK(t, save(t, r, s))
	// A sync state without a protocol keeps the one of the address.
	mustOK(t, r.Servers.SaveSyncState(ctx, "ext", domain.SyncSuccess(nil, t1, ""), nil))
	s = load(t, r, "ext")
	if s.ReviewURL() != "https://elsewhere.example.org/a2a" || s.ReviewProtocol() != "0.3" || s.URL() != "https://agent.example.com/a2a" || *s.ProtocolVersion() != "1.0" {
		t.Fatalf("%q %q %q", s.ReviewURL(), s.ReviewProtocol(), s.URL())
	}
	list, err := r.Servers.List(ctx)
	mustOK(t, err)
	if len(list) != 2 || list[0].Server.ReviewURL() == "" || list[0].Server.Kind() != domain.KindA2A {
		t.Fatalf("%+v", list)
	}
	mustOK(t, s.ApproveAgentURL("https://elsewhere.example.org/a2a", t2))
	mustOK(t, save(t, r, s))
	s = load(t, r, "ext")
	if s.URL() != "https://elsewhere.example.org/a2a" || s.NeedsReview() || s.ReviewProtocol() != "" || *s.ProtocolVersion() != "0.3" {
		t.Fatalf("%q %q %v", s.URL(), s.ReviewURL(), s.ProtocolVersion())
	}
	var nulls bool
	mustOK(t, pool.QueryRow(ctx, `select review_url is null and review_protocol is null from catalog.servers where slug = 'ext'`).Scan(&nulls))
	if !nulls {
		t.Fatal("nothing waits: the columns are null")
	}
}

// Every way a tool of an a2a server changes tells the bridge, in the transaction of the change.
func TestToolChangesOfAnA2AServerTellTheBridge(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	create(t, r, newServer(t, "ext", a2aParams))
	create(t, r, newServer(t, "gitea"))
	clearOutbox(t, pool)

	want := func(name string, types ...string) {
		t.Helper()
		if got := outboxTypes(t, pool); !slices.Equal(got, types) {
			t.Fatalf("%s: %v, want %v", name, got, types)
		}
		clearOutbox(t, pool)
	}
	for _, server := range []string{"ext", "gitea"} {
		extra := []string{}
		if server == "ext" {
			extra = []string{domain.EventBridgeNeedsChanged}
		}
		_, err := r.Tools.ApplySnapshot(ctx, server, []domain.ToolSnapshot{snap("a"), snap("b")}, t0)
		mustOK(t, err)
		want(server+" sync", append([]string{domain.EventToolsChanged}, extra...)...)
		_, err = r.Tools.ApplySnapshot(ctx, server, []domain.ToolSnapshot{snap("a"), snap("b")}, t1)
		mustOK(t, err)
		want(server + " nothing changed")

		tool := mustTool(t, r, server, "a")
		_, err = tool.SetHidden(true, t1)
		mustOK(t, err)
		mustOK(t, r.Tools.Save(ctx, tool, kernel.Effects{Events: tool.PullEvents()}))
		want(server+" hide one", append([]string{domain.EventToolsChanged}, extra...)...)

		mustOK(t, r.Tools.EditTools(ctx, server, []string{"b"}, func(tools []*domain.Tool) ([]*domain.Tool, kernel.Effects, error) {
			_, err := tools[0].SetHidden(true, t1)
			return tools, kernel.Effects{Events: []kernel.Event{domain.ToolsChangedEvent(server, []string{server + ".b"})}}, err
		}))
		want(server+" hide several", append([]string{domain.EventToolsChanged}, extra...)...)
	}
}
