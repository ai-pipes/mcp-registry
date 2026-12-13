package app

import (
	"context"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	catinfra "github.com/ai-pipes/mcp-registry/internal/modules/catalog/infra"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
	gwinfra "github.com/ai-pipes/mcp-registry/internal/modules/gateway/infra"
	"github.com/ai-pipes/mcp-registry/internal/platform/crypto"
)

type ctxKey struct{}

// markedUpstream is an upstream client with an identity (the real client is an empty struct, whose
// pointers all compare equal).
type markedUpstream struct {
	kernel.UpstreamClient
	id int
}

// What the gateway shares with the other modules is pinned by identity: a second connections
// service would lose the single flight (the Postgres lock hides it), a second upstream client
// would be a second configuration of the process, and every value from the configuration must come
// from it.
func TestTheGatewayIsBuiltFromTheProcessesOwnPieces(t *testing.T) {
	rt := bareRuntime(t)
	rt.Config.PublicURL = "https://gw.example.com/base//"
	rt.Config.UpstreamMaxResponseBytes = 123456
	ctx := context.WithValue(context.Background(), ctxKey{}, "calls")
	rt.CallsContext = ctx

	id := newIdentityWiring(rt)
	client := &markedUpstream{id: 1}
	cat := catalogWiringOver(rt, id, catinfra.NewPg(nil), client)
	con := newConnectionsWiring(rt, id, cat)
	gw := newGatewayWiring(rt, id, cat, con, newSearchWiring(rt, cat, newArtifactsWiring(rt, id)))

	if got, ok := gw.deps.Credentials.(*connections.Service); !ok || got != con.service {
		t.Errorf("the gateway's credentials are %T %p, want the connections wiring's one service %p", gw.deps.Credentials, got, con.service)
	}
	if gw.deps.Upstream != kernel.UpstreamClient(client) {
		t.Error("the gateway has its own upstream client, not the catalog's")
	}
	if _, ok := gw.deps.Validator.(*gwinfra.ArgsValidator); !ok {
		t.Errorf("validator %T", gw.deps.Validator)
	}
	if gw.deps.MaxResponseBytes != 123456 {
		t.Errorf("MaxResponseBytes = %d, want UPSTREAM_MAX_RESPONSE_BYTES", gw.deps.MaxResponseBytes)
	}
	if gw.deps.PublicURL != "https://gw.example.com/base" {
		t.Errorf("PublicURL = %q", gw.deps.PublicURL)
	}
	if gw.deps.BaseContext != ctx {
		t.Error("BaseContext is not Runtime.CallsContext")
	}
	if gw.deps.Concurrency != nil {
		t.Errorf("MCP_MAX_CONCURRENT_PER_USER is 0 (bare runtime), yet the gateway has a limiter %T", gw.deps.Concurrency)
	}
	if _, ok := gw.deps.Envelopes.(gwinfra.SealedEnvelopes); !ok {
		t.Errorf("envelopes %T", gw.deps.Envelopes)
	}
	if got := string(gw.httpOptions().ServerExtensions); got != `{"io.modelcontextprotocol/tasks":{}}` {
		t.Errorf("server/discover advertises %s", got)
	}
	if gw.deps.Clock == nil || gw.deps.Secrets == nil || gw.deps.CallLog == nil || gw.deps.Quota == nil || gw.deps.Catalog == nil {
		t.Errorf("deps: %+v", gw.deps)
	}
}

// MCP_MAX_CONCURRENT_PER_USER above 0 gives the gateway one in-memory limiter with that limit.
func TestTheGatewayCapsCallsInFlightPerPersonFromTheConfiguration(t *testing.T) {
	rt := bareRuntime(t)
	rt.Config.MCPMaxConcurrentPerUser = 3
	id := newIdentityWiring(rt)
	cat := catalogWiringOver(rt, id, catinfra.NewPg(nil), &markedUpstream{id: 2})
	con := newConnectionsWiring(rt, id, cat)
	gw := newGatewayWiring(rt, id, cat, con, newSearchWiring(rt, cat, newArtifactsWiring(rt, id)))
	l, ok := gw.deps.Concurrency.(*gwinfra.ConcurrencyLimiter)
	if !ok || l.Limit() != 3 {
		t.Fatalf("limiter %T, want *infra.ConcurrencyLimiter with limit 3", gw.deps.Concurrency)
	}
}

// countingMetrics is a kernel.Metrics with an identity.
type countingMetrics struct {
	kernel.Metrics
	id int
}

// The gateway and identity count into the process's one Runtime.Metrics (the registry METRICS_PORT
// serves); nothing builds its own.
func TestTheModulesCountIntoTheRuntimesMetrics(t *testing.T) {
	rt := bareRuntime(t)
	m := &countingMetrics{Metrics: kernel.NoMetrics, id: 1}
	rt.Metrics = m
	id := newIdentityWiring(rt)
	cat := catalogWiringOver(rt, id, catinfra.NewPg(nil), &markedUpstream{id: 3})
	con := newConnectionsWiring(rt, id, cat)
	gw := newGatewayWiring(rt, id, cat, con, newSearchWiring(rt, cat, newArtifactsWiring(rt, id)))
	if gw.deps.Metrics != kernel.Metrics(m) {
		t.Errorf("the gateway's metrics are %T, not Runtime.Metrics", gw.deps.Metrics)
	}
	if id.deps.Metrics != kernel.Metrics(m) {
		t.Errorf("identity's metrics are %T, not Runtime.Metrics", id.deps.Metrics)
	}
}

// An envelope sealed under the previous key opens while SECRETS_KEY_OLD is set (a rotation does
// not cut an input exchange or a task short), and not with an unrelated key.
func TestEnvelopeOpensWithTheOldKey(t *testing.T) {
	oldKey, newKey := []byte("0123456789abcdef0123456789abcdef"), []byte("fedcba9876543210fedcba9876543210")
	oldBox, err := crypto.NewAESGCMBox(oldKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	env, err := gwinfra.NewEnvelopes(oldBox).Seal(gateway.PurposeInput, []byte(`{"v":1}`))
	if err != nil {
		t.Fatal(err)
	}
	rotated, _ := crypto.NewAESGCMBox(newKey, oldKey)
	if got, ok := gwinfra.NewEnvelopes(rotated).Open(gateway.PurposeInput, env); !ok || string(got) != `{"v":1}` {
		t.Fatalf("the rotated box does not open it: %s %v", got, ok)
	}
	other, _ := crypto.NewAESGCMBox(newKey, nil)
	if _, ok := gwinfra.NewEnvelopes(other).Open(gateway.PurposeInput, env); ok {
		t.Fatal("another key opened it")
	}
}
