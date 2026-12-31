package app

import (
	"context"
	"fmt"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// ownRejected is the principal's rejected version of the artifact (LastRejected), or nil. Their role
// gives nothing here: the note and the text are for the author.
func ownRejected(ctx context.Context, deps Deps, a *domain.Artifact, p Principal) (*domain.Version, error) {
	if p.UserID == "" {
		return nil, nil
	}
	return deps.Artifacts.LastRejected(ctx, a.ID(), p.UserID)
}

// rejectedView is ownRejected as GetArtifact shows it, with the reviewer's name; the author's is left
// to withAuthorNames.
func rejectedView(ctx context.Context, deps Deps, a *domain.Artifact, p Principal) (*RejectedView, error) {
	if pending := a.Pending(); pending != nil && pending.AuthorID == p.UserID {
		return nil, nil // they sent another; and one decided since a was loaded is not shown as both
	}
	v, err := ownRejected(ctx, deps, a, p)
	if err != nil || v == nil {
		return nil, err
	}
	out := RejectedView{VersionView: toVersionView(*v), RejectedAt: *v.RejectedAt}
	names, err := deps.People.Names(ctx, []string{*v.ReviewerID})
	if err != nil {
		return nil, err
	}
	if name, ok := names[*v.ReviewerID]; ok {
		out.ReviewerName = &name
	}
	return &out, nil
}

// rejectedVersion is ownRejected when it is the version id. Another person's, one that is no longer
// the last and one that never was are the same not_found, which does not repeat the id.
func rejectedVersion(ctx context.Context, deps Deps, a *domain.Artifact, p Principal, id string) (*domain.Version, error) {
	v, err := ownRejected(ctx, deps, a, p)
	if err != nil {
		return nil, err
	}
	if v == nil || v.ID != id {
		return nil, kernel.NewDomainError(domain.CodeNotFound, fmt.Sprintf("%s %q has no such rejected version", a.Kind(), a.Slug()))
	}
	return v, nil
}
