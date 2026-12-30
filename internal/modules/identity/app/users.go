package app

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// UserSummary is a person as listed to admins.
type UserSummary struct {
	ID    string
	Name  string
	Email *string
	Role  domain.Role
	// Groups are the stored groups without reserved ar: names (never nil): such a name, stored
	// before the rule, gives no access and would be refused if sent back.
	Groups      []string
	Disabled    bool
	CreatedAt   time.Time
	LastLoginAt *time.Time
	// AccessSuspendedAt is when a refused sign-in suspended the person's access; nil when it is not.
	AccessSuspendedAt *time.Time
	// Kind is person or service (a service account).
	Kind domain.Kind
	// Sub is the OIDC subject of a person, the derived svc-... name of a service account.
	Sub string
	// DirectoryManaged is whether the identity provider owns the person now (domain.IDPOwns:
	// linked through SCIM and the directory mode on).
	DirectoryManaged bool
	// Linked is whether the person carries the directory's mark, whatever the mode (an admin may
	// unlink them).
	Linked bool
	// Blocked is whether an admin blocked a directory-managed person (the directory cannot lift it).
	Blocked bool
	// EcosystemManaged is whether the agents registry manages the service account.
	EcosystemManaged bool
	// EcosystemGroups are the ar: groups of the agent's latest token; never nil.
	EcosystemGroups []string
	// EcosystemState is the agent's state from the registry's events feed; "" when unknown.
	EcosystemState domain.AgentState
}

// summaryOf is the admin's view of u under the directory mode of deps.
func summaryOf(deps Deps, u domain.User) UserSummary {
	return UserSummary{
		ID: u.ID, Name: u.Name, Email: u.Email, Role: u.Role,
		Groups:   slices.DeleteFunc(domain.CopyGroups(u.Groups), domain.IsEcosystemGroup),
		Disabled: u.Disabled, CreatedAt: u.CreatedAt, LastLoginAt: u.LastLoginAt,
		AccessSuspendedAt: u.AccessSuspendedAt, Kind: kindOf(u), Sub: u.OIDCSub,
		DirectoryManaged: deps.idpOwns(&u), Linked: u.DirectoryManaged, Blocked: u.Blocked,
		EcosystemManaged: u.EcosystemManaged, EcosystemGroups: domain.CopyGroups(u.EcosystemGroups),
		EcosystemState: u.EcosystemState,
	}
}

// RoleChoice is the role argument of ProvisionUser; see the constants.
type RoleChoice = domain.RoleChoice

// The three role arguments: for an existing person RoleKeep leaves the role and the policy groups
// as they are, for a new person it means member.
const (
	RoleAdmin  = domain.ChooseAdmin
	RoleMember = domain.ChooseMember
	RoleKeep   = domain.ChooseKeep
)

// ListUsers returns everyone; admins only.
func ListUsers(ctx context.Context, deps Deps, principal domain.Principal) ([]UserSummary, error) {
	if !domain.IsAdmin(principal) {
		return nil, domain.Err(domain.CodeForbidden, "admin only")
	}
	rows, err := deps.Users.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]UserSummary, 0, len(rows))
	for _, u := range rows {
		out = append(out, summaryOf(deps, u))
	}
	return out, nil
}

// SetDisabledInput is the input of SetDisabled.
type SetDisabledInput struct {
	Principal domain.Principal
	UserID    string
	Disabled  bool
}

// SetDisabled sets the disabled flag of a person. Disabling is one transaction (Users.DisableTx):
// the flag, every session and pending login link ended, every token revoked and the event
// identity.user_disabled written to the outbox, on which connections deletes the person's
// connections. Enabling restores nothing. The record user.disable is written in the transaction
// of the change, even when nothing changed (disabling a disabled person writes the event again;
// its handler is idempotent); an unknown person writes neither. For a person the identity
// provider owns (domain.IDPOwns) it is the admin's block instead (setBlocked): being enabled is the
// directory's, the block is the admin's own lock on top of it. With the directory mode off a linked
// person is enabled and disabled as anyone, and enabling also clears the directory's deactivation.
// Disabling a linked person in either mode keeps them blocked once the mode is on again
// (DisableTx), so the directory does not lift what the admin did.
func SetDisabled(ctx context.Context, deps Deps, in SetDisabledInput) error {
	if denied := domain.DisableDenial(in.Principal, in.UserID, in.Disabled); denied != nil {
		return denied
	}
	target, err := deps.Users.FindByID(ctx, in.UserID)
	if err != nil {
		return err
	}
	if deps.idpOwns(target) {
		return setBlocked(ctx, deps, in)
	}
	audit := []kernel.AuditEntry{{
		ActorID: ptr(in.Principal.UserID),
		Action:  "user.disable",
		Target:  ptr(in.UserID),
		Meta:    map[string]any{"disabled": in.Disabled},
	}}
	var found bool
	if in.Disabled {
		found, err = deps.Users.DisableTx(ctx, in.UserID, in.Principal.UserID, deps.Clock.Now(), audit)
	} else {
		found, err = deps.Users.SetDisabled(ctx, in.UserID, false, deps.DirectoryMode.On(), audit)
	}
	if err != nil {
		return err
	}
	if !found {
		return domain.Err(domain.CodeNotFound, "user not found")
	}
	return nil
}

// setBlocked blocks (in.Disabled) or unblocks a directory-managed person: user.block or
// user.unblock by the admin, in the transaction of the change. A block of a person the directory
// already deactivated ends nothing more; an unblock leaves them disabled until the directory
// activates them.
func setBlocked(ctx context.Context, deps Deps, in SetDisabledInput) error {
	action := "user.unblock"
	if in.Disabled {
		action = "user.block"
	}
	audit := []kernel.AuditEntry{{ActorID: ptr(in.Principal.UserID), Action: action, Target: ptr(in.UserID)}}
	found, err := deps.Directory.SetBlocked(ctx, in.UserID, in.Disabled, in.Principal.UserID, deps.Clock.Now(), audit)
	if err != nil {
		return err
	}
	if !found {
		return errUserNotFound()
	}
	return nil
}

// IsUserEnabled reports whether the person exists and is not disabled, as stored now (another
// module's check right before it stores something for the person).
func IsUserEnabled(ctx context.Context, deps Deps, userID string) (bool, error) {
	u, err := deps.Users.FindByID(ctx, userID)
	if err != nil {
		return false, err
	}
	return u != nil && !u.Disabled, nil
}

// CountEnabledPeople is the number of seats in use for the enterprise licence: enabled people who
// signed in at least once, service accounts left out (domain.TakesASeat).
func CountEnabledPeople(ctx context.Context, deps Deps) (int, error) {
	return deps.Users.CountEnabledPeople(ctx)
}

// ExistingUsers returns the ids of ids that name a stored person or service account (disabled
// ones too), in the order given, each once: the catalog checks the people a server is granted to.
func ExistingUsers(ctx context.Context, deps Deps, ids []string) ([]string, error) {
	out := []string{}
	for _, id := range ids {
		if slices.Contains(out, id) {
			continue
		}
		u, err := deps.Users.FindByID(ctx, id)
		if err != nil {
			return nil, err
		}
		if u != nil {
			out = append(out, id)
		}
	}
	return out, nil
}

// UserNames maps the ids of ids that name a stored person or service account (disabled ones too)
// to their names, in one read: the artifacts module shows who wrote a version. Unknown ids are
// absent; no ids read nothing.
func UserNames(ctx context.Context, deps Deps, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	users, err := deps.Users.FindByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		out[u.ID] = u.Name
	}
	return out, nil
}

// IsUserActiveAdmin reports whether the person is still an enabled admin (role as of their last
// login), for work done on an admin's behalf without a session, such as scheduled catalog sync.
func IsUserActiveAdmin(ctx context.Context, deps Deps, userID string) (bool, error) {
	u, err := deps.Users.FindByID(ctx, userID)
	if err != nil {
		return false, err
	}
	return domain.IsActiveAdmin(u), nil
}

// IsAccessSuspended reports whether a refused sign-in suspended the person's access (false for an
// unknown person), for operator commands that warn about it.
func IsAccessSuspended(ctx context.Context, deps Deps, userID string) (bool, error) {
	u, err := deps.Users.FindByID(ctx, userID)
	if err != nil {
		return false, err
	}
	return domain.IsAccessSuspended(u), nil
}

// ProvisionInput is the input of ProvisionUser.
type ProvisionInput struct {
	Sub  string
	Name string
	Role RoleChoice
	// LocalGroups are local groups (domain.LocalGroupName) the person is added to, each created
	// when it does not exist; the person stays in every other local group.
	LocalGroups []string
}

// ProvisionResult is what ProvisionUser reports.
type ProvisionResult struct {
	ID      string
	Role    domain.Role
	Created bool
}

// ProvisionUser is operator provisioning (CLI): it creates the person as their first OIDC login
// would, with the login group or, with RoleAdmin, the admin group. It is idempotent by sub: an
// existing person keeps their id, email and other groups, and a disabled person stays disabled. The
// sub of a service account is refused (service_account). For a person the identity provider owns
// (domain.IDPOwns) a role flag is refused (directory_managed) and nothing the provider owns is
// changed (the upsert keeps name, email, groups and the suspension; the role is the one the current
// policy gives the stored groups).
// Like the first login it stamps last_login_at with now, for an existing person too. Then the
// person joins in.LocalGroups (joinLocalGroups); a bad group name is refused before anything is
// written.
func ProvisionUser(ctx context.Context, deps Deps, in ProvisionInput) (ProvisionResult, error) {
	sub := kernel.JSTrim(in.Sub)
	name := kernel.JSTrim(in.Name)
	if sub == "" || name == "" {
		return ProvisionResult{}, domain.Err(domain.CodeInvalidInput, "sub and name must not be blank")
	}
	localGroups, err := localGroupNames(in.LocalGroups)
	if err != nil {
		return ProvisionResult{}, err
	}
	existing, err := deps.Users.FindBySub(ctx, sub)
	if err != nil {
		return ProvisionResult{}, err
	}
	if domain.IsServiceAccount(existing) {
		return ProvisionResult{}, domain.Err(domain.CodeServiceAccount, `"`+sub+`" is a service account, not a person`)
	}
	// The role of a directory-managed person follows the provider's groups: a role flag is refused,
	// without one the person is stamped as signed in and joins the local groups (the admin's).
	owned := deps.idpOwns(existing)
	if owned && in.Role != RoleKeep {
		return ProvisionResult{}, domain.ErrDirectoryManaged()
	}
	if existing != nil && existing.Disabled {
		return ProvisionResult{}, domain.Err(domain.CodeDisabled, "account is disabled")
	}
	groups, role := domain.PlanProvision(existing, in.Role, deps.Policy)
	if owned {
		// The role follows the directory's groups under the current policy, as at a sign-in.
		role = domain.DirectoryRole(existing.Groups, deps.Policy)
	}
	var email *string
	if existing != nil {
		email = existing.Email
	}
	created := existing == nil
	stored, err := deps.Users.UpsertFromLogin(ctx, UpsertLogin{
		Claims:        domain.OIDCClaims{Sub: sub, Name: name, Email: email, Groups: groups},
		Role:          role,
		AdminGroup:    deps.Policy.AdminGroup,
		At:            deps.Clock.Now(),
		DirectoryMode: deps.DirectoryMode.On(),
	}, func(stored UpsertedUser) []kernel.AuditEntry {
		// The upsert cleared a suspension a refused sign-in set: recorded as a sign-in's lift is.
		return withRestored([]kernel.AuditEntry{{
			Action: "user.provision",
			Target: ptr(stored.User.ID),
			Meta:   map[string]any{"via": viaCLI, "role": string(stored.User.Role), "created": created},
		}}, liftable(deps, existing), viaCLI)
	})
	if err != nil {
		return ProvisionResult{}, err
	}
	if err := joinLocalGroups(ctx, deps, stored.User.ID, localGroups); err != nil {
		return ProvisionResult{}, err
	}
	return ProvisionResult{ID: stored.User.ID, Role: stored.User.Role, Created: created}, nil
}

// RekeyUser changes the sub of an existing person from from to to (the operator's `rekey-user`,
// for a person created under one subject whose provider now sends another, such as Entra's oid
// instead of sub). Both are trimmed and must differ and be non-blank (invalid_input); the row id
// stays, so sessions, tokens, connections and memberships follow. An unknown from is not_found, a
// service account service_account, a to any row holds conflict (the write itself decides, so two
// concurrent rekeys cannot both win). A directory-managed person may be rekeyed: the admin's.
// Audit user.rekey {from, to, via: cli} goes with the write.
func RekeyUser(ctx context.Context, deps Deps, from, to string) error {
	from, to = kernel.JSTrim(from), kernel.JSTrim(to)
	if from == "" || to == "" {
		return domain.Err(domain.CodeInvalidInput, "from and to must not be blank")
	}
	if from == to {
		return domain.Err(domain.CodeInvalidInput, "from and to must differ")
	}
	user, err := deps.Users.FindBySub(ctx, from)
	if err != nil {
		return err
	}
	if user == nil {
		return domain.Err(domain.CodeNotFound, "user not found")
	}
	if domain.IsServiceAccount(user) {
		return domain.Err(domain.CodeServiceAccount, `"`+from+`" is a service account, not a person`)
	}
	found, err := deps.Users.Rekey(ctx, from, to, []kernel.AuditEntry{{
		Action: "user.rekey",
		Target: ptr(user.ID),
		Meta:   map[string]any{"from": from, "to": to, "via": viaCLI},
	}})
	if errors.Is(err, ErrSubTaken) {
		return domain.Err(domain.CodeSubTaken, "the sub "+to+" is already in use")
	}
	if err != nil {
		return err
	}
	if !found {
		return domain.Err(domain.CodeNotFound, "user not found")
	}
	return nil
}

// ActAs is the principal of an enabled person, for operator commands (CLI) run on their behalf.
func ActAs(ctx context.Context, deps Deps, sub string) (domain.Principal, error) {
	user, err := deps.Users.FindBySub(ctx, sub)
	if err != nil {
		return domain.Principal{}, err
	}
	if user == nil {
		return domain.Principal{}, domain.Err(domain.CodeNotFound, `no user with sub "`+sub+`"`)
	}
	if user.Disabled {
		return domain.Principal{}, domain.Err(domain.CodeDisabled, "account is disabled")
	}
	return deps.principalOf(*user, domain.ViaSession, ""), nil
}
