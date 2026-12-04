package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/modules/connections/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// ServiceAccountFor is the principal of the service account id, for an admin who manages its
// connections: the use cases then run with it as the Principal (its groups decide which servers
// it may use) and the admin as the Actor. A member is forbidden (`admin only`) before the account
// is looked up; an unknown id, a person's id or a disabled account is not_found (`service account
// not found`).
func ServiceAccountFor(ctx context.Context, d Deps, admin Principal, id string) (Principal, error) {
	if admin.Role != identity.RoleAdmin {
		return Principal{}, domain.ErrForbidden()
	}
	return d.Accounts.ServiceAccount(ctx, id)
}
