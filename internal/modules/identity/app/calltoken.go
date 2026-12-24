package app

import (
	"context"
	"errors"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// AuthenticateCallToken checks an agents registry call token presented by client ip. The caller
// acts as the agent's service account, which the agent's first token creates (managedAgent), with
// the groups and sections of the token (domain.CallTokenPrincipal); TokenID is domain.CallTokenID.
//
// Only what a working registry never sends is counted per ip (rejectBearer): a value while call
// tokens are off, a token that does not verify and claims the registry never issues. An
// unreachable registry, an expired token and a refused account are not the presenter's guesswork
// and are not counted. An account refusal is the generic invalid token, whatever its reason, so it
// does not tell which accounts exist.
func AuthenticateCallToken(ctx context.Context, deps Deps, token, ip string) (domain.Principal, error) {
	reject := func() (domain.Principal, error) {
		return domain.Principal{}, rejectBearer(ctx, deps, ip, "")
	}

	if deps.CallTokens == nil {
		return reject()
	}
	claims, err := deps.CallTokens.Verify(ctx, token)
	if errors.Is(err, ErrCallTokenUnavailable) {
		return domain.Principal{}, domain.Err(domain.CodeCallTokenIssuerUnavailable, "the agents registry cannot be reached")
	}
	if err != nil {
		return reject()
	}
	now := deps.Clock.Now()
	if domain.CallTokenExpired(claims, now) {
		return domain.Principal{}, domain.ErrTokenRefused(domain.RejectText(domain.RejectExpired, deps.TokensURL))
	}
	sub, ok := domain.CallTokenSub(claims, now)
	if !ok {
		return reject()
	}
	groups := domain.CallTokenEcosystemGroups(claims.Groups)
	user, err := managedAgent(ctx, deps, sub, claims.Subject, groups)
	if err != nil {
		return domain.Principal{}, err
	}
	if user == nil {
		return domain.Principal{}, domain.Err(domain.CodeInvalidToken, "invalid token")
	}
	sections := domain.CallTokenSections(claims.Scope, deps.CallTokenResource)
	return domain.CallTokenPrincipal(*user, groups, sections, domain.CallTokenID(claims)), nil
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
