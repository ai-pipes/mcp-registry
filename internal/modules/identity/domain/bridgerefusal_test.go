package domain_test

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestRefusalOfFollowsSpecTable(t *testing.T) {
	for _, c := range []struct {
		code, reason string
		want         domain.BridgeRefusalKind
	}{
		{"consent_required", "consent_pending", domain.RefusalNeedsDelegation},
		{"consent_required", "presence_required", domain.RefusalNeedsDelegation},
		{"access_denied", "outside_delegation", domain.RefusalNeedsDelegation},
		{"invalid_grant", "delegation_revoked", domain.RefusalForgetDelegation},
		{"invalid_grant", "delegation_expired", domain.RefusalForgetDelegation},
		{"invalid_grant", "delegation_unknown", domain.RefusalForgetDelegation},
		{"authorization_pending", "confirmation_required", domain.RefusalNeedsConfirmation},
		{"access_denied", "on_behalf_not_declared", domain.RefusalCardPending},
		{"access_denied", "not_in_manifest", domain.RefusalCardPending},
		{"access_denied", "user_disabled", domain.RefusalNoRegistryAccess},
		{"access_denied", "user_lost_rights", domain.RefusalNoRegistryAccess},
		{"access_denied", "client_not_active", domain.RefusalAgentUnavailable},
		{"invalid_target", "target_unknown", domain.RefusalAgentUnavailable},
		{"access_denied", "target_not_active", domain.RefusalAgentUnavailable},
		{"invalid_target", "audience_not_delegation_capable", domain.RefusalAgentUnavailable},
		{"access_denied", "no_common_group", domain.RefusalAgentUnavailable},
		{"access_denied", "skill_not_supplied", domain.RefusalAgentUnavailable},
		{"invalid_scope", "skill_unknown", domain.RefusalAgentUnavailable},
		{"invalid_grant", "subject_token_invalid", domain.RefusalAgentUnavailable},
		{"invalid_client", "assertion_invalid", domain.RefusalAgentUnavailable},
		{"invalid_client", "assertion_replayed", domain.RefusalAgentUnavailable},
		{"invalid_request", "malformed_request", domain.RefusalAgentUnavailable},
		{"temporarily_unavailable", "idp_unreachable", domain.RefusalTemporary},
		{"slow_down", "rate_limited", domain.RefusalTemporary},
		{"invalid_request", "txn_conflict", domain.RefusalTemporary},
		{"invalid_request", "chain_expired", domain.RefusalTemporary},
		{"access_denied", "consent_denied", domain.RefusalConsentDenied},
		{"whatever", "never_seen", domain.RefusalAgentUnavailable},
		{"temporarily_unavailable", "", domain.RefusalTemporary},
		{"slow_down", "never_seen", domain.RefusalTemporary},
		{"invalid_grant", "", domain.RefusalAgentUnavailable},
		{"", "", domain.RefusalAgentUnavailable},
	} {
		if got := domain.RefusalOf(c.code, c.reason); got != c.want {
			t.Errorf("RefusalOf(%q, %q) = %q, want %q", c.code, c.reason, got, c.want)
		}
	}
}
