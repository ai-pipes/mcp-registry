package app

import (
	"context"
	"fmt"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// actorOf is the principal as access rules see them.
func actorOf(p Principal) kernel.Actor {
	return kernel.Actor{UserID: p.UserID, Groups: p.Groups, Admin: p.Role == identity.RoleAdmin}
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

// loadFolder reads a folder; an unknown slug is not_found.
func loadFolder(ctx context.Context, deps Deps, slug string) (*domain.Folder, error) {
	f, err := deps.Folders.FindBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	if f == nil {
		return nil, kernel.NewDomainError(domain.CodeNotFound, fmt.Sprintf("folder %q not found", slug))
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
		return nil, nil, kernel.NewDomainError(domain.CodeArchived, fmt.Sprintf("folder %q is archived", f.Slug()))
	}
	return a, f, nil
}

// publishableArtifact is visibleArtifact for a change: the principal must also be allowed to
// publish into the folder (forbidden, as the folder is visible to them).
func publishableArtifact(ctx context.Context, deps Deps, p Principal, kind domain.Kind, slug string) (*domain.Artifact, *domain.Folder, error) {
	a, f, err := visibleArtifact(ctx, deps, p, kind, slug, false)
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
