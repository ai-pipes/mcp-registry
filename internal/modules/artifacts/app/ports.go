package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// Principal is who is acting: the identity module's principal. The artifacts module reads only
// its UserID, Role and Groups.
type Principal = identity.Principal

// ArtifactRepository stores artifacts. Every write takes its effects (outbox events and audit
// records) and writes them in ONE transaction with the change. FindBy* return nil, nil when the
// artifact is absent.
type ArtifactRepository interface {
	FindBySlug(ctx context.Context, kind domain.Kind, slug string) (*domain.Artifact, error)
	FindByID(ctx context.Context, id string) (*domain.Artifact, error)
	ListInFolder(ctx context.Context, folderID string) ([]*domain.Artifact, error)
	ListByKind(ctx context.Context, kind domain.Kind) ([]*domain.Artifact, error)
	ListPending(ctx context.Context) ([]*domain.Artifact, error)
	FindVersion(ctx context.Context, artifactID string, number int) (*domain.Version, error)
	History(ctx context.Context, artifactID string) ([]domain.Version, error)
	// Create stores a new artifact and the blobs of its content; a duplicate (kind, slug) is a
	// domain.CodeExists error.
	Create(ctx context.Context, a *domain.Artifact, blobs map[string][]byte, eff kernel.Effects) error
	// Save stores a changed artifact; it fails with version_conflict when the stored current
	// number or folder differs from a.LoadedNumber() / a.LoadedFolderID().
	Save(ctx context.Context, a *domain.Artifact, blobs map[string][]byte, eff kernel.Effects) error
}

// FolderRepository stores folders. FindBy* return nil, nil when the folder is absent.
type FolderRepository interface {
	FindBySlug(ctx context.Context, slug string) (*domain.Folder, error)
	FindByID(ctx context.Context, id string) (*domain.Folder, error)
	List(ctx context.Context) ([]*domain.Folder, error)
	Create(ctx context.Context, f *domain.Folder, eff kernel.Effects) error
	Save(ctx context.Context, f *domain.Folder, eff kernel.Effects) error
	// ArchiveWithContents stores the archived folder and its archived artifacts in one transaction.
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
}
