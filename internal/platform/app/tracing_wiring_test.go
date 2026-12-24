package app

import (
	"context"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	conapp "github.com/ai-pipes/mcp-registry/internal/modules/connections/app"
	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/search"
	searchapp "github.com/ai-pipes/mcp-registry/internal/modules/search/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/scheduler"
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

// Every outbound HTTP client of the core opens its span through Runtime.Tracer, under its own
// service name. Nothing answers the requests: port 1 is closed, and the metadata fetcher refuses it.
func TestTheTracerReachesTheOutboundClients(t *testing.T) {
	r := tracetest.New()
	ctx, root := r.StartRoot(context.Background(), "root", kernel.SpanServer, kernel.TraceContext{})
	defer root.End()

	const closed = "http://127.0.0.1:1"
	rt := bareRuntime(t)
	rt.Tracer = r
	rt.Config.OIDC = &config.OIDCClient{Issuer: closed, ClientID: "cid", ClientSecret: config.NewSecret("fake")}
	rt.Config.Embedder, rt.Config.EmbedderURL, rt.Config.EmbedderModel = "openai-compatible", closed, "m"
	id := newIdentityWiring(rt)
	con := connectionsWiringOver(rt, id, newCatalogWiring(rt, id), &memConnections{}, &memPendingConnects{})
	revoke := closed + "/revoke"
	for service, request := range map[string]func() error{
		"oidc": func() error {
			_, err := id.deps.OIDC.AuthorizationURL(ctx, idapp.OIDCAuthorizationInput{State: kernel.NewSecret("s"), CodeChallenge: "c", Nonce: kernel.NewSecret("n")})
			return err
		},
		"client_metadata": func() error {
			_, err := id.deps.ClientMetadata.Fetch(ctx, "https://127.0.0.1:1/client.json")
			return err
		},
		"oauth": func() error {
			return con.deps.OAuth.Revoke(ctx, catalog.OAuthClientConfig{TokenURL: closed + "/token", RevokeURL: &revoke, ClientID: "c"}, conapp.NewClientSecret("fake"), kernel.NewSecret("fake"))
		},
		"embedder": func() error {
			_, err := embedderFor(rt.Config, rt.Metrics, rt.Tracer).EmbedQuery(ctx, "q")
			return err
		},
	} {
		before := len(r.Spans())
		if err := request(); err == nil {
			t.Errorf("%s: no error", service)
		}
		got := r.Spans()[before:]
		if len(got) != 1 || got[0].ParentID != root.Context().SpanID() || got[0].Attrs["mcp_registry.service"] != service || got[0].ErrorType == "" {
			t.Errorf("%s: spans %+v", service, got)
		}
	}
}

// The scheduled jobs run in spans of Runtime.Tracer. The watcher, which runs as long as the lead
// lasts, does not: it would hold one span for days, and everything it does would hang under it.
func TestTheTracerReachesTheJobs(t *testing.T) {
	rt := bareRuntime(t)
	rt.Config.UpstreamWatch = true
	own := map[string]bool{}
	for _, j := range newCatalogWiring(rt, newIdentityWiring(rt)).jobs() {
		own[j.Name] = j.OwnSpans
	}
	if len(own) != 2 || own["catalog-sync"] || !own["catalog-watch"] {
		t.Errorf("OwnSpans %v, want catalog-watch only", own)
	}

	r := tracetest.New()
	serving := make(chan struct{})
	close(serving)
	ctx, cancel := context.WithCancel(context.Background())
	runJobsWhileLeading(discardLogger(), r, nil, []scheduler.Job{{Name: "j", Every: time.Hour, Run: func(context.Context) error {
		cancel()
		return nil
	}}}, serving)(ctx)
	if got := r.Spans(); len(got) != 1 || got[0].Name != "job j" {
		t.Errorf("spans %+v", got)
	}
}
