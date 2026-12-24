package app

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// AccessSubject is a stored person or service account as access rules see them. Principal is made
// as for a request of theirs (domain.PrincipalUnder: effective groups, ProviderOwned) but has no Via:
// it only answers what they may see and never acts for them.
type AccessSubject struct {
	Principal domain.Principal
	Kind      domain.Kind
	// Disabled and Suspended: their sessions and tokens are refused, whatever their groups allow. A
	// service account is never suspended (domain.Exempt).
	Disabled, Suspended bool
	// LastLoginAt is when the groups from the identity provider were read (nil: never signed in).
	LastLoginAt *time.Time
}

// AccessSubjects maps the ids that name a stored person or service account to their AccessSubject,
// in one read; unknown ids are absent. Admins only: it tells people's groups.
func AccessSubjects(ctx context.Context, deps Deps, by domain.Principal, ids []string) (map[string]AccessSubject, error) {
	if err := adminOnly(by); err != nil {
		return nil, err
	}
	out := map[string]AccessSubject{}
	if len(ids) == 0 {
		return out, nil
	}
	users, err := deps.Users.FindByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		out[u.ID] = AccessSubject{
			Principal: deps.principalOf(u, "", ""), Kind: kindOf(u), Disabled: u.Disabled,
			Suspended: domain.IsAccessSuspended(&u) && !domain.Exempt(u), LastLoginAt: u.LastLoginAt,
		}
	}
	return out, nil
}
