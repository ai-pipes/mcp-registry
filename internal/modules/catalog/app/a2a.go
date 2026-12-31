package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

// PublishBridgeNeeds replaces what the bridge card requires with the a2a servers, by slug: for each
// its agent and the skills behind its visible tools. A disabled server stays, so that enabling it
// again needs no new approval in the agents registry; a server without a visible tool needs
// nothing. Without a publisher it does nothing.
func PublishBridgeNeeds(ctx context.Context, deps Deps) error {
	if deps.Bridge == nil {
		return nil
	}
	listing, err := deps.Servers.List(ctx)
	if err != nil {
		return err
	}
	needs := []BridgeNeed{}
	for _, l := range listing {
		s := l.Server
		if s.Kind() != domain.KindA2A {
			continue
		}
		tools, err := deps.Tools.ListByServer(ctx, s.Slug())
		if err != nil {
			return err
		}
		need := BridgeNeed{Server: s.Slug(), ServerName: s.Name(), AgentID: s.AgentID()}
		for _, t := range tools {
			if t.Visible() {
				need.Skills = append(need.Skills, t.Name())
			}
		}
		if len(need.Skills) > 0 {
			needs = append(needs, need)
		}
	}
	return deps.Bridge.PublishBridgeNeeds(ctx, needs)
}

// A2ATarget is what a person may let the bridge do on one a2a server: the agent and the skills.
type A2ATarget struct {
	Server, ServerName, AgentID string
	Skills                      []string
}

// A2ATargetFor is the target of the person on the server; false when the server is no a2a server,
// is not theirs to use, or has no skill they may use.
func A2ATargetFor(ctx context.Context, deps Deps, p Principal, slug string) (A2ATarget, bool, error) {
	server, err := deps.Servers.FindBySlug(ctx, slug)
	if err != nil || server == nil || server.Kind() != domain.KindA2A || !server.CanBeUsedBy(actorOf(p)) {
		return A2ATarget{}, false, err
	}
	tools, err := deps.Tools.ListByServer(ctx, slug)
	if err != nil {
		return A2ATarget{}, false, err
	}
	target := A2ATarget{Server: server.Slug(), ServerName: server.Name(), AgentID: server.AgentID()}
	for _, t := range tools {
		if server.CanUseTool(t, actorOf(p)) {
			target.Skills = append(target.Skills, t.Name())
		}
	}
	if len(target.Skills) == 0 {
		return A2ATarget{}, false, nil
	}
	return target, true, nil
}

// ApproveAgentAddressCommand approves the address of an agent's card that waits for review: URL is
// the one the administrator saw.
type ApproveAgentAddressCommand struct {
	Principal Principal
	Slug      string
	URL       string
}

// ApproveAgentAddress is for admins only. The address takes effect (saved at the read version with
// the audit record server.agent_address_approve), then the server is synchronised, so that the view
// returned has the card's tools; a failure of that is recorded on the server, as after a creation.
func ApproveAgentAddress(ctx context.Context, deps Deps, cmd ApproveAgentAddressCommand) (ServerView, error) {
	if err := requireAdmin(cmd.Principal); err != nil {
		return ServerView{}, err
	}
	server, err := load(ctx, deps, cmd.Slug)
	if err != nil {
		return ServerView{}, err
	}
	if err := server.ApproveAgentURL(cmd.URL, deps.Clock.Now()); err != nil {
		return ServerView{}, err
	}
	audit := []kernel.AuditEntry{auditOf(cmd.Principal, "server.agent_address_approve", server.Slug(), map[string]any{"url": cmd.URL})}
	if err := deps.Servers.Save(ctx, server, kernel.Effects{Events: server.PullEvents(), Audit: audit}); err != nil {
		return ServerView{}, err
	}
	// The approval stands whatever the synchronisation answers: the view carries its error.
	_, _ = SyncServerRecordingFailure(ctx, deps, SyncCommand{Principal: &cmd.Principal, Slug: server.Slug()})
	return GetServer(context.WithoutCancel(ctx), deps, cmd.Principal, server.Slug())
}
