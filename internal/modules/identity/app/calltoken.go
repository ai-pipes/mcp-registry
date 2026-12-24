package app

import (
	"context"
	"errors"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// AuthenticateCallToken checks an agents registry call token presented by client ip. The caller
// acts as the agent's service account, which must already exist and be enabled; TokenID is the
// thumbprint of the agent's key, so it stays the same from one token to the next.
//
// Only what a working registry never sends is counted per ip (rejectBearer): a value while call
// tokens are off, a token that does not verify and claims the registry never issues. An
// unreachable registry, an expired token and a missing or disabled account are not the
// presenter's guesswork and are not counted. An account refusal is the generic invalid token,
// whatever its reason, so it does not tell which accounts exist.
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
	user, err := deps.Users.FindBySub(ctx, sub)
	if err != nil {
		return domain.Principal{}, err
	}
	if user == nil || !domain.IsServiceAccount(user) || user.Disabled {
		return domain.Principal{}, domain.Err(domain.CodeInvalidToken, "invalid token")
	}
	return deps.principalOf(*user, domain.ViaCallToken, claims.KeyThumbprint), nil
}
