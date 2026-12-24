package infra

import (
	"context"
	"fmt"

	"github.com/ai-pipes/mcp-registry/internal/modules/search/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/search/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PgIndex is app.SearchIndex on search.documents (the only table this module touches). The table
// holds the gateway's tools (source 'catalog', kind 'tool') and artifacts (source 'artifacts',
// kind 'skill' or 'subagent', ref = the artifact id, an empty server, folder_id set; migration 0027).
// The tool methods read catalog rows only; the Artifact methods read artifact rows only.
type PgIndex struct {
	pool *pgxpool.Pool
}

var _ app.SearchIndex = (*PgIndex)(nil)

// NewPgIndex builds the index on a pool. The similarity floor is not a property of the index: it
// arrives with every VectorCandidates call (SEARCH_MIN_SIMILARITY, held by app.Deps).
func NewPgIndex(pool *pgxpool.Pool) *PgIndex { return &PgIndex{pool: pool} }

// wrap names the operation and keeps the driver's error for errors.As; the text carries no
// parameter (no query, no document text).
func wrap(op string, err error) error { return fmt.Errorf("search index: %s: %w", op, err) }

// upsertSQL is the TypeScript statement with the parameters numbered once each (the TypeScript
// client numbers every interpolation; here the description, body, ref and title are written once
// and used by both the columns and the tsv expression). Every use is cast ::text so the parameter
// type never depends on which use the server sees first. Tool names carry dots, dashes and
// underscores ("gitea.issues_create"): translate turns them into spaces so every part is a word of
// its own. Weights: A = ref and title (simple), B = description, C = body (russian and english).
const upsertHead = `
insert into search.documents
  (ref, server, title, description, body, tsv, embedding, updated_at)
values (
  $1::text, $2::text, $3::text, $4::text, $5::text,
  setweight(to_tsvector('simple', translate($1::text, '._-/', '    ')
      || ' ' || coalesce($3::text, '')), 'A')
    || setweight(to_tsvector('russian', $4::text), 'B')
    || setweight(to_tsvector('english', $4::text), 'B')
    || setweight(to_tsvector('russian', $5::text), 'C')
    || setweight(to_tsvector('english', $5::text), 'C'),
  $6::text::vector,
  now()
)
on conflict (ref) do update set
  server = excluded.server,
  title = excluded.title,
  description = excluded.description,
  body = excluded.body,
  tsv = excluded.tsv,
  updated_at = excluded.updated_at,`

// upsertSQL sets the vector as given (NULL included) and clears the mark when it is a vector.
const upsertSQL = upsertHead + `
  embedding = excluded.embedding,
  embed_failed_at = case when excluded.embedding is null
    then search.documents.embed_failed_at else null end`

// upsertEmbedFailedSQL is the same statement with $6 NULL (a new row has no vector) and an
// existing vector kept. Decided deviation vector-kept-on-failed-reembedding. A row that has a
// vector gets the mark (an older one stays); a row without one keeps its mark as it is.
const upsertEmbedFailedSQL = upsertHead + `
  embedding = search.documents.embedding,
  embed_failed_at = case when search.documents.embedding is not null
    then coalesce(search.documents.embed_failed_at, now()) else search.documents.embed_failed_at end`

// Upsert writes the document by ref. The stored row takes every column from doc: a nil Embedding
// stores NULL and keeps the embed-failed mark; a vector clears the mark.
func (p *PgIndex) Upsert(ctx context.Context, doc app.Document) error {
	var embedding *string
	if doc.Embedding != nil {
		lit, err := vectorLiteral(doc.Embedding)
		if err != nil {
			return wrap("upsert", err)
		}
		embedding = &lit
	}
	if _, err := p.pool.Exec(ctx, upsertSQL, doc.Ref, doc.Server, doc.Title, doc.Description, doc.Body, embedding); err != nil {
		return wrap("upsert", err)
	}
	return nil
}

// UpsertEmbedFailed writes the document when embedding it failed: text and tsv are replaced, an
// existing vector is kept byte for byte and marked for the sweep (decided deviation
// vector-kept-on-failed-reembedding), a new row is stored without a vector. doc.Embedding is ignored.
func (p *PgIndex) UpsertEmbedFailed(ctx context.Context, doc app.Document) error {
	if _, err := p.pool.Exec(ctx, upsertEmbedFailedSQL, doc.Ref, doc.Server, doc.Title, doc.Description, doc.Body, (*string)(nil)); err != nil {
		return wrap("upsert embed failed", err)
	}
	return nil
}

// Remove deletes the tool documents of the refs (an artifact document of the same ref is never
// touched); an empty list sends nothing.
func (p *PgIndex) Remove(ctx context.Context, refs []string) error {
	if len(refs) == 0 {
		return nil
	}
	if _, err := p.pool.Exec(ctx, `delete from search.documents where source = 'catalog' and ref = any($1::text[])`, refs); err != nil {
		return wrap("remove", err)
	}
	return nil
}

func (p *PgIndex) column(ctx context.Context, op, sql string, args ...any) ([]string, error) {
	rows, err := p.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, wrap(op, err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, wrap(op, err)
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// RefsOfServer is the refs indexed for a server, ordered by ref (database collation).
func (p *PgIndex) RefsOfServer(ctx context.Context, server string) ([]string, error) {
	return p.column(ctx, "refs of server", `select ref from search.documents where source = 'catalog' and server = $1 order by ref`, server)
}

// Servers is the servers that have at least one tool document, ordered by name.
func (p *PgIndex) Servers(ctx context.Context) ([]string, error) {
	return p.column(ctx, "servers", `select distinct server from search.documents where source = 'catalog' order by server`)
}

func (p *PgIndex) count(ctx context.Context, op, sql string) (int, error) {
	var n int
	if err := p.pool.QueryRow(ctx, sql).Scan(&n); err != nil {
		return 0, wrap(op, err)
	}
	return n, nil
}

// Count is the number of tool documents.
func (p *PgIndex) Count(ctx context.Context) (int, error) {
	return p.count(ctx, "count", `select count(*)::int as n from search.documents where source = 'catalog'`)
}

// collect is the candidates of rows, an empty list (not nil) when there are none.
func collect(rows pgx.Rows, scan pgx.RowToFunc[domain.Candidate]) ([]domain.Candidate, error) {
	out, err := pgx.CollectRows(rows, scan)
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []domain.Candidate{}
	}
	return out, nil
}

// candidates reads tool candidates: ref and server.
func candidates(rows pgx.Rows) ([]domain.Candidate, error) {
	return collect(rows, func(row pgx.CollectableRow) (domain.Candidate, error) {
		var c domain.Candidate
		err := row.Scan(&c.Ref, &c.Server)
		return c, err
	})
}

// artifactCandidates reads artifact candidates: id, kind and folder.
func artifactCandidates(rows pgx.Rows) ([]domain.Candidate, error) {
	return collect(rows, func(row pgx.CollectableRow) (domain.Candidate, error) {
		c := domain.Candidate{Source: domain.SourceArtifacts}
		err := row.Scan(&c.Ref, &c.Kind, &c.FolderID)
		return c, err
	})
}

// WithoutEmbedding is up to limit documents of both sources that need a vector: those stored
// without one and those that kept a stale one after a failed re-embedding (marked, vector not NULL;
// decided deviation vector-kept-on-failed-reembedding). Never-attempted ones first, then the
// oldest mark, then by ref; a document marked failed within the last hour is skipped. Every
// candidate carries its Source and Kind (and an artifact its FolderID; a tool's stays empty).
func (p *PgIndex) WithoutEmbedding(ctx context.Context, limit int) ([]domain.Candidate, error) {
	rows, err := p.pool.Query(ctx, `
select ref, server, source, kind, coalesce(folder_id::text, '') from search.documents
where (embedding is null or embed_failed_at is not null)
  and (embed_failed_at is null or embed_failed_at < now() - interval '1 hour')
order by embed_failed_at nulls first, ref limit $1`, limit)
	if err != nil {
		return nil, wrap("without embedding", err)
	}
	out, err := collect(rows, func(row pgx.CollectableRow) (domain.Candidate, error) {
		var c domain.Candidate
		err := row.Scan(&c.Ref, &c.Server, &c.Source, &c.Kind, &c.FolderID)
		return c, err
	})
	if err != nil {
		return nil, wrap("without embedding", err)
	}
	return out, nil
}

// MarkEmbedFailed records that embedding the candidate's document failed, so the sweep skips it
// for an hour: the row of c.Source (SourceCatalog when empty) and c.Ref.
func (p *PgIndex) MarkEmbedFailed(ctx context.Context, c domain.Candidate) error {
	source := c.Source
	if source == "" {
		source = domain.SourceCatalog
	}
	if _, err := p.pool.Exec(ctx, `update search.documents set embed_failed_at = now() where source = $1 and ref = $2`, source, c.Ref); err != nil {
		return wrap("mark embed failed", err)
	}
	return nil
}

// deniedRefs is never nil: `ref <> all(null)` would be true for no row.
func deniedRefs(f domain.ToolFilter) []string {
	if f.DeniedRefs == nil {
		return []string{}
	}
	return f.DeniedRefs
}

// FTSCandidates ranks by full text: the three per-language queries (russian, english, simple) of
// websearch syntax are OR-ed, ts_rank_cd with default weights and no normalisation orders them,
// the ref breaks ties (database collation). The source, servers and denied refs filters are in the
// WHERE, before the limit; the denied refs as a subquery, which Postgres hashes: `<> all` on a
// parameter compares every match with every ref (7 times slower at 5000 matches and 4900 refs).
// No servers: nothing, and no query.
func (p *PgIndex) FTSCandidates(ctx context.Context, query string, limit int, f domain.ToolFilter) ([]domain.Candidate, error) {
	if len(f.Servers) == 0 {
		return []domain.Candidate{}, nil
	}
	rows, err := p.pool.Query(ctx, `
with q as (
  select websearch_to_tsquery('russian', $1::text)
    || websearch_to_tsquery('english', $1::text)
    || websearch_to_tsquery('simple', $1::text) as q
)
select d.ref, d.server from search.documents d, q
where d.tsv @@ q.q and d.source = 'catalog' and d.server = any($2::text[])
  and d.ref not in (select unnest($4::text[]))
order by ts_rank_cd(d.tsv, q.q) desc, d.ref
limit $3`, query, f.Servers, limit, deniedRefs(f))
	if err != nil {
		return nil, wrap("full-text candidates", err)
	}
	out, err := candidates(rows)
	if err != nil {
		return nil, wrap("full-text candidates", err)
	}
	return out, nil
}

// vectorSQL: the inner query has a single sort key (the distance) so the HNSW index can serve it;
// the filters make the iterative scan (set local below) keep walking the graph until limit
// matching rows are found, instead of filtering the first ef_search neighbours. The floor and the
// ref tie-break apply outside. <=> is cosine distance, so similarity = 1 - distance. Rows without
// a vector are never candidates.
const vectorSQL = `
select ref, server from (
  select ref, server, embedding <=> $1::text::vector as distance from search.documents
  where embedding is not null and source = 'catalog' and server = any($2::text[]) and ref <> all($5::text[])
  order by embedding <=> $1::text::vector
  limit $3
) nearest
where 1 - distance >= $4::float8
order by distance, ref`

// VectorCandidates is the nearest documents by cosine similarity that reach minSimilarity.
// `set local hnsw.iterative_scan` (pgvector >= 0.8.0) is only effective inside the transaction it
// is issued in, so it and the query share one transaction on one connection.
func (p *PgIndex) VectorCandidates(ctx context.Context, embedding []float32, limit int, minSimilarity float64, f domain.ToolFilter) ([]domain.Candidate, error) {
	if len(f.Servers) == 0 {
		return []domain.Candidate{}, nil
	}
	lit, err := vectorLiteral(embedding)
	if err != nil {
		return nil, wrap("vector candidates", err)
	}
	var out []domain.Candidate
	err = db.InTx(ctx, p.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `set local hnsw.iterative_scan = relaxed_order`); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, vectorSQL, lit, f.Servers, limit, minSimilarity, deniedRefs(f))
		if err != nil {
			return err
		}
		out, err = candidates(rows)
		return err
	})
	if err != nil {
		return nil, wrap("vector candidates", err)
	}
	return out, nil
}

// upsertArtifactHead writes an artifact row: ref = the artifact id, an empty server, source 'artifacts'.
// Weights: A = the name with its dots, dashes, underscores and slashes made spaces, then the name
// as written (simple); B = description, C = body (russian and english), as for a tool.
const upsertArtifactHead = `
insert into search.documents
  (ref, server, source, kind, folder_id, title, description, body, tsv, embedding, updated_at)
values (
  $1::text, '', 'artifacts', $2::text, $3::uuid, $4::text, $5::text, $6::text,
  setweight(to_tsvector('simple', translate($4::text, '._-/', '    ') || ' ' || $4::text), 'A')
    || setweight(to_tsvector('russian', $5::text), 'B')
    || setweight(to_tsvector('english', $5::text), 'B')
    || setweight(to_tsvector('russian', $6::text), 'C')
    || setweight(to_tsvector('english', $6::text), 'C'),
  $7::text::vector,
  now()
)
on conflict (ref) do update set
  server = excluded.server,
  source = excluded.source,
  kind = excluded.kind,
  folder_id = excluded.folder_id,
  title = excluded.title,
  description = excluded.description,
  body = excluded.body,
  tsv = excluded.tsv,
  updated_at = excluded.updated_at,`

// The vector and mark semantics are upsertSQL's and upsertEmbedFailedSQL's.
const (
	upsertArtifactSQL = upsertArtifactHead + `
  embedding = excluded.embedding,
  embed_failed_at = case when excluded.embedding is null
    then search.documents.embed_failed_at else null end`
	upsertArtifactEmbedFailedSQL = upsertArtifactHead + `
  embedding = search.documents.embedding,
  embed_failed_at = case when search.documents.embedding is not null
    then coalesce(search.documents.embed_failed_at, now()) else search.documents.embed_failed_at end`
)

// UpsertArtifact writes the artifact's document by id, as Upsert does a tool's: every column from
// doc, a nil Embedding stores NULL and keeps the mark, a vector clears it.
func (p *PgIndex) UpsertArtifact(ctx context.Context, doc app.ArtifactDocument) error {
	var embedding *string
	if doc.Embedding != nil {
		lit, err := vectorLiteral(doc.Embedding)
		if err != nil {
			return wrap("upsert artifact", err)
		}
		embedding = &lit
	}
	if _, err := p.pool.Exec(ctx, upsertArtifactSQL, doc.ID, doc.Kind, doc.FolderID, doc.Name, doc.Description, doc.Body, embedding); err != nil {
		return wrap("upsert artifact", err)
	}
	return nil
}

// UpsertArtifactEmbedFailed writes the artifact's document when embedding it failed, as
// UpsertEmbedFailed does a tool's: an existing vector is kept and marked, a new row has none.
// doc.Embedding is ignored.
func (p *PgIndex) UpsertArtifactEmbedFailed(ctx context.Context, doc app.ArtifactDocument) error {
	if _, err := p.pool.Exec(ctx, upsertArtifactEmbedFailedSQL, doc.ID, doc.Kind, doc.FolderID, doc.Name, doc.Description, doc.Body, (*string)(nil)); err != nil {
		return wrap("upsert artifact embed failed", err)
	}
	return nil
}

// RemoveArtifacts deletes the artifact documents of the ids; unknown ids and tool refs are
// ignored, an empty list sends nothing.
func (p *PgIndex) RemoveArtifacts(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	if _, err := p.pool.Exec(ctx, `delete from search.documents where source = 'artifacts' and ref = any($1::text[])`, ids); err != nil {
		return wrap("remove artifacts", err)
	}
	return nil
}

// ArtifactIDs is the ids of every artifact document, ordered by id (database collation).
func (p *PgIndex) ArtifactIDs(ctx context.Context) ([]string, error) {
	return p.column(ctx, "artifact ids", `select ref from search.documents where source = 'artifacts' order by ref`)
}

// CountArtifacts is the number of artifact documents.
func (p *PgIndex) CountArtifacts(ctx context.Context) (int, error) {
	return p.count(ctx, "count artifacts", `select count(*)::int as n from search.documents where source = 'artifacts'`)
}

// ArtifactFTSCandidates is FTSCandidates over artifact documents: the kind and folder filters are
// in the WHERE, before the limit. An empty kind or folder list: nothing, and no query.
func (p *PgIndex) ArtifactFTSCandidates(ctx context.Context, query string, limit int, f domain.ArtifactFilter) ([]domain.Candidate, error) {
	if len(f.Kinds) == 0 || len(f.FolderIDs) == 0 {
		return []domain.Candidate{}, nil
	}
	rows, err := p.pool.Query(ctx, `
with q as (
  select websearch_to_tsquery('russian', $1::text)
    || websearch_to_tsquery('english', $1::text)
    || websearch_to_tsquery('simple', $1::text) as q
)
select d.ref, d.kind, d.folder_id::text from search.documents d, q
where d.tsv @@ q.q and d.source = 'artifacts' and d.kind = any($2::text[]) and d.folder_id = any($3::uuid[])
order by ts_rank_cd(d.tsv, q.q) desc, d.ref
limit $4`, query, f.Kinds, f.FolderIDs, limit)
	if err != nil {
		return nil, wrap("artifact full-text candidates", err)
	}
	out, err := artifactCandidates(rows)
	if err != nil {
		return nil, wrap("artifact full-text candidates", err)
	}
	return out, nil
}

// artifactVectorSQL is vectorSQL with the kind and folder filters in place of the server filter.
const artifactVectorSQL = `
select ref, kind, folder_id from (
  select ref, kind, folder_id::text as folder_id, embedding <=> $1::text::vector as distance from search.documents
  where embedding is not null and source = 'artifacts' and kind = any($2::text[]) and folder_id = any($3::uuid[])
  order by embedding <=> $1::text::vector
  limit $4
) nearest
where 1 - distance >= $5::float8
order by distance, ref`

// ArtifactVectorCandidates is VectorCandidates over artifact documents, filtered by kind and
// folder before the limit, with the iterative scan set in the query's transaction. An empty kind
// or folder list: nothing, and no query.
func (p *PgIndex) ArtifactVectorCandidates(ctx context.Context, embedding []float32, limit int, minSimilarity float64, f domain.ArtifactFilter) ([]domain.Candidate, error) {
	if len(f.Kinds) == 0 || len(f.FolderIDs) == 0 {
		return []domain.Candidate{}, nil
	}
	lit, err := vectorLiteral(embedding)
	if err != nil {
		return nil, wrap("artifact vector candidates", err)
	}
	var out []domain.Candidate
	err = db.InTx(ctx, p.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `set local hnsw.iterative_scan = relaxed_order`); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, artifactVectorSQL, lit, f.Kinds, f.FolderIDs, limit, minSimilarity)
		if err != nil {
			return err
		}
		out, err = artifactCandidates(rows)
		return err
	})
	if err != nil {
		return nil, wrap("artifact vector candidates", err)
	}
	return out, nil
}
