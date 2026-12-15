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

// ApproveVersion publishes the pending version as the next number. A reviewer may not approve
// their own version (an admin may).
func ApproveVersion(ctx context.Context, deps Deps, cmd ReviewCommand) (VersionView, error) {
	return review(ctx, deps, cmd, "artifact.approve", false, func(a *domain.Artifact, rp domain.ReviewParams) (*domain.Version, error) {
		if isPendingAuthor(a, cmd) && cmd.Role != identity.RoleAdmin {
			return nil, kernel.NewDomainError(domain.CodeForbidden, "you cannot approve your own version")
		}
		v, err := a.Approve(rp)
		if err != nil {
			return nil, err
		}
		return v, refuseStored(ctx, deps, cmd.Kind, v)
	})
}

// RejectVersion rejects the pending version; the current one stays. Besides the reviewers, the
// author of the pending version may reject (withdraw) it, also after the folder stopped requiring
// review.
func RejectVersion(ctx context.Context, deps Deps, cmd ReviewCommand) (VersionView, error) {
	return review(ctx, deps, cmd, "artifact.reject", true, (*domain.Artifact).Reject)
}

// isPendingAuthor reports whether the principal wrote the pending version the command names.
func isPendingAuthor(a *domain.Artifact, cmd ReviewCommand) bool {
	pending := a.Pending()
	return pending != nil && pending.ID == cmd.VersionID && pending.AuthorID == cmd.UserID
}

func review(ctx context.Context, deps Deps, cmd ReviewCommand, action string, authorMay bool,
	decide func(*domain.Artifact, domain.ReviewParams) (*domain.Version, error),
) (VersionView, error) {
	a, f, err := visibleArtifact(ctx, deps, cmd.Principal, cmd.Kind, cmd.Slug, true)
	if err != nil {
		return VersionView{}, err
	}
	if err := checkText("note", cmd.Note); err != nil {
		return VersionView{}, err
	}
	withdrawal := authorMay && isPendingAuthor(a, cmd)
	if !withdrawal && !f.Policy().CanReview(actorOf(cmd.Principal)) {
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
