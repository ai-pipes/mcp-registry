package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// The adapters between identity, which holds the bridge, and the catalog, which holds the a2a
// servers.

// lateBridgeCatalog is what the bridge asks of the catalog. The catalog is built after identity
// (it needs its service), so newCatalogWiring binds it; until then nothing is a target.
type lateBridgeCatalog struct{ service *catalog.Service }

var (
	_ idapp.DelegationTargets = (*lateBridgeCatalog)(nil)
	_ idapp.BridgeNeedsSource = (*lateBridgeCatalog)(nil)
)

// TargetFor implements identity's DelegationTargets.
func (l *lateBridgeCatalog) TargetFor(ctx context.Context, p domain.Principal, server string) (idapp.DelegationTarget, bool, error) {
	if l.service == nil {
		return idapp.DelegationTarget{}, false, nil
	}
	t, ok, err := l.service.A2ATargetFor(ctx, p, server)
	return idapp.DelegationTarget(t), ok, err
}

// RepublishBridgeNeeds implements identity's BridgeNeedsSource.
func (l *lateBridgeCatalog) RepublishBridgeNeeds(ctx context.Context) error {
	if l.service == nil {
		return nil
	}
	return l.service.PublishBridgeNeeds(ctx)
}

// catalogAgents is the catalog's AgentCards port over identity's root.
type catalogAgents struct{ svc *identity.Service }

// AgentCard reads a card through the bridge. A registry that gives none is a failure the
// synchronisation records; anything else is unexpected.
func (a catalogAgents) AgentCard(ctx context.Context, agentID string) (catalog.AgentCardDocument, error) {
	read, err := a.svc.ReadAgentCard(ctx, agentID)
	var failed *identity.RegistryError
	switch {
	case errors.Is(err, identity.ErrBridgeNotReady):
		return catalog.AgentCardDocument{}, fmt.Errorf("%w: %w", catalog.ErrBridgeNotReady, err)
	case errors.As(err, &failed):
		return catalog.AgentCardDocument{}, fmt.Errorf("%w: %w", catalog.ErrAgentCardUnavailable, err)
	case err != nil:
		return catalog.AgentCardDocument{}, err
	}
	return catalog.AgentCardDocument{Card: read.Card, CardURL: read.CardURL, AcceptsDelegated: read.AcceptsDelegated}, nil
}

// catalogBridge is the catalog's BridgeNeedsPublisher port over identity's root.
type catalogBridge struct{ svc *identity.Service }

func (b catalogBridge) PublishBridgeNeeds(ctx context.Context, needs []catalog.BridgeNeed) error {
	out := make([]identity.BridgeNeed, len(needs))
	for i, n := range needs {
		out[i] = identity.BridgeNeed(n)
	}
	return b.svc.SetBridgeNeeds(ctx, out)
}
