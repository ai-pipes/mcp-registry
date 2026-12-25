package app_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
	"github.com/ai-pipes/mcp-registry/internal/modules/search/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/search/domain"
)

// tracedSearch searches for "merge" under a span, compares the answer with that of the same search
// without tracing, and returns the search's spans as "name error.type", sorted.
func tracedSearch(t *testing.T, w *world, query string) []string {
	t.Helper()
	filter := domain.ToolFilter{Servers: []string{"gitea"}}
	plain, plainErr := app.SearchTools(ctx, w.d, query, 10, filter)
	plainLogs := slices.Clone(w.log.logs)
	w.log.logs = nil

	r := tracetest.New()
	w.d.Tracer = r
	ctx, root := r.StartRoot(ctx, "root", kernel.SpanServer, kernel.TraceContext{})
	hits, err := app.SearchTools(ctx, w.d, query, 10, filter)
	spans := r.Spans() // all ended before the search returned
	if !slices.Equal(hits, plain) || !errors.Is(err, plainErr) || !reflect.DeepEqual(w.log.logs, plainLogs) {
		t.Errorf("traced: %v, %v, %v\nplain: %v, %v, %v", hits, err, w.log.logs, plain, plainErr, plainLogs)
	}
	return describe(t, spans, root)
}

func describe(t *testing.T, spans []tracetest.Span, root kernel.Span) []string {
	t.Helper()
	out := []string{}
	for _, s := range spans {
		if s.ParentID != root.Context().SpanID() || s.Kind != kernel.SpanInternal || len(s.Attrs) != 0 {
			t.Errorf("span %+v, want an internal child of the search's span without attributes", s)
		}
		out = append(out, strings.TrimSpace(s.Name+" "+s.ErrorType))
	}
	slices.Sort(out)
	return out
}

func TestSearchSpans(t *testing.T) {
	label := kernel.ErrorLabel(errors.New("x"))
	long := strings.Repeat("merge ", 5000)
	for name, c := range map[string]struct {
		set   func(*world)
		query string
		want  []string
	}{
		"both halves":            {want: []string{"search.embed", "search.fts", "search.vector"}},
		"embedder not ready":     {set: func(w *world) { w.emb.notReady = true }, want: []string{"search.fts"}},
		"query too long":         {query: long, want: []string{"search.fts"}},
		"embedder fails":         {set: func(w *world) { w.emb.failQuery = errors.New("merge") }, want: []string{"search.embed embed_failed", "search.fts"}},
		"embedder panics":        {set: func(w *world) { w.emb.panicQuery = true }, want: []string{"search.embed embed_failed", "search.fts"}},
		"vector query fails":     {set: func(w *world) { w.idx.errVec = errors.New("merge") }, want: []string{"search.embed", "search.fts", "search.vector " + label}},
		"full-text query fails":  {set: func(w *world) { w.idx.errFTS = errors.New("merge") }, want: []string{"search.embed", "search.fts " + label, "search.vector"}},
		"full-text query panics": {set: func(w *world) { w.idx.panicFTS = true }, want: []string{"search.embed", "search.fts " + kernel.ErrorLabel(app.ErrPanicked), "search.vector"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := searchWorld(t)
			if c.set != nil {
				c.set(w)
			}
			query := c.query
			if query == "" {
				query = "merge"
			}
			got := tracedSearch(t, w, query)
			if !slices.Equal(got, c.want) {
				t.Errorf("spans %q, want %q", got, c.want)
			}
			if strings.Contains(fmt.Sprint(got), "merge") {
				t.Errorf("the query is in the spans: %q", got)
			}
		})
	}
}

// The ports run under their own step's span, so the SQL of a half is its child.
func TestSearchStepsCarryTheirSpan(t *testing.T) {
	w := searchWorld(t)
	r := tracetest.New()
	spy := &spanSpy{Embedder: w.emb, SearchIndex: w.idx}
	w.d.Tracer, w.d.Embedder, w.d.Index = r, spy, spy.index()
	ctx, root := r.StartRoot(ctx, "root", kernel.SpanServer, kernel.TraceContext{})
	defer root.End()
	if _, err := app.SearchTools(ctx, w.d, "merge", 10, domain.ToolFilter{Servers: []string{"gitea"}}); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, s := range r.Spans() {
		ids[s.Name] = s.SpanID
	}
	want := map[string]string{"search.fts": spy.fts, "search.embed": spy.embed, "search.vector": spy.vector}
	if !reflect.DeepEqual(ids, want) {
		t.Errorf("spans %v, the ports ran under %v", ids, want)
	}
}

// spanSpy notes the span each port was called under; every field has one writer.
type spanSpy struct {
	app.Embedder
	app.SearchIndex
	fts, embed, vector string
}

type spyIndex struct {
	app.SearchIndex
	s *spanSpy
}

func (s *spanSpy) index() app.SearchIndex { return spyIndex{s.SearchIndex, s} }

func spanIDOf(ctx context.Context) string {
	tc, _ := kernel.ActiveSpanOf(ctx)
	return tc.SpanID()
}

func (s *spanSpy) EmbedQuery(ctx context.Context, q string) ([]float32, error) {
	s.embed = spanIDOf(ctx)
	return s.Embedder.EmbedQuery(ctx, q)
}

func (i spyIndex) FTSCandidates(ctx context.Context, q string, limit int, f domain.ToolFilter) ([]domain.Candidate, error) {
	i.s.fts = spanIDOf(ctx)
	return i.SearchIndex.FTSCandidates(ctx, q, limit, f)
}

func (i spyIndex) VectorCandidates(ctx context.Context, e []float32, limit int, floor float64, f domain.ToolFilter) ([]domain.Candidate, error) {
	i.s.vector = spanIDOf(ctx)
	return i.SearchIndex.VectorCandidates(ctx, e, limit, floor, f)
}

func TestSkillSearchHasTheSameSpans(t *testing.T) {
	w := searchWorld(t)
	r := tracetest.New()
	w.d.Tracer = r
	ctx, root := r.StartRoot(ctx, "root", kernel.SpanServer, kernel.TraceContext{})
	defer root.End()
	f := domain.ArtifactFilter{Kinds: []string{"skill"}, FolderIDs: []string{"3f1c1a52-0000-4000-8000-000000000001"}}
	if _, err := app.SearchArtifacts(ctx, w.d, "merge", 10, f); err != nil {
		t.Fatal(err)
	}
	if got, want := describe(t, r.Spans(), root), []string{"search.embed", "search.fts", "search.vector"}; !slices.Equal(got, want) {
		t.Errorf("spans %q, want %q", got, want)
	}
}

func TestSearchWithoutAnActiveSpanMakesNone(t *testing.T) {
	w := searchWorld(t)
	r := tracetest.New()
	w.d.Tracer = r
	if _, err := app.SearchTools(ctx, w.d, "merge", 10, domain.ToolFilter{Servers: []string{"gitea"}}); err != nil {
		t.Fatal(err)
	}
	if got := r.Spans(); len(got) != 0 {
		t.Errorf("spans %+v", got)
	}
}
