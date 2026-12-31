package infra

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// noVersion is a uuid no version has: the pending id of an artifact without a pending version.
const noVersion = "00000000-0000-0000-0000-000000000000"

// pgArtifacts is app.ArtifactRepository on artifacts.artifacts, sources, versions and
// version_files, with the content in artifacts.blobs.
type pgArtifacts struct {
	pool *pgxpool.Pool
	// afterEvents: see pgFolders.afterEvents.
	afterEvents func() error
}

var _ app.ArtifactRepository = (*pgArtifacts)(nil)

const artifactColumns = `a.id::text, a.kind, a.slug, a.folder_id::text, a.status, a.revision, a.created_at, a.updated_at,
  s.host, s.repo, s.path, s.ref, s.synced_version`

func scanArtifact(row pgx.Row) (domain.ArtifactState, error) {
	var st domain.ArtifactState
	var kind, status string
	var created, updated time.Time
	var host, repo, path *string
	var ref *string
	var synced *int
	if err := row.Scan(&st.ID, &kind, &st.Slug, &st.FolderID, &status, &st.Revision, &created, &updated,
		&host, &repo, &path, &ref, &synced); err != nil {
		return st, err
	}
	st.Kind, st.Status, st.CreatedAt, st.UpdatedAt = domain.Kind(kind), domain.Status(status), created.UTC(), updated.UTC()
	if host != nil {
		st.Source = &domain.Source{SourceRef: domain.SourceRef{Host: *host, Repo: *repo, Path: *path, Ref: ref}, SyncedVersion: *synced}
	}
	return st, nil
}

// snapshot begins read-only REPEATABLE READ transactions: every query of one read sees the same
// committed state, so a write landing between two of them cannot tear the aggregate.
type snapshot struct{ pool *pgxpool.Pool }

func (s snapshot) Begin(ctx context.Context) (pgx.Tx, error) {
	return s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
}

// inSnapshot runs a read of several queries in one snapshot.
func inSnapshot[T any](ctx context.Context, pool *pgxpool.Pool, read func(tx pgx.Tx) (T, error)) (T, error) {
	var out T
	err := db.InTx(ctx, snapshot{pool}, func(tx pgx.Tx) error {
		var err error
		out, err = read(tx)
		return err
	})
	return out, err
}

// load reads whole artifacts in one snapshot and three queries whatever their number: the rows
// (with the source), then the current and pending versions, then their files. where filters
// artifacts.artifacts a; the order is kind, then slug.
func (r *pgArtifacts) load(ctx context.Context, where string, args ...any) ([]*domain.Artifact, error) {
	return inSnapshot(ctx, r.pool, func(tx pgx.Tx) ([]*domain.Artifact, error) { return loadArtifacts(ctx, tx, where, args...) })
}

func loadArtifacts(ctx context.Context, q querier, where string, args ...any) ([]*domain.Artifact, error) {
	rows, err := q.Query(ctx, `select `+artifactColumns+` from artifacts.artifacts a
      left join artifacts.sources s on s.artifact_id = a.id
      where `+where+` order by a.kind, a.slug collate "C"`, args...)
	if err != nil {
		return nil, err
	}
	states, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.ArtifactState, error) { return scanArtifact(r) })
	if err != nil {
		return nil, err
	}
	out := make([]*domain.Artifact, 0, len(states))
	if len(states) == 0 {
		return out, nil
	}
	ids := make([]string, len(states))
	for i, st := range states {
		ids[i] = st.ID
	}
	versions, err := loadVersions(ctx, q, `v.artifact_id = any($1::uuid[])
      and (v.state = 'pending' or (v.state = 'published' and v.number = a.current_version))`, ids)
	if err != nil {
		return nil, err
	}
	type pair struct{ current, pending *domain.Version }
	byArtifact := make(map[string]pair, len(states))
	for i := range versions {
		s := &versions[i]
		p := byArtifact[s.artifactID]
		if s.v.State == domain.StatePending {
			p.pending = &s.v
		} else {
			p.current = &s.v
		}
		byArtifact[s.artifactID] = p
	}
	for _, st := range states {
		p := byArtifact[st.ID]
		st.Current, st.Pending = p.current, p.pending
		out = append(out, domain.RehydrateArtifact(st))
	}
	return out, nil
}

func (r *pgArtifacts) loadOne(ctx context.Context, where string, args ...any) (*domain.Artifact, error) {
	list, err := r.load(ctx, where, args...)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

func (r *pgArtifacts) FindBySlug(ctx context.Context, kind domain.Kind, slug string) (*domain.Artifact, error) {
	return r.loadOne(ctx, `a.kind = $1 and a.slug = $2`, string(kind), slug)
}

func (r *pgArtifacts) FindByID(ctx context.Context, id string) (*domain.Artifact, error) {
	if !isUUID(id) {
		return nil, nil
	}
	return r.loadOne(ctx, `a.id = $1::uuid`, id)
}

func (r *pgArtifacts) ListInFolder(ctx context.Context, folderID string) ([]*domain.Artifact, error) {
	if !isUUID(folderID) {
		return []*domain.Artifact{}, nil
	}
	return r.load(ctx, `a.folder_id = $1::uuid`, folderID)
}

func (r *pgArtifacts) ListByKind(ctx context.Context, kind domain.Kind) ([]*domain.Artifact, error) {
	return r.load(ctx, `a.kind = $1`, string(kind))
}

// ListPage reads the page in one statement, of each artifact only its current and (when the viewer
// may see it) pending version row: no manifest. The order is bytewise (collate "C"), the same on
// every database and as Go's. The current version is the stored published one, as the loaded
// aggregate's Current would be. There is no index for this order: the sort keeps only the page
// (about 3 ms over 6000 skills).
func (r *pgArtifacts) ListPage(ctx context.Context, q app.ListPageQuery) ([]app.ListedArtifact, error) {
	folderIDs := onlyUUIDs(q.FolderIDs)
	if len(folderIDs) == 0 {
		return []app.ListedArtifact{}, nil
	}
	var viewer *string // null equals no author
	if isUUID(q.ViewerID) {
		viewer = &q.ViewerID
	}
	rows, err := r.pool.Query(ctx, `select a.slug, a.folder_id::text, coalesce(c.name, p.name, ''),
        coalesce(c.description, p.description, ''), a.status, coalesce(c.number, 0), p.id is not null, a.updated_at
      from artifacts.artifacts a
      left join artifacts.versions c on c.artifact_id = a.id and c.number = a.current_version and c.state = 'published'
      left join artifacts.versions p on p.artifact_id = a.id and p.state = 'pending'
        and (a.folder_id = any($4::uuid[]) or p.author_id = $5::uuid)
      where a.kind = $1 and a.slug collate "C" > $2 and a.folder_id = any($3::uuid[]) and ($6 = '' or a.status = $6)
        and (c.id is not null or p.id is not null or $7
          or exists (select 1 from artifacts.versions w where w.artifact_id = a.id and w.author_id = $5::uuid))
      order by a.slug collate "C" limit $8`,
		string(q.Kind), q.After, folderIDs, onlyUUIDs(q.ReviewFolderIDs), viewer, string(q.Status), q.KnowsAll, q.Limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (app.ListedArtifact, error) {
		var l app.ListedArtifact
		var status string
		err := row.Scan(&l.Slug, &l.FolderID, &l.Name, &l.Description, &status, &l.Version, &l.HasPending, &l.UpdatedAt)
		l.Status, l.UpdatedAt = domain.Status(status), l.UpdatedAt.UTC()
		return l, err
	})
}

// onlyUUIDs keeps the ids a uuid column can hold; any other id names no row.
func onlyUUIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if isUUID(id) {
			out = append(out, id)
		}
	}
	return out
}

func (r *pgArtifacts) ListByIDs(ctx context.Context, ids []string) ([]*domain.Artifact, error) {
	ids = onlyUUIDs(ids)
	if len(ids) == 0 {
		return []*domain.Artifact{}, nil
	}
	return r.load(ctx, `a.id = any($1::uuid[])`, ids)
}

// ListActivePublished reads through artifacts_folder_idx and the primary key (a BitmapOr), so its
// cost follows the folders and ids asked for, not the size of the catalog.
func (r *pgArtifacts) ListActivePublished(ctx context.Context, kind domain.Kind, folderIDs, ids []string) ([]*domain.Artifact, error) {
	folderIDs, ids = onlyUUIDs(folderIDs), onlyUUIDs(ids)
	if len(folderIDs) == 0 && len(ids) == 0 {
		return []*domain.Artifact{}, nil
	}
	return r.load(ctx, `a.kind = $1 and a.status = 'active' and a.current_version is not null
      and (a.folder_id = any($2::uuid[]) or a.id = any($3::uuid[]))`, string(kind), folderIDs, ids)
}

// CountPublished counts in the database: no version or file is read. An artifact counts when its
// current version is a stored published one, as the loaded aggregate's Current would be.
func (r *pgArtifacts) CountPublished(ctx context.Context) (map[string]map[domain.Kind]app.FolderCounts, error) {
	rows, err := r.pool.Query(ctx, `select a.folder_id::text, a.kind,
        count(*) filter (where a.status = 'active'), count(*) filter (where a.status = 'archived')
      from artifacts.artifacts a
      where exists (select 1 from artifacts.versions v
        where v.artifact_id = a.id and v.number = a.current_version and v.state = 'published')
      group by a.folder_id, a.kind`)
	if err != nil {
		return nil, err
	}
	out := map[string]map[domain.Kind]app.FolderCounts{}
	var folderID, kind string
	var active, archived int
	_, err = pgx.ForEachRow(rows, []any{&folderID, &kind, &active, &archived}, func() error {
		byKind := out[folderID]
		if byKind == nil {
			byKind = map[domain.Kind]app.FolderCounts{}
			out[folderID] = byKind
		}
		byKind[domain.Kind(kind)] = app.FolderCounts{Active: active, Archived: archived}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *pgArtifacts) ListPending(ctx context.Context) ([]*domain.Artifact, error) {
	return r.load(ctx, `exists (select 1 from artifacts.versions p where p.artifact_id = a.id and p.state = 'pending')`)
}

// versions reads versions with their files in one snapshot.
func (r *pgArtifacts) versions(ctx context.Context, whereOrder string, args ...any) ([]storedVersion, error) {
	return inSnapshot(ctx, r.pool, func(tx pgx.Tx) ([]storedVersion, error) { return loadVersions(ctx, tx, whereOrder, args...) })
}

// FindVersion is the published version number of the artifact, or nil, nil.
func (r *pgArtifacts) FindVersion(ctx context.Context, artifactID string, number int) (*domain.Version, error) {
	if !isUUID(artifactID) {
		return nil, nil
	}
	versions, err := r.versions(ctx, `v.artifact_id = $1::uuid and v.state = 'published' and v.number = $2`, artifactID, number)
	if err != nil || len(versions) == 0 {
		return nil, err
	}
	return &versions[0].v, nil
}

// History is the published versions of the artifact, by number ascending.
func (r *pgArtifacts) History(ctx context.Context, artifactID string) ([]domain.Version, error) {
	out := []domain.Version{}
	if !isUUID(artifactID) {
		return out, nil
	}
	versions, err := r.versions(ctx, `v.artifact_id = $1::uuid and v.state = 'published' order by v.number`, artifactID)
	if err != nil {
		return nil, err
	}
	for _, s := range versions {
		out = append(out, s.v)
	}
	return out, nil
}

// AuthoredAmong is which of the artifacts have a version (any state) by the user, in one query;
// ids and a user id that are no uuid name nothing.
func (r *pgArtifacts) AuthoredAmong(ctx context.Context, artifactIDs []string, userID string) (map[string]bool, error) {
	out := map[string]bool{}
	ids := onlyUUIDs(artifactIDs)
	if len(ids) == 0 || !isUUID(userID) {
		return out, nil
	}
	rows, err := r.pool.Query(ctx, `select distinct artifact_id::text from artifacts.versions where artifact_id = any($1::uuid[]) and author_id = $2::uuid`, ids, userID)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	for _, id := range found {
		out[id] = true
	}
	return out, nil
}

// LastRejected takes the user's newest version, whatever became of it, and only then asks whether it
// is one to show: asked the other way round, a withdrawn version would uncover an older rejection.
// Both times it compares come from the clocks of the replicas that wrote them: within their skew a
// version published right after the rejection may not count, or one from right before it may.
func (r *pgArtifacts) LastRejected(ctx context.Context, artifactID, userID string) (*domain.Version, error) {
	if !isUUID(artifactID) || !isUUID(userID) {
		return nil, nil
	}
	versions, err := r.versions(ctx, `v.id = (select w.id from artifacts.versions w
        where w.artifact_id = $1::uuid and w.author_id = $2::uuid order by w.created_at desc, w.id desc limit 1)
      and v.state = 'rejected' and v.reviewer_id <> v.author_id and v.rejected_at is not null
      and not exists (select 1 from artifacts.versions p where p.artifact_id = v.artifact_id and p.published_at > v.rejected_at)`,
		artifactID, userID)
	if err != nil || len(versions) == 0 {
		return nil, err
	}
	return &versions[0].v, nil
}

// currentParam is the current_version column: null while nothing is published.
func currentParam(a *domain.Artifact) *int {
	if n := a.CurrentNumber(); n > 0 {
		return &n
	}
	return nil
}

// insertArtifactRow inserts the artifact's row at revision 1 with createdAt and the artifact's
// updated time.
func insertArtifactRow(ctx context.Context, tx pgx.Tx, a *domain.Artifact, createdAt time.Time) error {
	_, err := tx.Exec(ctx, `insert into artifacts.artifacts (id, kind, slug, folder_id, status, current_version, revision, created_at, updated_at)
      values ($1::uuid, $2, $3, $4::uuid, $5, $6, 1, $7, $8)`,
		a.ID(), string(a.Kind()), a.Slug(), a.FolderID(), string(a.Status()), currentParam(a), us(createdAt), us(a.State().UpdatedAt))
	return err
}

// Create inserts the artifact at revision 1 with its source, blobs, versions and files, and its
// events and audit records, in one transaction; a taken (kind, slug) is domain.CodeExists and
// writes nothing.
func (r *pgArtifacts) Create(ctx context.Context, a *domain.Artifact, blobs map[string][]byte, eff kernel.Effects) error {
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		if err := lockFolderForWrite(ctx, tx, a.FolderID(), a.Status() == domain.StatusActive, nil); err != nil {
			return err
		}
		if err := insertArtifactRow(ctx, tx, a, a.State().CreatedAt); err != nil {
			return err
		}
		return r.writeContent(ctx, tx, a, blobs, eff)
	})
	if isViolation(err, uniqueViolation, artifactSlugKey) {
		return domainErr(domain.CodeExists, "%s %q already exists", a.Kind(), a.Slug())
	}
	return err
}

// Save locks the artifact's folders (see lockFolders), then is compare-and-set (see
// pgFolders.Save), then stores the source's synced version, the new blobs, the current, rejected
// and pending versions, and the effects. A replaced pending version is deleted (the audit log
// keeps the submission) before the new one is stored, so the partial unique index never sees two
// pending rows.
func (r *pgArtifacts) Save(ctx context.Context, a *domain.Artifact, blobs map[string][]byte, eff kernel.Effects) error {
	return r.save(ctx, a, blobs, nil, eff)
}

// Move is Save with the folders it locks compared to the revisions in seen. A folder of seen that is
// not locked is one the artifact has left meanwhile, and then the compare-and-set fails.
func (r *pgArtifacts) Move(ctx context.Context, a *domain.Artifact, seen []app.FolderRevision, eff kernel.Effects) error {
	return r.save(ctx, a, nil, seen, eff)
}

func (r *pgArtifacts) save(ctx context.Context, a *domain.Artifact, blobs map[string][]byte, seen []app.FolderRevision, eff kernel.Effects) error {
	return db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		if err := lockFolders(ctx, tx, a, seen); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `update artifacts.artifacts set
          folder_id = $2::uuid, status = $3, current_version = $4, updated_at = $5, revision = $6 + 1
        where id = $1::uuid and revision = $6`,
			a.ID(), a.FolderID(), string(a.Status()), currentParam(a), us(a.State().UpdatedAt), a.LoadedRevision())
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return artifactMiss(ctx, tx, a)
		}
		return r.writeContent(ctx, tx, a, blobs, eff)
	})
}

// lockFolderForWrite locks the folder row FOR SHARE, so a write of an artifact in it waits for
// an archive of the folder (which locks the row FOR UPDATE) and an archive waits for it. When the
// written artifact is active, an archived folder refuses the write: no artifact ends up active in
// an archived folder. A change of the folder itself waits and is waited for in the same way, so a
// folder that is at its revision in seen stays there until the write is stored.
func lockFolderForWrite(ctx context.Context, tx pgx.Tx, folderID string, active bool, seen []app.FolderRevision) error {
	var slug, status string
	var revision int
	err := tx.QueryRow(ctx, `select slug, status, revision from artifacts.folders where id = $1::uuid for share`, folderID).Scan(&slug, &status, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return domainErr(domain.CodeNotFound, "folder %q not found", folderID)
	}
	if err != nil {
		return err
	}
	for _, f := range seen {
		if f.ID == folderID && f.Revision != revision {
			return folderChanged(slug)
		}
	}
	if active && domain.FolderStatus(status) == domain.FolderArchived {
		return domainErr(domain.CodeArchived, "folder %q is archived", slug)
	}
	return nil
}

// lockFolders locks, before the artifact row, the folder the artifact is written to and, on a
// move, the folder it leaves, in id order: the lock order of every write is folder rows by id,
// then artifact rows. Only the folder it is written to refuses an active artifact when archived.
// The stored folder is read without a lock; a move landing meanwhile changes the revision, so the
// compare-and-set that follows fails.
func lockFolders(ctx context.Context, tx pgx.Tx, a *domain.Artifact, seen []app.FolderRevision) error {
	var stored string
	err := tx.QueryRow(ctx, `select folder_id::text from artifacts.artifacts where id = $1::uuid`, a.ID()).Scan(&stored)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	folders := []string{a.FolderID()}
	if stored != "" && stored != a.FolderID() {
		folders = append(folders, stored)
		slices.Sort(folders)
	}
	for _, id := range folders {
		if err := lockFolderForWrite(ctx, tx, id, id == a.FolderID() && a.Status() == domain.StatusActive, seen); err != nil {
			return err
		}
	}
	return nil
}

// writeContent stores what Create and Save share once the artifact row is written: the source,
// the blobs, the current and rejected versions, no other pending version than the artifact's,
// that pending version, and the effects.
func (r *pgArtifacts) writeContent(ctx context.Context, tx pgx.Tx, a *domain.Artifact, blobs map[string][]byte, eff kernel.Effects) error {
	if src := a.Source(); src != nil {
		if _, err := tx.Exec(ctx, `insert into artifacts.sources (artifact_id, host, repo, path, ref, synced_version)
          values ($1::uuid, $2, $3, $4, $5, $6)
          on conflict (artifact_id) do update set synced_version = excluded.synced_version`,
			a.ID(), src.Host, src.Repo, src.Path, src.Ref, src.SyncedVersion); err != nil {
			return err
		}
	}
	if err := insertBlobs(ctx, tx, blobs); err != nil {
		return err
	}
	if err := upsertVersion(ctx, tx, a.ID(), a.Current()); err != nil {
		return err
	}
	// Rejected is set only by a Reject on this value (nil on a loaded or new artifact).
	if err := upsertVersion(ctx, tx, a.ID(), a.Rejected()); err != nil {
		return err
	}
	pending := a.Pending()
	keep := noVersion
	if pending != nil {
		keep = pending.ID
	}
	if _, err := tx.Exec(ctx, `delete from artifacts.versions where artifact_id = $1::uuid and state = 'pending' and id <> $2::uuid`,
		a.ID(), keep); err != nil {
		return err
	}
	if err := upsertVersion(ctx, tx, a.ID(), pending); err != nil {
		return err
	}
	return appendEffects(ctx, tx, eff, r.afterEvents)
}

// artifactMiss tells a gone artifact (not_found) from one written meanwhile (version_conflict).
func artifactMiss(ctx context.Context, tx pgx.Tx, a *domain.Artifact) error {
	var exists int
	err := tx.QueryRow(ctx, `select 1 from artifacts.artifacts where id = $1::uuid`, a.ID()).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return domainErr(domain.CodeNotFound, "%s %q not found", a.Kind(), a.Slug())
	}
	if err != nil {
		return err
	}
	return domainErr(domain.CodeVersionConflict, "%s %q was changed meanwhile; reload it and try again", a.Kind(), a.Slug())
}
