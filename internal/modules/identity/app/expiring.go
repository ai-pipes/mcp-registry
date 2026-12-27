package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// ExpiringServiceTokens returns the tokens of enabled service accounts that need an administrator
// (domain.ExpiringTokens); admins only, never nil.
func ExpiringServiceTokens(ctx context.Context, deps Deps, principal domain.Principal) ([]domain.ServiceToken, error) {
	if !domain.IsAdmin(principal) {
		return nil, domain.Err(domain.CodeForbidden, "admin only")
	}
	now := deps.Clock.Now()
	// A token that expired before that is no problem itself, and it stands for its name only when
	// every other one expired earlier still: leaving it out changes nothing.
	tokens, err := deps.Tokens.ListOfServiceAccounts(ctx, now.Add(-domain.ExpiryNotice))
	if err != nil {
		return nil, err
	}
	return domain.ExpiringTokens(tokens, now), nil
}
