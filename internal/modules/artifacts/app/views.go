package app

import (
	"context"
	"slices"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// VersionView is a version as the interfaces show it. Number is 0 until the version is published.
// AuthorName is the author's name as identity knows it (nil when it does not); only the queries
// that say so fill it. A version imported from another registry whose author matched no user has
// no AuthorID (""; REST and JSON show `authorId: ""`): its AuthorName is the name that registry
// recorded, whatever the query.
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
	AuthorName   *string
	Message      *string
	RestoredFrom *int
	SourceCommit *string
	ReviewerID   *string
	ReviewNote   *string
	CreatedAt    time.Time
	PublishedAt  *time.Time
	// Checks is the outcome of the content checks: only CreateArtifact and SubmitVersion fill it
	// (CheckVersion answers for a stored version).
	Checks *domain.CheckReport
}

// ArtifactView is an artifact with its current version and, when the viewer may see it, the
// pending one. Current is nil while nothing is published. Name and Description summarise it: those
// of the current version, else of the pending one shown, else empty.
type ArtifactView struct {
	Kind              domain.Kind
	Slug              string
	FolderSlug        string
	FolderName        string
	Name, Description string
	Status            domain.Status
	Current           *VersionView
	Pending           *VersionView
	// Rejected is the viewer's own rejected version (LastRejected), whoever they are: administrators
	// and reviewers are not shown another person's. Only GetArtifact fills it.
	Rejected  *RejectedView
	Source    *domain.Source
	UpdatedAt time.Time
	// Revision grows with every change of the artifact; 0 (not told) for who may not publish into
	// its folder.
	Revision int
}

// RejectedView is a rejected version as its author reads it again. ReviewerName is nil when identity
// does not know who rejected it.
type RejectedView struct {
	VersionView
	ReviewerName *string
	RejectedAt   time.Time
}

// ArtifactSummary is an artifact in a listing, without its versions' contents. Version is the
// current one's number, 0 while nothing is published; HasPending is whether the viewer may see a
// pending version; Name and Description are as in ArtifactView.
type ArtifactSummary struct {
	Kind                   domain.Kind
	Slug                   string
	FolderSlug, FolderName string
	Name, Description      string
	Status                 domain.Status
	Version                int
	HasPending             bool
	UpdatedAt              time.Time
}

// ReviewItem is an artifact waiting for a review and the version to review (plan 03 adds the diff
// against the current version).
type ReviewItem struct {
	Artifact ArtifactView
	Pending  VersionView
}

func toVersionView(v domain.Version) VersionView {
	out := VersionView{
		ID: v.ID, Number: v.Number, State: v.State, BaseVersion: v.BaseVersion,
		Name: v.Parsed.Name, Description: v.Parsed.Description, Fields: v.Parsed.Fields,
		Files: v.Manifest.Entries(), AuthorID: v.AuthorID, Message: v.Message,
		RestoredFrom: v.RestoredFrom, SourceCommit: v.SourceCommit, ReviewerID: v.ReviewerID, ReviewNote: v.ReviewNote,
		CreatedAt: v.CreatedAt, PublishedAt: v.PublishedAt,
	}
	if v.AuthorID == "" && v.RecordedAuthor != nil {
		name := *v.RecordedAuthor
		out.AuthorName = &name
	}
	return out
}

func versionViewPtr(v *domain.Version) *VersionView {
	if v == nil {
		return nil
	}
	out := toVersionView(*v)
	return &out
}

// visiblePending is the pending version of the artifact if the principal may see it: its author,
// those who may review in the folder and administrators; nil otherwise (or without one).
func visiblePending(a *domain.Artifact, f *domain.Folder, p Principal) *domain.Version {
	pending := a.Pending()
	if pending != nil && (pending.AuthorID == p.UserID || f.Policy().CanReview(actorOf(p))) {
		return pending
	}
	return nil
}

// knowsArtifact reports whether the principal, who sees the folder, may know the artifact exists:
// always once it has a published version. Before that only administrators, those who may review
// in the folder while a version is pending (visiblePending) and the author of any of its versions
// (pending, or rejected: the author may resubmit). For anyone else it is absent from listings and
// a read by slug is the not_found of a missing one. Only that last case reads the repository.
func knowsArtifact(ctx context.Context, deps Deps, a *domain.Artifact, f *domain.Folder, p Principal) (bool, error) {
	if knownWithoutLookup(a, f, p) {
		return true, nil
	}
	authored, err := authoredAmong(ctx, deps, []string{a.ID()}, p)
	return authored[a.ID()], err
}

// knownWithoutLookup is knowsArtifact's answer when it needs no repository read: a published
// version, an administrator, or a pending version the principal may see.
func knownWithoutLookup(a *domain.Artifact, f *domain.Folder, p Principal) bool {
	return a.Current() != nil || actorOf(p).Admin || visiblePending(a, f, p) != nil
}

// authoredAmong is which of the artifacts (by id) the principal wrote a version of, in any state:
// one repository call for all of them, none for nobody signed in by id or no ids.
func authoredAmong(ctx context.Context, deps Deps, ids []string, p Principal) (map[string]bool, error) {
	if p.UserID == "" || len(ids) == 0 {
		return map[string]bool{}, nil
	}
	return deps.Artifacts.AuthoredAmong(ctx, ids, p.UserID)
}

// toArtifactView shows the artifact in its folder. The pending version is part of it only for its
// author, for those who may review in the folder and for administrators.
func toArtifactView(a *domain.Artifact, f *domain.Folder, p Principal) ArtifactView {
	v := ArtifactView{
		Kind: a.Kind(), Slug: a.Slug(), FolderSlug: f.Slug(), FolderName: f.Name(), Status: a.Status(),
		Current: versionViewPtr(a.Current()), Source: a.Source(), UpdatedAt: a.State().UpdatedAt,
	}
	v.Pending = versionViewPtr(visiblePending(a, f, p))
	if f.Policy().CanPublish(actorOf(p)) {
		v.Revision = a.LoadedRevision()
	}
	for _, shown := range []*VersionView{v.Current, v.Pending} {
		if shown != nil {
			v.Name, v.Description = shown.Name, shown.Description
			break
		}
	}
	return v
}

// withAuthorNames fills AuthorName of every view with one People.Names call over their author
// ids; an author identity does not know keeps a nil name. A view without an author id (an
// imported version's recorded author) is not looked up and keeps its recorded name.
func withAuthorNames(ctx context.Context, deps Deps, views ...*VersionView) error {
	var ids []string
	for _, v := range views {
		if v != nil && v.AuthorID != "" && !slices.Contains(ids, v.AuthorID) {
			ids = append(ids, v.AuthorID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	names, err := deps.People.Names(ctx, ids)
	if err != nil {
		return err
	}
	for _, v := range views {
		if v == nil || v.AuthorID == "" {
			continue
		}
		if name, ok := names[v.AuthorID]; ok {
			v.AuthorName = &name
		}
	}
	return nil
}
