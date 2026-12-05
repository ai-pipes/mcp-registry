package domain

import (
	"regexp"
	"slices"
	"strings"
)

// AccessKind says who may use a server.
type AccessKind string

// The kinds of access.
const (
	AccessAll    AccessKind = "all"
	AccessGroups AccessKind = "groups"
)

// MaxAccessUsers is the most people one server may be granted to by id.
const MaxAccessUsers = 100

// Access is "everybody who may sign in", or a list of groups and of people (user ids). Order is
// kept: it takes part in the "access changed" comparison, as in the TypeScript code. Users is nil
// when no person is named, so an access without people is what it was before people existed.
type Access struct {
	Kind   AccessKind
	Groups []string // only for AccessGroups
	Users  []string // only for AccessGroups: user ids (lower-case UUIDs)
}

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
}

// uuidPattern is the UUID zod's z.uuid() accepts (versions 1-8 with the RFC variant, the nil and
// the max UUID), any case.
var uuidPattern = regexp.MustCompile(`^(?i:[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)

// IsUserID reports whether s names a person: a UUID as zod's z.uuid() accepts it.
func IsUserID(s string) bool { return uuidPattern.MatchString(s) }

// ParseAccess validates and normalises access: groups are trimmed and de-duplicated (first
// occurrence kept) and none may be blank; people are trimmed, lower-cased and de-duplicated, must
// be UUIDs and at most MaxAccessUsers; at least one group or one person is required. Whether a
// named person exists is the application's question.
func ParseAccess(a Access) (Access, error) {
	switch a.Kind {
	case AccessAll:
		return Access{Kind: AccessAll}, nil
	case AccessGroups:
		groups := make([]string, 0, len(a.Groups))
		for _, g := range a.Groups {
			g = trim(g)
			if !slices.Contains(groups, g) {
				groups = append(groups, g)
			}
		}
		if slices.Contains(groups, "") {
			return Access{}, newError(CodeInvalidAccess, "list at least one non-empty group")
		}
		var users []string
		for _, u := range a.Users {
			u = trim(u)
			if !IsUserID(u) {
				return Access{}, newError(CodeInvalidAccess, `invalid user id "`+u+`"`)
			}
			if u = strings.ToLower(u); !slices.Contains(users, u) {
				users = append(users, u)
			}
		}
		if len(users) > MaxAccessUsers {
			return Access{}, newError(CodeInvalidAccess, "list at most 100 people")
		}
		if len(groups) == 0 && len(users) == 0 {
			return Access{}, newError(CodeInvalidAccess, "list at least one group or person")
		}
		return Access{Kind: AccessGroups, Groups: groups, Users: users}, nil
	default:
		return Access{}, newError(CodeInvalidAccess, "unknown access kind")
	}
}

// Equal compares kind, groups and people in order (no people and an empty list are the same).
func (a Access) Equal(b Access) bool {
	return a.Kind == b.Kind && slices.Equal(a.Groups, b.Groups) && slices.Equal(a.Users, b.Users)
}

// Clone returns a deep copy.
func (a Access) Clone() Access {
	a.Groups = slices.Clone(a.Groups)
	a.Users = slices.Clone(a.Users)
	return a
}

// IsAdmin reports whether the actor is an administrator.
func IsAdmin(a Actor) bool { return a.Role == RoleAdmin }

// CanUse reports whether the actor may use the server: an admin can use any active server; a
// member only an active one open to all, to one of their groups or to them by id; a disabled
// server nobody.
func CanUse(access Access, status ServerStatus, actor Actor) bool {
	if status != StatusActive {
		return false
	}
	if IsAdmin(actor) || access.Kind == AccessAll {
		return true
	}
	if actor.UserID != "" && slices.Contains(access.Users, actor.UserID) {
		return true
	}
	for _, g := range actor.Groups {
		if slices.Contains(access.Groups, g) {
			return true
		}
	}
	return false
}
