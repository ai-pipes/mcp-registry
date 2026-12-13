package infra

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pgFolders is app.FolderRepository on artifacts.folders.
type pgFolders struct {
	pool *pgxpool.Pool
	// afterEvents, when set, runs inside the transaction right after the events and the audit
	// records were appended; a test uses it to fail or to look at the database at that moment.
	// nil in production.
	afterEvents func() error
}

var _ app.FolderRepository = (*pgFolders)(nil)

const folderColumns = `id::text, slug, name, description, status, policy, revision, created_at, updated_at`

func scanFolder(row pgx.Row) (*domain.Folder, error) {
	var st domain.FolderState
	var status string
	var policy []byte
	var created, updated time.Time
	if err := row.Scan(&st.ID, &st.Slug, &st.Name, &st.Description, &status, &policy, &st.Revision, &created, &updated); err != nil {
		return nil, err
	}
	var err error
	if st.Policy, err = decodePolicy(policy); err != nil {
		return nil, fmt.Errorf("artifacts folder %q: %w", st.Slug, err)
	}
	st.Status = domain.FolderStatus(status)
	st.CreatedAt, st.UpdatedAt = created.UTC(), updated.UTC()
	return domain.RehydrateFolder(st), nil
}

func (r *pgFolders) findOne(ctx context.Context, where string, arg any) (*domain.Folder, error) {
	f, err := one(scanFolder(r.pool.QueryRow(ctx, `select `+folderColumns+` from artifacts.folders where `+where, arg)))
	if err != nil || f == nil {
		return nil, err
	}
	return *f, nil
}

func (r *pgFolders) FindBySlug(ctx context.Context, slug string) (*domain.Folder, error) {
	return r.findOne(ctx, `slug = $1`, slug)
}

func (r *pgFolders) FindByID(ctx context.Context, id string) (*domain.Folder, error) {
	if !isUUID(id) {
		return nil, nil
	}
	return r.findOne(ctx, `id = $1::uuid`, id)
}

func (r *pgFolders) List(ctx context.Context) ([]*domain.Folder, error) {
	rows, err := r.pool.Query(ctx, `select `+folderColumns+` from artifacts.folders order by slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*domain.Folder{}
	for rows.Next() {
		f, err := scanFolder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// policyParam is the policy column's parameter: nil (SQL null) when the folder has no own policy.
func policyParam(f *domain.Folder) (*string, error) {
	raw, err := encodePolicy(f.State().Policy)
	if err != nil || raw == nil {
		return nil, err
	}
	s := string(raw)
	return &s, nil
}

// Create inserts the folder at revision 1 with its events and audit records in one transaction;
// a taken slug is domain.CodeExists and writes nothing.
func (r *pgFolders) Create(ctx context.Context, f *domain.Folder, eff kernel.Effects) error {
	policy, err := policyParam(f)
	if err != nil {
		return err
	}
	err = db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `insert into artifacts.folders (id, slug, name, description, status, policy, revision, created_at, updated_at)
          values ($1::uuid, $2, $3, $4, $5, $6::text::jsonb, 1, $7, $8)`,
			f.ID(), f.Slug(), f.Name(), f.Description(), string(f.Status()), policy,
			us(f.State().CreatedAt), us(f.State().UpdatedAt)); err != nil {
			return err
		}
		return appendEffects(ctx, tx, eff, r.afterEvents)
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == uniqueViolation {
		return domainErr(domain.CodeExists, "folder %q already exists", f.Slug())
	}
	return err
}

// Save is compare-and-set: the row is written at LoadedRevision()+1 only if it is still at
// LoadedRevision(); otherwise version_conflict (not_found when the row is gone) and nothing is
// written. The UPDATE waits on a row lock held by another transaction, then Postgres re-checks
// the revision on the row as that transaction left it.
func (r *pgFolders) Save(ctx context.Context, f *domain.Folder, eff kernel.Effects) error {
	policy, err := policyParam(f)
	if err != nil {
		return err
	}
	return db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `update artifacts.folders set
          name = $2, description = $3, status = $4, policy = $5::text::jsonb, updated_at = $6, revision = $7 + 1
        where id = $1::uuid and revision = $7`,
			f.ID(), f.Name(), f.Description(), string(f.Status()), policy, us(f.State().UpdatedAt), f.LoadedRevision())
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return folderMiss(ctx, tx, f)
		}
		return appendEffects(ctx, tx, eff, r.afterEvents)
	})
}

// folderMiss tells a gone folder (not_found) from one written meanwhile (version_conflict).
func folderMiss(ctx context.Context, tx pgx.Tx, f *domain.Folder) error {
	var exists int
	err := tx.QueryRow(ctx, `select 1 from artifacts.folders where id = $1::uuid`, f.ID()).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return domainErr(domain.CodeNotFound, "folder %q not found", f.Slug())
	}
	if err != nil {
		return err
	}
	return domainErr(domain.CodeVersionConflict, "folder %q was changed meanwhile; reload it and try again", f.Slug())
}

// ArchiveWithContents comes with the folder lock (plan 02, Task 5).
func (r *pgFolders) ArchiveWithContents(context.Context, *domain.Folder, []*domain.Artifact, kernel.Effects) error {
	return errors.New("not implemented")
}
