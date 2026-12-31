package app

import (
	"slices"

	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

// toServerView is the only mapping from an aggregate to what leaves the module: no secret,
// sealed or not.
func toServerView(s *domain.Server, toolCount int) ServerView {
	return ServerView{
		Slug: s.Slug(), Name: s.Name(), Description: s.Description(), URL: s.URL(), Auth: s.Auth(),
		SecretSet: s.SecretSet(), Access: s.Access(), TimeoutMs: s.TimeoutMs(), DailyLimit: s.DailyLimit(),
		NewTools: s.NewTools(), OpenToEcosystem: s.OpenToEcosystem(), Status: s.Status(), LastSyncAt: s.LastSyncAt(), LastSyncError: s.LastSyncError(), ProtocolVersion: s.ProtocolVersion(), ToolCount: toolCount,
		Kind: s.Kind(), AgentID: s.AgentID(), ReviewURL: s.ReviewURL(),
	}
}

// toMemberServerView: denied are the visible tools of the server closed to the person; the count
// leaves them out (never below 0: the two reads are not one snapshot).
func toMemberServerView(s *domain.Server, toolCount int, denied []string) MemberServerView {
	return MemberServerView{
		Slug: s.Slug(), Name: s.Name(), Description: s.Description(),
		ToolCount: max(0, toolCount-len(denied)), AuthKind: s.Auth().Kind, DeniedRefs: denied,
	}
}

func toToolView(t *domain.Tool) ToolView {
	return ToolView{
		Server: t.Server(), Name: t.Name(), Ref: t.Ref(), Title: t.Title(), Description: t.Description(),
		InputSchema: slices.Clone(t.InputSchema()), OutputSchema: slices.Clone(t.OutputSchema()),
		Annotations: t.Annotations(), Hidden: t.Hidden(), Access: t.Access(),
	}
}

// toServerCallTarget holds the call parameters of a server, without its secret.
func toServerCallTarget(s *domain.Server) ServerCallTarget {
	target := ServerCallTarget{
		Slug: s.Slug(), Name: s.Name(), URL: s.URL(), Auth: s.Auth(), TimeoutMs: s.TimeoutMs(), DailyLimit: s.DailyLimit(),
	}
	if s.Kind() == domain.KindA2A {
		target.Kind, target.AgentID = domain.KindA2A, s.AgentID()
	}
	if p := s.ProtocolVersion(); p != nil {
		target.Protocol = *p
	}
	return target
}
