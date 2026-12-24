package domain

import (
	"slices"
)

// AuditFact is an audit record the domain decides on: its action and meta. The use case adds the
// actor and the target and hands it to the write it goes with.
type AuditFact struct {
	Action string
	Meta   map[string]any
}

// MaxAuditGroupNames is how many group names each group list of an audit record holds (both sides
// of user.groups_changed, the records of ManagedAgentFact); a longer list is cut (in sorted order) and the record says truncated.
const MaxAuditGroupNames = 50

const (
	// TokenLockAuditLimit is how many auth.token_ip_locked records the process writes per
	// TokenLockAuditWindowSec, over all addresses: past it a lock still applies, it is just not
	// recorded (an attacker with many addresses cannot flood the audit log).
	TokenLockAuditLimit = 60
	// TokenLockAuditWindowSec is that window in seconds.
	TokenLockAuditWindowSec = 60
)

// LoginChanges is what an OIDC sign-in changed about a person, as audit facts: before is the person
// as read before the sign-in's write (nil: the sign-in created them), after the stored row. A new
// person is user.create {sub, via: oidc}; otherwise a changed role is user.role_changed {from, to}
// and a changed set of groups (order and repeats do not count) is user.groups_changed {added,
// removed}, each sorted and at most MaxAuditGroupNames long, with truncated: true when either was
// cut. Nothing changed is nil.
func LoginChanges(before *User, after User) []AuditFact {
	if before == nil {
		return []AuditFact{{Action: "user.create", Meta: map[string]any{"sub": after.OIDCSub, "via": "oidc"}}}
	}
	var facts []AuditFact
	if before.Role != after.Role {
		facts = append(facts, AuditFact{Action: "user.role_changed", Meta: map[string]any{"from": string(before.Role), "to": string(after.Role)}})
	}
	// Only the provider's groups: a local: name a row stored before the rule is not one of them.
	added, removed := groupDifference(IDPGroups(before.Groups), IDPGroups(after.Groups))
	if len(added) > 0 || len(removed) > 0 {
		facts = append(facts, AuditFact{Action: "user.groups_changed", Meta: groupChanges(map[string]any{}, added, removed)})
	}
	return facts
}

// ManagedAgentFact is the record of a write a call token made to the account of the agent agentID
// (sub): before are the account's stored ar: groups, after the token's. AgentCreate is
// user.agent_provisioned and AgentAdopt user.agent_adopted, both with the groups; AgentRegroup is
// user.agent_groups_changed with what was added and removed. The lists are cut as in LoginChanges.
func ManagedAgentFact(step ManagedAgentStep, sub, agentID string, before, after []string) AuditFact {
	if step == AgentRegroup {
		added, removed := groupDifference(before, after)
		return AuditFact{Action: "user.agent_groups_changed", Meta: groupChanges(map[string]any{"sub": sub}, added, removed)}
	}
	action := "user.agent_provisioned"
	if step == AgentAdopt {
		action = "user.agent_adopted"
	}
	groups, cut := capNames(CopyGroups(after), false)
	meta := map[string]any{"sub": sub, "agentId": agentID, "groups": groups}
	if cut {
		meta["truncated"] = true
	}
	return AuditFact{Action: action, Meta: meta}
}

// groupChanges puts the capped added and removed names into meta, with truncated: true when either
// was cut.
func groupChanges(meta map[string]any, added, removed []string) map[string]any {
	cut := false
	meta["added"], cut = capNames(added, cut)
	meta["removed"], cut = capNames(removed, cut)
	if cut {
		meta["truncated"] = true
	}
	return meta
}

// TokenIPLockedFact is the record of an address the sk_ token limiter has just locked out for
// retryAfterSec seconds; the address itself is the record's IP.
func TokenIPLockedFact(retryAfterSec int) AuditFact {
	return AuditFact{Action: "auth.token_ip_locked", Meta: map[string]any{"retryAfterSec": retryAfterSec}}
}

// groupDifference is the names in after and not in before (added) and the reverse (removed), each
// sorted and without repeats; never nil.
func groupDifference(before, after []string) (added, removed []string) {
	b, a := setOf(before), setOf(after)
	added, removed = []string{}, []string{}
	for g := range a {
		if !b[g] {
			added = append(added, g)
		}
	}
	for g := range b {
		if !a[g] {
			removed = append(removed, g)
		}
	}
	slices.Sort(added)
	slices.Sort(removed)
	return added, removed
}

func setOf(names []string) map[string]bool {
	s := make(map[string]bool, len(names))
	for _, n := range names {
		s[n] = true
	}
	return s
}

// capNames keeps at most MaxAuditGroupNames names; cut becomes true when it dropped some.
func capNames(names []string, cut bool) ([]string, bool) {
	if len(names) > MaxAuditGroupNames {
		return names[:MaxAuditGroupNames], true
	}
	return names, cut
}
