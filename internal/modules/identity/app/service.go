package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// errServiceSignIn is the refusal of a sign-in (a login link, an OIDC login) of a service account.
const errServiceSignIn = "service accounts cannot sign in"

// CreateServiceAccountInput is a service account to create: its name (the sub is derived from it,
// domain.ServiceSub), its groups exactly as given (domain.ServiceGroups) and the admin who creates
// it (nil from the CLI).
type CreateServiceAccountInput struct {
	Name    string
	Groups  []string
	OwnerID *string
}

// CreateServiceAccount creates a service account: a member that never signs in and acts only
// through its API tokens (create-token <sub>). A taken sub is service_account_exists: two bots of
// one name are almost always a typo, so a repeat is an error, not idempotent. The creation is
// audited as user.service_account_create with the owner as the actor.
func CreateServiceAccount(ctx context.Context, deps Deps, in CreateServiceAccountInput) (domain.User, error) {
	name, derr := domain.ServiceName(in.Name)
	if derr != nil {
		return domain.User{}, derr
	}
	sub, derr := domain.ServiceSub(name)
	if derr != nil {
		return domain.User{}, derr
	}
	groups, derr := domain.ServiceGroups(in.Groups)
	if derr != nil {
		return domain.User{}, derr
	}
	user, created, err := deps.Users.CreateServiceAccount(ctx, NewServiceAccount{
		Sub: sub, Name: name, Groups: groups, OwnerID: in.OwnerID, At: deps.Clock.Now(),
	})
	if err != nil {
		return domain.User{}, err
	}
	if !created {
		return domain.User{}, errSubTaken(ctx, deps, name, sub)
	}
	if err := deps.Audit.Record(ctx, kernel.AuditEntry{
		ActorID: in.OwnerID,
		Action:  "user.service_account_create",
		Target:  ptr(user.ID),
		Meta:    map[string]any{"sub": sub, "groups": domain.CopyGroups(groups)},
	}); err != nil {
		return domain.User{}, err
	}
	return user, nil
}

// errSubTaken refuses a service account whose sub is taken: by another service account (the
// usual case, a repeated name), or by a person, which the text then does not call a service
// account. A failed read of the holder gives the service account's text.
func errSubTaken(ctx context.Context, deps Deps, name, sub string) *domain.Error {
	if holder, err := deps.Users.FindBySub(ctx, sub); err == nil && holder != nil && !domain.IsServiceAccount(holder) {
		return domain.Err(domain.CodeServiceAccountExists, `the name "`+name+`" is taken: its sub "`+sub+`" is already in use`)
	}
	return domain.Err(domain.CodeServiceAccountExists, `a service account named "`+name+`" already exists`)
}

// errNoServiceAccount answers an id that is not a service account: unknown, or a person.
func errNoServiceAccount() *domain.Error {
	return domain.Err(domain.CodeNotFound, "service account not found")
}

// CreateServiceAccountAsAdmin is CreateServiceAccount from the web UI: admins only, the admin
// recorded as the owner (informational: disabling the owner leaves the account working).
func CreateServiceAccountAsAdmin(ctx context.Context, deps Deps, p domain.Principal, name string, groups []string) (UserSummary, error) {
	if !domain.IsAdmin(p) {
		return UserSummary{}, domain.Err(domain.CodeForbidden, "admin only")
	}
	u, err := CreateServiceAccount(ctx, deps, CreateServiceAccountInput{Name: name, Groups: groups, OwnerID: ptr(p.UserID)})
	if err != nil {
		return UserSummary{}, err
	}
	return summaryOf(u), nil
}

// serviceAccountFor checks that p is an admin and id a service account: forbidden for a member,
// not_found for an unknown id or a person.
func serviceAccountFor(ctx context.Context, deps Deps, p domain.Principal, id string) error {
	if !domain.IsAdmin(p) {
		return domain.Err(domain.CodeForbidden, "admin only")
	}
	u, err := deps.Users.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if !domain.IsServiceAccount(u) {
		return errNoServiceAccount()
	}
	return nil
}

// SetServiceAccountGroups replaces the groups of a service account (domain.ServiceGroups: trimmed,
// no repeats, at most 50); admins only. A person's groups come from the identity provider, so a
// person's id is not_found, as an unknown one. Audited as user.groups_set with the admin as actor.
func SetServiceAccountGroups(ctx context.Context, deps Deps, p domain.Principal, id string, groups []string) error {
	if err := serviceAccountFor(ctx, deps, p, id); err != nil {
		return err
	}
	clean, derr := domain.ServiceGroups(groups)
	if derr != nil {
		return derr
	}
	found, err := deps.Users.SetGroups(ctx, id, clean)
	if err != nil {
		return err
	}
	if !found { // no longer a service account when the write ran
		return errNoServiceAccount()
	}
	return deps.Audit.Record(ctx, kernel.AuditEntry{
		ActorID: ptr(p.UserID),
		Action:  "user.groups_set",
		Target:  ptr(id),
		Meta:    map[string]any{"groups": domain.CopyGroups(clean)},
	})
}

// CreateServiceAccountToken issues an sk_ token for a service account, by an admin (how the web UI
// gives a bot a token). It is createToken with the service account as the owner and the admin as
// the actor of token.create (meta "for": the account's id). A person's id is not_found; a disabled
// service account is refused as CreateToken refuses a disabled owner (forbidden).
func CreateServiceAccountToken(ctx context.Context, deps Deps, p domain.Principal, id string, in CreateTokenInput) (CreatedToken, error) {
	if err := serviceAccountFor(ctx, deps, p, id); err != nil {
		return CreatedToken{}, err
	}
	return createToken(ctx, deps, id, p.UserID, in, map[string]any{"for": id})
}

// ServiceAccountPrincipal is the principal of an enabled service account, as stored now: an admin
// connects a server on its behalf and the connections module judges the server by its groups. Its
// Via is ViaSession (the admin's session carries the request) and it has no token. An unknown id,
// a person's or a disabled account's is not_found `service account not found`.
func ServiceAccountPrincipal(ctx context.Context, deps Deps, id string) (domain.Principal, error) {
	u, err := deps.Users.FindByID(ctx, id)
	if err != nil {
		return domain.Principal{}, err
	}
	if !domain.IsServiceAccount(u) || u.Disabled {
		return domain.Principal{}, errNoServiceAccount()
	}
	return domain.PrincipalOf(*u, domain.ViaSession, ""), nil
}

// kindOf is the stored kind of u; a row read without one is a person.
func kindOf(u domain.User) domain.Kind {
	if u.Kind == "" {
		return domain.KindPerson
	}
	return u.Kind
}
