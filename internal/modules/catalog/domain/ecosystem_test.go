package domain_test

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

func TestEcosystemAllows(t *testing.T) {
	scope := domain.EcosystemScope{Sections: []string{"git"}}
	const none, shared = domain.AuthNone, domain.AuthSharedSecret
	cases := []struct {
		name   string
		slug   string
		open   bool
		status domain.ServerStatus
		auth   domain.AuthKind
		scope  domain.EcosystemScope
		want   bool
	}{
		{"in scope and open", "git", true, domain.StatusActive, none, scope, true},
		{"the server's own secret", "git", true, domain.StatusActive, shared, scope, true},
		{"closed to the ecosystem", "git", false, domain.StatusActive, none, scope, false},
		{"disabled", "git", true, domain.StatusDisabled, none, scope, false},
		{"not in scope", "jira", true, domain.StatusActive, none, scope, false},
		{"empty scope", "git", true, domain.StatusActive, none, domain.EcosystemScope{Sections: []string{}}, false},
		{"nil scope", "git", true, domain.StatusActive, none, domain.EcosystemScope{}, false},
		// An older replica can switch an open server to personal credentials and keep the flag.
		{"personal token", "git", true, domain.StatusActive, domain.AuthPATUser, scope, false},
		{"personal OAuth", "git", true, domain.StatusActive, domain.AuthOAuthUser, scope, false},
	}
	for _, c := range cases {
		if got := domain.EcosystemAllows(c.slug, c.open, c.status, c.auth, c.scope); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// serverWith is an active server with that slug, access and ecosystem flag.
func serverWith(t *testing.T, slug string, access domain.Access, open bool) *domain.Server {
	t.Helper()
	return make1(t, func(p *domain.NewServerParams) { p.Slug, p.Access, p.OpenToEcosystem = slug, access, open })
}

func agentOf(sections []string, groups ...string) domain.Actor {
	return domain.Actor{Role: domain.RoleMember, Groups: groups, Ecosystem: &domain.EcosystemScope{Sections: sections}}
}

func TestAgentIgnoresServerAccess(t *testing.T) {
	agent := agentOf([]string{"git"}, "ops")
	everyone := domain.Access{Kind: domain.AccessAll}
	nobody := domain.Access{Kind: domain.AccessGroups, Groups: []string{"nobody"}}
	openToAll := serverWith(t, "git", everyone, false)
	if openToAll.CanBeUsedBy(agent) {
		t.Fatal("open to all opened a server to an agent")
	}
	if !serverWith(t, "git", nobody, true).CanBeUsedBy(agent) {
		t.Fatal("scope and the flag must be enough")
	}
	if serverWith(t, "git", domain.Access{Kind: domain.AccessGroups, Groups: []string{"ops"}}, false).CanBeUsedBy(agent) {
		t.Fatal("the server's access opened a closed server to an agent")
	}
	asAdmin := agent
	asAdmin.Role = domain.RoleAdmin
	if openToAll.CanBeUsedBy(asAdmin) || domain.IsAdmin(asAdmin) {
		t.Fatal("the admin rule applied to an agent")
	}
	for _, sections := range [][]string{{}, nil} {
		if serverWith(t, "git", everyone, true).CanBeUsedBy(agentOf(sections)) {
			t.Fatalf("sections %#v opened a server", sections)
		}
	}
	// CanUse knows neither the slug nor the flag, so it never lets an agent through.
	if domain.CanUse(everyone, domain.StatusActive, agent) {
		t.Fatal("CanUse let an agent through")
	}
	if !openToAll.CanBeUsedBy(domain.Actor{Role: domain.RoleMember}) {
		t.Fatal("people lost a server open to all")
	}
}

// A row an older replica left: personal credentials with the flag still on.
func TestAgentNeverUsesAServerWithPersonalCredentials(t *testing.T) {
	for _, kind := range []domain.AuthKind{domain.AuthPATUser, domain.AuthOAuthUser} {
		s := domain.RehydrateServer(domain.ServerState{
			Slug: "git", Auth: domain.AuthMode{Kind: kind}, Access: domain.Access{Kind: domain.AccessAll},
			Status: domain.StatusActive, OpenToEcosystem: true,
		})
		if s.CanBeUsedBy(agentOf([]string{"git"})) {
			t.Fatalf("%s: an agent got a server with personal credentials", kind)
		}
		if !s.CanBeUsedBy(member()) {
			t.Fatalf("%s: a person lost the server", kind)
		}
	}
}

// onBehalfOf is an agent acting for a person with those groups and that id.
func onBehalfOf(sections []string, userID string, groups ...string) domain.Actor {
	a := agentOf(sections, groups...)
	a.UserID, a.Ecosystem.OnBehalf = userID, true
	return a
}

func TestOnBehalfNeedsBothRules(t *testing.T) {
	for _, open := range []bool{true, false} {
		for _, inScope := range []bool{true, false} {
			for _, access := range []bool{true, false} {
				sections, group := []string{"jira"}, "ops"
				if inScope {
					sections = []string{"git"}
				}
				if access {
					group = "eng"
				}
				s := serverWith(t, "git", domain.Access{Kind: domain.AccessGroups, Groups: []string{"eng"}}, open)
				if got, want := s.CanBeUsedBy(onBehalfOf(sections, alice, group)), open && inScope && access; got != want {
					t.Errorf("open %v, in scope %v, access %v: got %v", open, inScope, access, got)
				}
			}
		}
	}
	named := serverWith(t, "git", usersAccess([]string{"nobody"}, alice), true)
	if !named.CanBeUsedBy(onBehalfOf([]string{"git"}, alice)) || named.CanBeUsedBy(onBehalfOf([]string{"git"}, bob)) {
		t.Fatal("a grant by name must follow the person")
	}
}

func TestOnBehalfAccessAllIsEnoughForThePerson(t *testing.T) {
	s := serverWith(t, "git", domain.Access{Kind: domain.AccessAll}, true)
	if !s.CanBeUsedBy(onBehalfOf([]string{"git"}, alice)) {
		t.Fatal("a server open to all, open to the ecosystem and in scope was refused")
	}
}

// The person's admin right never passes to the agent, even if the actor carried the role.
func TestOnBehalfAdminIsJudgedAsMember(t *testing.T) {
	a := onBehalfOf([]string{"git"}, alice, "eng")
	a.Role = domain.RoleAdmin
	s := serverWith(t, "git", domain.Access{Kind: domain.AccessGroups, Groups: []string{"ops"}}, true)
	if s.CanBeUsedBy(a) || domain.IsAdmin(a) {
		t.Fatal("the admin rule applied to an agent acting for an admin")
	}
}

func TestOnBehalfPersonalServerStaysClosed(t *testing.T) {
	s := domain.RehydrateServer(domain.ServerState{
		Slug: "git", Auth: domain.AuthMode{Kind: domain.AuthOAuthUser}, Access: domain.Access{Kind: domain.AccessAll},
		Status: domain.StatusActive, OpenToEcosystem: true,
	})
	if s.CanBeUsedBy(onBehalfOf([]string{"git"}, alice)) {
		t.Fatal("an agent got a server with personal credentials")
	}
}

func TestOnBehalfToolRuleUsesThePerson(t *testing.T) {
	rule := &domain.Access{Kind: domain.AccessGroups, Groups: []string{"eng"}}
	if !domain.ToolRuleAllows(rule, onBehalfOf([]string{"git"}, alice, "eng")) {
		t.Fatal("the person's group was refused")
	}
	admin := onBehalfOf([]string{"git"}, alice, "ops")
	admin.Role = domain.RoleAdmin
	if domain.ToolRuleAllows(rule, admin) {
		t.Fatal("a person outside the rule passed it")
	}
}
