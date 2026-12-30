package domain

import (
	"slices"
	"time"
)

// Role is what a person may do: admins manage servers and people, members use the gateway.
type Role string

// The two roles.
const (
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

// Via says how a Principal authenticated.
type Via string

// How a principal authenticated: a web session, an API token, an OAuth access token or a call
// token of the agents registry.
const (
	ViaSession   Via = "session"
	ViaToken     Via = "token"
	ViaOAuth     Via = "oauth"
	ViaCallToken Via = "call_token"
)

// Principal is who is making a request: a person with a session, or the owner of an sk_ token.
type Principal struct {
	UserID string
	Name   string
	Role   Role
	// Groups are EffectiveGroups: the provider's groups as of the person's last login (a service
	// account's own), then the local groups they are a member of; never nil.
	Groups []string
	Via    Via
	// TokenID is set (non-empty) when Via is ViaToken (the sk_ token's id), ViaOAuth (the id of
	// the OAuth chain, the grant) or ViaCallToken (cnf.jkt, or the jti without cnf).
	TokenID string
	// Sections are the sections of this gateway the call token names (CallTokenSections): nil
	// unless Via is ViaCallToken, never nil when it is.
	Sections []string
	// ProviderOwned is IDPOwns of the person when the principal was made: their access comes from
	// the provider's groups alone, so neither a local group (left out of Groups) nor a server's
	// grant by name (Access.Users) applies to them (owner decision of 2026-12-12).
	ProviderOwned bool
	// OnBehalf is set only under a call token with sub_profile user: the principal is the person,
	// and this is the agent that acts for them.
	OnBehalf *OnBehalf
	// Txn is the call token's txn, "" otherwise.
	Txn string
	// Client is the MCP client the person authorized: nil unless Via is ViaOAuth.
	Client *MCPClient
}

// MCPClient is an OAuth client of the gateway as it names itself. ID is the URL of its metadata
// document, or the id it was registered under.
type MCPClient struct{ ID, Name string }

// OnBehalf is the agent that acts for a person.
type OnBehalf struct {
	AgentAccountID, AgentID, Delegation string
	// Chain is the agents before this one, most recent first.
	Chain []string
}

// OIDCClaims is what the identity provider tells us about a person.
type OIDCClaims struct {
	Sub    string
	Name   string
	Email  *string
	Groups []string
}

// User is a person known to the gateway.
type User struct {
	ID          string
	OIDCSub     string
	Name        string
	Email       *string
	Groups      []string
	Role        Role
	Disabled    bool
	CreatedAt   time.Time
	LastLoginAt *time.Time
	// AccessSuspendedAt is set when the identity provider refused the person's last sign-in
	// attempt: their API tokens and web sessions are refused until the next successful sign-in
	// (OIDC or a login link) clears it. Nil when access is not suspended.
	AccessSuspendedAt *time.Time
	// Kind is KindPerson or KindService (a service account, which never signs in).
	Kind Kind
	// OwnerID is the admin who created a service account in the web UI; nil for a person, for one
	// created by the CLI, and once that admin is gone.
	OwnerID *string
	// DirectoryManaged is true for a person an identity provider keeps through SCIM; the
	// directory's rules apply only to them.
	DirectoryManaged bool
	// Blocked is true while the gateway holds a directory-managed person blocked (the provider
	// deactivated them).
	Blocked bool
	// DirectoryActive is the provider's own active flag for a directory-managed person.
	DirectoryActive bool
	// DirectoryGroupsSet is true once the directory has set a directory-managed person's groups
	// (a group push, also an empty set; a person the directory created starts so). Before that an
	// adopted person's groups and role still follow the sign-in claim (DirectoryOwnsGroups).
	DirectoryGroupsSet bool
	// LocalGroups are the names of the local groups the person is a member of, sorted; read with
	// the row (identity.local_group_members), never stored through Groups.
	LocalGroups []string
	// EcosystemManaged is true for a service account the agents registry manages: one an agent's
	// first call token created, or a svc-agent-<id> account such a token adopted.
	EcosystemManaged bool
	// EcosystemGroups are the ar: groups of that agent's latest token, sorted, never nil when read
	// from the store; for display and the known-groups list only, a request takes them from its
	// token.
	EcosystemGroups []string
	// EcosystemState is what the registry's events feed last said about the agent of a service
	// account named after one; "" when it said nothing. Read by the list of users only.
	EcosystemState AgentState
}

// GroupPolicy names the provider groups that open the door (LoginGroup) and that make a person an admin.
type GroupPolicy struct {
	LoginGroup string
	AdminGroup string
}

// RoleChoice is what an operator asks for when provisioning a person.
type RoleChoice int

// The three role arguments of provisioning.
const (
	// ChooseKeep leaves an existing person's role and policy groups alone; a new person becomes a member.
	ChooseKeep RoleChoice = iota
	ChooseAdmin
	ChooseMember
)

// CopyGroups returns a fresh, never-nil copy of groups.
func CopyGroups(groups []string) []string {
	return append([]string{}, groups...)
}

// AccessFor is the role a person with these groups gets; ok is false when they may not sign in at all.
func AccessFor(groups []string, policy GroupPolicy) (role Role, ok bool) {
	if slices.Contains(groups, policy.AdminGroup) {
		return RoleAdmin, true
	}
	if slices.Contains(groups, policy.LoginGroup) {
		return RoleMember, true
	}
	return "", false
}

// ProvisionedGroups are the groups for a person the operator provisions without the provider: the
// groups of their last login (nil for a new person) without the two policy groups, plus exactly one
// of them: the admin group with admin, else the login group. Their next real login replaces them.
func ProvisionedGroups(existing []string, admin bool, policy GroupPolicy) []string {
	out := make([]string, 0, len(existing)+1)
	for _, g := range existing {
		if g != policy.LoginGroup && g != policy.AdminGroup {
			out = append(out, g)
		}
	}
	if admin {
		return append(out, policy.AdminGroup)
	}
	return append(out, policy.LoginGroup)
}

// PlanProvision decides the groups and role a provisioned person ends up with. existing is nil for
// a new person. ChooseAdmin and ChooseMember swap the policy group; ChooseKeep keeps the existing
// groups and role (a new person becomes a member).
func PlanProvision(existing *User, choice RoleChoice, policy GroupPolicy) (groups []string, role Role) {
	if choice == ChooseKeep && existing != nil {
		return CopyGroups(existing.Groups), existing.Role
	}
	var current []string
	if existing != nil {
		current = existing.Groups
	}
	groups = ProvisionedGroups(current, choice == ChooseAdmin, policy)
	role, ok := AccessFor(groups, policy)
	if !ok {
		role = RoleMember
	}
	return groups, role
}

// IsAccessSuspended reports whether a refused sign-in suspended the person's access (nil: nobody).
func IsAccessSuspended(u *User) bool { return u != nil && u.AccessSuspendedAt != nil }

// IsAdmin reports whether the principal is an admin.
func IsAdmin(p Principal) bool { return p.Role == RoleAdmin }

// IsActiveAdmin is an admin as of their last login who has not been disabled since and whose
// access is not suspended by a refused sign-in (so scheduled sync lends no suspended admin's
// personal credential).
func IsActiveAdmin(u *User) bool {
	return u != nil && !u.Disabled && u.Role == RoleAdmin && u.AccessSuspendedAt == nil
}

// CanRevokeToken reports whether p may revoke a token of tokenOwnerID: anyone may revoke their own token; admins may revoke anyone's.
func CanRevokeToken(p Principal, tokenOwnerID string) bool {
	return p.UserID == tokenOwnerID || IsAdmin(p)
}

// CanRotateToken is whether p may rotate a token of tokenOwnerID (owner: that person, nil when
// unknown): its owner may, and an admin may rotate a service account's token. An admin may not
// rotate another person's token: the new value would be issued to the admin, not to its owner.
func CanRotateToken(p Principal, tokenOwnerID string, owner *User) bool {
	if owner == nil {
		return false
	}
	return p.UserID == tokenOwnerID || (IsAdmin(p) && IsServiceAccount(owner))
}

// DisableDenial is why p may not set the disabled flag of targetID, or nil when allowed.
func DisableDenial(p Principal, targetID string, disabled bool) *Error {
	if !IsAdmin(p) {
		return Err(CodeForbidden, "admin only")
	}
	if disabled && targetID == p.UserID {
		return Err(CodeForbidden, "cannot disable yourself")
	}
	return nil
}

// PrincipalOf is PrincipalUnder with the directory mode off (the CLI, the core edition, a service
// account, which the provider never owns).
func PrincipalOf(u User, via Via, tokenID string) Principal {
	return PrincipalUnder(u, false, via, tokenID)
}

// PrincipalUnder is the principal of a stored person under the directory mode; tokenID is empty
// unless via is ViaToken, ViaOAuth or ViaCallToken. Its groups are EffectiveGroups: a reserved
// local: name stored among the provider's groups (a row written before the rule) never counts, only
// a membership does.
// A person the provider owns (IDPOwns) gets the provider's groups alone and ProviderOwned (owner
// decision of 2026-12-12): their local memberships are kept but grant nothing while the provider
// owns them, nor does a server's grant by name, so the provider is the one source of their access.
func PrincipalUnder(u User, directoryMode bool, via Via, tokenID string) Principal {
	owned := IDPOwns(&u, directoryMode)
	local := u.LocalGroups
	if owned {
		local = nil
	}
	return Principal{
		UserID:        u.ID,
		Name:          u.Name,
		Role:          u.Role,
		Groups:        EffectiveGroups(u.Groups, local),
		Via:           via,
		TokenID:       tokenID,
		ProviderOwned: owned,
	}
}
