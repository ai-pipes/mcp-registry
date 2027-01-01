//go:build compat

package harness

import (
	"fmt"
	"os"
	"strings"
)

// Deviation names one behaviour of the reference image (the published 3.0.1) that the image under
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
// The registry holds three deviations, decided against 3.0.1: migrations-3-1, tool-access and
// connect-any-site.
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
// ready-live-probes, metrics-endpoint), the two 2.4.0 decided against 2.3.0 (mcp-oauth,
// migrations-2-4) and the seven 3.0.1 has over 2.4.0 (migration-sets, ee-downgrade-guard,
// migrations-2-6, cli-own-usage, mcp-2026, artifacts-mcp, security-headers).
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
		ID:          DevMigrations31,
		Description: "a database one image migrated and the other takes over: with the reference on both sides no migration is applied and none is unknown -> the image under test applies exactly the migration of this tree the reference lacks (0030_tool_access.sql), and the reference refuses a database the image under test migrated as migrated by a newer version (exit 1, one fatal record)",
	},
	{
		ID:          DevToolAccess,
		Description: "access rules of single tools and the setting for new tools: the reference has no PUT /api/servers/{slug}/tools/access and .../tools/hidden (404) and ignores newTools -> the image under test narrows the named tools to groups and people (to anyone else, administrators excepted, they are missing in the catalogue, the counts, search_tools, describe_tool and call_tool), hides several tools at once, and with newTools hide stores a tool name it has never seen as hidden",
	},
	{
		ID:          DevConnectAnySite,
		Description: "GET /api/connections/callback without a session (a browser coming back from a provider on another site holds back the SameSite=Strict cookie): the reference answers 302 /connections?error=unauthenticated at once -> the image under test answers 200 with a page that opens the callback once more with the same state and code and resumed=1, spending nothing; a callback with resumed still without a session gets the reference's 302",
	},
}

// The deviations.
const (
	// DevMigrations31: this tree adds the migration 0030_tool_access.sql, which 3.0.1 lacks. The
	// image under test applies exactly it to a database the reference left (forward hand-over), and
	// the reference refuses a database the image under test migrated (exit 1, one fatal record):
	// going back means restoring the dump taken before the upgrade.
	DevMigrations31 Deviation = "migrations-3-1"
	// DevToolAccess: an administrator narrows single tools of a server to groups and people, edits
	// several tools with one request and may keep tools a server adds later hidden (newTools).
	// Judged by TestCatalogToolAccess.
	DevToolAccess Deviation = "tool-access"
	// DevConnectAnySite: owner decision of 2026-12-22: an upstream's OAuth provider may be on any
	// site. The session cookie stays SameSite=Strict; the callback without a session answers once
	// with the gateway's own page, whose navigation brings the cookie. Judged by
	// TestConnectionsConnectCallbackRefusals.
	DevConnectAnySite Deviation = "connect-any-site"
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
