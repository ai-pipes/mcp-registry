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
