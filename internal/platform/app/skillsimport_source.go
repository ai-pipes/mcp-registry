package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The skills-registry source: the database of the TypeScript skills-registry that
// import-skills-registry reads. Every read runs in one read-only REPEATABLE READ transaction on a
// connection whose default_transaction_read_only is on, so the source is never written and the
// command sees one snapshot. The tables named here (catalog.*, identity.*,
// platform.schema_migrations) belong to that foreign database, not to this product's modules.
// Errors never quote the database URL or any part of it.

// tsMigrations is the exact migration set of the skills-registry release this command reads.
var tsMigrations = []string{
	"0001_platform.sql",
	"0002_catalog.sql",
	"0003_identity.sql",
	"0004_search.sql",
	"0005_search_embed_failures.sql",
	"0006_catalog_folders.sql",
	"0007_search_folders.sql",
	"0008_catalog_sources.sql",
	"0009_catalog_general_folder_english.sql",
	"0010_identity_sso.sql",
	"0011_catalog_subagents.sql",
	"0012_search_kinds.sql",
}

// tsMaxBlobBytes bounds one blob read from the source: skills-registry's own file limit
// (MAX_FILE_BYTES; SUBAGENT.md is smaller still). A larger blob is refused, not read.
const tsMaxBlobBytes = 1_048_576

// msgTSURLEmpty refuses an empty source URL (the reader and the command).
const msgTSURLEmpty = "the skills-registry database URL is empty"

const (
	tsConnectTimeout = 10 * time.Second
	tsAppName        = "mcp-registry import-skills-registry"
	tsSubagentFile   = "SUBAGENT.md"
	sqlstateNoTable  = "42P01"
)

// tsSource is an open, read-only snapshot of a skills-registry database.
type tsSource struct {
	conn *pgx.Conn
	tx   pgx.Tx
}

// tsSnapshot is everything the import reads from the source, in a fixed order.
type tsSnapshot struct {
	Folders   []tsFolder        // by slug
	Users     map[string]tsUser // by id
	Skills    []tsArtifact      // by slug
	Subagents []tsArtifact      // by slug
}

type tsFolder struct {
	ID, Slug, Name, Description, Status string
	CreatedAt, UpdatedAt                time.Time
}

// tsUser is a source user. OIDCIss and OIDCSub are its SSO link (both nil when not linked); the
// subject is always the provider's sub claim.
type tsUser struct {
	ID, Login        string
	OIDCIss, OIDCSub *string
}

// tsArtifact is a skill or a subagent with its whole history.
type tsArtifact struct {
	ID, Slug, FolderID, Status string
	CurrentVersion             int
	CreatedAt, UpdatedAt       time.Time
	Source                     *tsSourceRef // skills only
	Versions                   []tsVersion  // by number
}

type tsSourceRef struct {
	Host, Repo, Path string
	Ref              *string
	SyncedVersion    int
}

// tsVersion is one version. A subagent's version has one file, SUBAGENT.md, and no SourceCommit.
// Derived is what the source stored as derived from the entry file (a skill's name and
// description; a subagent's also tools, null = nil, model and skills).
type tsVersion struct {
	Number       int
	AuthorID     string
	Message      *string
	RestoredFrom *int
	SourceCommit *string
	CreatedAt    time.Time
	Files        []tsFile // by path (collate "C")
	Derived      artifacts.ImportDerived
}

type tsFile struct {
	Path, SHA256 string
	Size         int64
}

// openTSSource connects to the skills-registry database at url read-only, begins the snapshot
// transaction and checks that the database's migration set is exactly tsMigrations.
func openTSSource(ctx context.Context, url string) (*tsSource, error) {
	if strings.TrimSpace(url) == "" {
		// pgx would take an empty URL as "connect by the PG* environment".
		return nil, CommandError(msgTSURLEmpty)
	}
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, CommandError("the skills-registry database URL is not valid")
	}
	cfg.RuntimeParams["default_transaction_read_only"] = "on"
	cfg.RuntimeParams["application_name"] = tsAppName
	// One snapshot transaction spans the whole import, with this registry's writes in between: a
	// timeout the source database sets for its own sessions must not end it half way.
	cfg.RuntimeParams["idle_in_transaction_session_timeout"] = "0"
	cfg.RuntimeParams["statement_timeout"] = "0"
	cfg.ConnectTimeout = tsConnectTimeout
	connectCtx, cancel := context.WithTimeout(ctx, tsConnectTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(connectCtx, cfg)
	if err != nil {
		return nil, CommandError("cannot connect to the skills-registry database")
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		_ = conn.Close(ctx)
		return nil, tsReadError(err)
	}
	s := &tsSource{conn: conn, tx: tx}
	if err := s.checkMigrations(ctx); err != nil {
		s.Close(ctx)
		return nil, err
	}
	return s, nil
}

// Close ends the snapshot transaction and the connection.
func (s *tsSource) Close(ctx context.Context) {
	_ = s.tx.Rollback(ctx)
	_ = s.conn.Close(ctx)
}

func (s *tsSource) checkMigrations(ctx context.Context) error {
	names, err := func() ([]string, error) {
		rows, err := s.tx.Query(ctx, `select name from platform.schema_migrations order by name collate "C"`)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowTo[string])
	}()
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == sqlstateNoTable {
		return CommandError("this is not a skills-registry database")
	}
	if err != nil {
		return tsReadError(err)
	}
	for _, name := range names {
		if !slices.Contains(tsMigrations, name) {
			return CommandError("the skills-registry database has migration " + name + ", which this command does not know")
		}
	}
	for _, name := range tsMigrations {
		if !slices.Contains(names, name) {
			return CommandError("the skills-registry database lacks migration " + name + ": upgrade skills-registry first")
		}
	}
	return nil
}

// tsReadError is a failed read: a context error as is, a Postgres error by its message and
// SQLSTATE (the server's answer, which names no connection parameter), anything else (a network
// error may name the host) by a fixed text.
func tsReadError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return CommandError(fmt.Sprintf("cannot read the skills-registry database: %s (SQLSTATE %s)", pgErr.Message, pgErr.Code))
	}
	return CommandError("cannot read the skills-registry database")
}

// Snapshot reads the folders, users, skills and subagents with every version and its files: a
// fixed number of queries whatever the row count. Times are UTC.
func (s *tsSource) Snapshot(ctx context.Context) (tsSnapshot, error) {
	var snap tsSnapshot
	var err error
	if snap.Folders, err = s.folders(ctx); err != nil {
		return tsSnapshot{}, err
	}
	if snap.Users, err = s.users(ctx); err != nil {
		return tsSnapshot{}, err
	}
	if snap.Skills, err = s.skills(ctx); err != nil {
		return tsSnapshot{}, err
	}
	if snap.Subagents, err = s.subagents(ctx); err != nil {
		return tsSnapshot{}, err
	}
	return snap, nil
}

func (s *tsSource) folders(ctx context.Context) ([]tsFolder, error) {
	rows, err := s.tx.Query(ctx, `select id::text, slug, name, description, status, created_at, updated_at
      from catalog.folders order by slug collate "C"`)
	if err != nil {
		return nil, tsReadError(err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (tsFolder, error) {
		var f tsFolder
		err := r.Scan(&f.ID, &f.Slug, &f.Name, &f.Description, &f.Status, &f.CreatedAt, &f.UpdatedAt)
		f.CreatedAt, f.UpdatedAt = f.CreatedAt.UTC(), f.UpdatedAt.UTC()
		return f, err
	})
	if err != nil {
		return nil, tsReadError(err)
	}
	return out, nil
}

func (s *tsSource) users(ctx context.Context) (map[string]tsUser, error) {
	rows, err := s.tx.Query(ctx, `select id::text, login::text, oidc_iss, oidc_sub from identity.users`)
	if err != nil {
		return nil, tsReadError(err)
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (tsUser, error) {
		var u tsUser
		err := r.Scan(&u.ID, &u.Login, &u.OIDCIss, &u.OIDCSub)
		return u, err
	})
	if err != nil {
		return nil, tsReadError(err)
	}
	out := make(map[string]tsUser, len(list))
	for _, u := range list {
		out[u.ID] = u
	}
	return out, nil
}

// scanArtifact scans the columns every artifact query starts with: id, slug, folder_id, status,
// current_version, created_at, updated_at.
func scanArtifact(r pgx.CollectableRow, extra ...any) (tsArtifact, error) {
	var a tsArtifact
	dest := append([]any{&a.ID, &a.Slug, &a.FolderID, &a.Status, &a.CurrentVersion, &a.CreatedAt, &a.UpdatedAt}, extra...)
	err := r.Scan(dest...)
	a.CreatedAt, a.UpdatedAt = a.CreatedAt.UTC(), a.UpdatedAt.UTC()
	return a, err
}

// versionKey names one version across artifacts.
type versionKey struct {
	id     string
	number int
}

// attach puts each artifact's versions (already ordered by number) on it.
func attach(artifacts []tsArtifact, versions map[string][]tsVersion) {
	for i := range artifacts {
		artifacts[i].Versions = versions[artifacts[i].ID]
	}
}

func (s *tsSource) skills(ctx context.Context) ([]tsArtifact, error) {
	rows, err := s.tx.Query(ctx, `select s.id::text, s.slug, s.folder_id::text, s.status, s.current_version, s.created_at, s.updated_at,
        src.host, src.repo, src.path, src.ref, src.synced_version
      from catalog.skills s left join catalog.skill_sources src on src.skill_id = s.id
      order by s.slug collate "C"`)
	if err != nil {
		return nil, tsReadError(err)
	}
	skills, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (tsArtifact, error) {
		var host, repo, path, ref *string
		var synced *int
		a, err := scanArtifact(r, &host, &repo, &path, &ref, &synced)
		if err == nil && host != nil {
			a.Source = &tsSourceRef{Host: *host, Repo: *repo, Path: *path, Ref: ref, SyncedVersion: *synced}
		}
		return a, err
	})
	if err != nil {
		return nil, tsReadError(err)
	}

	rows, err = s.tx.Query(ctx, `select skill_id::text, number, author_id::text, message, restored_from, source_commit, created_at,
        name, description
      from catalog.skill_versions order by skill_id, number`)
	if err != nil {
		return nil, tsReadError(err)
	}
	type keyed struct {
		id string
		v  tsVersion
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (keyed, error) {
		var k keyed
		err := r.Scan(&k.id, &k.v.Number, &k.v.AuthorID, &k.v.Message, &k.v.RestoredFrom, &k.v.SourceCommit, &k.v.CreatedAt,
			&k.v.Derived.Name, &k.v.Derived.Description)
		k.v.CreatedAt = k.v.CreatedAt.UTC()
		return k, err
	})
	if err != nil {
		return nil, tsReadError(err)
	}

	rows, err = s.tx.Query(ctx, `select skill_id::text, number, path, hash, size
      from catalog.version_files order by skill_id, number, path collate "C"`)
	if err != nil {
		return nil, tsReadError(err)
	}
	files := map[versionKey][]tsFile{}
	var k versionKey
	var f tsFile
	if _, err := pgx.ForEachRow(rows, []any{&k.id, &k.number, &f.Path, &f.SHA256, &f.Size}, func() error {
		files[k] = append(files[k], f)
		return nil
	}); err != nil {
		return nil, tsReadError(err)
	}

	versions := map[string][]tsVersion{}
	for _, kv := range list {
		kv.v.Files = files[versionKey{kv.id, kv.v.Number}]
		versions[kv.id] = append(versions[kv.id], kv.v)
	}
	attach(skills, versions)
	return skills, nil
}

func (s *tsSource) subagents(ctx context.Context) ([]tsArtifact, error) {
	rows, err := s.tx.Query(ctx, `select id::text, slug, folder_id::text, status, current_version, created_at, updated_at
      from catalog.subagents order by slug collate "C"`)
	if err != nil {
		return nil, tsReadError(err)
	}
	subagents, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (tsArtifact, error) { return scanArtifact(r) })
	if err != nil {
		return nil, tsReadError(err)
	}

	rows, err = s.tx.Query(ctx, `select subagent_id::text, number, author_id::text, message, restored_from, created_at, content_hash, size,
        name, description, tools, model, skills
      from catalog.subagent_versions order by subagent_id, number`)
	if err != nil {
		return nil, tsReadError(err)
	}
	type keyed struct {
		id string
		v  tsVersion
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (keyed, error) {
		var k keyed
		var f tsFile
		d := &k.v.Derived
		err := r.Scan(&k.id, &k.v.Number, &k.v.AuthorID, &k.v.Message, &k.v.RestoredFrom, &k.v.CreatedAt, &f.SHA256, &f.Size,
			&d.Name, &d.Description, &d.Tools, &d.Model, &d.Skills)
		k.v.CreatedAt = k.v.CreatedAt.UTC()
		f.Path = tsSubagentFile
		k.v.Files = []tsFile{f}
		return k, err
	})
	if err != nil {
		return nil, tsReadError(err)
	}
	versions := map[string][]tsVersion{}
	for _, kv := range list {
		versions[kv.id] = append(versions[kv.id], kv.v)
	}
	attach(subagents, versions)
	return subagents, nil
}

// Blobs reads the blobs of hashes; a hash the source does not hold is absent from the result. A
// blob over tsMaxBlobBytes is refused before its bytes are read (an invalid_import refusal of the
// artifact that needs it), so one call holds at most len(hashes) × tsMaxBlobBytes: the caller asks
// for one artifact's blobs at a time.
func (s *tsSource) Blobs(ctx context.Context, hashes []string) (map[string][]byte, error) {
	rows, err := s.tx.Query(ctx, `select hash, octet_length(bytes), case when octet_length(bytes) <= $2 then bytes end
      from catalog.blobs where hash = any($1::char(64)[])`, hashes, tsMaxBlobBytes)
	if err != nil {
		return nil, tsReadError(err)
	}
	out := make(map[string][]byte, len(hashes))
	var hash string
	var size int64
	var bytes []byte
	if _, err := pgx.ForEachRow(rows, []any{&hash, &size, &bytes}, func() error {
		if size > tsMaxBlobBytes {
			return kernel.NewDomainError(artifacts.CodeInvalidImport,
				fmt.Sprintf("blob %s of %d bytes in skills-registry is over the limit of %d", hash, size, tsMaxBlobBytes))
		}
		out[hash] = bytes
		return nil
	}); err != nil {
		if _, ok := kernel.AsDomainError(err); ok {
			return nil, err
		}
		return nil, tsReadError(err)
	}
	return out, nil
}
