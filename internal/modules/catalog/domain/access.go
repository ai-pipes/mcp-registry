package domain

import "github.com/ai-pipes/mcp-registry/internal/kernel"

// Access, its kinds and parsing are shared with other modules and live in the kernel.
type (
	// AccessKind says who may use a server.
	AccessKind = kernel.AccessKind
	// Access is "everybody who may sign in", or a list of groups and of people (user ids).
	Access = kernel.Access
)

// The kinds of access.
const (
	AccessAll    = kernel.AccessAll
	AccessGroups = kernel.AccessGroups
)

// MaxAccessUsers is the most people one server may be granted to by id.
const MaxAccessUsers = kernel.MaxAccessUsers

// ParseAccess validates and normalises access; see kernel.ParseAccess.
func ParseAccess(a Access) (Access, error) { return kernel.ParseAccess(a) }

// IsUserID reports whether s names a person: a UUID as zod's z.uuid() accepts it.
func IsUserID(s string) bool { return kernel.IsUserID(s) }

// ServerStatus is active or disabled.
type ServerStatus string

// The statuses of a server.
const (
	StatusActive   ServerStatus = "active"
	StatusDisabled ServerStatus = "disabled"
)

// Role is the part of a person the catalog rules need.
type Role string

// The roles the catalog rules distinguish.
const (
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

// Actor is a person as the catalog rules see them (the application layer maps the identity
// principal onto it).
type Actor struct {
	Role   Role
	Groups []string
	// UserID is the person's id (identity's), matched against Access.Users.
	UserID string
	// Ecosystem is set for an agent of the agents registry (a call token), nil for a person or a
	// service account: an agent's servers are decided by it and never by a server's Access.
	Ecosystem *EcosystemScope
}

// IsAdmin reports whether the actor is an administrator; an agent never is.
func IsAdmin(a Actor) bool { return a.Role == RoleAdmin && a.Ecosystem == nil }

// CanUse is the rule of a server's access, for people and service accounts: an admin can use any
// active server; a member only an active one open to all, to one of their groups or to them by id;
// a disabled server nobody. An agent of the agents registry (Actor.Ecosystem) is judged by the other
// rule, EcosystemAllows, which needs more than a server's access: CanUse refuses it.
func CanUse(access Access, status ServerStatus, actor Actor) bool {
	return actor.Ecosystem == nil && status == StatusActive && allows(access, actor)
}

func allows(access Access, actor Actor) bool {
	return access.Allows(kernel.Actor{UserID: actor.UserID, Groups: actor.Groups, Admin: IsAdmin(actor)})
}

// ToolRuleAllows reports whether a tool's own rule lets the actor through: no rule (nil) means the
// server is enough. It judges the rule alone: a tool is usable only when its server is too
// (Server.CanBeUsedBy: CanUse for a person or service account, EcosystemAllows for an agent), so a
// rule narrows that and never widens it.
func ToolRuleAllows(rule *Access, actor Actor) bool { return rule == nil || allows(*rule, actor) }

// ParseToolRule validates a tool's rule like a server's access. Open to all is no rule (nil).
func ParseToolRule(rule *Access) (*Access, error) {
	if rule == nil {
		return nil, nil
	}
	a, err := ParseAccess(*rule)
	if err != nil || a.Kind == AccessAll {
		return nil, err
	}
	return &a, nil
}

func cloneRule(rule *Access) *Access {
	if rule == nil {
		return nil
	}
	a := rule.Clone()
	return &a
}

func sameRule(a, b *Access) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// AuditAccessLimit is how many groups and how many people an audit record lists of an access.
const AuditAccessLimit = 50

// AuditToolRule is a tool's rule for an audit record: nil when there is none, otherwise its kind, its
// groups and the ids of its people, each list cut to AuditAccessLimit with truncated: true.
func AuditToolRule(rule *Access) any {
	if rule == nil {
		return nil
	}
	out := map[string]any{"kind": string(rule.Kind)}
	list := func(key string, items []string) {
		if len(items) > AuditAccessLimit {
			items = items[:AuditAccessLimit]
			out["truncated"] = true
		}
		out[key] = append([]string{}, items...)
	}
	list("groups", rule.Groups)
	if len(rule.Users) > 0 {
		list("users", rule.Users)
	}
	return out
}
