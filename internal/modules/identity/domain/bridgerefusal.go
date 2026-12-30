package domain

// BridgeRefusalKind is what the bridge does when the registry's token service refuses a token.
type BridgeRefusalKind string

// The kinds of refusal.
const (
	// RefusalNeedsDelegation: the person has to delegate (again); a stored delegation id is kept.
	RefusalNeedsDelegation BridgeRefusalKind = "needs_delegation"
	// RefusalForgetDelegation: needs_delegation, and the stored delegation id is deleted.
	RefusalForgetDelegation  BridgeRefusalKind = "forget_delegation"
	RefusalNeedsConfirmation BridgeRefusalKind = "needs_confirmation"
	// RefusalCardPending: the registry has not approved what the bridge card requires.
	RefusalCardPending      BridgeRefusalKind = "card_pending"
	RefusalNoRegistryAccess BridgeRefusalKind = "no_registry_access"
	RefusalAgentUnavailable BridgeRefusalKind = "agent_unavailable"
	RefusalTemporary        BridgeRefusalKind = "temporarily_unavailable"
	RefusalConsentDenied    BridgeRefusalKind = "consent_denied"
)

var refusalsByReason = map[string]BridgeRefusalKind{
	"consent_pending":        RefusalNeedsDelegation,
	"presence_required":      RefusalNeedsDelegation,
	"outside_delegation":     RefusalNeedsDelegation,
	"delegation_revoked":     RefusalForgetDelegation,
	"delegation_expired":     RefusalForgetDelegation,
	"delegation_unknown":     RefusalForgetDelegation,
	"confirmation_required":  RefusalNeedsConfirmation,
	"on_behalf_not_declared": RefusalCardPending,
	"not_in_manifest":        RefusalCardPending,
	"user_disabled":          RefusalNoRegistryAccess,
	"user_lost_rights":       RefusalNoRegistryAccess,
	"consent_denied":         RefusalConsentDenied,
	"idp_unreachable":        RefusalTemporary,
	"rate_limited":           RefusalTemporary,
	"txn_conflict":           RefusalTemporary,
	"chain_expired":          RefusalTemporary,
}

// RefusalOf maps a refusal of an exchange of the token service (`error` and `reason`) to what the
// bridge does; it is not the mapping of a consent poll, where several reasons mean something else
// (consent_pending: ask again later). The reason decides; the code decides only for a transient
// refusal with a reason not listed. Anything else means the agent cannot be called.
func RefusalOf(code, reason string) BridgeRefusalKind {
	if kind, ok := refusalsByReason[reason]; ok {
		return kind
	}
	if code == "temporarily_unavailable" || code == "slow_down" {
		return RefusalTemporary
	}
	return RefusalAgentUnavailable
}
