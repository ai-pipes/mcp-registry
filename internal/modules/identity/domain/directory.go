package domain

import (
	"slices"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// The directory rules: a person an identity provider keeps through SCIM (DirectoryManaged) has
// their name, email, groups, role and being enabled from the provider while the directory mode is
// on (IDPOwns). They apply only to such people.

// CodeLastAdmin refuses a directory change that would leave no active admin (LastAdminMessage).
const CodeLastAdmin = "conflict"

// LastAdminMessage is the text of the CodeLastAdmin refusal.
const LastAdminMessage = "the change would leave no active admin"

// DirectoryVia is the meta value via of the records the directory's changes write.
const DirectoryVia = "scim"

// EffectiveDisabled is whether a directory-managed person is disabled: an admin blocked them, or
// the provider deactivated them. Each source lifts only itself.
func EffectiveDisabled(blocked, directoryActive bool) bool { return blocked || !directoryActive }

// keepsTheGatewayRunning is whether u counts towards the active admins the last-admin guard
// keeps: an enabled, unblocked admin whose access is not suspended.
func keepsTheGatewayRunning(u User) bool { return IsActiveAdmin(&u) && !u.Blocked }

// WouldLeaveNoAdmin is the last-admin guard: before holds the rows a change touches together with
// every active admin, after the same rows as the change leaves them. It is true when before had an
// active admin and after has none (a gateway that had none is not refused for staying so).
func WouldLeaveNoAdmin(before, after []User) bool {
	return slices.ContainsFunc(before, keepsTheGatewayRunning) && !slices.ContainsFunc(after, keepsTheGatewayRunning)
}

// DirectoryGroupNames are the groups the directory sends for a person: trimmed, empty names and
// repeats dropped, in the order given. A local: name is refused (those are the gateway's own). An ar:
// name (those come from the agents registry) is dropped instead: a set recomputed from groups stored
// before the prefix was reserved must still apply, or a removal it carries would be lost.
func DirectoryGroupNames(in []string) ([]string, *Error) {
	out := []string{}
	for _, raw := range in {
		g := kernel.JSTrim(raw)
		if g == "" || IsEcosystemGroup(g) || slices.Contains(out, g) {
			continue
		}
		if IsLocalGroup(g) {
			return nil, Err(CodeInvalidInput, "groups: local groups are managed in the gateway, not by the directory")
		}
		out = append(out, g)
	}
	return out, nil
}

// DirectoryProfile is a person's name and email as the directory sends them: the name trimmed and
// required, the email trimmed, an empty one none.
func DirectoryProfile(name string, email *string) (string, *string, *Error) {
	name = kernel.JSTrim(name)
	if name == "" {
		return "", nil, Err(CodeInvalidInput, "name must not be blank")
	}
	if email == nil {
		return name, nil, nil
	}
	e := kernel.JSTrim(*email)
	if e == "" {
		return name, nil, nil
	}
	return name, &e, nil
}

// DirectoryCreated is the record of a person the directory created.
func DirectoryCreated(sub string, active bool) AuditFact {
	return AuditFact{Action: "user.create", Meta: map[string]any{"sub": sub, "via": DirectoryVia, "active": active}}
}

// DirectoryLinked is the record of an existing person the directory took over (same subject).
func DirectoryLinked(sub string) AuditFact {
	return AuditFact{Action: "user.directory_linked", Meta: map[string]any{"sub": sub}}
}

// DirectoryUnlinked is the record of an admin (or the operator) taking a person back from the
// directory.
func DirectoryUnlinked(sub string) AuditFact {
	return AuditFact{Action: "user.directory_unlinked", Meta: map[string]any{"sub": sub}}
}

// NotLinkedMessage is the not_found text for a person the directory does not keep.
const NotLinkedMessage = "user is not linked to the identity provider"

// PlanDirectoryLink is u as the directory takes them over with its active flag: directory-managed,
// an earlier disable (an admin's) kept as a block the directory cannot lift, and the directory's
// flag applied as PlanDirectoryActive applies it (an inactive person is disabled now, with
// user.disable {via: scim}). Linking never enables anyone, and leaves the groups the sign-in's
// until the directory sets them (DirectoryGroupsSet false).
func PlanDirectoryLink(u User, active bool) (User, ActiveChange, []AuditFact) {
	u.DirectoryManaged = true
	u.DirectoryGroupsSet = false
	u.Blocked = u.Blocked || u.Disabled
	return PlanDirectoryActive(u, active)
}

// PlanDirectoryProfile is u with the directory's name and email (already DirectoryProfile) and
// user.profile_changed {fields} naming what changed; nothing changed is no record.
func PlanDirectoryProfile(u User, name string, email *string) (User, []AuditFact) {
	var fields []string
	if u.Name != name {
		fields = append(fields, "name")
	}
	if !sameEmail(u.Email, email) {
		fields = append(fields, "email")
	}
	if fields == nil {
		return u, nil
	}
	u.Name = name
	u.Email = email
	return u, []AuditFact{{Action: "user.profile_changed", Meta: map[string]any{"fields": fields}}}
}

func sameEmail(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// PlanDirectoryGroups is u with the directory's groups (already DirectoryGroupNames), marked as the
// directory's (DirectoryGroupsSet, also for an empty set): the role
// follows the group policy on the new set (admin group: admin, else member). A person who had
// access and loses it is suspended at now (auth.access_suspended {reason: scim}), as a refused
// sign-in suspends; a suspended person whose new set gives access is restored
// (auth.access_restored {via: scim}) whenever the new set gives access, also when the old one gave it
// already (a suspension set before the person was linked is never left stuck). A person who had no
// access and still has none is not suspended. user.role_changed and user.groups_changed are written as at a sign-in.
func PlanDirectoryGroups(u User, groups []string, policy GroupPolicy, now time.Time) (User, []AuditFact) {
	before := u
	_, hadAccess := AccessFor(u.Groups, policy)
	_, ok := AccessFor(groups, policy)
	role := DirectoryRole(groups, policy)
	u.Groups = CopyGroups(groups)
	u.Role = role
	u.DirectoryGroupsSet = true
	facts := LoginChanges(&before, u)
	switch {
	case !ok && hadAccess && u.AccessSuspendedAt == nil:
		at := now
		u.AccessSuspendedAt = &at
		facts = append(facts, AuditFact{Action: "auth.access_suspended", Meta: map[string]any{"reason": DirectoryVia}})
	case ok && u.AccessSuspendedAt != nil:
		u.AccessSuspendedAt = nil
		facts = append(facts, AuditFact{Action: "auth.access_restored", Meta: map[string]any{"via": DirectoryVia}})
	}
	return u, facts
}

// ActiveChange is what the directory's active flag does to a person's being enabled.
type ActiveChange int

// The three outcomes of PlanDirectoryActive.
const (
	// ActiveUnchanged leaves the person as enabled or disabled as they were.
	ActiveUnchanged ActiveChange = iota
	// ActiveDisables disables the person: the whole disable (sessions, tokens, links, grants, the
	// event) goes with it.
	ActiveDisables
	// ActiveEnables enables the person; nothing ended is restored.
	ActiveEnables
)

// PlanDirectoryActive is u with the directory's active flag and Disabled recomputed by
// EffectiveDisabled; the change says whether that disables (user.disable {via: scim}) or enables
// (user.enable {via: scim}) them. A block holds them disabled whatever the directory says.
func PlanDirectoryActive(u User, active bool) (User, ActiveChange, []AuditFact) {
	wasDisabled := u.Disabled
	u.DirectoryActive = active
	u.Disabled = EffectiveDisabled(u.Blocked, active)
	switch {
	case u.Disabled && !wasDisabled:
		return u, ActiveDisables, []AuditFact{{Action: "user.disable", Meta: map[string]any{"via": DirectoryVia}}}
	case !u.Disabled && wasDisabled:
		return u, ActiveEnables, []AuditFact{{Action: "user.enable", Meta: map[string]any{"via": DirectoryVia}}}
	}
	return u, ActiveUnchanged, nil
}

// ErrDirectoryManaged refuses an edit of what the identity provider owns for a directory-managed
// person (name, email, groups, role, being enabled): those change only through the directory.
func ErrDirectoryManaged() *Error {
	return Err(CodeDirectoryManaged, "managed by the identity provider: change it there")
}

// PlanBlock is a directory-managed u with an admin's block set or lifted and Disabled recomputed by
// EffectiveDisabled: the block is the admin's own source of being disabled, which the directory
// never lifts, and lifting it leaves a person the directory deactivated disabled. The change says
// whether that disables (the whole disable goes with it) or enables them.
func PlanBlock(u User, blocked bool) (User, ActiveChange) {
	wasDisabled := u.Disabled
	u.Blocked = blocked
	u.Disabled = EffectiveDisabled(blocked, u.DirectoryActive)
	switch {
	case u.Disabled && !wasDisabled:
		return u, ActiveDisables
	case !u.Disabled && wasDisabled:
		return u, ActiveEnables
	}
	return u, ActiveUnchanged
}

// IDPOwns is whether the identity provider owns u now: u is directory-managed and the directory
// mode is on (the scim extension switches it on when it serves /scim/v2). With the mode off a
// linked person is treated as anyone else (the link mark stays, so turning the mode on again makes
// the provider the owner again). Every "the provider owns it" rule asks this, never the mark alone.
func IDPOwns(u *User, directoryMode bool) bool {
	return directoryMode && u != nil && u.DirectoryManaged
}

// DirectoryOwnsGroups is whether the directory owns u's groups, role and access suspension now: the
// provider owns u (IDPOwns) and the directory has set their groups (DirectoryGroupsSet). An adopted
// person keeps following the sign-in claim until the first group push names them, so nobody is
// frozen on the groups of their last sign-in when the provider assigns people individually.
func DirectoryOwnsGroups(u *User, directoryMode bool) bool {
	return IDPOwns(u, directoryMode) && u.DirectoryGroupsSet
}

// SignInAccess is the group policy's verdict on a sign-in whose claim carries claimGroups, for the
// person existing as stored (nil: unknown). A person whose groups the directory owns (DirectoryOwnsGroups) is judged on their
// stored groups under the current policy, and the role is what that policy gives them now (a stored
// role is never trusted: the policy may have changed since the directory wrote it); the claim's
// groups are ignored, the directory owns them. Such a person whose access is suspended is refused:
// the directory lifts its own suspensions. Anyone else is judged on the claim (AccessFor).
func SignInAccess(existing *User, claimGroups []string, policy GroupPolicy, directoryMode bool) (Role, bool) {
	if !DirectoryOwnsGroups(existing, directoryMode) {
		return AccessFor(claimGroups, policy)
	}
	if existing.AccessSuspendedAt != nil {
		return "", false
	}
	return AccessFor(existing.Groups, policy)
}

// DirectoryRole is the role the policy gives a directory-managed person's groups: admin with the
// admin group, else member (also without access, which the login group decides).
func DirectoryRole(groups []string, policy GroupPolicy) Role {
	if role, ok := AccessFor(groups, policy); ok {
		return role
	}
	return RoleMember
}
