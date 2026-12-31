package app

import (
	"context"
	"errors"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// The bridge is the agent of the agents registry this gateway holds the key of, to call other
// agents on behalf of its people.

// BridgeStatus is the bridge as an administrator sees it.
type BridgeStatus struct {
	// Configured is that there is a bridge; Usable that it is approved and its link stands, the
	// same as when it was registered.
	Configured, Usable  bool
	AgentID, Thumbprint string
	State               domain.BridgeState
	// CardStatus is "" while no card was taken by the registry.
	CardStatus domain.CardStatus
	Needs      []BridgeNeedStatus // never nil
	// Problem is why no bridge can work: "", "no_link", "link_changed" or "no_oidc".
	Problem string
}

// The problems of BridgeStatus.
const (
	bridgeNoLink      = "no_link"
	bridgeLinkChanged = "link_changed"
	bridgeNoOIDC      = "no_oidc"
)

// BridgeNeedStatus is what the bridge card requires of one server; Approved is that the registry
// publishes the card that says so.
type BridgeNeedStatus struct {
	Server, AgentID string
	Skills          []string
	Approved        bool
}

// AgentCardRead is an agent's card with what the registry says beside it.
type AgentCardRead struct {
	Card             []byte
	Label            string
	AcceptsDelegated bool
	// CardURL is where the registry read the card: an address of the card on this origin takes
	// effect in the catalog without review.
	CardURL string
}

// ErrBridgeNotReady is that the bridge cannot act: no bridge, not approved yet, or its link or key
// is not the one it was registered with.
var ErrBridgeNotReady = errors.New("the bridge is not registered and approved in the agents registry")

// The refusals of RegisterBridge. Each text is all an administrator is told; the cause goes to the
// server log as a label.
var (
	errBridgeNeedsOIDC = domain.Err(domain.CodeInvalidInput, "calling agents needs sign-in through an identity provider (OIDC)")
	errBridgeNeedsLink = domain.Err(domain.CodeInvalidInput, "link the gateway to the agents registry with a link string first")
	errBridgeAgentID   = domain.Err(domain.CodeInvalidInput, "agentId must be a UUID")
	errBridgeExists    = domain.Err(domain.CodeInvalidInput, "the bridge is registered already; remove it first")
	errBridgeHost      = domain.Err(domain.CodeInvalidInput,
		"the agents registry does not allow this gateway's host for the agent; add it to the agent's allowed hosts")
	errBridgeCard = domain.Err(domain.CodeInvalidInput, "the agents registry refused the bridge card")
	errBridgeKey  = domain.Err(domain.CodeInvalidInput,
		"the agents registry refused the bridge's key for this agent; check the agent id and that the agent has no other key")
)

const (
	auditBridgeCreated = "ecosystem.bridge_created"
	auditBridgeRemoved = "ecosystem.bridge_removed"
)

func bridgeAudit(action, agentID string, actor *string) []kernel.AuditEntry {
	return []kernel.AuditEntry{{Action: action, ActorID: actor, Meta: map[string]any{"agentId": agentID}}}
}

// bridgeAround is the stored bridge (nil: none), the link and why no bridge can work with it.
func bridgeAround(ctx context.Context, d Deps) (b *Bridge, link *EcosystemLink, problem string, err error) {
	if b, err = d.Bridge.Get(ctx); err != nil {
		return nil, nil, "", err
	}
	if link, err = d.Links.Get(ctx); err != nil {
		return nil, nil, "", err
	}
	switch {
	case d.PersonIssuer == "":
		problem = bridgeNoOIDC
	case link == nil || link.Source != EcosystemSourceLink || link.State != domain.LinkLinked:
		problem = bridgeNoLink
	case b != nil && b.LinkGeneration != link.Generation:
		problem = bridgeLinkChanged
	}
	return b, link, problem, nil
}

// credentialsFor are the bridge's credentials at the registry of link; false when its key cannot be
// opened.
func credentialsFor(d Deps, b *Bridge, link *EcosystemLink) (BridgeCredentials, bool) {
	key, err := d.OpenKey(b.KeySealed)
	if err != nil {
		warnBridge(d, "key_unreadable")
		return BridgeCredentials{}, false
	}
	return BridgeCredentials{
		AgentID: b.AgentID, Issuer: link.Issuer, RegistryURL: link.RegistryURL,
		TokenEndpoint: link.Endpoints.Token, Key: key,
	}, true
}

// bridgeCredentials are those of a usable bridge: ErrBridgeNotReady otherwise.
func bridgeCredentials(ctx context.Context, d Deps) (BridgeCredentials, *Bridge, error) {
	b, link, problem, err := bridgeAround(ctx, d)
	if err != nil {
		return BridgeCredentials{}, nil, err
	}
	if b == nil || problem != "" || b.State != domain.BridgeActive {
		return BridgeCredentials{}, nil, ErrBridgeNotReady
	}
	c, ok := credentialsFor(d, b, link)
	if !ok {
		return BridgeCredentials{}, nil, ErrBridgeNotReady
	}
	return c, b, nil
}

func warnBridge(d Deps, reason string) {
	if d.Logger != nil {
		d.Logger.Warn("agents registry bridge failed", "reason", reason)
	}
}

// registryReason is the label of a failed request to the registry.
func registryReason(err error) string {
	var re *RegistryError
	if errors.As(err, &re) {
		return re.Reason
	}
	return "error"
}

// registerCard sends the bridge card of b's needs and records what the registry said. The public key
// goes along until the registry has answered once: until then it may not know it. A key that waits
// for its confirmation is recorded too; any other failure is returned and nothing is written.
func registerCard(ctx context.Context, d Deps, b *Bridge, c BridgeCredentials) error {
	answer, err := d.BridgeRegistry.Register(ctx, c, b.RegisteredAt == nil, d.PublicURL)
	switch {
	case errors.Is(err, ErrCredentialPending):
		answer = Registration{} // the registry has the key; nothing is said about the card
	case err != nil:
		return err
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ecosystemWriteTimeout)
	defer cancel()
	return d.Bridge.RecordRegistration(wctx, b.Thumbprint, b.NeedsVersion, answer.CardStatus, answer.Lifecycle == agentActive)
}

// agentActive is the lifecycle of an agent the registry's administrator approved.
const agentActive = "active"

// RegisterBridge makes the gateway the agent agentID of the registry it is linked to: a new key,
// stored sealed, and a registration. The bridge stays pending until the registry's administrator
// approves it; the bridge-card job (SyncBridgeCard) learns of that. A registry that refuses the
// registration itself leaves no bridge.
func RegisterBridge(ctx context.Context, d Deps, agentID string, actor *string) (BridgeStatus, error) {
	var none BridgeStatus
	b, link, problem, err := bridgeAround(ctx, d)
	switch {
	case err != nil:
		return none, err
	case problem == bridgeNoOIDC:
		return none, errBridgeNeedsOIDC
	case problem == bridgeNoLink:
		return none, errBridgeNeedsLink
	case b != nil:
		return none, errBridgeExists
	case !domain.IsAgentID(agentID):
		return none, errBridgeAgentID
	}
	sealed, key, err := newSealedKey(d)
	if err != nil {
		return none, err
	}
	b = &Bridge{
		AgentID: agentID, State: domain.BridgePending, KeySealed: sealed, Thumbprint: key.Thumbprint,
		LinkGeneration: link.Generation, Needs: []domain.BridgeNeed{},
	}
	created, err := d.Bridge.Create(ctx, *b, bridgeAudit(auditBridgeCreated, agentID, actor))
	if err != nil {
		return none, err
	}
	if !created {
		return none, errBridgeExists
	}
	b = withNeeds(ctx, d, b)
	c, ok := credentialsFor(d, b, link)
	if !ok {
		return none, errors.New("bridge: the sealed key cannot be opened")
	}
	if err := registerCard(ctx, d, b, c); err != nil {
		var refusal *domain.Error
		switch {
		case errors.Is(err, ErrRegistrationRefused) && registryReason(err) == RegistrationHostNotAllowed:
			refusal = errBridgeHost
		case errors.Is(err, ErrRegistrationRefused):
			refusal = errBridgeCard
		case errors.Is(err, ErrBridgeRefused):
			refusal = errBridgeKey
		default:
			// No answer: the job tries again.
			warnBridge(d, registryReason(err))
			return GetBridgeStatus(ctx, d)
		}
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ecosystemWriteTimeout)
		defer cancel()
		if err := d.Bridge.Delete(wctx, b.Thumbprint, bridgeAudit(auditBridgeRemoved, agentID, actor)); err != nil {
			return none, err
		}
		return none, refusal
	}
	return GetBridgeStatus(ctx, d)
}

// withNeeds asks for the needs of the new bridge b before it is registered, so that the first card
// the registry reads carries them, and returns the bridge as stored then. The row exists by now, so
// no failure here ends the registration: it is logged and left to the jobs.
func withNeeds(ctx context.Context, d Deps, b *Bridge) *Bridge {
	if d.BridgeNeedsSource == nil {
		return b
	}
	if err := d.BridgeNeedsSource.RepublishBridgeNeeds(ctx); err != nil {
		warnBridge(d, "needs_not_published")
	}
	stored, err := d.Bridge.Get(ctx)
	if err != nil {
		warnBridge(d, "needs_not_read")
		return b
	}
	if stored == nil || stored.Thumbprint != b.Thumbprint {
		return b
	}
	return stored
}

// GetBridgeStatus reads the bridge.
func GetBridgeStatus(ctx context.Context, d Deps) (BridgeStatus, error) {
	b, _, problem, err := bridgeAround(ctx, d)
	if err != nil {
		return BridgeStatus{}, err
	}
	s := BridgeStatus{Needs: []BridgeNeedStatus{}, Problem: problem}
	if b == nil {
		return s, nil
	}
	s.Configured, s.Usable = true, problem == "" && b.State == domain.BridgeActive
	s.AgentID, s.Thumbprint, s.State, s.CardStatus = b.AgentID, b.Thumbprint, b.State, b.CardStatus
	approved := b.RegisteredVersion != nil && *b.RegisteredVersion == b.NeedsVersion && b.CardStatus == domain.CardPublished
	for _, n := range b.Needs {
		s.Needs = append(s.Needs, BridgeNeedStatus{Server: n.Server, AgentID: n.AgentID, Skills: n.Skills, Approved: approved})
	}
	return s, nil
}

// RemoveBridge forgets the bridge, its key and what it keeps of people. Without one it does nothing.
func RemoveBridge(ctx context.Context, d Deps, actor *string) error {
	b, err := d.Bridge.Get(ctx)
	if err != nil || b == nil {
		return err
	}
	return d.Bridge.Delete(ctx, b.Thumbprint, bridgeAudit(auditBridgeRemoved, b.AgentID, actor))
}

// SetBridgeNeeds stores what the bridge card requires. A change of a usable bridge is registered at
// once; a failure is left to SyncBridgeCard.
func SetBridgeNeeds(ctx context.Context, d Deps, needs []domain.BridgeNeed) error {
	needs, refusal := domain.NormalizeNeeds(needs)
	if refusal != nil {
		return refusal
	}
	_, changed, err := d.Bridge.SetNeeds(ctx, needs)
	if err != nil || !changed {
		return err
	}
	c, b, err := bridgeCredentials(ctx, d)
	if errors.Is(err, ErrBridgeNotReady) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := registerCard(ctx, d, b, c); err != nil {
		warnBridge(d, registryReason(err))
	}
	return nil
}

// SyncBridgeCard is the bridge-card job: it registers while the registry has something to say, that
// is while the bridge waits for approval, its card for review, or the needs were not sent.
func SyncBridgeCard(ctx context.Context, d Deps) error {
	b, link, problem, err := bridgeAround(ctx, d)
	if err != nil || b == nil || problem != "" {
		return err
	}
	sent := b.RegisteredVersion != nil && *b.RegisteredVersion == b.NeedsVersion
	if b.State == domain.BridgeActive && sent && b.CardStatus != domain.CardPending {
		return nil
	}
	c, ok := credentialsFor(d, b, link)
	if !ok {
		return nil
	}
	if err := registerCard(ctx, d, b, c); err != nil {
		warnBridge(d, registryReason(err))
	}
	return nil
}

// BridgeCardNeeds are what the bridge card requires, never nil; found is false without a bridge.
func BridgeCardNeeds(ctx context.Context, d Deps) (needs []domain.BridgeNeed, found bool, err error) {
	b, err := d.Bridge.Get(ctx)
	if err != nil || b == nil {
		return nil, false, err
	}
	return append([]domain.BridgeNeed{}, b.Needs...), true, nil
}

// ListRegistryAgents lists the registry's agents as the bridge sees them.
func ListRegistryAgents(ctx context.Context, d Deps) ([]AgentRead, error) {
	c, _, err := bridgeCredentials(ctx, d)
	if err != nil {
		return nil, err
	}
	return d.BridgeRegistry.ListAgents(ctx, c)
}

// ReadAgentCard reads the card of one agent, with whether it takes calls on behalf of a person.
func ReadAgentCard(ctx context.Context, d Deps, agentID string) (AgentCardRead, error) {
	c, _, err := bridgeCredentials(ctx, d)
	if err != nil {
		return AgentCardRead{}, err
	}
	agent, err := d.BridgeRegistry.ReadAgent(ctx, c, agentID)
	if err != nil {
		return AgentCardRead{}, err
	}
	card, err := d.BridgeRegistry.ReadCard(ctx, c, agentID)
	if err != nil {
		return AgentCardRead{}, err
	}
	return AgentCardRead{Card: card, Label: agent.Label, AcceptsDelegated: agent.AcceptsDelegated, CardURL: agent.CardURL}, nil
}
