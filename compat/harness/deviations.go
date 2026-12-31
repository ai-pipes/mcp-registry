//go:build compat

package harness

import (
	"fmt"
	"os"
	"strings"
)

// Deviation names one behaviour of the reference image (the published 2.4.0) that the image under
// test deliberately does NOT reproduce (an owner decision). A scenario that touches it has two
// expectations: the reference behaviour, asserted as before, and the decided behaviour, asserted
// when the stack reports Fixed(deviation):
//
//	if s.Fixed(harness.DevX) { decided } else { reference, unchanged }
//
// COMPAT_FIXED selects the decided behaviour: "all", or a comma-separated list of deviation ids, or
// empty for none. Unset means all: the default image under test is the image built from this tree,
// which has every decided behaviour. The reference runs with COMPAT_FIXED set and empty (make
// compat-reference-run), so every reference branch is asserted there. Adding a deviation needs the
// owner's decision: a constant below, an entry in AllDeviations and the two branches in a scenario
// (a Docker-free test requires the Fixed call).
//
// The registry holds eight deviations, decided against 2.4.0: migration-sets, ee-downgrade-guard,
// migrations-2-6, cli-own-usage, mcp-2026, artifacts-mcp, security-headers and connect-any-site.
// The earlier ones are the reference behaviour now, and the scenarios judge them strictly: the twelve decided against
// 1.x (create-user-keeps-role, create-server-sync-exit, ready-before-serving, oauth-state-kept,
// reindex-wording, request-id-on-refusals, config-errors, audit-login-via, token-429-retry-after,
// oidc-binding-kept, vector-kept-on-failed-reembedding, stale-removal-rechecks-catalog), the four
// 2.1.0 decided against 2.0.1 (csp-base-uri-form-action, scheduler-sync-audit,
// concurrent-call-limit, reserved-header-names), the fifteen 2.2.0 decided against 2.1.0
// (scheduler-sync-failure-once, reserved-transport-headers, token-expiry,
// tokens-revoked-by-upgrade, migrations-2-2, foreign-token-not-found, admin-lists-tokens,
// disable-deletes-connections, suspend-on-refused-login, max-login-age, service-accounts,
// token-rotation, login-links-setting, logout-all, host-cookie-prefix), the seven 2.3.0 decided
// against 2.2.1 (migrations-2-3, audit-context, audit-login-changes, local-groups, access-users,
// ready-live-probes, metrics-endpoint) and the two 2.4.0 decided against 2.3.0 (mcp-oauth,
// migrations-2-4).
type Deviation string

// DeviationInfo is one registry entry.
type DeviationInfo struct {
	ID Deviation
	// Description is one line: the reference behaviour, then the decided behaviour.
	Description string
}

// AllDeviations lists every deviation; a test checks that each is used by a scenario.
var AllDeviations = []DeviationInfo{
	{
		ID:          DevMigrationSets,
		Description: "a database holding another edition's migration (ee_0001_platform.sql): the reference refuses it as migrated by a newer version (exit 1, one fatal record) -> the image under test starts and leaves the row alone",
	},
	{
		ID:          DevMigrations26,
		Description: "a database the image under test migrated (0020_replicas.sql, 0021_directory.sql, 0022_server_protocol.sql, 0023_call_outcomes.sql, 0024_oauth_client_metadata.sql, 0025_upstream_list_changed.sql, 0026_artifacts.sql, 0027_search_sources.sql, 0028_artifacts_imported_authors.sql, 0029_search_gin_pending.sql, 0030_tool_access.sql, 0031_identity_ecosystem.sql, 0032_catalog_ecosystem.sql, 0033_identity_ecosystem_link.sql, 0034_gateway_call_actor.sql, 0035_identity_bridge.sql, 0036_catalog_a2a.sql, 0037_gateway_call_bridge.sql) taken over by the reference, and a database the reference left taken over by the image under test: the reference takes the first and the image under test applies nothing -> the image under test applies exactly the migrations of this tree the reference lacks (0020_replicas.sql, 0021_directory.sql, 0022_server_protocol.sql, 0023_call_outcomes.sql, 0024_oauth_client_metadata.sql, 0025_upstream_list_changed.sql, 0026_artifacts.sql, 0027_search_sources.sql, 0028_artifacts_imported_authors.sql, 0029_search_gin_pending.sql, 0030_tool_access.sql, 0031_identity_ecosystem.sql, 0032_catalog_ecosystem.sql, 0033_identity_ecosystem_link.sql, 0034_gateway_call_actor.sql, 0035_identity_bridge.sql, 0036_catalog_a2a.sql, 0037_gateway_call_bridge.sql), and the reference refuses a database it did not migrate as migrated by a newer version (exit 1, one fatal record)",
	},
	{
		ID:          DevEEDowngradeGuard,
		Description: "a database whose enterprise restrictions are active (ee_platform.restrictions.active): the reference does not look at the table and starts -> the image under test refuses (exit 1, one fatal record) unless ALLOW_EE_DOWNGRADE=true, then starts with one warn record",
	},
	{
		ID:          DevCLIOwnUsage,
		Description: "a known command given wrong arguments (exit 2): the reference prints the usage of every command after the error line -> the image under test prints only that command's usage and the line `Run \"mcp-registry help\" to see every command.`; help, --help and -h: the reference refuses them as an unknown command (exit 2; without the configuration exit 1) -> the image under test prints every command's usage on stdout, exit 0, with or without the configuration",
	},
	{
		ID:          DevMCP2026,
		Description: "the inbound /mcp and the upstream client of MCP 2026-07-28 (design 2026-12-10): the reference serves JSON-RPC batches under every classic revision, answers an invalid initialize with -32603, subscriptions/listen with 404 -32601 and ignores a logLevel that is no level -> the image under test refuses a batch whose MCP-Protocol-Version names 2025-06-18 or later (400, -32600), answers an invalid initialize with -32602 acknowledges subscriptions/listen with an empty filter and ends it at once, and refuses a logLevel that is no level (400, -32602); and the reference speaks only the classic era to upstreams (initialize, so a modern-only upstream fails to sync), shows no protocol version and accepts Mcp-Method, Mcp-Name and Mcp-Param-* as the auth header name -> the image under test detects the era with server/discover and reaches modern upstreams in the 2026-07-28 era (re-probing a cached era that stops working, Mcp-Param-* from x-mcp-header), relays an upstream's input_required result to a modern agent as resultType input_required with a sealed requestState and the retry's inputResponses back to the upstream (a classic agent gets a text; the reference answers {\"content\":[]} and logs ok), relays an upstream's task to an agent declaring io.modelcontextprotocol/tasks (advertised by server/discover) under a sealed taskId and serves tasks/get, tasks/update and tasks/cancel (-32021 without the extension, also for a subscriptions/listen asking for taskIds; the reference projects the task as {\"content\":[]} and answers tasks/* 404 -32601), stores and shows the version (ServerView protocolVersion) and refuses those header names; and the reference forwards no trace context, logs no trace id and accepts traceparent, tracestate and baggage as the auth header name -> the image under test forwards an agent's traceparent and tracestate (from a 2026-07-28 _meta, else from the headers) to the upstream of the call (headers in both eras, _meta in the modern one; never baggage), names traceId in the access record and refuses those header names; and the reference advertises no client ID metadata documents -> the image under test adds client_id_metadata_document_supported: true to the authorization server metadata and refuses a URL client_id whose document is on a private address without connecting to it; and the reference opens no change stream to an upstream -> the image under test keeps one open on the leader to each upstream that announced tools.listChanged (subscriptions/listen in the 2026-07-28 era, the session's GET stream before it) and syncs the server as the scheduler about 10 s after a notifications/tools/list_changed (catalog sync record via list_changed)",
	},
	{
		ID:          DevArtifactsMCP,
		Description: "/mcp of the 3.0.0 artifacts (spec 2026-12-13 sections 5 and 7, approved by the owner): the reference lists four tools, capabilities {\"tools\":{\"listChanged\":false}} and the gateway's instructions -> the image under test lists the four tools unchanged and then search_skills, list_folders, get_skill, adds \"resources\":{\"listChanged\":false} and \"extensions\":{\"io.modelcontextprotocol/skills\":{}} to the capabilities of initialize and server/discover, appends the skills sentence to the instructions, and serves skills/list, skills/get, resources/list, resources/templates/list and resources/read",
	},
	{
		ID:          DevSecurityHeaders,
		Description: "the security headers of every response (owner decision of 2026-12-16): the reference sends Strict-Transport-Security max-age=15552000; includeSubDomains and a Content-Security-Policy without object-src -> the image under test sends max-age=31536000; includeSubDomains and adds object-src 'none' before form-action, and answers of /api/** carry Cache-Control: no-store",
	},
	{
		ID:          DevToolAccess,
		Description: "access rules of single tools and the setting for new tools: the reference has no PUT /api/servers/{slug}/tools/access and .../tools/hidden (404) and ignores newTools -> the image under test narrows the named tools to groups and people (to anyone else, administrators excepted, they are missing in the catalogue, the counts, search_tools, describe_tool and call_tool), hides several tools at once, and with newTools hide stores a tool name it has never seen as hidden",
	},
	{
		ID:          DevConnectAnySite,
		Description: "GET /api/connections/callback without a session (a browser coming back from a provider on another site holds back the SameSite=Strict cookie): the reference answers 302 /connections?error=unauthenticated at once -> the image under test answers 200 with a page that opens the callback once more with the same state and code and resumed=1, spending nothing; a callback with resumed still without a session gets the reference's 302",
	},
	{
		ID:          DevCallTokens,
		Description: "CALL_TOKEN_ISSUER and CALL_TOKEN_AUDIENCE are set and /mcp gets an EdDSA at+jwt call token of that issuer: the reference ignores the variables and answers 401 invalid_token as to any unknown bearer value -> the image under test acts as the service account svc-agent-<sub> (401 invalid_token for another aud or typ and a disabled account, 401 \"token expired\", 401 \"call tokens work only at /mcp\" on other routes, 503 call_token_issuer_unavailable when the keys cannot be had); the image under test creates the managed service account svc-agent-<sub> on the first valid token, adds ar:<group> from the token's groups, lets it use only servers named by `scope` (`<CALL_TOKEN_RESOURCE_NAME>:<slug>`) and open to the ecosystem, and publishes those servers to the registry; an administrator cannot give a service account an ar: group over the API (422) or with create-service-account (dropped), the reference stores it in both; GET /api/users answers ecosystemManaged and ecosystemGroups on every account (false and [] on an account the registry does not manage), the reference has neither member",
	},
	{
		ID:          DevClassicMetaTrace,
		Description: "a classic (2025) request's params._meta.traceparent/tracestate are read like a 2026-07-28 request's, before the headers; the reference forwards nothing -> the image under test forwards them to the upstream of the call and logs the trace id",
	},
	{
		ID:          DevEcosystem,
		Description: "openToEcosystem of a server: the reference drops the field of POST and PUT /api/servers and answers no such member -> the image under test stores and returns openToEcosystem (false unless set), refuses a value that is no boolean and refuses it for a server with personal credentials",
	},
	{
		ID:          DevEcosystemLink,
		Description: "the link to an agents registry: the reference has no /api/ecosystem (404) and no `ecosystem` command -> the image under test links to an agents registry with a link string (/api/ecosystem, `mcp-registry ecosystem`), polls its events feed and refuses call tokens of suspended agents and tokens issued before a feed event's not_before; while the registry refuses the resource and after an unlink it refuses every call token, and CALL_TOKEN_* beside a link made with a link string stop the start",
	},
	{
		ID:          DevCallTokensOnBehalf,
		Description: "a call token of an agents registry on behalf of a person (sub_profile=user) at /mcp: the reference answers 401 invalid token -> with CALL_TOKEN_ON_BEHALF=on the call runs as the person who signed in to the gateway, limited to their servers within the token's scope, the call log names the agent, the delegation and txn, and published sections declare contract 2; off (default) refuses it",
	},
	{
		ID:          DevA2ABridge,
		Description: "the reference has no bridge (404 on /api/ecosystem/bridge, no kind a2a) -> the image under test registers itself as an agent, adds a2a servers and calls agents on behalf of a person",
	},
}

// DevMigrationSets is the deviation of migration sets: the core skips the rows of a set it does not ship.
const (
	DevMigrationSets Deviation = "migration-sets"
	// DevEEDowngradeGuard is the deviation of the downgrade guard: the core refuses active enterprise restrictions.
	DevEEDowngradeGuard Deviation = "ee-downgrade-guard"
	// DevMigrations26: this tree adds the migrations 0020_replicas.sql, 0021_directory.sql,
	// 0022_server_protocol.sql, 0023_call_outcomes.sql, 0024_oauth_client_metadata.sql, 0025_upstream_list_changed.sql, 0026_artifacts.sql, 0027_search_sources.sql, 0028_artifacts_imported_authors.sql, 0029_search_gin_pending.sql, 0030_tool_access.sql, 0031_identity_ecosystem.sql, 0032_catalog_ecosystem.sql, 0033_identity_ecosystem_link.sql, 0034_gateway_call_actor.sql, 0035_identity_bridge.sql, 0036_catalog_a2a.sql and 0037_gateway_call_bridge.sql, which 2.4.0 lacks. The
	// image under test applies exactly them to a database the reference left (upgrade, forward hand-over), and the
	// reference refuses a database the image under test migrated (exit 1, one fatal record): going back
	// means restoring the dump taken before the upgrade.
	DevMigrations26 Deviation = "migrations-2-6"
	// DevCLIOwnUsage: owner decision of 2026-12-07 (asked for directly by the owner): a known command
	// given wrong arguments prints only its own usage and one hint line, not every command's. An
	// unknown command or none still prints every command's usage. Exit codes are unchanged. help,
	// --help and -h print every command's usage on stdout, exit 0, before the configuration.
	DevCLIOwnUsage Deviation = "cli-own-usage"
	// DevMCP2026: MCP revision 2026-07-28 and the classic-era fixes (design 2026-12-10, approved by
	// the owner 2026-12-10; Parts B and G on /mcp, Part A on the upstream client: the era detected
	// per upstream, the version stored and shown, the protocol header names reserved for the auth
	// header; Part E, Client ID Metadata Documents for MCP OAuth; Part F, the W3C trace context
	// forwarded to the upstream of a call, its trace id in the access record and its header names
	// reserved; Part H, the leader's change streams to upstreams that announce tools.listChanged
	// and the sync a notification triggers).
	DevMCP2026 Deviation = "mcp-2026"
	// DevArtifactsMCP: the artifacts of 3.0.0 on /mcp (spec 2026-12-13 sections 5 and 7, approved by
	// the owner): three tools after the gateway's four, the resources capability and the SEP-2640
	// skills extension, a sentence appended to the instructions, and the skills/* and resources/*
	// methods. A deviation, not a rewritten golden: goldens are never recorded from the image under test.
	DevArtifactsMCP Deviation = "artifacts-mcp"
	// DevSecurityHeaders: the security headers of 3.0.0 (owner decision of 2026-12-16, commit
	// "fix(security): tighten OAuth errors, sign-in sessions and unstorable claims"):
	// Strict-Transport-Security lasts a year (the reference: 180 days), the Content-Security-Policy
	// names object-src 'none', and answers of /api/** carry Cache-Control: no-store (a handler
	// that wants its answer cached sets its own value). Judged by assertSecurityHeaders in every
	// TestPlatform* scenario that calls it, and by TestPlatformSecurityHeaders for no-store.
	DevSecurityHeaders Deviation = "security-headers"
	// DevToolAccess: an administrator narrows single tools of a server to groups and people, edits
	// several tools with one request and may keep tools a server adds later hidden (newTools).
	// Judged by TestCatalogToolAccess.
	DevToolAccess Deviation = "tool-access"
	// DevConnectAnySite: owner decision of 2026-12-22: an upstream's OAuth provider may be on any
	// site. The session cookie stays SameSite=Strict; the callback without a session answers once
	// with the gateway's own page, whose navigation brings the cookie. Judged by
	// TestConnectionsConnectCallbackRefusals.
	DevConnectAnySite Deviation = "connect-any-site"
	// DevCallTokens: owner task of 2026-12-24 (agents registry STS): with CALL_TOKEN_ISSUER and
	// CALL_TOKEN_AUDIENCE set, /mcp accepts the issuer's EdDSA at+jwt call tokens as the service
	// account svc-agent-<sub>, which the first token creates, and publishes the servers open to the
	// ecosystem to the registry. Judged by TestIdentityCallTokens.
	DevCallTokens Deviation = "call-tokens"
	// DevClassicMetaTrace: a classic (2025) request's params._meta.traceparent and tracestate are
	// read like a 2026-07-28 request's, before the headers. Judged by TestGatewayTraceContext.
	DevClassicMetaTrace Deviation = "classic-meta-trace"
	// DevEcosystem: owner task of 2026-12-24 (agents registry, slice 0): an administrator opens a
	// server to the agents of the agents registry. Judged by TestCatalogEcosystemFlag.
	DevEcosystem Deviation = "ecosystem"
	// DevEcosystemLink: owner task of 2026-12-25 (agents ecosystem, stage 1): the gateway links to
	// an agents registry with one string and applies the registry's events feed to call tokens.
	// Judged by TestEcosystemLink.
	DevEcosystemLink Deviation = "ecosystem-link"
	// DevCallTokensOnBehalf: owner task of agent modes, M1+M2 (spec §11.3): with
	// CALL_TOKEN_ON_BEHALF=on, /mcp runs a call token on behalf of a person as that person within
	// the token's scope, and the gateway declares contract 2 when it publishes its sections. Judged
	// by TestIdentityOnBehalf.
	//nolint:gosec // a deviation id, not a credential (its own line: the registry test reads the constant's)
	DevCallTokensOnBehalf Deviation = "call-tokens-on-behalf"
	// DevA2ABridge: owner task of 2026-12-30 (agents as tools): an a2a server is an agent of the
	// agents registry, which a person calls through the gateway's bridge agent. Judged by
	// TestBridgeA2A.
	DevA2ABridge Deviation = "a2a-bridge"
)

// FixedEnv is the environment variable that selects the decided behaviours.
const FixedEnv = "COMPAT_FIXED"

// ParseFixed parses the value of COMPAT_FIXED: "" = none, "all" = every deviation, otherwise a
// comma-separated list of ids (spaces around ids are ignored, empty items are an error). An
// unknown id is an error that lists the valid ones.
func ParseFixed(value string) (map[Deviation]bool, error) {
	return parseFixed(value, AllDeviations)
}

// parseFixed is ParseFixed over an explicit registry.
func parseFixed(value string, registry []DeviationInfo) (map[Deviation]bool, error) {
	fixed := map[Deviation]bool{}
	value = strings.TrimSpace(value)
	if value == "" {
		return fixed, nil
	}
	if value == "all" {
		for _, d := range registry {
			fixed[d.ID] = true
		}
		return fixed, nil
	}
	valid := map[Deviation]bool{}
	ids := []string{"all"}
	for _, d := range registry {
		valid[d.ID] = true
		ids = append(ids, string(d.ID))
	}
	for _, item := range strings.Split(value, ",") {
		id := Deviation(strings.TrimSpace(item))
		if !valid[id] {
			return nil, fmt.Errorf("%s: unknown deviation %q; valid ids: %s", FixedEnv, string(id), strings.Join(ids, ", "))
		}
		fixed[id] = true
	}
	return fixed, nil
}

// fixedFromEnv reads COMPAT_FIXED; boot fails on an invalid value. Unset is "all" (the default image
// under test), set and empty is none (the reference).
func fixedFromEnv() (map[Deviation]bool, error) {
	value, set := os.LookupEnv(FixedEnv)
	if !set {
		value = "all"
	}
	return ParseFixed(value)
}

// Fixed reports whether the image under test is expected to show the decided behaviour of d
// instead of the reference one (COMPAT_FIXED is "all" or lists d). It is false for the reference image.
func (s *Stack) Fixed(d Deviation) bool { return s.fixed[d] }
