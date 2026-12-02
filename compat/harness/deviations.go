//go:build compat

package harness

import (
	"fmt"
	"os"
	"strings"
)

// Deviation names one behaviour of the reference image (the published 2.0.1) that the image under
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
// The registry holds only decisions of 2.x: the twelve deviations decided earlier (create-user-keeps-role,
// create-server-sync-exit, ready-before-serving, oauth-state-kept, reindex-wording,
// request-id-on-refusals, config-errors, audit-login-via, token-429-retry-after, oidc-binding-kept,
// vector-kept-on-failed-reembedding, stale-removal-rechecks-catalog) are the reference behaviour,
// which the scenarios judge strictly. The registry holds what 2.1.0 decides against 2.0.1.
type Deviation string

// DevCSPBaseURIFormAction is the deviation where the reference's Content-Security-Policy has no base-uri and form-action and
// the decided policy adds base-uri 'none' and form-action 'self' (2.1.0).
const (
	DevCSPBaseURIFormAction Deviation = "csp-base-uri-form-action"
)

// DeviationInfo is one registry entry.
type DeviationInfo struct {
	ID Deviation
	// Description is one line: the reference behaviour, then the decided behaviour.
	Description string
}

// The deviations of 2.1.0.
const (
	// DevSchedulerSyncAudit: scheduled syncs leave a server.sync audit record; tool count and
	// description limits.
	DevSchedulerSyncAudit Deviation = "scheduler-sync-audit"
	// DevConcurrentCallLimit is concurrent-call-limit: call_tool caps a person's calls in flight
	// (MCP_MAX_CONCURRENT_PER_USER, default 8, 0 = no cap). A call over the cap is refused before
	// credentials and the daily limit with "Too many calls in progress for you (limit N). Try
	// again when one finishes." and logged denied:quota. The reference runs every call.
	DevConcurrentCallLimit Deviation = "concurrent-call-limit"
	// DevReservedHeaderNames: reserved upstream header names are refused in the server form.
	DevReservedHeaderNames Deviation = "reserved-header-names"
)

// AllDeviations lists every deviation; a test checks that each is used by a scenario. The entries
// are the decisions of 2.1 against the reference 2.0.1.
var AllDeviations = []DeviationInfo{
	{DevCSPBaseURIFormAction, "CSP without base-uri and form-action -> base-uri 'none'; form-action 'self' before frame-ancestors"},
	{DevSchedulerSyncAudit, "a scheduled catalog sync writes no audit record and stores every listed tool -> it writes server.sync without an actor (meta via scheduler, the changed tool names) when it failed or changed something, an upstream listing more than SYNC_MAX_TOOLS tools fails the sync, and a tool whose description is over 8000 UTF-16 units is skipped (its stored version kept, its name in the record)"},
	{DevConcurrentCallLimit, "a person may have any number of call_tool calls in flight -> at most MCP_MAX_CONCURRENT_PER_USER (default 8); the next is refused at once, logged denied:quota"},
	{DevReservedHeaderNames, "any well-formed upstream header name is accepted -> a header name the HTTP layer, a proxy or request tracing owns (Host, Cookie, X-Forwarded-*, Proxy-*...) is refused with invalid_auth when a server is created or its header name is changed; a stored one keeps working"},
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
