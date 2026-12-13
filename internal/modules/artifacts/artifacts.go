package artifacts

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// The types other modules exchange with the artifacts module. They are aliases, so a value of one
// is a value of the module's own type.
type (
	// Principal is who is acting: the identity module's principal.
	Principal = app.Principal
	// Deps is what the use cases need; the composition fills it.
	Deps = app.Deps
	// Kind is the type of an artifact: skill or subagent.
	Kind = domain.Kind
	// Status is an artifact's lifecycle status.
	Status = domain.Status
	// VersionState is where a version is in its life.
	VersionState = domain.VersionState
	// ManifestEntry is one file of a version.
	ManifestEntry = domain.ManifestEntry
	// SourceRef is where an imported artifact lives upstream.
	SourceRef = domain.SourceRef
	// Source is an artifact's source plus the last version taken from upstream.
	Source = domain.Source
	// Artifact is the aggregate (CanSee takes one read from the repository).
	Artifact = domain.Artifact

	// FileInput is one file of a submission.
	FileInput = app.FileInput
	// CreateArtifactCommand creates an artifact.
	CreateArtifactCommand = app.CreateArtifactCommand
	// SubmitVersionCommand adds a version to an artifact.
	SubmitVersionCommand = app.SubmitVersionCommand
	// RestoreVersionCommand re-creates a published version as a new one.
	RestoreVersionCommand = app.RestoreVersionCommand
	// ArtifactCommand names an artifact.
	ArtifactCommand = app.ArtifactCommand
	// MoveArtifactCommand moves an artifact to another folder.
	MoveArtifactCommand = app.MoveArtifactCommand
	// ReviewCommand approves or rejects a pending version.
	ReviewCommand = app.ReviewCommand
	// VersionView is a version as the interfaces show it.
	VersionView = app.VersionView
	// ArtifactView is an artifact with its current (and maybe pending) version.
	ArtifactView = app.ArtifactView
	// IndexSource is what search indexes of a published artifact.
	IndexSource = app.IndexSource
	// ReviewItem is a pending version waiting for a review.
	ReviewItem = app.ReviewItem
)

// The kinds, the statuses and the version states.
const (
	KindSkill    = domain.KindSkill
	KindSubagent = domain.KindSubagent

	StatusActive   = domain.StatusActive
	StatusArchived = domain.StatusArchived

	StatePending   = domain.StatePending
	StatePublished = domain.StatePublished
	StateRejected  = domain.StateRejected
)

// The error codes the module answers with (kernel.DomainError.Code) that callers act on.
const (
	CodeNotFound        = domain.CodeNotFound
	CodeForbidden       = domain.CodeForbidden
	CodeExists          = domain.CodeExists
	CodeArchived        = domain.CodeArchived
	CodeVersionConflict = domain.CodeVersionConflict
	CodeNoPending       = domain.CodeNoPending
)

// The outbox events of the module that the search module reads with ParseArtifactEvent.
const (
	EventVersionPublished = domain.EventVersionPublished
	EventVersionSubmitted = domain.EventVersionSubmitted
	EventVersionRejected  = domain.EventVersionRejected
	EventArchived         = domain.EventArchived
	EventUnarchived       = domain.EventUnarchived
	EventMoved            = domain.EventMoved

	EventFolderPolicyChanged = domain.EventFolderPolicyChanged
	EventFolderArchived      = domain.EventFolderArchived
	EventFolderUnarchived    = domain.EventFolderUnarchived
)

// EventTypes lists every event type the module may write to the outbox (the outbox registry
// needs them).
func EventTypes() []string { return domain.EventTypes() }

// ArtifactEvent is what the search handlers read of an artifact event. Version is the published
// number (0 for events that carry none).
type ArtifactEvent struct {
	ArtifactID string
	Kind       Kind
	Slug       string
	Version    int
}

// ParseArtifactEvent reads the payload of an artifact event as it comes out of the outbox (JSON:
// numbers may be float64). ok is false when the id, the kind or the slug is missing or the kind
// is unknown.
func ParseArtifactEvent(payload map[string]any) (ev ArtifactEvent, ok bool) {
	id, idOK := payload["artifactId"].(string)
	kind, kindOK := payload["kind"].(string)
	slug, slugOK := payload["slug"].(string)
	if !idOK || !kindOK || !slugOK || id == "" || slug == "" {
		return ArtifactEvent{}, false
	}
	if _, err := domain.SpecFor(Kind(kind)); err != nil {
		return ArtifactEvent{}, false
	}
	ev = ArtifactEvent{ArtifactID: id, Kind: Kind(kind), Slug: slug}
	if raw, present := payload["version"]; present {
		switch n := raw.(type) {
		case int:
			ev.Version = n
		case int64:
			ev.Version = int(n)
		case float64:
			ev.Version = int(n)
		default:
			return ArtifactEvent{}, false
		}
	}
	return ev, true
}

// Service is the artifacts module's surface for the other modules and the interfaces. It holds the
// dependencies privately; build it once with New and share it.
type Service struct{ d app.Deps }

// New builds the service over the module's dependencies.
func New(d Deps) *Service { return &Service{d: d} }

// CreateArtifact creates an artifact in a folder; see app.CreateArtifact.
func (s *Service) CreateArtifact(ctx context.Context, cmd CreateArtifactCommand) (VersionView, error) {
	return app.CreateArtifact(ctx, s.d, cmd)
}

// SubmitVersion adds a version to an artifact; see app.SubmitVersion.
func (s *Service) SubmitVersion(ctx context.Context, cmd SubmitVersionCommand) (VersionView, error) {
	return app.SubmitVersion(ctx, s.d, cmd)
}

// RestoreVersion re-creates a published version as a new one; see app.RestoreVersion.
func (s *Service) RestoreVersion(ctx context.Context, cmd RestoreVersionCommand) (VersionView, error) {
	return app.RestoreVersion(ctx, s.d, cmd)
}

// ArchiveArtifact archives an artifact.
func (s *Service) ArchiveArtifact(ctx context.Context, cmd ArtifactCommand) error {
	return app.ArchiveArtifact(ctx, s.d, cmd)
}

// UnarchiveArtifact reactivates an archived artifact.
func (s *Service) UnarchiveArtifact(ctx context.Context, cmd ArtifactCommand) error {
	return app.UnarchiveArtifact(ctx, s.d, cmd)
}

// MoveArtifact moves an artifact to another folder.
func (s *Service) MoveArtifact(ctx context.Context, cmd MoveArtifactCommand) error {
	return app.MoveArtifact(ctx, s.d, cmd)
}

// ApproveVersion publishes a pending version.
func (s *Service) ApproveVersion(ctx context.Context, cmd ReviewCommand) (VersionView, error) {
	return app.ApproveVersion(ctx, s.d, cmd)
}

// RejectVersion rejects a pending version.
func (s *Service) RejectVersion(ctx context.Context, cmd ReviewCommand) (VersionView, error) {
	return app.RejectVersion(ctx, s.d, cmd)
}

// GetArtifact reads an artifact the principal may see.
func (s *Service) GetArtifact(ctx context.Context, p Principal, kind Kind, slug string) (ArtifactView, error) {
	return app.GetArtifact(ctx, s.d, p, kind, slug)
}

// ListArtifacts lists the visible artifacts of a kind, in one folder or ("") in all.
func (s *Service) ListArtifacts(ctx context.Context, p Principal, kind Kind, folderSlug string) ([]ArtifactView, error) {
	return app.ListArtifacts(ctx, s.d, p, kind, folderSlug)
}

// History lists the published versions of an artifact, newest first.
func (s *Service) History(ctx context.Context, p Principal, kind Kind, slug string) ([]VersionView, error) {
	return app.History(ctx, s.d, p, kind, slug)
}

// GetFile reads a file of a published version (version 0 = current).
func (s *Service) GetFile(ctx context.Context, p Principal, kind Kind, slug string, version int, path string) ([]byte, ManifestEntry, error) {
	return app.GetFile(ctx, s.d, p, kind, slug, version, path)
}

// PendingReviews lists the pending versions the principal may review.
func (s *Service) PendingReviews(ctx context.Context, p Principal) ([]ReviewItem, error) {
	return app.PendingReviews(ctx, s.d, p)
}

// CanSee reports whether the principal may see the artifact.
func (s *Service) CanSee(ctx context.Context, p Principal, a *Artifact) (bool, error) {
	return app.CanSee(ctx, s.d, p, a)
}

// ArtifactForIndex reads what search indexes of an artifact; nil when it is unknown, archived,
// unpublished or in a missing or archived folder. A content it cannot read (a missing blob, a
// broken entry file) is a *kernel.DomainError.
func (s *Service) ArtifactForIndex(ctx context.Context, id string) (*IndexSource, error) {
	return app.IndexSourceOf(ctx, s.d, id)
}

// ArtifactIDsForIndex lists the ids of the artifacts indexable by their state, sorted; it reads no
// content, so ArtifactForIndex may still fail (a domain error) for one whose entry file cannot be
// read.
func (s *Service) ArtifactIDsForIndex(ctx context.Context) ([]string, error) {
	return app.IndexIDs(ctx, s.d)
}
