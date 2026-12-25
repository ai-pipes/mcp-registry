package app

import (
	"context"
	"slices"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// The directory's calls: what an identity provider changes through SCIM. Every record they write
// has no actor and via scim; each write carries its records in its own transaction.

// DirectoryPerson is a person as the directory provisions them.
type DirectoryPerson struct {
	Sub    string
	Name   string
	Email  *string
	Active bool
}

// DirectoryResult is the person ProvisionDirectoryPerson stored and whether it created them.
type DirectoryResult struct {
	UserID  string
	Created bool
}

// DirectoryGroups is a person's whole set of directory groups.
type DirectoryGroups struct {
	UserID string
	Groups []string
}

// DirectoryView is a person as the directory reads them back. Active is the directory's own flag.
type DirectoryView struct {
	UserID           string
	Sub              string
	Name             string
	Email            *string
	Groups           []string
	Active           bool
	DirectoryManaged bool
}

// directoryAudit turns facts about the person target into records: no actor, via scim.
func directoryAudit(target string, facts []domain.AuditFact) []kernel.AuditEntry {
	out := make([]kernel.AuditEntry, 0, len(facts))
	for _, f := range facts {
		out = append(out, kernel.AuditEntry{Action: f.Action, Target: ptr(target), Meta: f.Meta, Via: kernel.AuditViaSCIM})
	}
	return out
}

func errUserNotFound() *domain.Error { return domain.Err(domain.CodeNotFound, "user not found") }

// ProvisionDirectoryPerson creates the person with that exact subject (never matched by email) or
// links the existing one: user.create {sub, via: scim} or user.directory_linked {sub}. Linking applies
// the directory's active flag: an enabled person linked as inactive is disabled in the same write
// (the whole disable, user.disable {via: scim}; refused with domain.CodeLastAdmin when that would
// leave no active admin). A person linked already is returned with nothing written; a service
// account's subject and the break-glass local-admin's are refused. It never suspends: a person with no groups simply has no access at
// sign-in.
func ProvisionDirectoryPerson(ctx context.Context, deps Deps, in DirectoryPerson) (DirectoryResult, error) {
	sub := kernel.JSTrim(in.Sub)
	if sub == "" {
		return DirectoryResult{}, domain.Err(domain.CodeInvalidInput, "sub must not be blank")
	}
	if sub == LocalAdminSub {
		return DirectoryResult{}, domain.Err(domain.CodeInvalidInput, "local-admin cannot be provisioned by the directory")
	}
	name, email, bad := domain.DirectoryProfile(in.Name, in.Email)
	if bad != nil {
		return DirectoryResult{}, bad
	}
	existing, err := deps.Users.FindBySub(ctx, sub)
	if err != nil {
		return DirectoryResult{}, err
	}
	if domain.IsServiceAccount(existing) {
		return DirectoryResult{}, domain.Err(domain.CodeServiceAccount, `"`+sub+`" is a service account, not a person`)
	}
	stored, err := deps.Directory.Provision(ctx, NewDirectoryPerson{
		Sub: sub, Name: name, Email: email, Active: in.Active, At: deps.Clock.Now(),
	}, func(p ProvisionedPerson) []kernel.AuditEntry {
		switch {
		case p.Created:
			return directoryAudit(p.User.ID, []domain.AuditFact{domain.DirectoryCreated(sub, in.Active)})
		case p.Linked && p.Disabled:
			return directoryAudit(p.User.ID, []domain.AuditFact{
				domain.DirectoryLinked(sub),
				{Action: "user.disable", Meta: map[string]any{"via": domain.DirectoryVia}},
			})
		case p.Linked:
			return directoryAudit(p.User.ID, []domain.AuditFact{domain.DirectoryLinked(sub)})
		}
		return nil
	})
	if err != nil {
		return DirectoryResult{}, err
	}
	return DirectoryResult{UserID: stored.User.ID, Created: stored.Created}, nil
}

// target is the locked directory-managed person id, or not_found.
func target(locked []domain.User, id string) (domain.User, error) {
	i := slices.IndexFunc(locked, func(u domain.User) bool { return u.ID == id })
	if i < 0 || !locked[i].DirectoryManaged || locked[i].Kind == domain.KindService {
		return domain.User{}, errUserNotFound()
	}
	return locked[i], nil
}

// UpdateDirectoryProfile sets a linked person's name and email (not_found for anyone else);
// user.profile_changed {fields} only when something changed.
func UpdateDirectoryProfile(ctx context.Context, deps Deps, userID, name string, email *string) error {
	name, email, bad := domain.DirectoryProfile(name, email)
	if bad != nil {
		return bad
	}
	return deps.Directory.Change(ctx, []string{userID}, false, deps.Clock.Now(), func(locked []domain.User) ([]DirectoryWrite, []kernel.AuditEntry, error) {
		u, err := target(locked, userID)
		if err != nil {
			return nil, nil, err
		}
		after, facts := domain.PlanDirectoryProfile(u, name, email)
		if facts == nil {
			return nil, nil, nil
		}
		return []DirectoryWrite{{After: after}}, directoryAudit(userID, facts), nil
	})
}

// ApplyDirectoryGroups replaces the groups of each linked person of the batch, in one transaction,
// and marks them as the directory's (DirectoryGroupsSet: from then on a sign-in's claim is ignored):
// the role follows the group policy, losing access suspends and regaining it lifts the suspension
// (domain.PlanDirectoryGroups). The whole batch is refused, nothing written, when a person is not
// a linked one (not_found), a name is a local: one (invalid_input), a person is named twice
// (invalid_input) or the batch would leave no active admin (domain.CodeLastAdmin). An ar: name is
// left out, with one warn record for the batch, and refuses nothing (domain.DirectoryGroupNames).
func ApplyDirectoryGroups(ctx context.Context, deps Deps, batch []DirectoryGroups) error {
	sets := make(map[string][]string, len(batch))
	ids := make([]string, 0, len(batch))
	ignored := 0
	for _, b := range batch {
		if _, twice := sets[b.UserID]; twice {
			return domain.Err(domain.CodeInvalidInput, "a person is named twice in one batch")
		}
		groups, bad := domain.DirectoryGroupNames(b.Groups)
		if bad != nil {
			return bad
		}
		if slices.ContainsFunc(b.Groups, domain.IsEcosystemGroup) {
			ignored++
		}
		sets[b.UserID] = groups
		ids = append(ids, b.UserID)
	}
	if len(ids) == 0 {
		return nil
	}
	if ignored > 0 && deps.Logger != nil {
		deps.Logger.Warn("directory: groups with the reserved ar: prefix ignored", "people", ignored)
	}
	now := deps.Clock.Now()
	return deps.Directory.Change(ctx, ids, true, now, func(locked []domain.User) ([]DirectoryWrite, []kernel.AuditEntry, error) {
		after := slices.Clone(locked)
		var writes []DirectoryWrite
		var audit []kernel.AuditEntry
		for _, id := range ids {
			u, err := target(locked, id)
			if err != nil {
				return nil, nil, err
			}
			next, facts := domain.PlanDirectoryGroups(u, sets[id], deps.Policy, now)
			after[slices.IndexFunc(after, func(a domain.User) bool { return a.ID == id })] = next
			// The first push also marks an unchanged set as the directory's (no record).
			if facts != nil || !u.DirectoryGroupsSet {
				writes = append(writes, DirectoryWrite{After: next})
				audit = append(audit, directoryAudit(id, facts)...)
			}
		}
		if domain.WouldLeaveNoAdmin(locked, after) {
			return nil, nil, domain.Err(domain.CodeLastAdmin, domain.LastAdminMessage)
		}
		return writes, audit, nil
	})
}

// SetDirectoryActive sets a linked person's directory flag; the person is disabled while blocked or
// inactive (domain.EffectiveDisabled). Becoming disabled is the whole disable (sessions, links,
// tokens, grants, identity.user_disabled without by) with user.disable {via: scim}; becoming
// enabled writes user.enable {via: scim}. Refused, nothing written, when it would leave no active
// admin (domain.CodeLastAdmin) or the person is not a linked one (not_found).
func SetDirectoryActive(ctx context.Context, deps Deps, userID string, active bool) error {
	return deps.Directory.Change(ctx, []string{userID}, true, deps.Clock.Now(), func(locked []domain.User) ([]DirectoryWrite, []kernel.AuditEntry, error) {
		u, err := target(locked, userID)
		if err != nil {
			return nil, nil, err
		}
		next, change, facts := domain.PlanDirectoryActive(u, active)
		after := slices.Clone(locked)
		after[slices.IndexFunc(after, func(a domain.User) bool { return a.ID == userID })] = next
		if domain.WouldLeaveNoAdmin(locked, after) {
			return nil, nil, domain.Err(domain.CodeLastAdmin, domain.LastAdminMessage)
		}
		if next.DirectoryActive == u.DirectoryActive {
			return nil, nil, nil
		}
		return []DirectoryWrite{{After: next, Change: change}}, directoryAudit(userID, facts), nil
	})
}

func directoryView(u domain.User) DirectoryView {
	return DirectoryView{
		UserID: u.ID, Sub: u.OIDCSub, Name: u.Name, Email: u.Email, Groups: domain.CopyGroups(u.Groups),
		Active: u.DirectoryActive, DirectoryManaged: u.DirectoryManaged,
	}
}

// DirectoryPersonOf reads a person (linked or not) for the directory; a service account or an
// unknown id is not_found.
func DirectoryPersonOf(ctx context.Context, deps Deps, userID string) (DirectoryView, error) {
	u, err := deps.Users.FindByID(ctx, userID)
	if err != nil {
		return DirectoryView{}, err
	}
	if u == nil || domain.IsServiceAccount(u) {
		return DirectoryView{}, errUserNotFound()
	}
	return directoryView(*u), nil
}

// DirectoryPeopleOf reads several people (linked or not) for the directory in one read, by user id:
// service accounts and unknown ids are left out (never nil).
func DirectoryPeopleOf(ctx context.Context, deps Deps, ids []string) (map[string]DirectoryView, error) {
	users, err := deps.Users.FindByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]DirectoryView, len(users))
	for _, u := range users {
		if !domain.IsServiceAccount(&u) {
			out[u.ID] = directoryView(u)
		}
	}
	return out, nil
}

// DirectoryPersonBySub reads the person with that exact subject; nil when there is none (or it is
// a service account's).
func DirectoryPersonBySub(ctx context.Context, deps Deps, sub string) (*DirectoryView, error) {
	u, err := deps.Users.FindBySub(ctx, sub)
	if err != nil || u == nil || domain.IsServiceAccount(u) {
		return nil, err
	}
	v := directoryView(*u)
	return &v, nil
}
