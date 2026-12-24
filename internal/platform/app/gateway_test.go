package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
	catinfra "github.com/ai-pipes/mcp-registry/internal/modules/catalog/infra"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
	gwhttp "github.com/ai-pipes/mcp-registry/internal/modules/gateway/http"
	gwinfra "github.com/ai-pipes/mcp-registry/internal/modules/gateway/infra"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/crypto"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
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
	tracer := tracetest.New()
	rt.Tracer = tracer

	id := newIdentityWiring(rt)
	client := &markedUpstream{id: 1}
	cat := catalogWiringOver(rt, id, catinfra.NewPg(nil), client)
	con := newConnectionsWiring(rt, id, cat)
	gw := gatewayOver(rt, id, cat, con)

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
	if gw.deps.Tracer != kernel.Tracer(tracer) || con.deps.Tracer != kernel.Tracer(tracer) {
		t.Errorf("tracers %T and %T, want Runtime.Tracer in the gateway and in connections", gw.deps.Tracer, con.deps.Tracer)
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
	gw := gatewayOver(rt, id, cat, con)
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
	gw := gatewayOver(rt, id, cat, con)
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

// The composed /mcp carries the artifacts extension: seven tools in order, the resources
// capability and the skills extension in both eras (server/discover adds the gateway's tasks
// extension), and tools/list with the instructions inside the agents' budget.
func TestMCPSurfaceWithArtifacts(t *testing.T) {
	w := newWirings(bareRuntime(t))
	deps := w.gw.mcpDeps()
	if len(deps.Extensions) != 1 {
		t.Fatalf("extensions %v", deps.Extensions)
	}
	if deps.Catalog != w.cat.service || deps.Connections != w.con.service || deps.Search != w.srch.service || deps.Gateway != w.gw.service {
		t.Fatal("the /mcp deps are not the wirings' services")
	}
	bearer := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			p := identity.Principal{UserID: "alice", Name: "alice", Role: identity.RoleMember, Groups: []string{}, Via: identity.ViaToken}
			next.ServeHTTP(rw, r.WithContext(context.WithValue(r.Context(), skillsPrincipalKey{}, p)))
		})
	}
	principal := func(r *http.Request) (identity.Principal, bool) {
		p, ok := r.Context().Value(skillsPrincipalKey{}).(identity.Principal)
		return p, ok
	}
	opts := w.gw.httpOptions()
	opts.PublicURL = "http://localhost"
	h := gwhttp.MCPHandler(gwhttp.Guards{Bearer: httpx.Middleware(bearer), Principal: principal}, deps, opts)

	list := postMCP(t, h, "tools/list", map[string]any{}, false)
	var tools []map[string]any
	if err := json.Unmarshal(list.Result["tools"], &tools); err != nil {
		t.Fatalf("tools/list %+v", list)
	}
	var names []string
	for _, tl := range tools {
		names = append(names, tl["name"].(string))
	}
	if want := []string{"list_servers", "search_tools", "describe_tool", "call_tool", "search_skills", "list_folders", "get_skill"}; !slices.Equal(names, want) {
		t.Fatalf("tools %v, want %v", names, want)
	}

	init := postMCP(t, h, "initialize", map[string]any{
		"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "x", "version": "1"},
	}, false)
	const caps = `{"tools":{"listChanged":false},"resources":{"listChanged":false},"extensions":{"io.modelcontextprotocol/skills":{}}}`
	if got := compactJSON(t, init.Result["capabilities"]); got != caps {
		t.Errorf("initialize capabilities %s", got)
	}
	discover := postMCP(t, h, "server/discover", map[string]any{}, true)
	const discoverCaps = `{"tools":{"listChanged":false},"resources":{"listChanged":false},"extensions":{"io.modelcontextprotocol/skills":{},"io.modelcontextprotocol/tasks":{}}}`
	if got := compactJSON(t, discover.Result["capabilities"]); got != discoverCaps {
		t.Errorf("server/discover capabilities %s", got)
	}
	var instructions string
	_ = json.Unmarshal(init.Result["instructions"], &instructions)
	if !strings.HasSuffix(instructions, " Skills: before a task that needs specialized knowledge, a project convention or a repeatable process, call search_skills with a short description of the task; if a result fits, call get_skill with its slug and follow its SKILL.md (load other files only when SKILL.md says so, with get_skill(slug, path)). list_folders gives folder slugs to narrow search_skills.") {
		t.Errorf("instructions %q", instructions)
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]any{"tools": tools}); err != nil {
		t.Fatal(err)
	}
	size := len(utf16.Encode([]rune(strings.TrimSpace(buf.String())))) + len(utf16.Encode([]rune(instructions)))
	if size >= 8000 {
		t.Fatalf("tools/list + instructions: %d UTF-16 units, the budget is under 8000", size)
	}
	t.Logf("tools/list + instructions: %d of 8000", size)
}

func compactJSON(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		t.Fatalf("not JSON: %s", raw)
	}
	return buf.String()
}

// gatewayOver is the gateway wiring over the given modules, with search and artifacts built from
// them as newWirings does.
func gatewayOver(rt Runtime, id identityWiring, cat catalogWiring, con connectionsWiring) gatewayWiring {
	art := newArtifactsWiring(rt, id)
	srch := newSearchWiring(rt, cat, art)
	art.bindSearch(srch)
	return newGatewayWiring(rt, id, cat, con, srch, art)
}
