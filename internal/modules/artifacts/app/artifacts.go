package app

import (
	"context"
	"fmt"
	"slices"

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
// Keep names files of published version BaseVersion that the new version takes over unchanged, so
// their content is not sent again.
type SubmitVersionCommand struct {
	Principal
	Kind         domain.Kind
	Slug         string
	BaseVersion  int
	Files        []FileInput
	Keep         []string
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

// MoveArtifactCommand moves an artifact to another folder. Seen, when given, is what the principal
// decided on: the move is refused when any of it has changed since.
type MoveArtifactCommand struct {
	Principal
	Kind           domain.Kind
	Slug, ToFolder string
	Seen           *MoveSeen
}

// MoveSeen is the revisions of the artifact, of the folder it was in and of the one it goes to.
type MoveSeen struct{ Artifact, From, To int }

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
	f, err := visibleFolder(ctx, deps, cmd.Principal, folderSlug)
	if err != nil {
		return VersionView{}, err
	}
	if !f.Policy().CanPublish(actorOf(cmd.Principal)) {
		return VersionView{}, forbiddenIn(f, "publish")
	}
	if f.Status() == domain.FolderArchived {
		return VersionView{}, archivedFolder(f)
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
	report, err := checkSubmitted(ctx, deps, cmd.Kind, content, blobs)
	if err != nil {
		return VersionView{}, err
	}
	if err := report.Refusal(deps.ContentChecks); err != nil {
		return VersionView{}, err
	}
	v := firstVersion(a)
	eff := kernel.Effects{Events: a.PullEvents(), Audit: []kernel.AuditEntry{auditOf(cmd.Principal, "artifact.create", targetOf(a), versionAudit(v))}}
	if err := deps.Artifacts.Create(ctx, a, blobs, eff); err != nil {
		if de, ok := kernel.AsDomainError(err); ok && de.Code == domain.CodeExists {
			return VersionView{}, alreadyExists(a)
		}
		return VersionView{}, err
	}
	view := toVersionView(*v)
	view.Checks = &report
	return view, nil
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
	a, f, err := publishableArtifact(ctx, deps, cmd.Principal, cmd.Kind, cmd.Slug, true)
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
	kept, err := keptFiles(ctx, deps, a, cmd.BaseVersion, cmd.Keep)
	if err != nil {
		return VersionView{}, err
	}
	content, blobs, err := BuildContent(deps, spec, append(slices.Clip(cmd.Files), kept...), cmd.UserID, cmd.Message)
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
	report, err := checkSubmitted(ctx, deps, cmd.Kind, content, blobs)
	if err != nil {
		return VersionView{}, err
	}
	if err := report.Refusal(deps.ContentChecks); err != nil {
		return VersionView{}, err
	}
	action := "artifact.publish"
	if v.State == domain.StatePending {
		action = "artifact.submit"
	}
	if err := writeChange(ctx, deps, cmd.Principal, a, blobs, action, versionAudit(v)); err != nil {
		return VersionView{}, err
	}
	view := toVersionView(*v)
	view.Checks = &report
	return view, nil
}

// keptFiles reads the kept paths of published version base as files of the submission: at most
// maxFiles (limit_exceeded), each a valid path present in that version (else not_found). A blob
// the store does not have (or of another size) is an unexpected failure, not an empty file.
func keptFiles(ctx context.Context, deps Deps, a *domain.Artifact, base int, keep []string) ([]FileInput, error) {
	if len(keep) == 0 {
		return nil, nil
	}
	if len(keep) > maxFiles {
		return nil, limitExceeded(fmt.Sprintf("at most %d files may be kept", maxFiles))
	}
	var from *domain.Version
	if base > 0 {
		v, err := deps.Artifacts.FindVersion(ctx, a.ID(), base)
		if err != nil {
			return nil, err
		}
		if v != nil && v.State == domain.StatePublished {
			from = v
		}
	}
	out := make([]FileInput, 0, len(keep))
	for _, raw := range keep {
		path, err := domain.ParsePath(raw)
		if err != nil {
			return nil, err
		}
		var entry domain.ManifestEntry
		found := false
		if from != nil {
			entry, found = from.Manifest.Get(path)
		}
		if !found {
			return nil, kernel.NewDomainError(domain.CodeNotFound, fmt.Sprintf("file %q not found in version %d", path, base))
		}
		b, err := deps.Blobs.Get(ctx, entry.SHA256)
		if err != nil {
			return nil, err
		}
		if int64(len(b)) != entry.Size {
			return nil, fmt.Errorf("blob %s of %s %q version %d is missing", entry.SHA256, a.Kind(), a.Slug(), base)
		}
		out = append(out, FileInput{Path: path, Bytes: b})
	}
	return out, nil
}

// RestoreVersion re-creates the content of a published version as a new version (pending when
// the folder requires review).
func RestoreVersion(ctx context.Context, deps Deps, cmd RestoreVersionCommand) (VersionView, error) {
	a, f, err := publishableArtifact(ctx, deps, cmd.Principal, cmd.Kind, cmd.Slug, true)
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
	if err := refuseStored(ctx, deps, cmd.Kind, v); err != nil {
		return VersionView{}, err
	}
	if err := writeChange(ctx, deps, cmd.Principal, a, nil, "artifact.restore", versionAudit(v)); err != nil {
		return VersionView{}, err
	}
	return toVersionView(*v), nil
}

// ArchiveArtifact archives an artifact; nothing is written when it already is. Never needs review.
func ArchiveArtifact(ctx context.Context, deps Deps, cmd ArtifactCommand) error {
	a, _, err := publishableArtifact(ctx, deps, cmd.Principal, cmd.Kind, cmd.Slug, true)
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
	a, f, err := publishableArtifact(ctx, deps, cmd.Principal, cmd.Kind, cmd.Slug, false)
	if err != nil {
		return err
	}
	if f.Status() == domain.FolderArchived {
		return archivedFolder(f)
	}
	if !a.Unarchive(deps.Clock.Now()) {
		return nil
	}
	return writeChange(ctx, deps, cmd.Principal, a, nil, "artifact.unarchive", nil)
}

// MoveArtifact moves an artifact to another folder; the principal must be able to publish into
// both, both must be active, and the target must be visible to them. What they saw (cmd.Seen) is
// compared here with what was read, also when there is nothing to move, and by the repository with
// what is there when the move is written.
func MoveArtifact(ctx context.Context, deps Deps, cmd MoveArtifactCommand) error {
	a, from, err := publishableArtifact(ctx, deps, cmd.Principal, cmd.Kind, cmd.Slug, true)
	if err != nil {
		return err
	}
	to, err := visibleFolder(ctx, deps, cmd.Principal, cmd.ToFolder)
	if err != nil {
		return err
	}
	if !to.Policy().CanPublish(actorOf(cmd.Principal)) {
		return forbiddenIn(to, "publish")
	}
	seen, err := checkMoveSeen(cmd.Seen, a, from, to)
	if err != nil {
		return err
	}
	if to.Status() == domain.FolderArchived {
		return archivedFolder(to)
	}
	if err := checkMoveUnderReview(cmd.Principal, a, to); err != nil {
		return err
	}
	moved, err := a.MoveTo(to.ID(), to.Slug(), deps.Clock.Now())
	if err != nil || !moved {
		return err
	}
	eff := kernel.Effects{Events: a.PullEvents(), Audit: []kernel.AuditEntry{
		auditOf(cmd.Principal, "artifact.move", targetOf(a), map[string]any{"folder": to.Slug()}),
	}}
	return deps.Artifacts.Move(ctx, a, seen, eff)
}

// checkMoveSeen compares what was seen, if told, with what was read, and answers the folders for the
// repository to compare again. The artifact needs no second look: it is written by compare-and-set.
func checkMoveSeen(seen *MoveSeen, a *domain.Artifact, from, to *domain.Folder) ([]FolderRevision, error) {
	if seen == nil {
		return nil, nil
	}
	if err := a.CheckSeen(seen.Artifact); err != nil {
		return nil, err
	}
	if err := from.CheckSeen(seen.From); err != nil {
		return nil, err
	}
	if err := to.CheckSeen(seen.To); err != nil {
		return nil, err
	}
	return []FolderRevision{{ID: from.ID(), Revision: seen.From}, {ID: to.ID(), Revision: seen.To}}, nil
}

// checkMoveUnderReview keeps a move from putting unreviewed content under a review guarantee: only
// a reviewer of the target may move into a folder that requires review, and (unless an admin)
// not an artifact whose current version they wrote, which would approve their own version. Such a
// move is review-equivalent, so (like approve and reject) it needs a signed-in session: a token,
// even an admin's, is refused.
func checkMoveUnderReview(p Principal, a *domain.Artifact, to *domain.Folder) error {
	if !to.Policy().NeedsReview() {
		return nil
	}
	if err := requireSession(p); err != nil {
		return err
	}
	actor := actorOf(p)
	if !to.Policy().CanReview(actor) {
		return forbiddenIn(to, "move artifacts without a review")
	}
	if cur := a.Current(); !actor.Admin && cur != nil && cur.AuthorID == p.UserID {
		return kernel.NewDomainError(domain.CodeForbidden, "you cannot move your own version into a folder that requires review")
	}
	return nil
}
