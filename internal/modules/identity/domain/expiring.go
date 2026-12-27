package domain

import (
	"cmp"
	"slices"
	"time"
)

// ExpiryNotice is how long before its expiry a service account's token is called out, and for how
// long after it.
const ExpiryNotice = 14 * 24 * time.Hour

// ServiceToken is a token of a service account as its expiry is judged: nothing of its value.
type ServiceToken struct {
	TokenID, UserID, UserName, Name string
	CreatedAt, ExpiresAt            time.Time
	LastUsedAt, RevokedAt           *time.Time
}

func (t ServiceToken) live(now time.Time) bool { return now.Before(t.ExpiresAt) }

// ExpiringTokens keeps the newest token of each account and name that expires within ExpiryNotice,
// or did so within ExpiryNotice after having been used; the earliest expiry first. A name is one
// agent: a rotation leaves the replaced token alive for a while, or expired, and neither needs
// anyone once the new one is there. A revoked token is neither a problem nor a replacement.
func ExpiringTokens(tokens []ServiceToken, now time.Time) []ServiceToken {
	type agent struct{ userID, name string }
	newest := map[agent]ServiceToken{}
	for _, t := range tokens {
		if t.RevokedAt != nil {
			continue
		}
		k := agent{t.UserID, t.Name}
		if other, ok := newest[k]; ok {
			t = newerToken(t, other, now)
		}
		newest[k] = t
	}
	out := []ServiceToken{}
	for _, t := range newest {
		if t.expiryMatters(now) {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b ServiceToken) int {
		return cmp.Or(a.ExpiresAt.Compare(b.ExpiresAt), cmp.Compare(a.UserName, b.UserName),
			cmp.Compare(a.Name, b.Name), cmp.Compare(a.TokenID, b.TokenID))
	})
	return out
}

func (t ServiceToken) expiryMatters(now time.Time) bool {
	if t.live(now) {
		return t.ExpiresAt.Sub(now) <= ExpiryNotice
	}
	return t.LastUsedAt != nil && now.Sub(t.ExpiresAt) <= ExpiryNotice
}

// newerToken is the one of two tokens of a name that stands for it: a live one before an expired
// one; of two live ones the one created last, with the last use of both, since the agent may still
// hold the other; of two expired ones the one that worked longest.
func newerToken(a, b ServiceToken, now time.Time) ServiceToken {
	if a.live(now) != b.live(now) {
		if a.live(now) {
			return a
		}
		return b
	}
	order := cmp.Or(a.ExpiresAt.Compare(b.ExpiresAt), a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.TokenID, b.TokenID))
	if a.live(now) {
		order = cmp.Or(a.CreatedAt.Compare(b.CreatedAt), order)
	}
	kept := a
	if order < 0 {
		kept = b
	}
	if a.live(now) {
		kept.LastUsedAt = laterOf(a.LastUsedAt, b.LastUsedAt)
	}
	return kept
}

func laterOf(a, b *time.Time) *time.Time {
	if a == nil || (b != nil && b.After(*a)) {
		return b
	}
	return a
}
