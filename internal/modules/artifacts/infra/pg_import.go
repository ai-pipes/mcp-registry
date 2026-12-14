package infra

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
)

var _ app.ImportRepository = (*pgArtifacts)(nil)

// Import stores an imported artifact at revision 1 with its source, its blobs, every version of
// its history (each with its files) and the effects, in one transaction; the artifact row keeps
// createdAt. A taken id or (kind, slug) is domain.CodeExists and writes nothing. The folder is
// locked as for any write: an active artifact is refused in an archived folder.
func (r *pgArtifacts) Import(ctx context.Context, a *domain.Artifact, history []domain.Version, createdAt time.Time, blobs map[string][]byte, eff kernel.Effects) error {
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		if err := lockFolderForWrite(ctx, tx, a.FolderID(), a.Status() == domain.StatusActive); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `insert into artifacts.artifacts (id, kind, slug, folder_id, status, current_version, revision, created_at, updated_at)
          values ($1::uuid, $2, $3, $4::uuid, $5, $6, 1, $7, $8)`,
			a.ID(), string(a.Kind()), a.Slug(), a.FolderID(), string(a.Status()), currentParam(a), us(createdAt), us(a.State().UpdatedAt)); err != nil {
			return err
		}
		if src := a.Source(); src != nil {
			if _, err := tx.Exec(ctx, `insert into artifacts.sources (artifact_id, host, repo, path, ref, synced_version)
              values ($1::uuid, $2, $3, $4, $5, $6)`,
				a.ID(), src.Host, src.Repo, src.Path, src.Ref, src.SyncedVersion); err != nil {
				return err
			}
		}
		if err := insertBlobs(ctx, tx, blobs); err != nil {
			return err
		}
		for i := range history {
			if err := upsertVersion(ctx, tx, a.ID(), &history[i]); err != nil {
				return err
			}
		}
		return appendEffects(ctx, tx, eff, r.afterEvents)
	})
	if isViolation(err, uniqueViolation, artifactSlugKey) || isViolation(err, uniqueViolation, artifactPrimaryKey) {
		return domainErr(domain.CodeExists, "%s %q already exists", a.Kind(), a.Slug())
	}
	return err
}
