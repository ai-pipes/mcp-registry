package app

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// Principal is who is acting: the identity module's principal. The artifacts module reads only
// its UserID, Role and Groups.
type Principal = identity.Principal

// AccessSubject is a person or service account as access rules see them, whether signed in or not.
type AccessSubject = identity.AccessSubject

// ArtifactRepository stores artifacts. Every write takes its effects (outbox events and audit
// records) and writes them in ONE transaction with the change. FindBy* return nil, nil when the
// artifact is absent.
//
// Compare-and-set: every stored artifact carries an opaque revision. The repository rehydrates an
// artifact with the stored revision (ArtifactState.Revision, read back as LoadedRevision) and
// every write stores LoadedRevision()+1, so a write of an aggregate loaded before any other write
// of the same artifact is detected, whatever that other write changed.
type ArtifactRepository interface {
	FindBySlug(ctx context.Context, kind domain.Kind, slug string) (*domain.Artifact, error)
	FindByID(ctx context.Context, id string) (*domain.Artifact, error)
	ListInFolder(ctx context.Context, folderID string) ([]*domain.Artifact, error)
	ListByKind(ctx context.Context, kind domain.Kind) ([]*domain.Artifact, error)
	// ListPage is one page of a catalog listing: at most q.Limit rows, by slug (byte order), of the
	// artifacts q admits. Every condition applies before the limit, so a page is short only when
	// nothing follows it, and no version but the one shown, and no file, is read.
	ListPage(ctx context.Context, q ListPageQuery) ([]ListedArtifact, error)
	// ListByIDs is the artifacts with these ids, any kind and status; an unknown id is skipped.
	ListByIDs(ctx context.Context, ids []string) ([]*domain.Artifact, error)
	// ListActivePublished is the active artifacts of the kind with a current (published) version
	// that are in one of the folders or have one of the ids: a skill set's candidates, read without
	// the rest of the registry. An unknown id matches nothing.
	ListActivePublished(ctx context.Context, kind domain.Kind, folderIDs, ids []string) ([]*domain.Artifact, error)
	// CountPublished counts the artifacts with a current (published) version per folder id and
	// kind, active and archived apart (countInto's rule); a folder without any is absent.
	CountPublished(ctx context.Context) (map[string]map[domain.Kind]FolderCounts, error)
	ListPending(ctx context.Context) ([]*domain.Artifact, error)
	FindVersion(ctx context.Context, artifactID string, number int) (*domain.Version, error)
	History(ctx context.Context, artifactID string) ([]domain.Version, error)
	// AuthoredAmong is which of the artifacts (by id) have a version in any state (pending,
	// published, rejected) written by the user: true for those, absent for the rest and for unknown
	// ids. It tells who may still see an artifact whose only versions were rejected (the aggregate
	// keeps no rejected version); one call answers for all of them.
	AuthoredAmong(ctx context.Context, artifactIDs []string, userID string) (map[string]bool, error)
	// LastRejected is the user's newest version of the artifact when somebody else rejected it and
	// nothing was published since; nil otherwise. Newest counts versions in any state, so one the user
	// sent later, or withdrew, takes its place; a rejection without a recorded time is not told.
	LastRejected(ctx context.Context, artifactID, userID string) (*domain.Version, error)
	// Create stores a new artifact and the blobs of its content; a duplicate (kind, slug) is a
	// domain.CodeExists error.
	Create(ctx context.Context, a *domain.Artifact, blobs map[string][]byte, eff kernel.Effects) error
	// Save stores a changed artifact at revision a.LoadedRevision()+1; it fails with
	// version_conflict (and writes nothing) when the stored revision differs from
	// a.LoadedRevision().
	Save(ctx context.Context, a *domain.Artifact, blobs map[string][]byte, eff kernel.Effects) error
	// Move is Save of an artifact put into another folder. It also fails with version_conflict (and
	// writes nothing) unless each folder of seen is at that revision, compared under a lock that no
	// change of the folder passes until the move is stored.
	Move(ctx context.Context, a *domain.Artifact, seen []FolderRevision, eff kernel.Effects) error
}

// FolderRevision is a folder by its id at a revision.
type FolderRevision struct {
	ID       string
	Revision int
}

// ListPageQuery selects a page of a listing for one viewer. The rules are knowsArtifact's and
// visiblePending's: an artifact never published is listed only for KnowsAll, with a pending version
// the viewer may see (one they wrote, or one in ReviewFolderIDs), or when they wrote any of its
// versions.
type ListPageQuery struct {
	Kind domain.Kind
	// Status "" is any status.
	Status domain.Status
	// FolderIDs are the folders listed: the visible ones, or the one asked for. None lists nothing.
	FolderIDs []string
	// ReviewFolderIDs are those of them whose pending versions the viewer may see.
	ReviewFolderIDs []string
	// ViewerID is the viewer's user id ("" wrote nothing).
	ViewerID string
	// KnowsAll is an administrator, who may know of every artifact.
	KnowsAll bool
	// After is the slug the page starts after, exclusive; "" is the first page.
	After string
	Limit int
}

// ListedArtifact is a row of a listing. Name and Description are those of the current version,
// else of the pending one the viewer may see, else empty; Version is 0 while nothing is published;
// HasPending is whether the viewer may see a pending version.
type ListedArtifact struct {
	Slug, FolderID    string
	Name, Description string
	Status            domain.Status
	Version           int
	HasPending        bool
	UpdatedAt         time.Time
}

// FolderRepository stores folders. FindBy* return nil, nil when the folder is absent. Folders use
// the same compare-and-set as artifacts: rehydrated with the stored revision (FolderState.Revision,
// LoadedRevision), every write stores LoadedRevision()+1.
type FolderRepository interface {
	FindBySlug(ctx context.Context, slug string) (*domain.Folder, error)
	FindByID(ctx context.Context, id string) (*domain.Folder, error)
	List(ctx context.Context) ([]*domain.Folder, error)
	Create(ctx context.Context, f *domain.Folder, eff kernel.Effects) error
	// Save stores a changed folder at revision f.LoadedRevision()+1; it fails with
	// version_conflict (and writes nothing) when the stored revision differs from
	// f.LoadedRevision().
	Save(ctx context.Context, f *domain.Folder, eff kernel.Effects) error
	// ArchiveWithContents stores the archived folder and its archived artifacts in one
	// transaction, each at its LoadedRevision()+1; it fails with version_conflict (and writes
	// nothing) when the stored revision of the folder or of any of the artifacts differs from
	// its LoadedRevision().
	ArchiveWithContents(ctx context.Context, f *domain.Folder, artifacts []*domain.Artifact, eff kernel.Effects) error
}

// SkillSetRepository stores admin baselines and each user's subscriptions and hidden defaults.
type SkillSetRepository interface {
	Baselines(ctx context.Context) ([]domain.Baseline, error)
	PutBaseline(ctx context.Context, b domain.Baseline, audit []kernel.AuditEntry) error
	RemoveBaseline(ctx context.Context, artifactID string, audit []kernel.AuditEntry) error
	Subscriptions(ctx context.Context, userID string) ([]domain.Subscription, error)
	Subscribe(ctx context.Context, userID string, s domain.Subscription) error
	Unsubscribe(ctx context.Context, userID string, s domain.Subscription) error
	Hidden(ctx context.Context, userID string) (map[string]bool, error)
	SetHidden(ctx context.Context, userID, artifactID string, hidden bool) error
}

// BlobStore reads file content addressed by its SHA-256 (hex).
type BlobStore interface {
	Get(ctx context.Context, sha256 string) ([]byte, error)
}

// Hasher computes the hex SHA-256 of content.
type Hasher interface{ SHA256(b []byte) string }

// FrontmatterDecoder decodes the YAML text of a frontmatter block. Its errors carry only a line
// and column, never content.
type FrontmatterDecoder interface {
	Decode(yamlText string) (map[string]any, error)
}

// People answers questions about the people (and service accounts) identity stores, by user id.
// Existing returns the subset of ids that name one (any order), for an access that grants by
// name; Names maps the ids of the known ones to their names (unknown ids absent). An unexpected
// failure is the error.
type People interface {
	Existing(ctx context.Context, ids []string) ([]string, error)
	Names(ctx context.Context, ids []string) (map[string]string, error)
	// Subjects maps the ids of the known ones to how access rules see them now (unknown ids absent).
	// Only an administrator may ask (forbidden otherwise): it tells people's groups.
	Subjects(ctx context.Context, by Principal, ids []string) (map[string]AccessSubject, error)
}

// SearchHit is one artifact the search index found: its id and a score in (0, 1].
type SearchHit struct {
	ID    string
	Score float64
}

// ArtifactSearch is the search index over the published artifacts: the hits of the kinds in the
// folders, best first, at most limit. The folder ids are those read from the folder repository (the
// index takes UUIDs only). The index is updated asynchronously, so a hit's kind, status and folder
// may be stale: callers re-check every hit on the live artifact.
type ArtifactSearch interface {
	Search(ctx context.Context, query string, limit int, kinds, folderIDs []string) ([]SearchHit, error)
}

// ImportRepository stores an imported artifact with its whole published history, its source,
// its blobs and the effects in ONE transaction. A taken id or (kind, slug) is
// domain.CodeExists and writes nothing.
type ImportRepository interface {
	Import(ctx context.Context, a *domain.Artifact, history []domain.Version, createdAt time.Time, blobs map[string][]byte, eff kernel.Effects) error
}

// IDs makes new unique ids.
type IDs interface{ New() string }

// Deps are the ports the use cases need.
type Deps struct {
	Artifacts ArtifactRepository
	Folders   FolderRepository
	SkillSets SkillSetRepository
	Blobs     BlobStore
	Hasher    Hasher
	Decoder   FrontmatterDecoder
	IDs       IDs
	Clock     kernel.Clock
	People    People
	Search    ArtifactSearch
	Imports   ImportRepository
	// ContentChecks is what a high finding of the content checks does (ARTIFACT_CONTENT_CHECKS): the
	// zero value only reports, as warn. An import of a whole history is never refused.
	ContentChecks domain.CheckMode
	// Checks bounds the cost of the content checks; artifacts.New makes it, one per service.
	Checks *CheckRuns
}
