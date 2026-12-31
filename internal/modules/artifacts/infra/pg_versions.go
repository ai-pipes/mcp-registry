package infra

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/jackc/pgx/v5"
)

// versionColumns are read from artifacts.versions v joined with its artifact a (for the kind,
// which names the manifest's entry file). A version has exactly one of author_id and author_name
// (the name an imported source recorded, migration 0028); a null author_id reads as "".
const versionColumns = `v.id::text, v.artifact_id::text, a.kind, v.number, v.state, v.base_version, v.name,
  v.description, v.fields, coalesce(v.author_id::text, ''), v.author_name, v.message, v.restored_from, v.source_commit, v.created_at,
  v.published_at, v.reviewer_id::text, v.review_note, v.rejected_at`

// storedVersion is a version row before its files are attached.
type storedVersion struct {
	artifactID string
	kind       domain.Kind
	v          domain.Version
}

func scanVersion(row pgx.Row) (storedVersion, error) {
	var s storedVersion
	var kind, state string
	var number *int
	var fields []byte
	var created time.Time
	var published, rejected *time.Time
	v := &s.v
	if err := row.Scan(&v.ID, &s.artifactID, &kind, &number, &state, &v.BaseVersion, &v.Parsed.Name,
		&v.Parsed.Description, &fields, &v.AuthorID, &v.RecordedAuthor, &v.Message, &v.RestoredFrom, &v.SourceCommit, &created,
		&published, &v.ReviewerID, &v.ReviewNote, &rejected); err != nil {
		return s, err
	}
	s.kind, v.State = domain.Kind(kind), domain.VersionState(state)
	if number != nil {
		v.Number = *number
	}
	if err := json.Unmarshal(fields, &v.Parsed.Fields); err != nil {
		return s, fmt.Errorf("artifacts version %s: stored fields are not valid", v.ID)
	}
	if s.kind == domain.KindSubagent {
		stringLists(v.Parsed.Fields, "tools", "skills")
	}
	v.CreatedAt = created.UTC()
	if published != nil {
		p := published.UTC()
		v.PublishedAt = &p
	}
	if rejected != nil {
		r := rejected.UTC()
		v.RejectedAt = &r
	}
	return s, nil
}

// querier runs a query: the pool or a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// loadVersions reads the versions a where clause (over v and a, with its order) selects, with
// their manifests, in two queries whatever their number.
func loadVersions(ctx context.Context, q querier, whereOrder string, args ...any) ([]storedVersion, error) {
	rows, err := q.Query(ctx, `select `+versionColumns+` from artifacts.versions v
      join artifacts.artifacts a on a.id = v.artifact_id where `+whereOrder, args...)
	if err != nil {
		return nil, err
	}
	versions, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (storedVersion, error) { return scanVersion(r) })
	if err != nil || len(versions) == 0 {
		return versions, err
	}
	ids := make([]string, len(versions))
	for i, s := range versions {
		ids[i] = s.v.ID
	}
	files, err := loadFiles(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	for i := range versions {
		s := &versions[i]
		spec, err := domain.SpecFor(s.kind)
		if err != nil {
			return nil, err
		}
		if s.v.Manifest, err = domain.NewManifest(files[s.v.ID], spec.EntryFile); err != nil {
			return nil, fmt.Errorf("artifacts version %s: stored manifest: %w", s.v.ID, err)
		}
	}
	return versions, nil
}

// loadFiles reads the manifest entries of the versions, each version's ordered by path.
func loadFiles(ctx context.Context, q querier, versionIDs []string) (map[string][]domain.ManifestEntry, error) {
	rows, err := q.Query(ctx, `select version_id::text, path, sha256, size, "binary" from artifacts.version_files
      where version_id = any($1::uuid[]) order by version_id, path collate "C"`, versionIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]domain.ManifestEntry, len(versionIDs))
	for rows.Next() {
		var id string
		var e domain.ManifestEntry
		if err := rows.Scan(&id, &e.Path, &e.SHA256, &e.Size, &e.Binary); err != nil {
			return nil, err
		}
		out[id] = append(out[id], e)
	}
	return out, rows.Err()
}

// fieldsParam is the stored form of a version's frontmatter fields. BuildContent refuses what
// JSON cannot hold, so an error here is a programming mistake (internal).
func fieldsParam(v *domain.Version) (string, error) {
	raw, err := json.Marshal(v.Parsed.Fields)
	if err != nil {
		return "", fmt.Errorf("artifacts version %s: fields cannot be stored: %w", v.ID, err)
	}
	return string(raw), nil
}

func numberParam(v *domain.Version) *int {
	if v.Number == 0 {
		return nil
	}
	n := v.Number
	return &n
}

// upsertVersion stores a version of the artifact. A new row is inserted with its files; an
// existing row (a pending version approved or rejected) takes the review outcome: state, number,
// published_at, rejected_at, reviewer and note. The content of a version never changes. The author is the user
// AuthorID or, when it is "", the RecordedAuthor name (versions_author_check holds exactly one).
func upsertVersion(ctx context.Context, tx pgx.Tx, artifactID string, v *domain.Version) error {
	if v == nil {
		return nil
	}
	fields, err := fieldsParam(v)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `insert into artifacts.versions (id, artifact_id, number, state, base_version, name,
        description, fields, author_id, message, restored_from, source_commit, created_at, published_at, reviewer_id, review_note,
        author_name, rejected_at)
      values ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8::text::jsonb, nullif($9, '')::uuid, $10, $11, $12, $13, $14, $15::uuid, $16, $17, $18)
      on conflict (id) do update set state = excluded.state, number = excluded.number, published_at = excluded.published_at,
        reviewer_id = excluded.reviewer_id, review_note = excluded.review_note, rejected_at = excluded.rejected_at
      where artifacts.versions.artifact_id = excluded.artifact_id`,
		v.ID, artifactID, numberParam(v), string(v.State), v.BaseVersion, v.Parsed.Name, v.Parsed.Description, fields,
		v.AuthorID, v.Message, v.RestoredFrom, v.SourceCommit, us(v.CreatedAt), usPtr(v.PublishedAt), v.ReviewerID, v.ReviewNote,
		v.RecordedAuthor, usPtr(v.RejectedAt))
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("artifacts version %s belongs to another artifact", v.ID)
	}
	return insertFiles(ctx, tx, v)
}

// insertFiles stores the manifest entries of a version not stored yet, in one statement.
func insertFiles(ctx context.Context, tx pgx.Tx, v *domain.Version) error {
	entries := v.Manifest.Entries()
	paths := make([]string, len(entries))
	hashes := make([]string, len(entries))
	sizes := make([]int64, len(entries))
	binary := make([]bool, len(entries))
	for i, e := range entries {
		paths[i], hashes[i], sizes[i], binary[i] = e.Path, e.SHA256, e.Size, e.Binary
	}
	_, err := tx.Exec(ctx, `insert into artifacts.version_files (version_id, path, sha256, size, "binary")
      select $1::uuid, p, h, s, b from unnest($2::text[], $3::text[], $4::bigint[], $5::boolean[]) as t(p, h, s, b)
      on conflict do nothing`, v.ID, paths, hashes, sizes, binary)
	return err
}

// stringLists turns the named JSON arrays of strings back into the []string a fresh parse holds
// (decoding gives []any), so a stored version equals a freshly built one for these keys; a null or
// absent key stays as it is. The other values come back as JSON decoding makes them: a number is
// a float64.
func stringLists(fields map[string]any, keys ...string) {
	for _, key := range keys {
		list, ok := fields[key].([]any)
		if !ok {
			continue
		}
		out := make([]string, 0, len(list))
		for _, e := range list {
			str, ok := e.(string)
			if !ok {
				out = nil
				break
			}
			out = append(out, str)
		}
		if out != nil {
			fields[key] = out
		}
	}
}
