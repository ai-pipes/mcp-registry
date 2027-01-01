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
		NewTools: s.NewTools(), Status: s.Status(), LastSyncAt: s.LastSyncAt(), LastSyncError: s.LastSyncError(), ProtocolVersion: s.ProtocolVersion(), ToolCount: toolCount, Version: int(s.Version()),
	}
}

func toMemberServerView(j judgedServer) MemberServerView {
	s := j.Server
	return MemberServerView{
		Slug: s.Slug(), Name: s.Name(), Description: s.Description(),
		ToolCount: j.open(), AuthKind: s.Auth().Kind, DeniedRefs: j.denied,
	}
}

func toPersonServerView(j judgedServer, actor domain.Actor) PersonServerView {
	s := j.Server
	v := PersonServerView{
		Slug: s.Slug(), Name: s.Name(), Status: s.Status(), Access: s.Access(),
		Allowed: s.CanBeUsedBy(actor), Reasons: s.AccessReasons(actor), ToolCount: j.ToolCount,
	}
	if v.Allowed {
		v.Tools = j.open()
	}
	return v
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
	target := ServerCallTarget{Slug: s.Slug(), Name: s.Name(), URL: s.URL(), Auth: s.Auth(), TimeoutMs: s.TimeoutMs(), DailyLimit: s.DailyLimit()}
	if p := s.ProtocolVersion(); p != nil {
		target.Protocol = *p
	}
	return target
}
