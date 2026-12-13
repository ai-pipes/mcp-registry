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
}

// IsAdmin reports whether the actor is an administrator.
func IsAdmin(a Actor) bool { return a.Role == RoleAdmin }

// CanUse reports whether the actor may use the server: an admin can use any active server; a
// member only an active one open to all, to one of their groups or to them by id; a disabled
// server nobody.
func CanUse(access Access, status ServerStatus, actor Actor) bool {
	return status == StatusActive &&
		access.Allows(kernel.Actor{UserID: actor.UserID, Groups: actor.Groups, Admin: IsAdmin(actor)})
}
