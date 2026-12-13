package app

import (
	"context"
	"fmt"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// defaultFolderSlug is where a new artifact goes when no folder is named.
const defaultFolderSlug = "general"

// CreateArtifactCommand creates an artifact with its first version. Source and SourceCommit
// (both or none) say it was imported from GitHub.
type CreateArtifactCommand struct {
	Principal
	Kind         domain.Kind
	Slug         string
	FolderSlug   string // "" = general
	Files        []FileInput
	Message      *string
	Source       *domain.SourceRef
	SourceCommit *string
}

// SubmitVersionCommand adds a version on top of BaseVersion (the current number the author saw).
type SubmitVersionCommand struct {
	Principal
	Kind         domain.Kind
	Slug         string
	BaseVersion  int
	Files        []FileInput
	Message      *string
	SourceCommit *string
}

// RestoreVersionCommand re-creates published version Version as a new one on top of BaseVersion.
type RestoreVersionCommand struct {
	Principal
	Kind                 domain.Kind
	Slug                 string
	Version, BaseVersion int
}

// ArtifactCommand names an artifact.
type ArtifactCommand struct {
	Principal
	Kind domain.Kind
	Slug string
}

// MoveArtifactCommand moves an artifact to another folder.
type MoveArtifactCommand struct {
	Principal
	Kind           domain.Kind
	Slug, ToFolder string
}

// versionAudit is the meta of an audit record about a version: its number once published, else
// its id.
func versionAudit(v *domain.Version) map[string]any {
	if v.State == domain.StatePublished {
		return map[string]any{"version": v.Number}
	}
	return map[string]any{"versionId": v.ID}
}

// writeChange stores a changed artifact with its events and one audit record.
func writeChange(ctx context.Context, deps Deps, p Principal, a *domain.Artifact, blobs map[string][]byte, action string, meta map[string]any) error {
	eff := kernel.Effects{Events: a.PullEvents(), Audit: []kernel.AuditEntry{auditOf(p, action, targetOf(a), meta)}}
	return deps.Artifacts.Save(ctx, a, blobs, eff)
}

// CreateArtifact creates an artifact in a folder the principal may publish into. The first version
// is published, or pending when the folder requires review. A slug taken by any artifact of the
// kind is refused with exists, whatever folder the other one is in (the message does not say).
func CreateArtifact(ctx context.Context, deps Deps, cmd CreateArtifactCommand) (VersionView, error) {
	spec, err := domain.SpecFor(cmd.Kind)
	if err != nil {
		return VersionView{}, err
	}
	folderSlug := cmd.FolderSlug
	if folderSlug == "" {
		folderSlug = defaultFolderSlug
	}
	f, err := deps.Folders.FindBySlug(ctx, folderSlug)
	if err != nil {
		return VersionView{}, err
	}
	if f == nil || !f.Policy().CanSee(actorOf(cmd.Principal)) {
		return VersionView{}, notFound("folder", folderSlug)
	}
	if !f.Policy().CanPublish(actorOf(cmd.Principal)) {
		return VersionView{}, forbiddenIn(f, "publish")
	}
	if f.Status() == domain.FolderArchived {
		return VersionView{}, kernel.NewDomainError(domain.CodeArchived, fmt.Sprintf("folder %q is archived", f.Slug()))
	}
	var source *domain.SourceRef
	if cmd.Source != nil {
		s, err := domain.ParseSourceRef(*cmd.Source)
		if err != nil {
			return VersionView{}, err
		}
		source = &s
	}
	commit, err := parseCommit(cmd.SourceCommit)
	if err != nil {
		return VersionView{}, err
	}
	content, blobs, err := BuildContent(deps, spec, cmd.Files, cmd.UserID, cmd.Message)
	if err != nil {
		return VersionView{}, err
	}
	a, err := domain.NewArtifact(domain.NewArtifactParams{
		ID: deps.IDs.New(), VersionID: deps.IDs.New(), Kind: cmd.Kind, Slug: cmd.Slug, FolderID: f.ID(),
		Content: content, Source: source, SourceCommit: commit, Review: f.Policy().NeedsReview(), Now: deps.Clock.Now(),
	})
	if err != nil {
		return VersionView{}, err
	}
	taken, err := deps.Artifacts.FindBySlug(ctx, cmd.Kind, a.Slug())
	if err != nil {
		return VersionView{}, err
	}
	if taken != nil {
		return VersionView{}, alreadyExists(a)
	}
	v := firstVersion(a)
	eff := kernel.Effects{Events: a.PullEvents(), Audit: []kernel.AuditEntry{auditOf(cmd.Principal, "artifact.create", targetOf(a), versionAudit(v))}}
	if err := deps.Artifacts.Create(ctx, a, blobs, eff); err != nil {
		if de, ok := kernel.AsDomainError(err); ok && de.Code == domain.CodeExists {
			return VersionView{}, alreadyExists(a)
		}
		return VersionView{}, err
	}
	return toVersionView(*v), nil
}

// alreadyExists names the kind and slug only: the folder of the other artifact may be hidden.
func alreadyExists(a *domain.Artifact) error {
	return kernel.NewDomainError(domain.CodeExists, fmt.Sprintf("%s %q already exists", a.Kind(), a.Slug()))
}

// firstVersion is the only version of a new artifact: the current one, or the pending one.
func firstVersion(a *domain.Artifact) *domain.Version {
	if v := a.Current(); v != nil {
		return v
	}
	return a.Pending()
}

func parseCommit(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	c, err := domain.ParseSourceCommit(*raw)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// SubmitVersion adds a version to an artifact: published at once, or pending when the folder
// requires review (also for a version taken from the artifact's GitHub source).
func SubmitVersion(ctx context.Context, deps Deps, cmd SubmitVersionCommand) (VersionView, error) {
	a, f, err := publishableArtifact(ctx, deps, cmd.Principal, cmd.Kind, cmd.Slug)
	if err != nil {
		return VersionView{}, err
	}
	spec, err := domain.SpecFor(cmd.Kind)
	if err != nil {
		return VersionView{}, err
	}
	commit, err := parseCommit(cmd.SourceCommit)
	if err != nil {
		return VersionView{}, err
	}
	content, blobs, err := BuildContent(deps, spec, cmd.Files, cmd.UserID, cmd.Message)
	if err != nil {
		return VersionView{}, err
	}
	v, err := a.Submit(domain.SubmitParams{
		VersionID: deps.IDs.New(), Content: content, BaseVersion: cmd.BaseVersion, SourceCommit: commit,
		Review: f.Policy().NeedsReview(), Now: deps.Clock.Now(),
	})
	if err != nil {
		return VersionView{}, err
	}
	action := "artifact.publish"
	if v.State == domain.StatePending {
		action = "artifact.submit"
	}
	if err := writeChange(ctx, deps, cmd.Principal, a, blobs, action, versionAudit(v)); err != nil {
		return VersionView{}, err
	}
	return toVersionView(*v), nil
}

// RestoreVersion re-creates the content of a published version as a new version (pending when
// the folder requires review).
func RestoreVersion(ctx context.Context, deps Deps, cmd RestoreVersionCommand) (VersionView, error) {
	a, f, err := publishableArtifact(ctx, deps, cmd.Principal, cmd.Kind, cmd.Slug)
	if err != nil {
		return VersionView{}, err
	}
	from, err := deps.Artifacts.FindVersion(ctx, a.ID(), cmd.Version)
	if err != nil {
		return VersionView{}, err
	}
	if from == nil || from.State != domain.StatePublished {
		return VersionView{}, notFound(fmt.Sprintf("%s %q version", a.Kind(), a.Slug()), fmt.Sprint(cmd.Version))
	}
	v, err := a.Restore(domain.RestoreParams{
		VersionID: deps.IDs.New(), From: *from, BaseVersion: cmd.BaseVersion, AuthorID: cmd.UserID,
		Review: f.Policy().NeedsReview(), Now: deps.Clock.Now(),
	})
	if err != nil {
		return VersionView{}, err
	}
	if err := writeChange(ctx, deps, cmd.Principal, a, nil, "artifact.restore", versionAudit(v)); err != nil {
		return VersionView{}, err
	}
	return toVersionView(*v), nil
}

// ArchiveArtifact archives an artifact; nothing is written when it already is. Never needs review.
func ArchiveArtifact(ctx context.Context, deps Deps, cmd ArtifactCommand) error {
	a, _, err := publishableArtifact(ctx, deps, cmd.Principal, cmd.Kind, cmd.Slug)
	if err != nil {
		return err
	}
	if !a.Archive(deps.Clock.Now()) {
		return nil
	}
	return writeChange(ctx, deps, cmd.Principal, a, nil, "artifact.archive", nil)
}

// UnarchiveArtifact reactivates an archived artifact (its folder must be active); nothing is
// written when it already is active. Never needs review.
func UnarchiveArtifact(ctx context.Context, deps Deps, cmd ArtifactCommand) error {
	a, f, err := publishableArtifact(ctx, deps, cmd.Principal, cmd.Kind, cmd.Slug)
	if err != nil {
		return err
	}
	if f.Status() == domain.FolderArchived {
		return kernel.NewDomainError(domain.CodeArchived, fmt.Sprintf("folder %q is archived", f.Slug()))
	}
	if !a.Unarchive(deps.Clock.Now()) {
		return nil
	}
	return writeChange(ctx, deps, cmd.Principal, a, nil, "artifact.unarchive", nil)
}

// MoveArtifact moves an artifact to another folder; the principal must be able to publish into
// both, and the target must be active and visible to them.
func MoveArtifact(ctx context.Context, deps Deps, cmd MoveArtifactCommand) error {
	a, _, err := publishableArtifact(ctx, deps, cmd.Principal, cmd.Kind, cmd.Slug)
	if err != nil {
		return err
	}
	to, err := deps.Folders.FindBySlug(ctx, cmd.ToFolder)
	if err != nil {
		return err
	}
	if to == nil || !to.Policy().CanSee(actorOf(cmd.Principal)) {
		return notFound("folder", cmd.ToFolder)
	}
	if !to.Policy().CanPublish(actorOf(cmd.Principal)) {
		return forbiddenIn(to, "publish")
	}
	if to.Status() == domain.FolderArchived {
		return kernel.NewDomainError(domain.CodeArchived, fmt.Sprintf("folder %q is archived", to.Slug()))
	}
	// A move must not put unreviewed content under a review guarantee.
	if to.Policy().NeedsReview() && !to.Policy().CanReview(actorOf(cmd.Principal)) {
		return forbiddenIn(to, "move artifacts without a review")
	}
	moved, err := a.MoveTo(to.ID(), to.Slug(), deps.Clock.Now())
	if err != nil || !moved {
		return err
	}
	return writeChange(ctx, deps, cmd.Principal, a, nil, "artifact.move", map[string]any{"folder": to.Slug()})
}
