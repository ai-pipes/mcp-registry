package app

import (
	"context"
	"errors"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/search/domain"
)

// ErrPanicked is what a panic inside a port during a search becomes. The panic value is never
// kept or logged (it could quote the query).
var ErrPanicked = errors.New("search: a search half panicked")

// MsgVectorFallback is the warning logged when the vector half of a search fails (the module's
// other record is MsgArtifactSkipped). Its fields are exactly {err: <kernel.ErrorLabel>}, never the query.
const MsgVectorFallback = "search: vector search failed, text-only fallback"

// SearchTools is hybrid search: full-text and vector candidates (similarity >= MinSimilarity)
// fused with RRF; it works on text alone when the embedder is not ready, fails, or the query is
// too long for it. Nothing matching and nothing above the floor gives no hits. A blank query,
// limit <= 0 or no servers gives none at once, with no index or embedder call. The filter says what
// the person may use; it reaches both candidate queries, so nothing else ever eats the limit.
// Both halves run concurrently; a full-text error is returned, a vector error only logged.
func SearchTools(ctx context.Context, d Deps, query string, limit int, f domain.ToolFilter) ([]domain.ToolHit, error) {
	q, ok := domain.PrepareQuery(query, limit, f.Servers)
	if !ok {
		return []domain.ToolHit{}, nil // never nil: callers render it as []
	}
	fts, vector, err := hybrid(ctx, d, q,
		func(ctx context.Context) ([]domain.Candidate, error) {
			return d.Index.FTSCandidates(ctx, q, domain.Candidates, f)
		},
		func(ctx context.Context, embedding []float32) ([]domain.Candidate, error) {
			return d.Index.VectorCandidates(ctx, embedding, domain.Candidates, d.MinSimilarity, f)
		})
	if err != nil {
		return nil, err
	}
	return domain.Fuse(fts, vector, limit), nil
}

// hybrid runs the two halves of a search for the prepared query q: textHalf (the full-text
// candidates) and vectorHalf (the vector candidates of the query's embedding). Its error is the
// full-text one; the vector half falls back to nil (see vectorCandidates).
func hybrid(
	ctx context.Context, d Deps, q string,
	textHalf func(ctx context.Context) ([]domain.Candidate, error),
	vectorHalf func(ctx context.Context, embedding []float32) ([]domain.Candidate, error),
) (fts, vector []domain.Candidate, err error) {
	// The full-text query runs in its own goroutine, the vector half on this one. A panic in a
	// port must not bypass the callers' recovery (HTTP, outbox) from a goroutine of ours.
	var (
		ftsErr error
		done   = make(chan struct{})
	)
	go func() {
		defer close(done)
		defer func() {
			if recover() != nil { // the value is dropped: it could quote the query
				fts, ftsErr = nil, ErrPanicked
			}
		}()
		ftsErr = step(ctx, d, "search.fts", kernel.ErrorLabel, func(ctx context.Context) (err error) {
			fts, err = textHalf(ctx)
			return err
		})
	}()
	vector = vectorCandidates(ctx, d, q, vectorHalf)
	<-done
	if ftsErr != nil {
		return nil, nil, ftsErr
	}
	return fts, vector, nil
}

// vectorCandidates is nil when the embedder is not ready, fails, or the query is too long (the
// last two without ever touching the embedder when too long); a failure after that is logged.
func vectorCandidates(ctx context.Context, d Deps, query string, vectorHalf func(ctx context.Context, embedding []float32) ([]domain.Candidate, error)) (found []domain.Candidate) {
	defer func() {
		if recover() != nil { // treated like any vector failure; the value is dropped
			found = nil
			warnFallback(ctx, d, ErrPanicked)
		}
	}()
	if !domain.QueryFitsTheEmbedder(query) || !d.Embedder.Ready(ctx) {
		return nil
	}
	var embedding []float32
	err := step(ctx, d, "search.embed", embedFailed, func(ctx context.Context) (err error) {
		embedding, err = d.Embedder.EmbedQuery(ctx, query)
		return err
	})
	if err == nil {
		err = step(ctx, d, "search.vector", kernel.ErrorLabel, func(ctx context.Context) (err error) {
			found, err = vectorHalf(ctx, embedding)
			return err
		})
		if err == nil {
			if found == nil {
				found = []domain.Candidate{}
			}
			return found
		}
	}
	warnFallback(ctx, d, err)
	return nil
}

// embedFailed is the error.type of every failed embedding of a query.
func embedFailed(error) string { return "embed_failed" }

// step runs one step of a search in a span of its own, which carries no attribute: nothing about
// the query or its hits. label gives the error.type of fn's error; a panic of fn passes through to
// the half's recovery with the span failed as ErrPanicked and ended.
func step(ctx context.Context, d Deps, name string, label func(error) string, fn func(ctx context.Context) error) error {
	ctx, span := kernel.TracerOr(d.Tracer).Start(ctx, name, kernel.SpanInternal)
	err := ErrPanicked
	defer func() {
		if err != nil {
			span.Fail(label(err))
		}
		span.End()
	}()
	err = fn(ctx)
	return err
}

func warnFallback(ctx context.Context, d Deps, err error) {
	if d.Logger != nil {
		d.Logger.WarnContext(ctx, MsgVectorFallback, "err", kernel.ErrorLabel(err))
	}
}
