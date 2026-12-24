package search

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/modules/search/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/search/domain"
)

// The types the composition and the other modules exchange with the search module. They are
// aliases, so a value of one is a value of the module's own type.
type (
	// Deps is what the use cases need: the index, the embedder, the catalog's tool source, the
	// artifacts module's source and plain values. The composition fills it from the infrastructure.
	Deps = app.Deps
	// Embedder turns a text into a vector (Ready, EmbedPassage, EmbedQuery; the prefixes are its own).
	Embedder = app.Embedder
	// Index is the store of documents and the two candidate queries.
	Index = app.SearchIndex
	// ToolSource is the catalog as the index reads it (the catalog's Service satisfies it).
	ToolSource = app.ToolSource
	// ArtifactSource is the artifacts module as the index reads it (the artifacts Service
	// satisfies it).
	ArtifactSource = app.ArtifactSource
	// Document is one tool row of the index.
	Document = app.Document
	// ArtifactDocument is one artifact row of the index.
	ArtifactDocument = app.ArtifactDocument
	// ToolFilter narrows a tool search to servers and leaves out the refs closed to the person.
	ToolFilter = domain.ToolFilter
	// ArtifactFilter narrows an artifact search to kinds and folders (both required).
	ArtifactFilter = domain.ArtifactFilter
	// ArtifactHit is one artifact search result: the id, its kind and folder and a score in (0, 1].
	ArtifactHit = domain.ArtifactHit
	// Logger is what the module logs to (a *slog.Logger); it logs one warning and never content.
	Logger = app.Logger
	// Candidate is a document a query or the sweep names: its ref and server (SearchIndex returns them).
	Candidate = domain.Candidate
	// ToolHit is one search result: the tool ref, its server and a score in (0, 1].
	ToolHit = domain.ToolHit
	// EventHandler handles one outbox event (the shape of the platform's outbox handler).
	EventHandler = app.EventHandler
	// SweepOptions bound one run of the sweep that fills missing vectors.
	SweepOptions = app.SweepOptions
	// SweepResult is what a sweep did (refs only).
	SweepResult = app.SweepResult
)

// Dimensions is the length of every vector (multilingual-e5-small).
const Dimensions = app.Dimensions

// MsgVectorFallback is a record the module logs: the vector half of a search failed and the
// answer is text only.
const MsgVectorFallback = app.MsgVectorFallback

// MsgArtifactSkipped is the module's other record: an artifact was not indexed because its content
// cannot be read (it names the artifact id, never content).
const MsgArtifactSkipped = app.MsgArtifactSkipped

// Service is the search module's surface for the other modules, the CLI and the outbox worker. It
// holds the dependencies privately, since callers cannot name the application layer. Build it once
// with New and share it; it is safe for concurrent use as far as its ports are.
type Service struct{ d app.Deps }

// New builds the service over the module's dependencies. It panics when Index, Embedder, Tools or
// Artifacts is nil (a module without them would fail at the first event or search); Logger and
// Clock may be nil.
func New(d Deps) *Service {
	switch {
	case d.Index == nil:
		panic("search: Deps.Index is nil")
	case d.Embedder == nil:
		panic("search: Deps.Embedder is nil")
	case d.Tools == nil:
		panic("search: Deps.Tools is nil")
	case d.Artifacts == nil:
		panic("search: Deps.Artifacts is nil")
	}
	return &Service{d: d}
}

// SearchTools ranks the tools of the filter's servers for a query (full text and vector, fused). The
// caller decides which servers the person may use and which of their tools not; no server means no
// hits. A hit's ref is
// not checked against the catalog here.
func (s *Service) SearchTools(ctx context.Context, query string, limit int, f ToolFilter) ([]ToolHit, error) {
	return app.SearchTools(ctx, s.d, query, limit, f)
}

// SearchArtifacts ranks the artifacts of the filter's kinds and folders for a query (full text and
// vector, fused). The caller passes the folder ids the person may see, as read from the database;
// no kind or no folder means no hits.
func (s *Service) SearchArtifacts(ctx context.Context, query string, limit int, f ArtifactFilter) ([]ArtifactHit, error) {
	return app.SearchArtifacts(ctx, s.d, query, limit, f)
}

// ReindexArtifacts rebuilds the artifact documents and drops those of artifacts no longer
// indexable; it returns the number of artifact documents afterwards. An artifact whose content
// cannot be read loses its document and is logged; an embedder failure does not stop the run (the first error
// is returned at the end).
func (s *Service) ReindexArtifacts(ctx context.Context) (int, error) {
	return app.ReindexArtifacts(ctx, s.d)
}

// ReindexAll rebuilds the index from the catalog and drops documents of servers that are gone; it
// returns the number of tool rows in the index afterwards (artifact documents
// are rebuilt by ReindexArtifacts). An embedder failure does not stop the run:
// every tool still gets its text row, then the first error is returned.
func (s *Service) ReindexAll(ctx context.Context) (int, error) { return app.ReindexAll(ctx, s.d) }

// IndexMissingEmbeddings is the recovery sweep for documents stored without a vector and for
// documents marked after a failed re-embedding that kept their older vector.
func (s *Service) IndexMissingEmbeddings(ctx context.Context, opts SweepOptions) (SweepResult, error) {
	return app.IndexMissingEmbeddings(ctx, s.d, opts)
}

// EventKey names the aggregate an event of EventHandlers belongs to, for the outbox worker:
// "server:<slug>" for the catalog events, "artifact:<id>" for the artifact events that index, ""
// for the rest. Events of one key must be delivered one after another; different keys may run at
// once.
func EventKey(typ string, payload map[string]any) string { return app.EventKey(typ, payload) }

// EventHandlers is the table of outbox handlers keyed by event type: the catalog's
// tools_changed, tools_removed and server_changed (catalog.ecosystem_changed is handled by the
// catalog's wiring) and artifacts.EventTypes() (version_published,
// archived, unarchived and moved re-index the artifact; version_submitted, version_rejected,
// folder_policy_changed, folder_archived and folder_unarchived change no searchable row).
func (s *Service) EventHandlers() map[string]EventHandler { return app.EventHandlers(s.d) }
