package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/search"
	searchinfra "github.com/ai-pipes/mcp-registry/internal/modules/search/infra"
	"github.com/ai-pipes/mcp-registry/internal/modules/search/infra/onnx"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
	"github.com/ai-pipes/mcp-registry/internal/platform/outbox"
	"github.com/ai-pipes/mcp-registry/internal/platform/tracing"
)

// The sweep that fills the vectors an embedder outage left empty: v1.0.1:apps/server/src/platform/main.ts
// (EMBED_SWEEP_INTERVAL_MS, EMBED_SWEEP_LIMIT). It runs from the outbox worker's loop.
const (
	embedSweepEvery = 5 * time.Minute
	embedSweepLimit = 20
)

// The one record the search wiring adds (the TypeScript server logs nothing here: it loads the
// model on first use). A warning, not an error: text search keeps working and the embedder is
// tried again on use. "reason" is a fixed word, never a path or an error text.
const (
	msgEmbedderUnavailable = "search: local embedder unavailable, search is text-only until it loads"
	reasonNotBuilt         = "not_built"
	reasonLoadFailed       = "load_failed"
	reasonLoadTimeout      = "load_timeout"
)

// modelLoadBound is how long the start waits for the local model. A load that takes longer (a
// hung disk, a stuck mount) logs the same record with reason load_timeout and the start goes on;
// the load itself continues in the background and the embedder reports ready when it is done.
const modelLoadBound = 2 * time.Minute

// embedderHandle is the embedder the composition chose and what the lifecycle needs from it. load
// and close are nil for an embedder that has none (the OpenAI-compatible adapter holds no state).
type embedderHandle struct {
	search.Embedder
	// load blocks until the model is loaded and returns the load error.
	load func(ctx context.Context) error
	// close releases the model; it waits for a run in flight and is safe to call twice.
	close func() error
}

// embedderFor is the embedder named by EMBEDDER: `local` (the default) is the ONNX model read
// from MODEL_DIR, the library at the image's fixed path, running up to EMBED_CONCURRENCY texts at
// once (at most EMBED_INDEX_CONCURRENCY of them passages) and reporting its slot waits to m
// and, as spans, to tracer; `openai-compatible` is the HTTP adapter at EMBEDDER_URL, its requests
// spans of tracer.
// Building one loads nothing (the CLI builds every module for every command).
func embedderFor(cfg config.Config, m kernel.Metrics, tracer kernel.Tracer) embedderHandle {
	if cfg.Embedder == "openai-compatible" {
		return embedderHandle{Embedder: searchinfra.NewOpenAIEmbedder(cfg.EmbedderURL, cfg.EmbedderModel, nil, tracing.Transport(tracer, "embedder"))}
	}
	e := onnx.NewLocal(onnx.Options{ModelDir: cfg.ModelDir, Concurrency: cfg.EmbedConcurrency, IndexConcurrency: cfg.EmbedIndexConcurrency, OnWait: embedWaitReporter(m), Tracer: tracer})
	return embedderHandle{Embedder: e, load: e.Load, close: e.Close}
}

// embedWaitReporter is the local embedder's OnWait: mcp_registry_embed_wait_seconds by lane.
func embedWaitReporter(m kernel.Metrics) func(lane string, d time.Duration) {
	m = kernel.MetricsOr(m)
	return func(lane string, d time.Duration) { m.EmbedWait(lane, d) }
}

// searchWiring is the search module built from the runtime. Building it makes no request and
// loads no model.
type searchWiring struct {
	rt       Runtime
	service  *search.Service
	embedder embedderHandle
	// loadBound is how long BeforeServing waits for the load (modelLoadBound; tests shorten it).
	loadBound time.Duration
}

func newSearchWiring(rt Runtime, cat catalogWiring, art artifactsWiring) searchWiring {
	return searchWiringOver(rt, searchinfra.NewPgIndex(rt.Pool), embedderFor(rt.Config, rt.Metrics, rt.Tracer), cat.service, art.service)
}

// searchWiringOver builds the module over the given index, embedder, catalog and artifacts (tests
// hand in an in-memory index and a fake embedder). It panics when one of them would be nil.
func searchWiringOver(rt Runtime, index search.Index, emb embedderHandle, tools search.ToolSource, arts search.ArtifactSource) searchWiring {
	return searchWiring{
		rt: rt, embedder: emb, loadBound: modelLoadBound,
		service: search.New(search.Deps{
			Index: index, Embedder: emb.Embedder, Tools: tools, Artifacts: arts,
			Clock: rt.Clock, Logger: rt.Logger, MinSimilarity: rt.Config.SearchMinSimilarity,
			SkillsMinSimilarity: rt.Config.SearchSkillsMinSimilarity,
			// No more documents at once than the embedder lets passages run.
			Parallelism: rt.Config.EmbedIndexConcurrency,
			Tracer:      rt.Tracer,
		}),
	}
}

// module is what search adds to the server: handlers for ALL the catalog's and the artifacts'
// event types (the assembly refuses a partial table, because the worker marks an event of an
// unhandled type as processed), the sweep, the model load before serving, the embedder's release and `reindex`.
// search_tools is the gateway's (a later milestone); search has no routes.
func (w searchWiring) module() Module {
	m := Module{
		Handlers: map[string]outbox.Handler{},
		EventKey: search.EventKey,
		Sweeps:   []outbox.Sweep{{Every: embedSweepEvery, Run: w.sweep}},
		Commands: []CLICommand{w.reindexCommand()},
	}
	for typ, h := range w.service.EventHandlers() {
		m.Handlers[typ] = outbox.Handler(h)
	}
	if w.embedder.load != nil {
		m.BeforeServing = w.loadModel
	}
	if w.embedder.close != nil {
		m.Closers = []func(context.Context) error{w.closeEmbedder}
	}
	return m
}

// sweep is indexMissingEmbeddings with the TypeScript period and limit; the result is dropped, as
// there. A cancelled run (the worker stops) returns an error wrapping context.Canceled.
func (w searchWiring) sweep(ctx context.Context) error {
	_, err := w.service.IndexMissingEmbeddings(ctx, search.SweepOptions{Limit: embedSweepLimit})
	return err
}

// closeEmbedder releases the embedder, but gives up waiting when ctx ends: Close waits for a load
// or a run in flight, and a hung one must not hold the shutdown past its limit. The shutdown then
// logs its timeout and exits 1; the close goes on in its goroutine until the process ends.
func (w searchWiring) closeEmbedder(ctx context.Context) error {
	done := make(chan error, 1)
	go func() { done <- w.embedder.close() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// loadModel loads the local embedder before the server accepts requests (decided deviation
// ready-before-serving: the first search is answered with the vector half, and /healthz never
// reports the model). A failure never stops the start: one warning and text search; the embedder
// tries again on its next use, so a model that appears later is picked up. The wait is bounded
// (loadBound): past it the same warning with reason load_timeout, and the start goes on while the
// load finishes in the background. A load cut short by the shutdown logs nothing.
func (w searchWiring) loadModel(ctx context.Context) {
	done := make(chan error, 1)
	go func() { done <- w.embedder.load(ctx) }()
	timer := time.NewTimer(w.loadBound)
	defer timer.Stop()
	var err error
	reason := reasonLoadFailed
	select {
	case err = <-done:
	case <-timer.C:
		w.rt.Logger.WarnContext(ctx, msgEmbedderUnavailable, "reason", reasonLoadTimeout)
		return
	case <-ctx.Done():
		return
	}
	if err == nil || ctx.Err() != nil {
		return
	}
	if errors.Is(err, onnx.ErrNotBuilt) {
		reason = reasonNotBuilt
	}
	w.rt.Logger.WarnContext(ctx, msgEmbedderUnavailable, "reason", reason, logging.ErrAttr(err))
}

// reindexCommand is `reindex` (v1.0.1:apps/server/src/platform/cli-commands.ts reindexCommand; the guard only warns).
func (w searchWiring) reindexCommand() CLICommand {
	return CLICommand{Name: "reindex", Usage: `  reindex
      Rebuild the search index for every server and artifact.
`, Guard: GuardWarn, Run: w.reindex}
}

// reindex rebuilds the index from the catalog, drops the documents of servers that are gone and
// prints `reindexed <n> tool(s)`, n being the tool rows of the index afterwards (decided deviation
// reindex-wording: the reference says `server(s)` for the same number). It then rebuilds the
// artifact documents, even when the tools failed, and prints `reindexed <m> artifact(s)` when m >
// 0: an install without artifacts prints exactly what it printed before (compat pins it). Each
// line is printed only when its part succeeded. An embedder failure does not stop either part:
// every tool and artifact gets its text row first, then the command fails with the first error,
// `error: unexpected failure` (the reference ends with an unhandled rejection), exit 1, and what
// was written stays. The process loads the model itself, on its first embedding, and releases it
// on exit.
func (w searchWiring) reindex(ctx context.Context, cio CLIIO, args []string) error {
	p, err := argSpec{}.parse(args)
	if err != nil {
		return err
	}
	if err := p.expectPositionals(0); err != nil {
		return err
	}
	tools, toolsErr := w.service.ReindexAll(ctx)
	if toolsErr == nil {
		out(cio, fmt.Sprintf("reindexed %d tool(s)", tools))
	}
	artsErr := ctx.Err() // an interrupted run stops here
	if artsErr == nil {
		var arts int
		arts, artsErr = w.service.ReindexArtifacts(ctx)
		if artsErr == nil && arts > 0 {
			out(cio, fmt.Sprintf("reindexed %d artifact(s)", arts))
		}
	}
	err = toolsErr
	if err == nil {
		err = artsErr
	}
	if err == nil {
		return nil
	}
	if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return CommandError(msgInterrupted)
	}
	return err
}
