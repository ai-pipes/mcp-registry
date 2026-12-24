package app

import (
	"context"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
	"github.com/ai-pipes/mcp-registry/internal/modules/search"
	searchapp "github.com/ai-pipes/mcp-registry/internal/modules/search/app"
)

func (i *fakeIndex) FTSCandidates(context.Context, string, int, search.ToolFilter) ([]search.Candidate, error) {
	return nil, nil
}

func (i *fakeIndex) VectorCandidates(context.Context, []float32, int, float64, search.ToolFilter) ([]search.Candidate, error) {
	return nil, nil
}

var _ searchapp.SearchIndex = (*fakeIndex)(nil)

// Runtime.Tracer reaches the process's upstream client and the search module.
func TestTheTracerReachesTheUpstreamClientAndSearch(t *testing.T) {
	r := tracetest.New()
	ctx, root := r.StartRoot(context.Background(), "root", kernel.SpanServer, kernel.TraceContext{})
	defer root.End()

	rt := bareRuntime(t)
	rt.Tracer = r
	cat := newCatalogWiring(rt, newIdentityWiring(rt))
	// Not a URL a request can go to: the operation fails before it opens a connection.
	if _, err := cat.upstream.ListTools(ctx, kernel.UpstreamTarget{URL: "ftp://upstream.invalid", Timeout: time.Second}); err == nil {
		t.Fatal("no error")
	}
	srt := searchRuntime(&logBuf{})
	srt.Tracer = r
	w := searchWiringOver(srt, newFakeIndex(), embedderHandle{Embedder: &fakeEmbedder{}}, fakeTools{}, fakeArtifacts{})
	if _, err := w.service.SearchTools(ctx, "q", 1, search.ToolFilter{Servers: []string{"gitea"}}); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, s := range r.Spans() {
		got[s.Name] = true
	}
	if !got["tools/list"] || !got["search.fts"] {
		t.Errorf("spans %v, want tools/list and search.fts among them", got)
	}
}
