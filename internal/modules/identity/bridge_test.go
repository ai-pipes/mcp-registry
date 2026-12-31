package identity_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
)

type noBridge struct{ app.BridgeRepository }

func (noBridge) Get(context.Context) (*app.Bridge, error) { return nil, nil }

func (noBridge) SetNeeds(context.Context, []identity.BridgeNeed) (int64, bool, error) {
	return 0, false, nil
}

type noLink struct{ app.EcosystemLinkRepository }

func (noLink) Get(context.Context) (*app.EcosystemLink, error) { return nil, nil }

// A gateway without a bridge answers the other modules without failing them.
func TestServiceWithoutBridge(t *testing.T) {
	ctx := context.Background()
	s := identity.New(app.Deps{Bridge: noBridge{}, Links: noLink{}}, identity.Options{})
	res, err := s.AgentToken(ctx, identity.AgentTokenRequest{})
	if err != nil || res.Refusal != identity.RefusalAgentUnavailable {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := s.ReadAgentCard(ctx, "a"); !errors.Is(err, identity.ErrBridgeNotReady) {
		t.Fatal(err)
	}
	if err := errors.Join(s.SetBridgeNeeds(ctx, nil), s.SyncBridgeCard(ctx), s.PollBridgeConsents(ctx)); err != nil {
		t.Fatal(err)
	}
}
