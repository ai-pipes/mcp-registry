package identity

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// The bridge as other modules use it: the gateway is an agent of the agents registry and calls other
// agents on behalf of its people.

type (
	// AgentTokenRequest asks for the token of one call to an agent.
	AgentTokenRequest = app.AgentTokenRequest
	// AgentTokenResult is that token, or why there is none.
	AgentTokenResult = app.AgentTokenResult
	// BridgeNeed is a server of the gateway that is an agent, as the bridge card requires it.
	BridgeNeed = domain.BridgeNeed
	// AgentCardRead is an agent's card with what the registry says beside it.
	AgentCardRead = app.AgentCardRead
	// DelegationTarget is a server a person may delegate to the bridge for.
	DelegationTarget = app.DelegationTarget
	// BridgeRefusalKind is why there is no token.
	BridgeRefusalKind = domain.BridgeRefusalKind
	// RegistryError is a request to the agents registry that got no usable answer.
	RegistryError = app.RegistryError
)

// The kinds of refusal of AgentToken.
const (
	RefusalNeedsDelegation   = domain.RefusalNeedsDelegation
	RefusalForgetDelegation  = domain.RefusalForgetDelegation
	RefusalNeedsConfirmation = domain.RefusalNeedsConfirmation
	RefusalCardPending       = domain.RefusalCardPending
	RefusalNoRegistryAccess  = domain.RefusalNoRegistryAccess
	RefusalAgentUnavailable  = domain.RefusalAgentUnavailable
	RefusalTemporary         = domain.RefusalTemporary
	RefusalConsentDenied     = domain.RefusalConsentDenied
)

// ErrBridgeNotReady is that the bridge cannot act (app.ErrBridgeNotReady).
var ErrBridgeNotReady = app.ErrBridgeNotReady

// AgentToken is the token of one call to an agent on behalf of a person.
func (s *Service) AgentToken(ctx context.Context, r AgentTokenRequest) (AgentTokenResult, error) {
	return app.AgentToken(ctx, s.d, r)
}

// SetBridgeNeeds stores what the bridge card requires.
func (s *Service) SetBridgeNeeds(ctx context.Context, needs []BridgeNeed) error {
	return app.SetBridgeNeeds(ctx, s.d, needs)
}

// ReadAgentCard reads an agent's card as the bridge sees it.
func (s *Service) ReadAgentCard(ctx context.Context, agentID string) (AgentCardRead, error) {
	return app.ReadAgentCard(ctx, s.d, agentID)
}

// SyncBridgeCard is the bridge-card job.
func (s *Service) SyncBridgeCard(ctx context.Context) error { return app.SyncBridgeCard(ctx, s.d) }

// PollBridgeConsents is the job that asks about waited-for consents.
func (s *Service) PollBridgeConsents(ctx context.Context) error {
	return app.PollBridgeConsents(ctx, s.d)
}
