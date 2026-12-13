package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// actorOf is the principal as access rules see them. A person the identity provider owns
// (Principal.ProviderOwned) is matched by groups only: a grant by name (Access.Users) does not
// apply to them (owner decision of 2026-12-12, as the catalog's). Authorship checks compare
// Principal.UserID, not this actor.
func actorOf(p Principal) kernel.Actor {
	userID := p.UserID
	if p.ProviderOwned {
		userID = ""
	}
	return kernel.Actor{UserID: userID, Groups: p.Groups, Admin: p.Role == identity.RoleAdmin}
}

// checkPeople refuses accesses that name a person identity does not know: invalid_access
// `unknown user <id>` for the first one, in the order of next. Only the people named in none of
// stored (the accesses being replaced) are looked up, in one call, so a person granted earlier
// never blocks an unrelated edit.
func checkPeople(ctx context.Context, deps Deps, stored, next []kernel.Access) error {
	granted := map[string]bool{}
	for _, a := range stored {
		for _, id := range a.Users {
			granted[id] = true
		}
	}
	var added []string
	for _, a := range next {
		for _, id := range a.Users {
			if !granted[id] && !slices.Contains(added, id) {
				added = append(added, id)
			}
		}
	}
	if len(added) == 0 {
		return nil
	}
	existing, err := deps.People.Existing(ctx, added)
	if err != nil {
		return err
	}
	for _, id := range added {
		if !slices.Contains(existing, id) {
			return kernel.NewDomainError(domain.CodeInvalidAccess, "unknown user "+id)
		}
	}
	return nil
}

// requireAdmin refuses everybody but an administrator with forbidden.
func requireAdmin(p Principal) error {
	if p.Role != identity.RoleAdmin {
		return kernel.NewDomainError(domain.CodeForbidden, "only an administrator may do this")
	}
	return nil
}

// auditOf is one audit record about the acting person. The use case hands it to the repository
// with the change, which writes both in one transaction.
func auditOf(p Principal, action, target string, meta map[string]any) kernel.AuditEntry {
	actor, tgt := p.UserID, target
	return kernel.AuditEntry{ActorID: &actor, Action: action, Target: &tgt, Meta: meta}
}

func notFound(what, slug string) error {
	return kernel.NewDomainError(domain.CodeNotFound, fmt.Sprintf("%s %q not found", what, slug))
}

// archivedFolder refuses a change in (or into) an archived folder.
func archivedFolder(f *domain.Folder) error {
	return kernel.NewDomainError(domain.CodeArchived, fmt.Sprintf("folder %q is archived", f.Slug()))
}

// loadFolder reads a folder; an unknown slug is not_found.
func loadFolder(ctx context.Context, deps Deps, slug string) (*domain.Folder, error) {
	f, err := deps.Folders.FindBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	if f == nil {
		return nil, notFound("folder", slug)
	}
	return f, nil
}

// visibleFolder reads a folder the principal may see; a hidden one is not_found, the same as a
// missing one.
func visibleFolder(ctx context.Context, deps Deps, p Principal, slug string) (*domain.Folder, error) {
	f, err := deps.Folders.FindBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	if f == nil || !f.Policy().CanSee(actorOf(p)) {
		return nil, notFound("folder", slug)
	}
	return f, nil
}

// visibleArtifact reads an artifact of the kind together with its folder; one the principal may
// not see is not_found, so a hidden artifact cannot be told from a missing one. With active set,
// an artifact in an archived folder is refused with archived.
func visibleArtifact(ctx context.Context, deps Deps, p Principal, kind domain.Kind, slug string, active bool) (*domain.Artifact, *domain.Folder, error) {
	if _, err := domain.SpecFor(kind); err != nil {
		return nil, nil, err
	}
	a, err := deps.Artifacts.FindBySlug(ctx, kind, slug)
	if err != nil {
		return nil, nil, err
	}
	if a == nil {
		return nil, nil, notFound(string(kind), slug)
	}
	f, err := deps.Folders.FindByID(ctx, a.FolderID())
	if err != nil {
		return nil, nil, err
	}
	if f == nil || !f.Policy().CanSee(actorOf(p)) {
		return nil, nil, notFound(string(kind), slug)
	}
	if active && f.Status() == domain.FolderArchived {
		return nil, nil, archivedFolder(f)
	}
	return a, f, nil
}

// publishableArtifact is visibleArtifact for a change: the principal must also be allowed to
// publish into the folder (forbidden, as the folder is visible to them).
func publishableArtifact(ctx context.Context, deps Deps, p Principal, kind domain.Kind, slug string, active bool) (*domain.Artifact, *domain.Folder, error) {
	a, f, err := visibleArtifact(ctx, deps, p, kind, slug, active)
	if err != nil {
		return nil, nil, err
	}
	if !f.Policy().CanPublish(actorOf(p)) {
		return nil, nil, forbiddenIn(f, "publish")
	}
	return a, f, nil
}

func forbiddenIn(f *domain.Folder, what string) error {
	return kernel.NewDomainError(domain.CodeForbidden, fmt.Sprintf("you may not %s in folder %q", what, f.Slug()))
}

// targetOf is the audit target of an artifact: "<kind>/<slug>".
func targetOf(a *domain.Artifact) string { return string(a.Kind()) + "/" + a.Slug() }
