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
// The registry holds seventeen deviations, decided against 2.4.0: migration-sets, ee-downgrade-guard,
// migrations-2-6, cli-own-usage, mcp-2026, artifacts-mcp, security-headers, tool-access,
// connect-any-site, own-calls, company-calls, expiring-service-tokens, audit-actions,
// call-log-filters, gateway-address, person-servers and server-version.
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
		Description: "a database the image under test migrated (0020_replicas.sql, 0021_directory.sql, 0022_server_protocol.sql, 0023_call_outcomes.sql, 0024_oauth_client_metadata.sql, 0025_upstream_list_changed.sql, 0026_artifacts.sql, 0027_search_sources.sql, 0028_artifacts_imported_authors.sql, 0029_search_gin_pending.sql, 0030_tool_access.sql, 0031_calls_by_user.sql, 0032_version_rejected_at.sql) taken over by the reference, and a database the reference left taken over by the image under test: the reference takes the first and the image under test applies nothing -> the image under test applies exactly the migrations of this tree the reference lacks (0020_replicas.sql, 0021_directory.sql, 0022_server_protocol.sql, 0023_call_outcomes.sql, 0024_oauth_client_metadata.sql, 0025_upstream_list_changed.sql, 0026_artifacts.sql, 0027_search_sources.sql, 0028_artifacts_imported_authors.sql, 0029_search_gin_pending.sql, 0030_tool_access.sql, 0031_calls_by_user.sql, 0032_version_rejected_at.sql), and the reference refuses a database it did not migrate as migrated by a newer version (exit 1, one fatal record)",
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
		ID:          DevOwnCalls,
		Description: "the summary of a person's own calls: the reference has no GET /api/usage (404) -> the image under test answers everyone with a session, for their own calls only: whether there is any record, the calls and failures of the last seven days of the time zone tz (required, else 422) and the same by server",
	},
	{
		ID:          DevCompanyCalls,
		Description: "the calls of everyone: the reference has no GET /api/calls/summary and no GET /api/calls/failing (404) -> the image under test answers administrators only (a member gets 403): the calls and failures of everyone in the last seven days of the time zone tz (required, else 422) by day, failure, server and caller; and the servers whose calls fail in the last 24 hours (a fifth without an answer or half of any kind, of at least ten that reached the server), with the most frequent reason",
	},
	{
		ID:          DevExpiringServiceTokens,
		Description: "the tokens of service accounts that need an administrator: the reference has no GET /api/users/expiring-tokens (404) -> the image under test answers administrators only (a member gets 403): of each enabled service account and token name the newest live token, else the one that expired last, if it expires within 14 days, or expired within the last 14 days after having been used; the earliest expiry first, without the token's prefix",
	},
	{
		ID:          DevPersonServers,
		Description: "what one person or service account can use: the reference has no GET /api/users/{id}/servers (404) -> the image under test answers administrators only (a member gets 403): every server by slug with its status and access, whether the person may use it, the reasons its access lets them in, and how many of its visible tools they may use; a disabled or suspended account is judged as if it were back; an unknown id is 404",
	},
	{
		ID:          DevAuditActions,
		Description: "GET /api/audit?actions=a,b: the reference ignores the parameter and answers with the whole log -> the image under test answers with the records of any of these actions (1 to 60 codes of up to 100 characters, an unknown one finds nothing), combined with the other filters; an empty code, more codes or action beside it is a 422 of actions",
	},
	{
		ID:          DevCallLogFilters,
		Description: "GET /api/calls?from=&to=&failed=true: the reference ignores the parameters and answers with the whole log -> the image under test answers with the calls that started between from and to (ISO date-times with an offset, both included), and with failed=true with those that did not work, combined with the other filters; to before from is a 422 of to, another value of failed or outcome beside it a 422 of failed",
	},
	{
		ID:          DevGatewayAddress,
		Description: "GET /api/auth/me: the reference does not tell where agents connect -> the image under test adds mcpUrl, the resource of its OAuth metadata, <PUBLIC_URL>/mcp",
	},
	{
		ID:          DevServerVersion,
		Description: "GET, POST and PUT /api/servers: the reference shows no version and ignores one in the body of a PUT -> the image under test shows version, 0 until the first save, and refuses a PUT that names another version than the stored one with 409 server_conflict, writing nothing; a PUT without a version is taken by both",
	},
}

// DevMigrationSets is the deviation of migration sets: the core skips the rows of a set it does not ship.
const (
	DevMigrationSets Deviation = "migration-sets"
	// DevEEDowngradeGuard is the deviation of the downgrade guard: the core refuses active enterprise restrictions.
	DevEEDowngradeGuard Deviation = "ee-downgrade-guard"
	// DevMigrations26: this tree adds the migrations 0020_replicas.sql, 0021_directory.sql,
	// 0022_server_protocol.sql, 0023_call_outcomes.sql, 0024_oauth_client_metadata.sql, 0025_upstream_list_changed.sql, 0026_artifacts.sql, 0027_search_sources.sql, 0028_artifacts_imported_authors.sql, 0029_search_gin_pending.sql, 0030_tool_access.sql, 0031_calls_by_user.sql and 0032_version_rejected_at.sql, which 2.4.0 lacks. The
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
	// DevOwnCalls: owner decision of 2026-12-26: a person sees a summary of the calls of their own
	// agents (GET /api/usage); the call log itself stays for administrators. Judged by
	// TestGatewayOwnCalls.
	DevOwnCalls Deviation = "own-calls"
	// DevCompanyCalls: owner decision of 2026-12-27: administrators see the calls of everyone summed
	// up (GET /api/calls/summary) and the servers that fail now (GET /api/calls/failing). Judged by
	// TestGatewayCompanyCalls.
	DevCompanyCalls Deviation = "company-calls"
	// DevExpiringServiceTokens: owner decision of 2026-12-27: administrators see which tokens of
	// service accounts expire soon or have just expired (GET /api/users/expiring-tokens). Judged by
	// TestIdentityExpiringServiceTokens.
	DevExpiringServiceTokens Deviation = "expiring-service-tokens"
	// DevPersonServers: owner decision of 2026-12-28: administrators see which servers a person or a
	// service account can use, and why (GET /api/users/{id}/servers). Judged by
	// TestCatalogPersonServers.
	DevPersonServers Deviation = "person-servers"
	// DevAuditActions: owner decision of 2026-12-27: the audit log is read by several actions at once
	// (GET /api/audit?actions=). Judged by TestGatewayAuditAPI.
	DevAuditActions Deviation = "audit-actions"
	// DevCallLogFilters: owner decision of 2026-12-27: the call log is read by time and by the calls
	// that did not work, whatever the reason (GET /api/calls?from=&to=&failed=true). Judged by
	// TestGatewayCallsAPI.
	DevCallLogFilters Deviation = "call-log-filters"
	// DevGatewayAddress: owner decision of 2026-12-26: the web UI takes the address of its connection
	// hints from the server (mcpUrl), not from the page. Judged by TestIdentityGatewayAddress.
	DevGatewayAddress Deviation = "gateway-address"
	// DevServerVersion: owner decision of 2027-01-01: an edit of a server can name the version it
	// was made from, so that one administrator does not silently undo another's change. Judged by
	// TestCatalogServerVersion and TestCatalogOptimisticConcurrency.
	DevServerVersion Deviation = "server-version"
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
