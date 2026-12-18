package infra

import (
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/jackc/pgx/v5/pgxpool"
)

// GeneralFolderID is the id of the default folder `general`, seeded by migration 0026.
const GeneralFolderID = "00000000-0000-4000-8000-000000000001"

// Repos is every Postgres port implementation of the artifacts module.
type Repos struct {
	Artifacts app.ArtifactRepository
	Folders   app.FolderRepository
	SkillSets app.SkillSetRepository
	Blobs     app.BlobStore
	// Imports is the same repository as Artifacts.
	Imports app.ImportRepository
}

// NewPg builds the repositories on one pool.
func NewPg(pool *pgxpool.Pool) Repos {
	artifacts := &pgArtifacts{pool: pool}
	return Repos{Artifacts: artifacts, Folders: &pgFolders{pool: pool}, SkillSets: &pgSkillSets{pool: pool}, Blobs: &pgBlobs{pool: pool}, Imports: artifacts}
}
