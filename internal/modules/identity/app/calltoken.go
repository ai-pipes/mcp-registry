package app

import (
	"context"
	"errors"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// AuthenticateCallToken checks an agents registry call token presented by client ip. An agent's
// own token acts as the agent's service account, which the agent's first token creates
// (managedAgent), with the groups and sections of the token (domain.CallTokenPrincipal). A token on
// behalf of a person (Deps.OnBehalf) acts as that person within the token's sections
// (domain.OnBehalfPrincipal); the agent still needs its account, and its local disable wins.
// TokenID is domain.CallTokenID.
//
// The token is judged against the trust snapshot (Deps.Trust) and what the registry's feed said
// about the link and every agent it names (domain.JudgeEcosystemAgents): a refused agent or link
// is the generic invalid token, a token older than a threshold is answered as an expired one.
//
// Only what a working registry never sends is counted per ip (rejectBearer): a value while call
// tokens are off, a token that does not verify and claims the registry never issues. An
// unreachable registry, an expired token, a refusal by the link or the feed, a kind of token that
// is not served and a refused account or person are not the presenter's guesswork and are not
// counted. An account refusal is the generic invalid token, whatever its reason, so it does not
// tell which accounts exist; a person the gateway does not know, a suspended one and a sign-in
// that is too old are told, as the agent has to send the person to sign in (onBehalfPerson).
func AuthenticateCallToken(ctx context.Context, deps Deps, token, ip string) (domain.Principal, error) {
	reject := func() (domain.Principal, error) {
		return domain.Principal{}, rejectBearer(ctx, deps, ip, "")
	}

	unavailable := func() (domain.Principal, error) {
		return domain.Principal{}, domain.Err(domain.CodeCallTokenIssuerUnavailable, "the agents registry cannot be reached")
	}

	snap, err := currentTrust(ctx, deps)
	if err != nil {
		return unavailable()
	}
	if !snap.Configured {
		return reject()
	}
	// A link that is not usable says nothing about the presented value: not counted.
	invalid := func() (domain.Principal, error) {
		return domain.Principal{}, domain.Err(domain.CodeInvalidToken, "invalid token")
	}
	if snap.Verifier == nil || snap.Link.State != domain.LinkLinked {
		return invalid()
	}
	claims, err := snap.Verifier.Verify(ctx, token)
	if errors.Is(err, ErrCallTokenUnavailable) {
		return unavailable()
	}
	if err != nil {
		return reject()
	}
	now := deps.Clock.Now()
	// renew answers an expired token and one issued before a threshold of the feed alike, so that
	// an agent fetches a new one.
	renew := func() (domain.Principal, error) {
		return domain.Principal{}, domain.ErrTokenRefused(domain.RejectText(domain.RejectExpired, deps.TokensURL))
	}
	if domain.CallTokenExpired(claims, now) {
		return renew()
	}
	reading, fault := domain.JudgeCallTokenClaims(claims, now)
	if fault == domain.FaultClaims {
		return reject()
	}
	if fault != domain.FaultNone || (reading.Mode == domain.CallOnBehalf && !deps.OnBehalf) {
		return invalid()
	}
	// Before the account: a refused agent gets none.
	agents := make([]*domain.EcosystemAgent, 0, len(reading.Agents))
	for _, id := range reading.Agents {
		agent, err := deps.EcosystemAgents.Get(ctx, id)
		if err != nil {
			return domain.Principal{}, err
		}
		agents = append(agents, agent)
	}
	switch domain.JudgeEcosystemAgents(claims.IssuedAt, snap.Link, agents) {
	case domain.VerdictAccept:
	case domain.VerdictRenew:
		return renew()
	case domain.VerdictRefuse:
		return invalid()
	default:
		return invalid()
	}
	groups := domain.CallTokenEcosystemGroups(claims.Groups)
	user, err := managedAgent(ctx, deps, reading.AccountSub, reading.AgentID, groups)
	if err != nil {
		return domain.Principal{}, err
	}
	if user == nil {
		return invalid()
	}
	sections := domain.CallTokenSections(claims.Scope, snap.ResourceName)
	if reading.Mode != domain.CallOnBehalf {
		p := domain.CallTokenPrincipal(*user, groups, sections, domain.CallTokenID(claims))
		p.Txn = reading.Txn
		return p, nil
	}
	person, err := onBehalfPerson(ctx, deps, reading)
	if err != nil {
		return domain.Principal{}, err
	}
	tokenID := domain.CallTokenID(claims)
	return domain.OnBehalfPrincipal(deps.principalOf(*person, domain.ViaCallToken, tokenID), sections, tokenID,
		domain.OnBehalf{
			AgentAccountID: user.ID, AgentID: reading.AgentID,
			Delegation: reading.Delegation, Chain: reading.Chain,
		}, reading.Txn), nil
}

// onBehalfPerson is the person a token on behalf of someone acts for, or the refusal: they must be
// of this gateway's identity provider (idp.iss byte for byte), have signed in here before, and be
// usable as the owner of an OAuth token is (domain.OAuthHolderRefusal). Nobody is created.
func onBehalfPerson(ctx context.Context, deps Deps, r domain.CallTokenReading) (*domain.User, error) {
	refuse := func(reason domain.RejectReason) error {
		if reason == "" {
			return domain.Err(domain.CodeInvalidToken, "invalid token")
		}
		return domain.ErrTokenRefused(domain.RejectText(reason, deps.TokensURL))
	}
	if deps.PersonIssuer == "" || r.PersonIssuer != deps.PersonIssuer {
		if deps.Logger != nil {
			deps.Logger.Debug("call token on behalf of a person refused", "reason", "person_issuer_mismatch")
		}
		return nil, refuse("")
	}
	person, err := deps.Users.FindBySub(ctx, r.PersonSub)
	if err != nil {
		return nil, err
	}
	if person == nil {
		return nil, refuse(domain.RejectUnknownPerson)
	}
	switch domain.OAuthHolderRefusal(person, deps.Clock.Now(), deps.MaxLoginAge) {
	case "":
		return person, nil
	case domain.HolderSuspended:
		return nil, refuse(domain.RejectSuspended)
	case domain.HolderLoginTooOld:
		return nil, refuse(domain.RejectLoginTooOld)
	default:
		return nil, refuse("")
	}
}

// managedAgent is the account of the agent agentID as its token leaves it (domain.PlanManagedAgent):
// created, adopted or given the token's groups, each write with its audit record. nil: the account
// is refused. Nothing is written when the stored account already agrees with the token.
func managedAgent(ctx context.Context, deps Deps, sub, agentID string, groups []string) (*domain.User, error) {
	user, err := deps.Users.FindBySub(ctx, sub)
	if err != nil {
		return nil, err
	}
	step := domain.PlanManagedAgent(user, groups)
	if step == domain.AgentCreate {
		stored, created, err := deps.Users.CreateManagedAgent(ctx, NewManagedAgent{
			Sub: sub, Name: domain.ManagedAgentName(agentID), Groups: groups, At: deps.Clock.Now(),
		}, func(u domain.User) []kernel.AuditEntry {
			return agentAudit(u.ID, domain.ManagedAgentFact(domain.AgentCreate, sub, agentID, nil, groups))
		})
		if err != nil {
			return nil, err
		}
		if created {
			return &stored, nil
		}
		// Another request inserted the sub first: judge its row, once.
		if user, err = deps.Users.FindBySub(ctx, sub); err != nil {
			return nil, err
		}
		step = domain.PlanManagedAgent(user, groups)
	}
	switch step {
	case domain.AgentUse:
		return user, nil
	case domain.AgentAdopt, domain.AgentRegroup:
		fact := domain.ManagedAgentFact(step, sub, agentID, user.EcosystemGroups, groups)
		stored, err := deps.Users.SetEcosystemGroups(ctx, user.ID, groups, agentAudit(user.ID, fact))
		if err != nil || stored != nil {
			return stored, err
		}
		return unwrittenAgent(ctx, deps, sub, groups)
	}
	return nil, nil
}

// unwrittenAgent judges the account again after SetEcosystemGroups wrote nothing: another request
// wrote the same first, and the account serves, or it is no longer an enabled service account (nil).
func unwrittenAgent(ctx context.Context, deps Deps, sub string, groups []string) (*domain.User, error) {
	user, err := deps.Users.FindBySub(ctx, sub)
	if err != nil || user == nil || domain.PlanManagedAgent(user, groups) == domain.AgentRefuse {
		return nil, err
	}
	return user, nil
}

// agentAudit is fact about the account id, with no actor: the agent's own token made the change.
func agentAudit(id string, fact domain.AuditFact) []kernel.AuditEntry {
	return []kernel.AuditEntry{{Action: fact.Action, Target: ptr(id), Meta: fact.Meta}}
}
