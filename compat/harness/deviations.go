//go:build compat

package harness

import (
	"fmt"
	"os"
	"strings"
)

// Deviation names one behaviour of the reference image (the published 2.1.0) that the image under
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
// The registry holds what the next 2.x decides against the reference 2.1.0. The twelve deviations
// decided against 1.x (create-user-keeps-role, create-server-sync-exit, ready-before-serving,
// oauth-state-kept, reindex-wording, request-id-on-refusals, config-errors, audit-login-via,
// token-429-retry-after, oidc-binding-kept, vector-kept-on-failed-reembedding,
// stale-removal-rechecks-catalog) and the four 2.1.0 decided against 2.0.1
// (csp-base-uri-form-action, scheduler-sync-audit, concurrent-call-limit, reserved-header-names)
// are the reference behaviour, which the scenarios judge strictly.
type Deviation string

// DeviationInfo is one registry entry.
type DeviationInfo struct {
	ID Deviation
	// Description is one line: the reference behaviour, then the decided behaviour.
	Description string
}

// The deviations decided against 2.1.0.
const (
	// DevSchedulerSyncFailureOnce: a scheduled sync that fails with the failure text the server
	// already has writes no audit record.
	DevSchedulerSyncFailureOnce Deviation = "scheduler-sync-failure-once"
	// DevReservedTransportHeaders: the MCP transport's own header names are reserved too.
	DevReservedTransportHeaders Deviation = "reserved-transport-headers"
	// DevTokenExpiry: API tokens expire (API_TOKEN_MAX_DAYS, days, --days, expiresAt). The
	// directive stands on its own line: the registry test reads `Name Deviation = "id"` lines whole.
	//nolint:gosec // G101: a deviation id, not a credential
	DevTokenExpiry Deviation = "token-expiry"
	// DevTokensRevokedByUpgrade: migration 0011 revokes every API token that still worked.
	DevTokensRevokedByUpgrade Deviation = "tokens-revoked-by-upgrade"
	// DevMigrations22: 2.2 adds migrations, so 2.1 refuses a database 2.2 has started on.
	DevMigrations22 Deviation = "migrations-2-2"
	// DevForeignTokenNotFound: a member revoking another person's token gets the answer for an
	// unknown token.
	DevForeignTokenNotFound Deviation = "foreign-token-not-found"
	// DevAdminListsTokens: an admin lists another person's tokens.
	DevAdminListsTokens Deviation = "admin-lists-tokens"
	// DevDisableDeletesConnections: disabling a person deletes their connections and revokes them.
	DevDisableDeletesConnections Deviation = "disable-deletes-connections"
	// DevSuspendOnRefusedLogin: a sign-in the identity provider's groups refuse suspends the
	// person's tokens and sessions until the next successful sign-in (accessSuspendedAt).
	DevSuspendOnRefusedLogin Deviation = "suspend-on-refused-login"
	// DevMaxLoginAge: OIDC_MAX_LOGIN_AGE_DAYS (with OIDC) refuses the tokens of a person whose last
	// sign-in is older.
	DevMaxLoginAge Deviation = "max-login-age"
	// DevServiceAccounts: service accounts (create-service-account, kind and sub in UserSummary, the
	// admin REST routes under /api/users).
	DevServiceAccounts Deviation = "service-accounts"
	// DevTokenRotation: rotate-token and POST /api/tokens/:id/rotate.
	//nolint:gosec // G101: a deviation id, not a credential
	DevTokenRotation Deviation = "token-rotation"
	// DevLoginLinksSetting: LOGIN_LINKS=auto|off exists and GET /api/auth/methods carries links.
	DevLoginLinksSetting Deviation = "login-links-setting"
	// DevLogoutAll: POST /api/auth/logout-all ends every session of the signed-in person.
	DevLogoutAll Deviation = "logout-all"
	// DevHostCookiePrefix: with COOKIE_SECURE=true the session cookie is __Host-mcp_session and the
	// login binding cookie __Secure-mcp_login.
	DevHostCookiePrefix Deviation = "host-cookie-prefix"
)

// AllDeviations lists every deviation; a test checks that each is used by a scenario.
var AllDeviations = []DeviationInfo{
	{DevSchedulerSyncFailureOnce, "every failed scheduled sync writes server.sync (via scheduler) -> only one whose failure text differs from the server's last_sync_error (a first failure, or one after a success or another failure) writes it; a repeat of the same failure writes nothing, last_sync_at and last_sync_error are still recorded"},
	{DevReservedTransportHeaders, "Content-Type, Accept, Mcp-Session-Id, Mcp-Protocol-Version and Last-Event-ID are accepted as upstream header names -> refused with invalid_auth (any case) when a server is created or its header name is changed; a stored one keeps working"},
	{DevTokenExpiry, "API tokens never expire, POST /api/tokens ignores days, create-token refuses --days, no expiresAt -> a token expires after days (default and maximum API_TOKEN_MAX_DAYS, 90), expiresAt in CreateTokenResponse and TokenSummary, create-token --days, an expired token on /mcp is 401 with WWW-Authenticate: Bearer error=\"invalid_token\", error_description=\"token expired\""},
	{DevTokensRevokedByUpgrade, "a token keeps working across the upgrade -> migration 0011 revokes every live token (revoked_reason upgrade); /mcp answers it 401 with error_description \"token revoked by the upgrade to 2.2: create a new one at <PUBLIC_URL>/tokens\""},
	{DevMigrations22, "the image under test applies no migration to a 2.1.0 database, and 2.1.0 starts on a database it left -> 0011_token_expiry.sql (and later 2.2 files) are applied, and 2.1.0 refuses such a database with exit 1 and one fatal record"},
	{DevForeignTokenNotFound, "DELETE /api/tokens/<id> of another person's token by a member is 403 forbidden \"not your token\" -> 404 not_found \"token not found\", the answer for an unknown token"},
	{DevAdminListsTokens, "GET /api/users/<id>/tokens is no route of 2.1.0 and answers 404 not_found -> an admin gets that person's TokenSummary[] (no values; 403 admin only for a member, 404 user not found for an unknown person)"},
	{DevDisableDeletesConnections, "disabling a person keeps their connections (rows stay, nothing is revoked) -> the person's connections made up to the disabling are deleted soon after it (outbox event identity.user_disabled), each OAuth grant is revoked at the provider where a disconnect would revoke it, and each removal is audited as connection.disconnect by the disabling admin with meta {via: user_disabled, userId}"},
	{DevSuspendOnRefusedLogin, "an OIDC sign-in refused with not_allowed changes nothing for the person's tokens and sessions, and UserSummary has no accessSuspendedAt -> it suspends a known person (auth.access_suspended): their tokens get 401 with error_description \"access suspended: sign in to the web UI to restore it\", their sessions are refused, GET /api/users shows accessSuspendedAt; the next successful sign-in (OIDC or a login link) lifts it (auth.access_restored) and the same tokens work again; a suspended admin lends no credential to scheduled sync, and create-token and rotate-token for a suspended person print one warning: line"},
	{DevMaxLoginAge, "OIDC_MAX_LOGIN_AGE_DAYS is an unknown variable and changes nothing -> with OIDC configured a token whose owner's last_login_at is older than that many days is 401 with error_description \"sign in to the web UI to keep your tokens working\" until the next sign-in; without OIDC the setting is ignored (one warn record) and the server starts"},
	{DevServiceAccounts, "create-service-account is an unknown command (exit 2) -> it creates a service account (kind service, role member, exactly the given groups) and prints its sub svc-<name> as the only stdout line; a repeat of the name is exit 1 service_account_exists; create-token <sub> gives it a token that works on /mcp; login-link <sub> is exit 1 service_account and an OIDC sign-in with its sub is refused; POST /api/users/service-accounts, PUT /api/users/:id/groups and POST /api/users/:id/tokens (404 in 2.1.0) create one owned by the admin (201, 409 on a repeat), replace its groups (204) and issue its token (201, the token works on /mcp); a person's id is 404; GET, PUT .../pat, POST .../start and DELETE under /api/users/:id/connections (404 in 2.1.0) let an admin list, save a PAT for, OAuth-connect (the callback ends on /admin/service-accounts/:id) and disconnect a service account's servers, and its token reaches the upstream with that credential"},
	{DevTokenRotation, "rotate-token is an unknown command (exit 2) and POST /api/tokens/:id/rotate is 404 -> rotate-token <sub> --name <name> [--days D] [--grace-hours H] replaces the person's live tokens of that name by a new one (stdout: the new token alone; stderr: when the earlier ones stop working), which keep working for H hours (default 24, 0..720, never past their own expiry); no live token of that name is exit 1, --grace-hours outside 0..720 exit 2; the REST route does the same for one's own token (an admin also for a service account's) and answers 201 CreateTokenResponse, another person's token 404, graceHours outside 0..720 422; audited as token.rotate"},
	{DevLoginLinksSetting, "GET /api/auth/methods answers {oidc} and LOGIN_LINKS is not read -> it answers {oidc, links}; LOGIN_LINKS=off (needs OIDC, else a startup error) makes POST /api/auth/link 404 not_found and the login-link command exit 1 with 'login links are disabled (LOGIN_LINKS=off)'"},
	{DevLogoutAll, "POST /api/auth/logout-all is an unknown route (404) -> 204, every session of the person ends, the cookie is cleared, audit auth.logout_all; without a session 401"},
	{DevHostCookiePrefix, "with COOKIE_SECURE=true the session cookie is mcp_session and the login binding cookie mcp_login -> __Host-mcp_session (Secure, Path=/, no Domain) and __Secure-mcp_login (Path=/api/auth); the old session name is not read, so everyone signs in once more; with COOKIE_SECURE=false the names are unchanged"},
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
// started with Options.Image, which behave as 2.1.0). A nil stack (a client built by hand in an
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
