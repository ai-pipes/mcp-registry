package domain

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// EcosystemGroupPrefix starts the name of a group of the agents registry: such a group comes only
// from a call token. The prefix is reserved like LocalGroupPrefix, so such a name from anywhere else
// (the provider's claim, the directory, a service account's stored groups) gives no access.
const EcosystemGroupPrefix = "ar:"

// CallTokenGroupsMax is the most groups taken from one call token.
const CallTokenGroupsMax = 100

var sectionSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// IsEcosystemGroup reports whether name uses the reserved prefix, as IsLocalGroup judges its own.
func IsEcosystemGroup(name string) bool {
	return strings.HasPrefix(strings.ToLower(kernel.JSTrim(name)), EcosystemGroupPrefix)
}

// IsReservedGroup reports whether name uses a prefix nothing from outside may claim.
func IsReservedGroup(name string) bool { return IsLocalGroup(name) || IsEcosystemGroup(name) }

// CallTokenSections returns the sections a call token's scope names for the resource resourceName:
// the slugs of the space-separated "<resourceName>:<slug>" entries, sorted, each once; other
// entries are ignored. Never nil.
func CallTokenSections(scope, resourceName string) []string {
	out := []string{}
	for entry := range strings.SplitSeq(scope, " ") {
		if slug, ok := strings.CutPrefix(entry, resourceName+":"); ok && sectionSlug.MatchString(slug) {
			out = append(out, slug)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// CallTokenEcosystemGroups returns the groups of a call token's groups claim as "ar:<name>":
// trimmed, sorted, each once, at most CallTokenGroupsMax. An empty name, one with a NUL (Postgres
// text cannot hold it) and one too long for a stored group are dropped. Never nil.
func CallTokenEcosystemGroups(groups []string) []string {
	out := []string{}
	for _, g := range groups {
		g = kernel.JSTrim(g)
		if g == "" || strings.ContainsRune(g, 0) || len(EcosystemGroupPrefix)+len(g) > ServiceGroupMaxChars {
			continue
		}
		out = append(out, EcosystemGroupPrefix+g)
	}
	slices.Sort(out)
	out = slices.Compact(out)
	return out[:min(len(out), CallTokenGroupsMax)]
}

// ManagedAgentStep is what a valid call token does with the service account of its agent.
type ManagedAgentStep string

// The steps of PlanManagedAgent.
const (
	AgentUse     ManagedAgentStep = "use"
	AgentCreate  ManagedAgentStep = "create"
	AgentAdopt   ManagedAgentStep = "adopt"
	AgentRegroup ManagedAgentStep = "regroup"
	AgentRefuse  ManagedAgentStep = "refuse"
)

// PlanManagedAgent decides the step for the account that holds the agent's sub (nil: none) and the
// token's groups (CallTokenEcosystemGroups). A disabled account and a person are refused: the
// local disable wins over anything the agents registry says. An account made by hand is adopted.
func PlanManagedAgent(existing *User, groups []string) ManagedAgentStep {
	switch {
	case existing == nil:
		return AgentCreate
	case !IsServiceAccount(existing) || existing.Disabled:
		return AgentRefuse
	case !existing.EcosystemManaged:
		return AgentAdopt
	case !slices.Equal(existing.EcosystemGroups, groups):
		return AgentRegroup
	}
	return AgentUse
}

// ManagedAgentName is the name of an agent's service account; its ServiceSub is
// CallTokenSubPrefix and the agent's id.
func ManagedAgentName(agentID string) string { return "agent-" + agentID }

// CallTokenPrincipal is the principal of an agent's account u under its call token: the account's
// own groups and local groups, then the token's groups (already "ar:..." and sorted), and the
// sections the token names. The stored EcosystemGroups give no access. An agent is always a member,
// whatever the account's role, so no admin check anywhere can pass under a call token.
func CallTokenPrincipal(u User, groups, sections []string, tokenID string) Principal {
	p := PrincipalOf(u, ViaCallToken, tokenID)
	p.Role = RoleMember
	p.Groups = append(p.Groups, groups...)
	p.Sections = sections
	return p
}

// OnBehalfPrincipal is the principal of person under a call token an agent presents for them: the
// person's own groups and grants (never the token's), limited to the sections the token names. A
// person is a member here even if an administrator, so an agent never gets their admin reach.
func OnBehalfPrincipal(person Principal, sections []string, tokenID string, ob OnBehalf, txn string) Principal {
	person.Role = RoleMember
	person.Via = ViaCallToken
	person.TokenID = tokenID
	person.Sections = sections
	person.OnBehalf = &ob
	person.Txn = txn
	return person
}

// JudgeEcosystemAgents judges a call token against every agent it names (JudgeEcosystemToken) and
// returns the strongest verdict: refuse over renew over accept. No agent at all is refused.
func JudgeEcosystemAgents(issuedAt time.Time, link LinkView, agents []*EcosystemAgent) TokenVerdict {
	if len(agents) == 0 {
		return VerdictRefuse
	}
	verdict := VerdictAccept
	for _, a := range agents {
		// The verdicts are declared from the weakest to the strongest.
		verdict = max(verdict, JudgeEcosystemToken(issuedAt, link, a))
	}
	return verdict
}
