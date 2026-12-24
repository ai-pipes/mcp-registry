package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/search/domain"
)

// Dimensions is the length of every vector (multilingual-e5-small); the column is vector(384).
const Dimensions = 384

// Embedder turns text into vectors. The prefixes belong to the implementation, as in the
// TypeScript embedder: EmbedPassage embeds "passage: <text>" and EmbedQuery embeds
// "query: <text>"; the use cases pass the bare text. One text per call, never a batch: the q8
// model scales its activations per run, so a vector must not depend on its neighbours.
// Implementations are safe for concurrent use (a search and an indexing handler can call at once).
type Embedder interface {
	// Ready reports whether the model is usable now. It never blocks on a load; as a side effect
	// it starts the load when none is running (and retries a failed one), and a load failure is
	// not reported here: Ready just keeps answering false.
	Ready(ctx context.Context) bool
	// EmbedPassage waits for the model to load. It returns exactly Dimensions numbers or an error.
	EmbedPassage(ctx context.Context, text string) ([]float32, error)
	// EmbedQuery is EmbedPassage with the query prefix.
	EmbedQuery(ctx context.Context, text string) ([]float32, error)
}

// ToolSource is the catalog as the index needs it: the catalog's root Service satisfies it.
type ToolSource interface {
	// ListToolsForIndex is nil, nil for an unknown server; a disabled server has no tools.
	ListToolsForIndex(ctx context.Context, slug string) (*catalog.ServerIndexSource, error)
	// ListServerSlugs is every server, disabled ones included.
	ListServerSlugs(ctx context.Context) ([]string, error)
}

// ArtifactSource is the artifacts module as the index needs it: the artifacts root Service
// satisfies it.
type ArtifactSource interface {
	// ArtifactForIndex is the current published version of an indexable artifact (a skill or a
	// subagent, active, in an active folder), or nil, nil when there is none: unknown, archived,
	// unpublished, or in a missing or archived folder. A content it cannot read (a missing blob, a
	// broken entry file) is a *kernel.DomainError; any other error is an infrastructure failure.
	ArtifactForIndex(ctx context.Context, id string) (*artifacts.IndexSource, error)
	// ArtifactIDsForIndex is the ids of the indexable artifacts, sorted.
	ArtifactIDsForIndex(ctx context.Context) ([]string, error)
}

// Document is one row of search.documents as the use cases write it.
type Document struct {
	Ref         string
	Server      string
	Title       *string
	Description string
	// Body is the parameter names and descriptions: full text only.
	Body string
	// Embedding is nil for a document stored without a vector (SQL NULL), else Dimensions long.
	Embedding []float32
}

// ArtifactDocument is one artifact row of search.documents as the use cases write it: a skill or
// subagent of a folder, keyed by the artifact id (a UUID).
type ArtifactDocument struct {
	ID string
	// Kind is "skill" or "subagent".
	Kind     string
	FolderID string
	Name     string
	// Description and Body are full text; Body is already cut to domain.MaxArtifactBodyChars.
	Description string
	Body        string
	// Embedding is nil for a document stored without a vector (SQL NULL), else Dimensions long.
	Embedding []float32
}

// SearchIndex is the store of documents (schema search.*).
type SearchIndex interface {
	// Upsert writes the document by ref: the stored row takes every column from doc ("set this
	// vector"). A non-nil Embedding also clears the embed-failed mark; a nil one stores NULL (the
	// use cases call it with a vector only; a failed embedding goes through UpsertEmbedFailed).
	Upsert(ctx context.Context, doc Document) error
	// UpsertEmbedFailed writes the document by ref when embedding its passage failed (doc.Embedding
	// is ignored). Decided deviation vector-kept-on-failed-reembedding (the TypeScript server nulls
	// the vector instead): the text columns and the full-text vector are written as by Upsert, a
	// vector the row already has is kept as it is, and such a row is marked as needing a new one
	// (embed_failed_at is set when it is not yet; an older mark is left, so an outage does not push
	// the retry back at every attempt). A row without a vector, new or not, stays without one and
	// keeps its mark as it is.
	UpsertEmbedFailed(ctx context.Context, doc Document) error
	// Remove deletes the tool documents of the refs; unknown refs and artifact documents are
	// ignored, an empty list is a no-op.
	Remove(ctx context.Context, refs []string) error
	// RefsOfServer is the refs indexed for a server, ordered by ref.
	RefsOfServer(ctx context.Context, server string) ([]string, error)
	// Servers is the servers that have at least one document, ordered by server (that order
	// decides which error ReindexAll reports first).
	Servers(ctx context.Context) ([]string, error)
	// Count is the number of tool documents (artifact documents are not counted).
	Count(ctx context.Context) (int, error)
	// WithoutEmbedding is up to limit documents that need a vector, in the sweep's order (never
	// attempted first, then the oldest mark, then by ref), skipping those marked failed within the
	// last hour: the rows stored without a vector and the rows that kept a stale one after a failed
	// re-embedding (UpsertEmbedFailed; their mark is set, their vector is not NULL).
	WithoutEmbedding(ctx context.Context, limit int) ([]domain.Candidate, error)
	// MarkEmbedFailed records that embedding the candidate's document failed, so the sweep skips it
	// for a while: the row (c.Source, or SourceCatalog when empty; c.Ref).
	MarkEmbedFailed(ctx context.Context, c domain.Candidate) error
	// FTSCandidates is up to limit refs ranked by full-text relevance, best first, among the
	// tools the filter lets through (filtered before the limit).
	FTSCandidates(ctx context.Context, query string, limit int, f domain.ToolFilter) ([]domain.Candidate, error)
	// VectorCandidates is up to limit documents whose cosine similarity to embedding is at least
	// minSimilarity, nearest first, among the tools the filter lets through (filtered before the limit).
	VectorCandidates(ctx context.Context, embedding []float32, limit int, minSimilarity float64, f domain.ToolFilter) ([]domain.Candidate, error)

	// UpsertArtifact writes the artifact's document by id as Upsert does a tool's ("set this
	// vector"); it does not cut the body (the use cases do).
	UpsertArtifact(ctx context.Context, doc ArtifactDocument) error
	// UpsertArtifactEmbedFailed writes the artifact's document when embedding it failed, as
	// UpsertEmbedFailed does a tool's: a stored vector is kept and marked, a new row has none.
	UpsertArtifactEmbedFailed(ctx context.Context, doc ArtifactDocument) error
	// RemoveArtifacts deletes the artifact documents of the ids; unknown ids and tool refs are
	// ignored, an empty list is a no-op.
	RemoveArtifacts(ctx context.Context, ids []string) error
	// ArtifactIDs is the ids of every artifact document, ordered by id.
	ArtifactIDs(ctx context.Context) ([]string, error)
	// CountArtifacts is the number of artifact documents.
	CountArtifacts(ctx context.Context) (int, error)
	// ArtifactFTSCandidates is FTSCandidates over the artifact documents of the filter's kinds and
	// folders (filtered before the limit). The folder ids are UUIDs.
	ArtifactFTSCandidates(ctx context.Context, query string, limit int, f domain.ArtifactFilter) ([]domain.Candidate, error)
	// ArtifactVectorCandidates is VectorCandidates over the artifact documents of the filter's
	// kinds and folders (filtered before the limit).
	ArtifactVectorCandidates(ctx context.Context, embedding []float32, limit int, minSimilarity float64, f domain.ArtifactFilter) ([]domain.Candidate, error)
}

// Logger receives the warnings the module absorbs. Fields never carry query text or document
// content. *slog.Logger satisfies it.
type Logger interface {
	WarnContext(ctx context.Context, msg string, args ...any)
}

// Deps is everything the use cases need: ports and plain values.
type Deps struct {
	Index    SearchIndex
	Embedder Embedder
	Tools    ToolSource
	// Artifacts is the source of the artifact documents.
	Artifacts ArtifactSource
	// Logger may be nil.
	Logger Logger
	// Clock may be nil (the wall clock); the sweep's time budget reads it.
	Clock kernel.Clock
	// MinSimilarity is the cosine floor of tool vector candidates (SEARCH_MIN_SIMILARITY).
	MinSimilarity float64
	// SkillsMinSimilarity is the cosine floor of artifact vector candidates, skills and
	// subagents (SEARCH_SKILLS_MIN_SIMILARITY).
	SkillsMinSimilarity float64
	// Parallelism is how many passages one indexing run embeds at once: the tools of one server
	// (IndexTools, IndexToolRefs, ReindexAll per server) and the artifacts of ReindexArtifacts.
	// Below 1 means 1, one after another. The composition passes EMBED_INDEX_CONCURRENCY.
	Parallelism int
	// Tracer opens a span per step of a search; nil: none.
	Tracer kernel.Tracer
}

func (d Deps) clock() kernel.Clock {
	if d.Clock == nil {
		return kernel.SystemClock{}
	}
	return d.Clock
}
