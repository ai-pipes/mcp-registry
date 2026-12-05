//go:build compat

package harness

import (
	"fmt"
	"os"
	"strings"
)

// Deviation names one behaviour of the reference image (the published 2.3.0) that the image under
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
// The registry is empty: the twelve deviations decided against 1.x (create-user-keeps-role,
// create-server-sync-exit, ready-before-serving, oauth-state-kept, reindex-wording,
// request-id-on-refusals, config-errors, audit-login-via, token-429-retry-after, oidc-binding-kept,
// vector-kept-on-failed-reembedding, stale-removal-rechecks-catalog), the four 2.1.0 decided
// against 2.0.1 (csp-base-uri-form-action, scheduler-sync-audit, concurrent-call-limit,
// reserved-header-names) and the fifteen 2.2.0 decided against 2.1.0 (scheduler-sync-failure-once,
// reserved-transport-headers, token-expiry, tokens-revoked-by-upgrade, migrations-2-2,
// foreign-token-not-found, admin-lists-tokens, disable-deletes-connections,
// suspend-on-refused-login, max-login-age, service-accounts, token-rotation, login-links-setting,
// logout-all, host-cookie-prefix) and the seven 2.3.0 decided against 2.2.1 (migrations-2-3,
// audit-context, audit-login-changes, local-groups, access-users, ready-live-probes,
// metrics-endpoint) are the reference behaviour, which the scenarios judge strictly. The registry
// holds the deviations decided against 2.3.0: mcp-oauth and migrations-2-4.
type Deviation string

// The deviations decided against 2.3.0.
const (
	// DevMCPOAuth: the gateway is the OAuth authorization server of its own /mcp (MCP_OAUTH=auto,
	// the default): /mcp accepts oat_ access tokens and every 401 of /mcp points at the
	// protected-resource metadata, `Bearer resource_metadata="<origin>/.well-known/
	// oauth-protected-resource/mcp", scope="mcp"`, a refused token adding error (and
	// error_description when described). The metadata documents under /.well-known/oauth-*, the
	// endpoints /oauth/{register,authorize,token,revoke} and the consent API exist (TestMCPOAuth);
	// MCP_OAUTH=off answers as the reference.
	DevMCPOAuth Deviation = "mcp-oauth"
	// DevMigrations24: this tree adds the migration 0019_oauth.sql, which 2.3.0 lacks. The image under
	// test applies exactly it to a database 2.3.0 left (upgrade, forward hand-over), and 2.3.0
	// refuses a database the image under test migrated (exit 1, one fatal record): going back
	// means restoring the dump taken before the upgrade.
	DevMigrations24 Deviation = "migrations-2-4"
)

// DeviationInfo is one registry entry.
type DeviationInfo struct {
	ID Deviation
	// Description is one line: the reference behaviour, then the decided behaviour.
	Description string
}

// AllDeviations lists every deviation; a test checks that each is used by a scenario.
var AllDeviations = []DeviationInfo{
	{DevMigrations24, "the image under test applies no migration to a database 2.3.0 left, and 2.3.0 takes over a database the image under test created -> " +
		"the image under test applies exactly the migrations of this tree 2.3.0 lacks (0019_oauth.sql), and 2.3.0 refuses a database it migrated (exit 1, one fatal record)"},
	{DevMCPOAuth, "/mcp's 401 is the plain Bearer challenge (error and error_description for a described refusal) and only sk_ tokens open it -> " +
		"the challenge names resource_metadata (<origin>/.well-known/oauth-protected-resource<path>/mcp) and scope=\"mcp\", a refused token adds error=\"invalid_token\"; oat_ access tokens open /mcp; /.well-known/oauth-* and /oauth/* (404, or the UI shell for a browser's GET of /oauth/*) are the authorization server's metadata and endpoints"},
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
