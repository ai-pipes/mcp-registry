package app

import (
	"context"
	"fmt"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// isAdmin reports whether the principal acts as an administrator. An agent of the agents registry
// (a call token) never does, whatever role its account has; folder rules for members apply to it.
func isAdmin(p Principal) bool {
	return p.Role == identity.RoleAdmin && p.Via != identity.ViaCallToken
}

// actorOf is the principal as access rules see them. A person the identity provider owns
// (Principal.ProviderOwned) is matched by groups only: a grant by name (Access.Users) does not
// apply to them (owner decision of 2026-12-12, as the catalog's). Authorship checks compare
// Principal.UserID, not this actor.
func actorOf(p Principal) kernel.Actor {
	userID := p.UserID
	if p.ProviderOwned {
		userID = ""
	}
	return kernel.Actor{UserID: userID, Groups: p.Groups, Admin: isAdmin(p)}
}

// checkPeople refuses accesses that name a person identity does not know: invalid_access
// `unknown user <id>` for the first one, in the order of next; only the people named in none of
// stored (the accesses being replaced) are looked up (kernel.CheckPeople, the catalog's rule too).
func checkPeople(ctx context.Context, deps Deps, stored, next []kernel.Access) error {
	return kernel.CheckPeople(ctx, deps.People, stored, next)
}

// requireAdmin refuses everybody but an administrator with forbidden.
func requireAdmin(p Principal) error {
	if !isAdmin(p) {
		return kernel.NewDomainError(domain.CodeForbidden, "only an administrator may do this")
	}
	return nil
}

// requireSession refuses, with forbidden, a principal that did not come with a signed-in session
// (an `sk_` or OAuth token's): the same text as the REST SessionOnly guard.
func requireSession(p Principal) error {
	if p.Via != identity.ViaSession {
		return kernel.NewDomainError(domain.CodeForbidden, "this action needs a signed-in session")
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
// not see (its folder is hidden, or knowsArtifact says no) is not_found, so a hidden artifact
// cannot be told from a missing one. With active set,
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
	if known, err := knowsArtifact(ctx, deps, a, f, p); err != nil || !known {
		if err != nil {
			return nil, nil, err
		}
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
