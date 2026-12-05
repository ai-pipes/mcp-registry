package app

import (
	"context"
	"slices"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// Local groups (domain.LocalGroupName) are kept by the gateway: an admin creates one, sets its
// members (people and service accounts), and server access lists name it like a provider group.
// Every use case here is for admins only; each write carries its audit record to the repository's
// transaction (group.create, group.delete, group.members).

func adminOnly(p domain.Principal) error {
	if !domain.IsAdmin(p) {
		return domain.Err(domain.CodeForbidden, "admin only")
	}
	return nil
}

func errGroupNotFound() *domain.Error { return domain.Err(domain.CodeNotFound, "group not found") }

// CreateGroup creates the local group name (domain.LocalGroupName: invalid_input otherwise) with no
// members; a taken name is group_exists. Audited as group.create {name}, the group as the target.
func CreateGroup(ctx context.Context, deps Deps, p domain.Principal, name string) (LocalGroup, error) {
	if err := adminOnly(p); err != nil {
		return LocalGroup{}, err
	}
	clean, derr := domain.LocalGroupName(name)
	if derr != nil {
		return LocalGroup{}, derr
	}
	g, created, err := deps.Groups.Create(ctx, clean, deps.Clock.Now(), func(stored LocalGroup) []kernel.AuditEntry {
		return []kernel.AuditEntry{{ActorID: ptr(p.UserID), Action: "group.create", Target: ptr(stored.ID), Meta: map[string]any{"name": stored.Name}}}
	})
	if err != nil {
		return LocalGroup{}, err
	}
	if !created {
		return LocalGroup{}, domain.Err(domain.CodeGroupExists, `a group named "`+clean+`" already exists`)
	}
	return g, nil
}

// DeleteGroup deletes a local group and every membership of it (the members lose the name at their
// next request); an unknown id is not_found. Audited as group.delete {name}.
func DeleteGroup(ctx context.Context, deps Deps, p domain.Principal, id string) error {
	if err := adminOnly(p); err != nil {
		return err
	}
	found, err := deps.Groups.Delete(ctx, id, func(deleted LocalGroup) []kernel.AuditEntry {
		return []kernel.AuditEntry{{ActorID: ptr(p.UserID), Action: "group.delete", Target: ptr(deleted.ID), Meta: map[string]any{"name": deleted.Name}}}
	})
	if err != nil {
		return err
	}
	if !found {
		return errGroupNotFound()
	}
	return nil
}

// SetGroupMembers replaces the members of a local group with userIDs (repeats dropped, at most
// domain.LocalGroupMembersMax): an unknown group is not_found, an id that is neither a person nor a
// service account invalid_input `members: unknown user <id>`. Audited as group.members {name,
// added, removed} (sorted ids), also when nothing changed.
func SetGroupMembers(ctx context.Context, deps Deps, p domain.Principal, id string, userIDs []string) error {
	if err := adminOnly(p); err != nil {
		return err
	}
	members, derr := domain.UniqueMembers(userIDs)
	if derr != nil {
		return derr
	}
	_, err := deps.Groups.SetMembers(ctx, id, members, func(r MembersReplaced) []kernel.AuditEntry {
		return []kernel.AuditEntry{membersRecord(ptr(p.UserID), id, r.Name, r.Added, r.Removed)}
	})
	return err
}

// membersRecord is group.members of the group id: who was added and removed, by actor (nil: the CLI).
func membersRecord(actor *string, id, name string, added, removed []string) kernel.AuditEntry {
	return kernel.AuditEntry{
		ActorID: actor, Action: "group.members", Target: ptr(id),
		Meta: map[string]any{"name": name, "added": added, "removed": removed},
	}
}

// ListGroups returns every local group with its members, by name.
func ListGroups(ctx context.Context, deps Deps, p domain.Principal) ([]LocalGroup, error) {
	if err := adminOnly(p); err != nil {
		return nil, err
	}
	return deps.Groups.List(ctx)
}

// KnownGroups lists the group names an admin may grant a server to: every local group and every
// group an enabled person or service account has, sorted, at most domain.KnownGroupsMax.
func KnownGroups(ctx context.Context, deps Deps, p domain.Principal) ([]string, error) {
	if err := adminOnly(p); err != nil {
		return nil, err
	}
	return deps.Groups.KnownGroups(ctx, domain.KnownGroupsMax)
}

// localGroupNames checks the local groups an operator names (create-user --group), in the order
// given and without repeats.
func localGroupNames(names []string) ([]string, error) {
	out := make([]string, 0, len(names))
	for _, n := range names {
		clean, derr := domain.LocalGroupName(n)
		if derr != nil {
			return nil, derr
		}
		if !slices.Contains(out, clean) {
			out = append(out, clean)
		}
	}
	return out, nil
}

// joinLocalGroups adds the person to each group, creating the ones that do not exist; the person
// stays in every other group. The operator's act: no actor, group.create for a new group and
// group.members {added: [the person]} when they were not a member.
func joinLocalGroups(ctx context.Context, deps Deps, userID string, names []string) error {
	for _, name := range names {
		if _, err := deps.Groups.AddMember(ctx, name, userID, deps.Clock.Now(), func(r MemberAdded) []kernel.AuditEntry {
			var out []kernel.AuditEntry
			if r.Created {
				out = append(out, kernel.AuditEntry{Action: "group.create", Target: ptr(r.GroupID), Meta: map[string]any{"name": r.Name}})
			}
			if r.Added {
				out = append(out, membersRecord(nil, r.GroupID, r.Name, []string{userID}, []string{}))
			}
			return out
		}); err != nil {
			return err
		}
	}
	return nil
}
