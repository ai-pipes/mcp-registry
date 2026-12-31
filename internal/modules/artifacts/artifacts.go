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
	// RejectedView is a rejected version as its author reads it again.
	RejectedView = app.RejectedView
	// ListQuery asks for one page of the visible artifacts of a kind.
	ListQuery = app.ListQuery
	// ArtifactPage is one page of a listing and where the next one starts.
	ArtifactPage = app.ArtifactPage
	// ArtifactSummary is an artifact in a listing.
	ArtifactSummary = app.ArtifactSummary
	// IndexSource is what search indexes of a published artifact.
	IndexSource = app.IndexSource
	// FileDiff is what happened to one file between two versions.
	FileDiff = app.FileDiff
	// DiffQuery asks for the difference between two versions, or a version and the pending one.
	DiffQuery = app.DiffQuery
	// ChecksQuery asks for the content checks of a version.
	ChecksQuery = app.ChecksQuery
	// CheckReport is the outcome of the content checks of a version.
	CheckReport = domain.CheckReport
	// CheckFinding is one thing the content checks found.
	CheckFinding = domain.CheckFinding
	// NamedText is a text of another module to check (CheckTexts).
	NamedText = domain.NamedText
	// CheckMode says what a high finding does (ARTIFACT_CONTENT_CHECKS).
	CheckMode = domain.CheckMode
	// ReviewItem is a pending version waiting for a review.
	ReviewItem = app.ReviewItem
	// Version is a version of an artifact (a skill-set entry carries its current one).
	Version = domain.Version
	// People is the port that answers who identity knows, by user id.
	People = app.People
	// SearchHit is one artifact the search index found.
	SearchHit = app.SearchHit
	// ArtifactSearch is the port over the search index (the composition adapts the search module).
	ArtifactSearch = app.ArtifactSearch
	// SearchQuery searches the artifacts of a kind the principal may see.
	SearchQuery = app.SearchQuery
	// SearchResult is the re-checked hits of a search, or the requested folder that is unknown (or
	// archived).
	SearchResult = app.SearchResult
	// ArtifactHit is one search result: the artifact and its score.
	ArtifactHit = app.ArtifactHit

	// AccessSubject is a person or service account as access rules see them (the People port).
	AccessSubject = app.AccessSubject
	// AccessQuery asks who may see an artifact and why.
	AccessQuery = app.AccessQuery
	// ArtifactAccess is who may see an artifact and why.
	ArtifactAccess = app.ArtifactAccess
	// BaselineAccess is a skill's baseline and whom of it the folder leaves out.
	BaselineAccess = app.BaselineAccess
	// PersonAccess is whether one person sees an artifact.
	PersonAccess = app.PersonAccess
	// PersonBaseline is a baseline that names a person.
	PersonBaseline = app.PersonBaseline

	// FolderView is a folder as the interfaces show it.
	FolderView = app.FolderView
	// MoveSeen is what a move was decided on.
	MoveSeen = app.MoveSeen
	// FolderListing is a folder with its counts and the principal's permissions.
	FolderListing = app.FolderListing
	// FolderCounts counts a folder's artifacts of one kind.
	FolderCounts = app.FolderCounts
	// CreateFolderCommand creates a folder.
	CreateFolderCommand = app.CreateFolderCommand
	// EditFolderCommand changes a folder's name and description.
	EditFolderCommand = app.EditFolderCommand
	// SetFolderPolicyCommand sets or clears a folder's own policy.
	SetFolderPolicyCommand = app.SetFolderPolicyCommand
	// FolderCommand names a folder.
	FolderCommand = app.FolderCommand
	// Policy is who may see, publish into and review in a folder.
	Policy = domain.Policy
	// ReviewMode says whether a folder's publications wait for a reviewer.
	ReviewMode = domain.ReviewMode
	// FolderStatus is a folder's lifecycle state.
	FolderStatus = domain.FolderStatus

	// BaselineMode says whether a baseline skill is required or a hideable default.
	BaselineMode = domain.BaselineMode
	// SetBaselineCommand puts a skill into the skill set of everyone an access allows.
	SetBaselineCommand = app.SetBaselineCommand
	// BaselineCommand names the skill of a baseline.
	BaselineCommand = app.BaselineCommand
	// SubscriptionCommand names a skill or a folder to (un)subscribe.
	SubscriptionCommand = app.SubscriptionCommand
	// HideCommand hides or shows a default baseline skill for the user.
	HideCommand = app.HideCommand
	// SkillSetEntry is one skill of a user's set.
	SkillSetEntry = app.SkillSetEntry
	// BaselineCheckQuery asks whom a baseline would not reach.
	BaselineCheckQuery = app.BaselineCheckQuery
	// BaselineCheck is the skill's folder and whom of a baseline its visibility leaves out.
	BaselineCheck = app.BaselineCheck
	// Unreached is the part of an access whose folder is not visible to it.
	Unreached = domain.Unreached
	// BaselineView is a baseline as the interfaces show it.
	BaselineView = app.BaselineView
	// Choices is what the user chose for their own skill set.
	Choices = app.Choices

	// ImportRepository is the port that stores an imported artifact with its whole history.
	ImportRepository = app.ImportRepository
	// ImportFile is one file of an imported version, with the sha256 the source recorded.
	ImportFile = app.ImportFile
	// ImportVersion is one published version as the source stored it.
	ImportVersion = app.ImportVersion
	// ImportDerived is what the source stored as derived from a version's entry file.
	ImportDerived = app.ImportDerived
	// PendingFolder is a folder a dry-run folder import reported imported (not stored).
	PendingFolder = app.PendingFolder
	// ImportArtifactCommand imports an artifact with its whole history.
	ImportArtifactCommand = app.ImportArtifactCommand
	// ImportOutcome is what an artifact import did.
	ImportOutcome = app.ImportOutcome
	// ImportResult is the outcome of an artifact import.
	ImportResult = app.ImportResult
	// ImportFolderCommand imports a folder.
	ImportFolderCommand = app.ImportFolderCommand
	// FolderOutcome is what a folder import did.
	FolderOutcome = app.FolderOutcome
	// FolderImportResult is the outcome of a folder import.
	FolderImportResult = app.FolderImportResult
)

// The outcomes of the imports from the skills-registry server.
const (
	ImportImported  = app.ImportImported
	ImportUnchanged = app.ImportUnchanged
	ImportDiffers   = app.ImportDiffers

	FolderImported = app.FolderImported
	FolderExists   = app.FolderExists
	FolderMerged   = app.FolderMerged
)

// The kinds, the statuses, the version states, the review modes, the folder statuses, the modes of
// the content checks and the baseline modes.
const (
	KindSkill    = domain.KindSkill
	KindSubagent = domain.KindSubagent

	StatusActive   = domain.StatusActive
	StatusArchived = domain.StatusArchived

	StatePending   = domain.StatePending
	StatePublished = domain.StatePublished
	StateRejected  = domain.StateRejected

	ReviewNone     = domain.ReviewNone
	ReviewRequired = domain.ReviewRequired

	FolderActive   = domain.FolderActive
	FolderArchived = domain.FolderArchived

	ChecksWarn  = domain.ChecksWarn
	ChecksBlock = domain.ChecksBlock

	BaselineDefault  = domain.BaselineDefault
	BaselineRequired = domain.BaselineRequired
)

// The error codes the module answers with (kernel.DomainError.Code) that callers act on.
const (
	CodeNotFound        = domain.CodeNotFound
	CodeForbidden       = domain.CodeForbidden
	CodeExists          = domain.CodeExists
	CodeArchived        = domain.CodeArchived
	CodeVersionConflict = domain.CodeVersionConflict
	CodeNoPending       = domain.CodeNoPending
	CodeInvalidFolder   = domain.CodeInvalidFolder
	CodeLimitExceeded   = domain.CodeLimitExceeded
	CodeInvalidImport   = domain.CodeInvalidImport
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
func New(d Deps) *Service {
	d.Checks = app.NewCheckRuns()
	return &Service{d: d}
}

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

// ListArtifacts lists one page of the visible artifacts of a kind, in one folder or ("") in all.
func (s *Service) ListArtifacts(ctx context.Context, q ListQuery) (ArtifactPage, error) {
	return app.ListArtifacts(ctx, s.d, q)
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

// ImportArtifact imports an artifact with its whole history; see app.ImportArtifact.
func (s *Service) ImportArtifact(ctx context.Context, cmd ImportArtifactCommand) (ImportResult, error) {
	return app.ImportArtifact(ctx, s.d, cmd)
}

// ImportFolder imports a folder; see app.ImportFolder.
func (s *Service) ImportFolder(ctx context.Context, cmd ImportFolderCommand) (FolderImportResult, error) {
	return app.ImportFolder(ctx, s.d, cmd)
}

// CreateFolder creates a folder (admin only); see app.CreateFolder.
func (s *Service) CreateFolder(ctx context.Context, cmd CreateFolderCommand) (FolderListing, error) {
	return app.CreateFolder(ctx, s.d, cmd)
}

// EditFolder changes a folder's name and description (admin only).
func (s *Service) EditFolder(ctx context.Context, cmd EditFolderCommand) (FolderListing, error) {
	return app.EditFolder(ctx, s.d, cmd)
}

// SetFolderPolicy sets or clears a folder's own policy (admin only).
func (s *Service) SetFolderPolicy(ctx context.Context, cmd SetFolderPolicyCommand) (FolderListing, error) {
	return app.SetFolderPolicy(ctx, s.d, cmd)
}

// ArchiveFolder archives a folder and its artifacts (admin only).
func (s *Service) ArchiveFolder(ctx context.Context, cmd FolderCommand) (FolderListing, error) {
	return app.ArchiveFolder(ctx, s.d, cmd)
}

// UnarchiveFolder makes a folder active again (admin only).
func (s *Service) UnarchiveFolder(ctx context.Context, cmd FolderCommand) (FolderListing, error) {
	return app.UnarchiveFolder(ctx, s.d, cmd)
}

// ListFolders lists the visible folders with the status (active, archived or all).
func (s *Service) ListFolders(ctx context.Context, p Principal, status string) ([]FolderListing, error) {
	return app.ListFolders(ctx, s.d, p, status)
}

// SetBaseline puts a skill into the skill set of everyone the access allows (admin only).
func (s *Service) SetBaseline(ctx context.Context, cmd SetBaselineCommand) error {
	return app.SetBaseline(ctx, s.d, cmd)
}

// RemoveBaseline takes a skill out of the baselines (admin only).
func (s *Service) RemoveBaseline(ctx context.Context, cmd BaselineCommand) error {
	return app.RemoveBaseline(ctx, s.d, cmd)
}

// ListBaselines lists every baseline (admin only).
func (s *Service) ListBaselines(ctx context.Context, p Principal) ([]BaselineView, error) {
	return app.ListBaselines(ctx, s.d, p)
}

// CheckBaseline tells whom a baseline would not reach, before it is saved (admin only).
func (s *Service) CheckBaseline(ctx context.Context, q BaselineCheckQuery) (BaselineCheck, error) {
	return app.CheckBaseline(ctx, s.d, q)
}

// ExplainAccess tells who may see an artifact and why (admin only); see app.ExplainAccess.
func (s *Service) ExplainAccess(ctx context.Context, q AccessQuery) (ArtifactAccess, error) {
	return app.ExplainAccess(ctx, s.d, q)
}

// Subscribe adds a skill or a folder to the user's own skill set.
func (s *Service) Subscribe(ctx context.Context, cmd SubscriptionCommand) error {
	return app.Subscribe(ctx, s.d, cmd)
}

// Unsubscribe removes a skill or a folder from the user's own skill set.
func (s *Service) Unsubscribe(ctx context.Context, cmd SubscriptionCommand) error {
	return app.Unsubscribe(ctx, s.d, cmd)
}

// SetHidden hides or shows a default baseline skill for the user.
func (s *Service) SetHidden(ctx context.Context, cmd HideCommand) error {
	return app.SetHidden(ctx, s.d, cmd)
}

// SkillSetFor is the user's skill set, ordered by slug.
func (s *Service) SkillSetFor(ctx context.Context, p Principal) ([]SkillSetEntry, error) {
	return app.SkillSetFor(ctx, s.d, p)
}

// MyChoices is the user's subscriptions and hidden skills they can still see.
func (s *Service) MyChoices(ctx context.Context, p Principal) (Choices, error) {
	return app.MyChoices(ctx, s.d, p)
}

// GetVersion reads a published version of a visible artifact.
func (s *Service) GetVersion(ctx context.Context, p Principal, kind Kind, slug string, number int) (VersionView, error) {
	return app.GetVersion(ctx, s.d, p, kind, slug, number)
}

// DiffVersions compares two versions of a visible artifact (or one and the pending version).
func (s *Service) DiffVersions(ctx context.Context, q DiffQuery) ([]FileDiff, error) {
	return app.DiffVersions(ctx, s.d, q)
}

// CheckVersion runs the content checks over a version of a visible artifact.
func (s *Service) CheckVersion(ctx context.Context, q ChecksQuery) (CheckReport, error) {
	return app.CheckVersion(ctx, s.d, q)
}

// SearchArtifacts searches the published artifacts of a kind the principal may see; every hit is
// re-checked on the live artifact before the limit. The limit is at most 50, the candidates the
// index is asked for: the interfaces hold it there (REST asks for 50, MCP validates 1..50).
func (s *Service) SearchArtifacts(ctx context.Context, q SearchQuery) (SearchResult, error) {
	return app.SearchArtifacts(ctx, s.d, q)
}

// ServedSkill is the active, published skill in a folder the principal sees, or nil.
func (s *Service) ServedSkill(ctx context.Context, p Principal, slug string) (*ArtifactView, error) {
	return app.ServedSkill(ctx, s.d, p, slug)
}

// CheckTexts runs the content checks over texts that are not files of a version: the catalog's
// tools, which agents read as they read skills. Deterministic, nothing stored.
func CheckTexts(ctx context.Context, texts []NamedText) (CheckReport, error) {
	return domain.CheckTexts(ctx, texts)
}
