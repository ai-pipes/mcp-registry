package kernel

import (
	"regexp"
	"slices"
	"strings"
)

// AccessKind says who may use a resource.
type AccessKind string

// The kinds of access.
const (
	AccessAll    AccessKind = "all"
	AccessGroups AccessKind = "groups"
)

// MaxAccessUsers is the most people one resource may be granted to by id.
const MaxAccessUsers = 100

// codeInvalidAccess is the error code of an access that fails validation.
const codeInvalidAccess = "invalid_access"

// Access is "everybody who may sign in", or a list of groups and of people (user ids). Order is
// kept: it takes part in the "access changed" comparison, as in the TypeScript code. Users is nil
// when no person is named, so an access without people is what it was before people existed.
type Access struct {
	Kind   AccessKind
	Groups []string // only for AccessGroups
	Users  []string // only for AccessGroups: user ids (lower-case UUIDs)
}

// Actor is a person as access rules see them: their id, groups and whether they administrate.
type Actor struct {
	UserID string
	Groups []string
	Admin  bool
}

// uuidPattern is the UUID zod's z.uuid() accepts (versions 1-8 with the RFC variant, the nil and
// the max UUID), any case.
var uuidPattern = regexp.MustCompile(`^(?i:[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)

// IsUserID reports whether s names a person: a UUID as zod's z.uuid() accepts it.
func IsUserID(s string) bool { return uuidPattern.MatchString(s) }

// ParseAccess validates and normalises access: groups are trimmed and de-duplicated (first
// occurrence kept) and none may be blank or contain a NUL character (Postgres text and jsonb
// cannot hold one); people are trimmed, lower-cased and de-duplicated, must be UUIDs and at most
// MaxAccessUsers; at least one group or one person is required. Whether a named person exists is
// the application's question.
func ParseAccess(a Access) (Access, error) {
	switch a.Kind {
	case AccessAll:
		return Access{Kind: AccessAll}, nil
	case AccessGroups:
		groups := make([]string, 0, len(a.Groups))
		for _, g := range a.Groups {
			g = JSTrim(g)
			if strings.ContainsRune(g, 0) {
				return Access{}, NewDomainError(codeInvalidAccess, "group names must not contain a NUL character")
			}
			if !slices.Contains(groups, g) {
				groups = append(groups, g)
			}
		}
		if slices.Contains(groups, "") {
			return Access{}, NewDomainError(codeInvalidAccess, "list at least one non-empty group")
		}
		var users []string
		for _, u := range a.Users {
			u = JSTrim(u)
			if !IsUserID(u) {
				return Access{}, NewDomainError(codeInvalidAccess, `invalid user id "`+u+`"`)
			}
			if u = strings.ToLower(u); !slices.Contains(users, u) {
				users = append(users, u)
			}
		}
		if len(users) > MaxAccessUsers {
			return Access{}, NewDomainError(codeInvalidAccess, "list at most 100 people")
		}
		if len(groups) == 0 && len(users) == 0 {
			return Access{}, NewDomainError(codeInvalidAccess, "list at least one group or person")
		}
		return Access{Kind: AccessGroups, Groups: groups, Users: users}, nil
	default:
		return Access{}, NewDomainError(codeInvalidAccess, "unknown access kind")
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

// Allows reports whether the actor may use what the access guards: an admin always; anyone when
// the access is open to all; otherwise a listed person or a member of a listed group.
func (a Access) Allows(actor Actor) bool {
	if actor.Admin || a.Kind == AccessAll {
		return true
	}
	if actor.UserID != "" && slices.Contains(a.Users, actor.UserID) {
		return true
	}
	for _, g := range actor.Groups {
		if slices.Contains(a.Groups, g) {
			return true
		}
	}
	return false
}
