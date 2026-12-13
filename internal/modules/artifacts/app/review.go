package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// ReviewCommand approves or rejects the pending version VersionID of an artifact.
type ReviewCommand struct {
	Principal
	Kind            domain.Kind
	Slug, VersionID string
	Note            *string
}

// ApproveVersion publishes the pending version as the next number.
func ApproveVersion(ctx context.Context, deps Deps, cmd ReviewCommand) (VersionView, error) {
	return review(ctx, deps, cmd, "artifact.approve", func(a *domain.Artifact, rp domain.ReviewParams) (*domain.Version, error) {
		if pending := a.Pending(); pending != nil && pending.ID == rp.VersionID &&
			pending.AuthorID == cmd.UserID && cmd.Role != identity.RoleAdmin {
			return nil, kernel.NewDomainError(domain.CodeForbidden, "you cannot approve your own version")
		}
		return a.Approve(rp)
	})
}

// RejectVersion rejects the pending version; the current one stays.
func RejectVersion(ctx context.Context, deps Deps, cmd ReviewCommand) (VersionView, error) {
	return review(ctx, deps, cmd, "artifact.reject", (*domain.Artifact).Reject)
}

func review(ctx context.Context, deps Deps, cmd ReviewCommand, action string,
	decide func(*domain.Artifact, domain.ReviewParams) (*domain.Version, error),
) (VersionView, error) {
	a, f, err := visibleArtifact(ctx, deps, cmd.Principal, cmd.Kind, cmd.Slug, false)
	if err != nil {
		return VersionView{}, err
	}
	if !f.Policy().CanReview(actorOf(cmd.Principal)) {
		return VersionView{}, forbiddenIn(f, "review")
	}
	v, err := decide(a, domain.ReviewParams{VersionID: cmd.VersionID, ReviewerID: cmd.UserID, Note: cmd.Note, Now: deps.Clock.Now()})
	if err != nil {
		return VersionView{}, err
	}
	if err := writeChange(ctx, deps, cmd.Principal, a, nil, action, versionAudit(v)); err != nil {
		return VersionView{}, err
	}
	return toVersionView(*v), nil
}
