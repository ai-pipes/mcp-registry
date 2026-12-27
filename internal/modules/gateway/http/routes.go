package http

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// Catalog is what the meta-tools read of the catalog (*catalog.Service): the port of the use cases.
type Catalog = app.PersonCatalog

// Connections is the person's connection list (*connections.Service).
type Connections = app.PersonConnections

// Search is the tool search (*search.Service).
type Search = app.ToolSearch

// Gateway is the module's own use cases (*gateway.Service).
type Gateway interface {
	CallTool(ctx context.Context, c gateway.CallToolCommand) (gateway.CallToolAnswer, error)
	TaskGet(ctx context.Context, c gateway.TaskCommand) (gateway.TaskReply, error)
	TaskUpdate(ctx context.Context, c gateway.TaskCommand) (gateway.TaskReply, error)
	TaskCancel(ctx context.Context, c gateway.TaskCommand) (gateway.TaskReply, error)
	ListCalls(ctx context.Context, q gateway.ListCallsQuery) ([]gateway.CallRecord, error)
	OwnUsage(ctx context.Context, q gateway.OwnUsageQuery) (gateway.Usage, error)
	SummarizeCalls(ctx context.Context, q gateway.CallsSummaryQuery) (gateway.CallsSummary, error)
	ListFailingServers(ctx context.Context, p gateway.Principal) ([]gateway.FailingServer, error)
}

// Deps are the services the routes use; the composition passes the modules' shared services.
type Deps struct {
	Catalog     Catalog
	Connections Connections
	Search      Search
	Gateway     Gateway
	// Extensions are what other modules add to /mcp (MCPHandler merges them once, in order).
	Extensions []MCPExtension
}

// Options configure the routes.
type Options struct {
	// PublicURL is PUBLIC_URL: its origin is the only Origin /mcp accepts, its host name is
	// allowed as Host, and the connections link of the meta-tools is built from it.
	PublicURL string
	// AllowedHosts is ALLOWED_HOSTS: further Host names /mcp is served under.
	AllowedHosts []string
	// Version is the server version in serverInfo.
	Version string
	// MaxBodyBytes is MCP_MAX_BODY_BYTES; the composition's body limit already enforces it, the
	// handler reads at most that much again. Zero or less: no second limit.
	MaxBodyBytes int64
	// Logger receives the unexpected failures of the meta-tools; nil is slog's default.
	Logger *slog.Logger
	// ServerExtensions is the extensions object server/discover advertises in its capabilities
	// (2026-07-28 ServerCapabilities.extensions); nil or empty: none, the key is left out. It must be
	// a JSON object; once an extension declares an extension key, its values must be JSON objects
	// too (they are merged with the extensions' entries). The classic initialize result never
	// carries it.
	ServerExtensions json.RawMessage
}

// Guards are what the routes take from the identity module.
type Guards struct {
	// Session demands a session (the web API), Admin an administrator after it.
	Session, Admin httpx.Middleware
	// Bearer demands an sk_ token (/mcp only).
	Bearer httpx.Middleware
	// Principal reads the principal a guard stored.
	Principal func(*http.Request) (identity.Principal, bool)
}

// mcpMethods are the HTTP methods routed to /mcp: every one goes through the guards, then POST is
// served and the others are 405 (HEAD is served by the GET route).
var mcpMethods = []string{
	http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete,
	http.MethodOptions, http.MethodTrace,
}

// Routes is everything the gateway serves: /mcp (exactly that path, every method above, behind
// Host, Origin and the bearer token), GET /api/calls, /api/calls/summary and /api/calls/failing for
// administrators and GET /api/usage for everyone with a session (a prefix guards every path at or under it, so an unknown one there gets
// the guard's answer first). The guards are identity's.
func Routes(svc *identity.Service, d Deps, o Options) ([]httpx.Route, []httpx.Prefix) {
	return RoutesWith(Guards{
		Session: svc.RequireSession(), Admin: identity.RequireAdmin(), Bearer: svc.RequireBearerToken(), Principal: identity.PrincipalOf,
	}, d, o)
}

// RoutesWith is Routes over the given guards. It panics when PUBLIC_URL has no origin
// (configuration validates it earlier).
func RoutesWith(g Guards, d Deps, o Options) ([]httpx.Route, []httpx.Prefix) {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	mcp := MCPHandler(g, d, o)
	routes := make([]httpx.Route, 0, len(mcpMethods)+4)
	for _, m := range mcpMethods {
		routes = append(routes, httpx.Route{Method: m, Path: "/mcp", Handler: mcp})
	}
	routes = append(routes,
		httpx.Route{Method: http.MethodGet, Path: "/api/calls", Handler: &callsHandler{g: g, gw: d.Gateway}},
		httpx.Route{Method: http.MethodGet, Path: "/api/calls/summary", Handler: &callsSummaryHandler{g: g, gw: d.Gateway}},
		httpx.Route{Method: http.MethodGet, Path: "/api/calls/failing", Handler: &failingServersHandler{g: g, gw: d.Gateway}},
		httpx.Route{Method: http.MethodGet, Path: "/api/usage", Handler: &usageHandler{g: g, gw: d.Gateway}})
	prefixes := []httpx.Prefix{
		{Path: "/api/calls", Middleware: []httpx.Middleware{g.Session, g.Admin}},
		{Path: "/api/usage", Middleware: []httpx.Middleware{g.Session}},
	}
	return routes, prefixes
}

// MCPHandler is /mcp with its guards, in the reference's order: the Host allow-list, the Origin,
// the bearer token, then the JSON-RPC endpoint. The body limit is the composition's. It panics on
// extensions that collide with the gateway or with each other (newSurface).
func MCPHandler(g Guards, d Deps, o Options) http.Handler {
	origin, ok := httpx.OriginOf(o.PublicURL)
	if !ok {
		panic("gateway http: the public URL is not an absolute URL")
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if ext := bytes.TrimSpace(o.ServerExtensions); len(ext) > 0 && (httpx.JSONKind(ext) != "object" || !json.Valid(ext)) {
		panic("gateway http: ServerExtensions is not a JSON object")
	}
	h := &endpoint{
		d: d, o: o, principal: g.Principal, log: o.Logger,
		meta:    app.MetaDeps{Catalog: d.Catalog, Connections: d.Connections, Search: d.Search, PublicURL: o.PublicURL},
		surface: newSurface(d.Extensions, o.ServerExtensions),
	}
	return httpx.Chain(h, hostCheck(AllowedHosts(o.PublicURL, o.AllowedHosts)), originCheck(origin), g.Bearer)
}
