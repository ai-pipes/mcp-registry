package app

import (
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// VersionView is a version as the interfaces show it. Number is 0 until the version is published.
type VersionView struct {
	ID           string
	Number       int
	State        domain.VersionState
	BaseVersion  int
	Name         string
	Description  string
	Fields       map[string]any
	Files        []domain.ManifestEntry
	AuthorID     string
	Message      *string
	RestoredFrom *int
	CreatedAt    time.Time
	PublishedAt  *time.Time
}

// ArtifactView is an artifact with its current version and, when the viewer may see it, the
// pending one. Current is nil while nothing is published.
type ArtifactView struct {
	Kind       domain.Kind
	Slug       string
	FolderSlug string
	Status     domain.Status
	Current    *VersionView
	Pending    *VersionView
	Source     *domain.Source
	UpdatedAt  time.Time
}

// ReviewItem is an artifact waiting for a review and the version to review (plan 03 adds the diff
// against the current version).
type ReviewItem struct {
	Artifact ArtifactView
	Pending  VersionView
}

func toVersionView(v domain.Version) VersionView {
	return VersionView{
		ID: v.ID, Number: v.Number, State: v.State, BaseVersion: v.BaseVersion,
		Name: v.Parsed.Name, Description: v.Parsed.Description, Fields: v.Parsed.Fields,
		Files: v.Manifest.Entries(), AuthorID: v.AuthorID, Message: v.Message,
		RestoredFrom: v.RestoredFrom, CreatedAt: v.CreatedAt, PublishedAt: v.PublishedAt,
	}
}

func versionViewPtr(v *domain.Version) *VersionView {
	if v == nil {
		return nil
	}
	out := toVersionView(*v)
	return &out
}

// toArtifactView shows the artifact in its folder. The pending version is part of it only for its
// author, for those who may review in the folder and for administrators.
func toArtifactView(a *domain.Artifact, f *domain.Folder, p Principal) ArtifactView {
	v := ArtifactView{
		Kind: a.Kind(), Slug: a.Slug(), FolderSlug: f.Slug(), Status: a.Status(),
		Current: versionViewPtr(a.Current()), Source: a.Source(), UpdatedAt: a.State().UpdatedAt,
	}
	if pending := a.Pending(); pending != nil && (pending.AuthorID == p.UserID || f.Policy().CanReview(actorOf(p))) {
		v.Pending = versionViewPtr(pending)
	}
	return v
}
