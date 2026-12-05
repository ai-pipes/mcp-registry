//go:build compat

package harness

import (
	"fmt"
	"os"
	"strings"
)

// Deviation names one behaviour of the reference image (the published 2.2.1) that the image under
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
// The registry holds the deviations decided against 2.2.1 (below). The twelve deviations decided
// against 1.x (create-user-keeps-role,
// create-server-sync-exit, ready-before-serving, oauth-state-kept, reindex-wording,
// request-id-on-refusals, config-errors, audit-login-via, token-429-retry-after, oidc-binding-kept,
// vector-kept-on-failed-reembedding, stale-removal-rechecks-catalog), the four 2.1.0 decided
// against 2.0.1 (csp-base-uri-form-action, scheduler-sync-audit, concurrent-call-limit,
// reserved-header-names) and the fifteen 2.2.0 decided against 2.1.0 (scheduler-sync-failure-once,
// reserved-transport-headers, token-expiry, tokens-revoked-by-upgrade, migrations-2-2,
// foreign-token-not-found, admin-lists-tokens, disable-deletes-connections,
// suspend-on-refused-login, max-login-age, service-accounts, token-rotation, login-links-setting,
// logout-all, host-cookie-prefix) are the reference behaviour, which the scenarios judge strictly.
// A response contract a deviation changes is judged on the reference branch by the frozen 2.2.1
// schema (contract.go).
type Deviation string

// DeviationInfo is one registry entry.
type DeviationInfo struct {
	ID Deviation
	// Description is one line: the reference behaviour, then the decided behaviour.
	Description string
}

// The deviations decided against 2.2.1.
const (
	// DevMigrations23: 2.3 adds migrations, so 2.2 refuses a database 2.3 has started on.
	DevMigrations23 Deviation = "migrations-2-3"
	// DevAuditContext: audit records carry the request context (ip, requestId, via) and GET
	// /api/audit filters by actor, action, from and to.
	DevAuditContext Deviation = "audit-context"
	// DevAuditLoginChanges: an OIDC sign-in records what it changed (user.create, user.role_changed,
	// user.groups_changed) and the sk_ token limiter records the address it locks out
	// (auth.token_ip_locked).
	DevAuditLoginChanges Deviation = "audit-login-changes"
	// DevLocalGroups: local groups (/api/groups, create-user --group); a local: name from the
	// identity provider or among a service account's groups is not a group.
	DevLocalGroups Deviation = "local-groups"
	// DevAccessUsers: a server's access may name people by user id (access.users) besides groups.
	DevAccessUsers Deviation = "access-users"
	// DevReadyLiveProbes: GET /readyz and GET /livez are the orchestrator's probes on the main port.
	DevReadyLiveProbes Deviation = "ready-live-probes"
	// DevMetricsEndpoint: with METRICS_PORT set, GET /metrics on that port serves the Prometheus
	// metrics.
	DevMetricsEndpoint Deviation = "metrics-endpoint"
)

// AllDeviations lists every deviation; a test checks that each is used by a scenario.
var AllDeviations = []DeviationInfo{
	{DevMigrations23, "the image under test applies no migration to a 2.2.1 database, and 2.2.1 starts on a database it left -> 0016_audit_context.sql (and later 2.3 files) are applied, and 2.2.1 refuses such a database with exit 1 and one fatal record (going back needs the dump taken before the upgrade)"},
	{DevAuditContext, "GET /api/audit answers id, at, actorId, action, target and meta per record and ignores actor, action, from and to -> every record also has ip, requestId and via (null where there is none; an admin's REST action has via session and the client's address), actor (a UUID), action (exact, at most 100 characters), from and to (inclusive, ISO date-times with an offset, to not before from) filter the list, a bad one is 422 invalid_request"},
	{DevAuditLoginChanges, "an OIDC sign-in writes auth.login (and auth.access_restored) only, and a token lockout writes nothing -> the first sign-in also writes user.create (actor and target the person, meta {sub, via: oidc}), a later one user.role_changed {from, to} and user.groups_changed {added, removed} (sorted, at most 50 names a side, truncated: true when cut) when they changed, in the sign-in's transaction, and the failed sk_ check that locks an address out writes auth.token_ip_locked (no actor or target, the address as ip, meta {retryAfterSec}), at most 60 a minute per process"},
	{DevLocalGroups, "/api/groups is an unknown path, create-user --group is a bad invocation (exit 2) and a group name local:<x> from the identity provider's claim or among a service account's groups counts like any group -> admins manage local groups under /api/groups (GET list with members, POST {name} 201 or 409 group_exists, DELETE /{id} 204, PUT /{id}/members {userIds} 204, GET /known; a member 403), create-user --group local:<name> adds the person (creating the group), a member's local groups are among their groups (server access, /api/auth/me), and local: names from the claim or a service account's groups are dropped (PUT /api/users/:id/groups with one is 422)"},
	{DevAccessUsers, "a server's access is all or {kind: groups, groups: 1-100 names}: access.users in a body is ignored and groups [] is 422 invalid_request access.groups -> access.users (at most 100 user ids, UUIDs, repeats dropped, stored in lower case) also grants the server to those people, groups may then be empty, an id nobody has is 422 invalid_access `unknown user <id>`, the views list users only when someone is named, and a named member sees and calls the server like a member of one of its groups"},
	{DevReadyLiveProbes, "/readyz and /livez are paths of the web UI (the shell with Accept text/html, else the plain 404) -> GET and HEAD /readyz answer \"ok\" 200 or \"fail\" 503 (the database within 1 s, and fail from the start of a shutdown), /livez always \"ok\" 200, both text/plain with the security headers, and neither they nor their subpaths are ever the shell"},
	{DevMetricsEndpoint, "METRICS_PORT is not a setting: nothing listens on it -> with METRICS_PORT set a second listener serves GET /metrics there in the Prometheus text format, without authentication (mcp_registry_build_info{version}, mcp_registry_calls_total{server,outcome} and the other mcp_registry_* series, go_* and process_*), and the main port does not serve metrics"},
}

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
// under test), set and empty is none (the reference). A selection that picks only some of the
// deviations shaping one frozen response contract is invalid too (frozenSelectionProblem).
func fixedFromEnv() (map[Deviation]bool, error) {
	value, set := os.LookupEnv(FixedEnv)
	if !set {
		value = "all"
	}
	fixed, err := ParseFixed(value)
	if err != nil {
		return nil, err
	}
	if err := frozenSelectionProblem(fixed, frozenContracts); err != nil {
		return nil, err
	}
	return fixed, nil
}

// Fixed reports whether the image under test is expected to show the decided behaviour of d
// instead of the reference one (COMPAT_FIXED is "all" or lists d). It is false for the reference image.
func (s *Stack) Fixed(d Deviation) bool { return s.fixed[d] }

// servingFixed is the selection that describes the image the stack runs now: COMPAT_FIXED while it
// runs the image under test, none while it runs another image (the reference or an upgrade source
// started with Options.Image, which behave as 2.2.1). A nil stack (a client built by hand in an
// internal test) gives nil: nothing is frozen.
func (s *Stack) servingFixed() map[Deviation]bool {
	if s == nil {
		return nil
	}
	if s.image != DefaultImage() {
		return map[Deviation]bool{}
	}
	return s.fixed
}
