package app

import (
	"encoding/json"
	"fmt"
	"strings"

	arthttp "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/http"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
	gwhttp "github.com/ai-pipes/mcp-registry/internal/modules/gateway/http"
	gwinfra "github.com/ai-pipes/mcp-registry/internal/modules/gateway/infra"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/scheduler"
)

// gatewayWiring is the gateway module built from the runtime: call_tool, `/mcp`, `GET /api/calls`
// and the history retention. Building it makes no request.
type gatewayWiring struct {
	rt      Runtime
	id      identityWiring
	cat     catalogWiring
	con     connectionsWiring
	srch    searchWiring
	art     artifactsWiring
	service *gateway.Service
	deps    gateway.Deps // what the service was built from (tests pin what is shared)
}

// newGatewayWiring builds the module over the Postgres stores, the other modules' public services
// and the process's one upstream client (shared with the catalog's synchronisation) and ONE
// argument validator (its compiled-schema cache lives in it). A missing piece is a programming
// error of the composition, so it panics at start. art contributes the skill tools and the MCP
// Skills Extension to /mcp.
func newGatewayWiring(rt Runtime, id identityWiring, cat catalogWiring, con connectionsWiring, srch searchWiring, art artifactsWiring) gatewayWiring {
	if id.service == nil || cat.service == nil || cat.upstream == nil || con.service == nil || srch.service == nil || art.service == nil {
		panic("gateway wiring: the identity, catalog, connections, search and artifacts wirings are not built")
	}
	stores := gwinfra.NewPg(rt.Pool)
	deps := gateway.Deps{
		CallLog:     stores.CallLog,
		Quota:       stores.Quota,
		Catalog:     gwinfra.NewToolCatalog(cat.service),
		Credentials: gwinfra.NewPersonalCredentials(con.service),
		Validator:   gwinfra.NewArgsValidator(rt.Logger),
		Upstream:    cat.upstream,
		Clock:       rt.Clock,
		Logger:      rt.Logger,
		Secrets:     gwinfra.ConstantTimeSecrets{},
		// The process's SecretBox: an envelope sealed before a SECRETS_KEY rotation still opens
		// while SECRETS_KEY_OLD is set.
		Envelopes: gwinfra.NewEnvelopes(rt.Box),
		// The links in the agent's texts: `PUBLIC_URL` without trailing slashes (a path is kept).
		PublicURL:        strings.TrimRight(rt.Config.PublicURL, "/"),
		MaxResponseBytes: int64(rt.Config.UpstreamMaxResponseBytes),
		BaseContext:      rt.CallsContext,
		Metrics:          rt.Metrics,
	}
	// MCP_MAX_CONCURRENT_PER_USER: 0 is no cap, so no limiter at all.
	if n := rt.Config.MCPMaxConcurrentPerUser; n > 0 {
		deps.Concurrency = gwinfra.NewConcurrencyLimiter(n)
	}
	svc, err := gateway.New(deps)
	if err != nil {
		panic(fmt.Sprintf("gateway wiring: %v", err))
	}
	return gatewayWiring{rt: rt, id: id, cat: cat, con: con, srch: srch, art: art, service: svc, deps: deps}
}

// httpOptions configure `/mcp`: server/discover advertises the tasks extension (design Part D),
// whose requests the gateway relays to the upstream that created the task.
func (w gatewayWiring) httpOptions() gwhttp.Options {
	return gwhttp.Options{
		PublicURL:        w.rt.Config.PublicURL,
		AllowedHosts:     w.rt.Config.AllowedHosts,
		Version:          w.rt.Version,
		MaxBodyBytes:     int64(w.rt.Config.MCPMaxBodyBytes),
		Logger:           w.rt.Logger,
		ServerExtensions: json.RawMessage(`{"` + gateway.TasksExtension + `":{}}`),
	}
}

// module is what the gateway adds to the server: `/mcp` (with the artifacts extension and every
// module's Module.MCPExtensions, mcpDeps) and `GET /api/calls` with identity's guards, built by
// assemble once all modules are known (mcpRoutes), and the retention job (the call log older than
// CALL_LOG_RETENTION_DAYS and the quota counters older than yesterday, at start and then every
// day). It emits no events and has no closer: in-flight calls end through Runtime.CallsContext
// when the shutdown begins.
func (w gatewayWiring) module() Module {
	return Module{
		mcpRoutes: func(extra []gwhttp.MCPExtension) ([]httpx.Route, []httpx.Prefix) {
			return gwhttp.Routes(w.id.service, w.mcpDeps(extra...), w.httpOptions())
		},
		Jobs: []scheduler.Job{{
			Name:  "gateway-retention",
			Every: gateway.RetentionEvery,
			Run:   w.service.RetentionJob(w.rt.Config.CallLogRetentionDays, w.rt.Logger),
		}},
	}
}

// mcpDeps are what the gateway's routes serve: the modules' services, and the /mcp extensions:
// the artifacts' skill tools and MCP Skills Extension first, then extra (the other modules'
// Module.MCPExtensions) in order. Without extra it is exactly the core's.
func (w gatewayWiring) mcpDeps(extra ...gwhttp.MCPExtension) gwhttp.Deps {
	return gwhttp.Deps{
		Catalog: w.cat.service, Connections: w.con.service, Search: w.srch.service, Gateway: w.service,
		Extensions: append([]gwhttp.MCPExtension{arthttp.NewMCP(w.art.service, w.rt.Logger)}, extra...),
	}
}
