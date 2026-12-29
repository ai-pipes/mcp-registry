package domain_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestIsEcosystemGroup(t *testing.T) {
	for name, want := range map[string]bool{"ar:ops": true, " AR:ops": true, "ar:": true, "arops": false, "local:ops": false, "ops": false} {
		if got := domain.IsEcosystemGroup(name); got != want {
			t.Errorf("IsEcosystemGroup(%q) = %v, want %v", name, got, want)
		}
	}
	if domain.EcosystemGroupPrefix != "ar:" {
		t.Fatalf("prefix %q", domain.EcosystemGroupPrefix)
	}
}

func TestIsReservedGroupCoversEcosystemAndLocal(t *testing.T) {
	for name, want := range map[string]bool{"ar:ops": true, "local:ops": true, " LOCAL:x": true, "ops": false} {
		if got := domain.IsReservedGroup(name); got != want {
			t.Errorf("IsReservedGroup(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestEcosystemNamesNeverComeFromOutside(t *testing.T) {
	// OIDC claim and a service account's stored groups (written before the rule)
	if got := domain.EffectiveGroups([]string{"ops", "ar:ops", "AR:x"}, nil); !slices.Equal(got, []string{"ops"}) {
		t.Fatalf("EffectiveGroups = %v", got)
	}
	if got := domain.ClaimGroups(domain.OIDCClaims{Groups: []string{"ar:ops", "dev"}}).Groups; !slices.Equal(got, []string{"dev"}) {
		t.Fatalf("ClaimGroups = %v", got)
	}
	if got, _ := domain.ServiceGroups([]string{"ar:ops", "ci"}); !slices.Equal(got, []string{"ci"}) {
		t.Fatalf("ServiceGroups = %v", got)
	}
}

// A stored ar: group of the directory must not fail the change it travels with.
func TestDirectoryDropsEcosystemGroups(t *testing.T) {
	got, err := domain.DirectoryGroupNames([]string{"ar:ops", "dev", " AR:x", "ci"})
	if err != nil || !slices.Equal(got, []string{"dev", "ci"}) {
		t.Fatalf("%v %v", got, err)
	}
}

func TestCallTokenSections(t *testing.T) {
	got := domain.CallTokenSections("mcp:jira  mcp:git other:git mcp: mcp:git call mcp:Git", "mcp")
	if want := []string{"git", "jira"}; !slices.Equal(got, want) {
		t.Fatalf("CallTokenSections = %v, want %v", got, want)
	}
	if got := domain.CallTokenSections("", "mcp"); got == nil || len(got) != 0 {
		t.Fatalf("empty scope: %#v", got)
	}
}

func TestCallTokenSectionsShape(t *testing.T) {
	longest := "a" + strings.Repeat("-", 62)
	got := domain.CallTokenSections("mcp:0._- mcp:"+longest+" mcp:"+longest+"b mcp:-a mcp:.a mcp:_a mcp:a:b mcp:a/b mcp:é mcpx:c", "mcp")
	if want := []string{"0._-", longest}; !slices.Equal(got, want) {
		t.Fatalf("CallTokenSections = %v, want %v", got, want)
	}
}

func TestCallTokenEcosystemGroups(t *testing.T) {
	got := domain.CallTokenEcosystemGroups([]string{"ops", "", "dev", "ops", "a\x00b", strings.Repeat("x", 198)})
	if want := []string{"ar:dev", "ar:ops"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	many := make([]string, 150)
	for i := range many {
		many[i] = fmt.Sprintf("g%03d", i)
	}
	if got := domain.CallTokenEcosystemGroups(many); len(got) != domain.CallTokenGroupsMax || got[0] != "ar:g000" {
		t.Fatalf("cap: %d %v", len(got), got[:1])
	}
}

func TestCallTokenEcosystemGroupsTrimsAndBounds(t *testing.T) {
	longest := strings.Repeat("x", 197)
	got := domain.CallTokenEcosystemGroups([]string{" ops ", "ops", "  ", longest})
	if want := []string{"ar:ops", "ar:" + longest}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := domain.CallTokenEcosystemGroups(nil); got == nil || len(got) != 0 {
		t.Fatalf("no groups: %#v", got)
	}
}

func TestPlanManagedAgent(t *testing.T) {
	svc := domain.User{Kind: domain.KindService, EcosystemManaged: true, EcosystemGroups: []string{"ar:ops"}}
	cases := []struct {
		name     string
		existing *domain.User
		groups   []string
		want     domain.ManagedAgentStep
	}{
		{"new agent", nil, []string{"ar:ops"}, domain.AgentCreate},
		{"same groups", &svc, []string{"ar:ops"}, domain.AgentUse},
		{"groups changed", &svc, []string{}, domain.AgentRegroup},
		{"manual account", &domain.User{Kind: domain.KindService, Groups: []string{"ct-ops"}}, []string{}, domain.AgentAdopt},
		{"disabled", &domain.User{Kind: domain.KindService, Disabled: true, EcosystemManaged: true}, nil, domain.AgentRefuse},
		{"a person holds the sub", &domain.User{Kind: domain.KindPerson}, nil, domain.AgentRefuse},
	}
	for _, c := range cases {
		if got := domain.PlanManagedAgent(c.existing, c.groups); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestManagedAgentNameGivesTheCallTokenSub(t *testing.T) {
	const id = "0b6f2c1e-8d3a-4f7b-9c2d-1a2b3c4d5e6f"
	sub, err := domain.ServiceSub(domain.ManagedAgentName(id))
	if err != nil || sub != domain.CallTokenSubPrefix+id {
		t.Fatalf("sub = %q, %v", sub, err)
	}
}

func TestCallTokenPrincipalAddsEcosystemGroupsAndSections(t *testing.T) {
	u := domain.User{ID: "u1", Kind: domain.KindService, Role: domain.RoleMember, Groups: []string{"ct-ops"}, LocalGroups: []string{"local:x"}}
	p := domain.CallTokenPrincipal(u, []string{"ar:ops"}, []string{"git"}, "jti-1")
	want := domain.Principal{
		UserID: "u1", Role: domain.RoleMember, Groups: []string{"ct-ops", "local:x", "ar:ops"},
		Via: domain.ViaCallToken, TokenID: "jti-1", Sections: []string{"git"},
	}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("principal = %+v, want %+v", p, want)
	}
	if other := domain.PrincipalOf(u, domain.ViaToken, "t"); other.Sections != nil {
		t.Fatalf("Sections = %v for a principal that is not of a call token", other.Sections)
	}
}

func TestCallTokenPrincipalIsNeverAdmin(t *testing.T) {
	u := domain.User{ID: "u1", Kind: domain.KindService, Role: domain.RoleAdmin}
	p := domain.CallTokenPrincipal(u, nil, []string{}, "jti-1")
	if p.Role != domain.RoleMember || domain.IsAdmin(p) {
		t.Fatalf("Role = %q, want %q", p.Role, domain.RoleMember)
	}
}

func TestOnBehalfPrincipal(t *testing.T) {
	person := domain.PrincipalOf(domain.User{ID: "u1", Name: "Jane", Role: domain.RoleAdmin, Groups: []string{"eng"}},
		domain.ViaCallToken, "jkt")
	ob := domain.OnBehalf{AgentAccountID: "a1", AgentID: "agent", Delegation: "d1", Chain: []string{"inner"}}

	got := domain.OnBehalfPrincipal(person, []string{"dev"}, "jkt-2", ob, "txn-1")

	want := person
	want.Role, want.TokenID, want.Sections, want.OnBehalf, want.Txn = domain.RoleMember, "jkt-2", []string{"dev"}, &ob, "txn-1"
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestJudgeEcosystemAgentsWorstWins(t *testing.T) {
	iat := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	linked := domain.LinkView{State: domain.LinkLinked}
	accept := &domain.EcosystemAgent{State: domain.AgentActive}
	renew := &domain.EcosystemAgent{State: domain.AgentActive, NotBefore: iat.Add(time.Second)}
	refuse := &domain.EcosystemAgent{State: domain.AgentState("suspended")}
	cases := []struct {
		name   string
		link   domain.LinkView
		agents []*domain.EcosystemAgent
		want   domain.TokenVerdict
	}{
		{"unnamed by the feed", linked, []*domain.EcosystemAgent{nil, nil}, domain.VerdictAccept},
		{"accept and renew", linked, []*domain.EcosystemAgent{accept, renew}, domain.VerdictRenew},
		{"renew then accept", linked, []*domain.EcosystemAgent{renew, accept}, domain.VerdictRenew},
		{"accept and refuse", linked, []*domain.EcosystemAgent{accept, refuse}, domain.VerdictRefuse},
		{"refuse then renew", linked, []*domain.EcosystemAgent{refuse, renew}, domain.VerdictRefuse},
		{"no agents", linked, nil, domain.VerdictRefuse},
		{"link not linked", domain.LinkView{}, []*domain.EcosystemAgent{accept}, domain.VerdictRefuse},
	}
	for _, tc := range cases {
		if got := domain.JudgeEcosystemAgents(iat, tc.link, tc.agents); got != tc.want {
			t.Errorf("%s: verdict = %v, want %v", tc.name, got, tc.want)
		}
	}
}
