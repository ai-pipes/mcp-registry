package domain_test

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

// The administrator's rights do not pass to agents: on an a2a server a tool's rule judges an
// administrator as a member too.
func TestA2AToolRuleJudgesAdminAsMember(t *testing.T) {
	rule := &domain.Access{Kind: domain.AccessGroups, Groups: []string{"ops"}}
	tool := func(server string, access *domain.Access, hidden bool) *domain.Tool {
		return domain.RehydrateTool(domain.ToolState{
			ToolSnapshot: domain.ToolSnapshot{Name: "read"}, Server: server, Access: access, Hidden: hidden,
		})
	}
	a2a := newA2A(t)
	mcp := make1(t, func(p *domain.NewServerParams) {
		p.Access = domain.Access{Kind: domain.AccessGroups, Groups: []string{"dev"}}
	})
	admin := domain.Actor{Role: domain.RoleAdmin, Groups: []string{"dev"}}
	both := domain.Actor{Role: domain.RoleMember, Groups: []string{"dev", "ops"}}

	if a2a.CanUseTool(tool("extractor", rule, false), admin) || a2a.AllowsToolRule(rule, admin) {
		t.Error("an admin outside the tool's rule uses a tool of an a2a server")
	}
	if !mcp.CanUseTool(tool("gitea", rule, false), admin) || !mcp.AllowsToolRule(rule, admin) {
		t.Error("an admin of an ordinary server passes every rule, as before")
	}
	if !a2a.CanUseTool(tool("extractor", rule, false), both) || !a2a.CanUseTool(tool("extractor", nil, false), admin) {
		t.Error("the group of the server and of the rule give the tool")
	}
	// Both gates hold, and the tool must be the server's and visible.
	outside := domain.Actor{Role: domain.RoleMember, Groups: []string{"ops"}}
	if a2a.CanUseTool(tool("extractor", rule, false), outside) {
		t.Error("the rule opens a server")
	}
	if a2a.CanUseTool(tool("extractor", nil, true), both) {
		t.Error("a hidden tool")
	}
	if a2a.CanUseTool(tool("gitea", nil, false), both) {
		t.Error("another server's tool")
	}
}
