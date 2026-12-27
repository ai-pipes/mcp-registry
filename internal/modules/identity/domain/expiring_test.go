package domain

import (
	"slices"
	"testing"
	"time"
)

var expiringNow = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

const tokenDay = 24 * time.Hour

// svcToken is a token named "ci" of the account a, created createdAgo before now and expiring in
// expiresIn (negative: expired).
func svcToken(id string, createdAgo, expiresIn time.Duration, change ...func(*ServiceToken)) ServiceToken {
	t := ServiceToken{
		TokenID: id, UserID: "a", UserName: "Bot A", Name: "ci",
		CreatedAt: expiringNow.Add(-createdAgo), ExpiresAt: expiringNow.Add(expiresIn),
	}
	for _, f := range change {
		f(&t)
	}
	return t
}

func usedAgo(d time.Duration) func(*ServiceToken) {
	return func(t *ServiceToken) { at := expiringNow.Add(-d); t.LastUsedAt = &at }
}

func revoked(t *ServiceToken) { at := expiringNow.Add(-time.Hour); t.RevokedAt = &at }

func ofB(t *ServiceToken) { t.UserID, t.UserName = "b", "Bot B" }

func named(name string) func(*ServiceToken) { return func(t *ServiceToken) { t.Name = name } }

func TestExpiringTokens(t *testing.T) {
	used := usedAgo(20 * tokenDay)
	for _, c := range []struct {
		name   string
		tokens []ServiceToken
		want   []string
	}{
		{"no tokens", nil, nil},
		{"expires in 13 days", []ServiceToken{svcToken("t", tokenDay, 13*tokenDay)}, []string{"t"}},
		{"expires in exactly 14 days", []ServiceToken{svcToken("t", tokenDay, 14*tokenDay)}, []string{"t"}},
		{"expires a moment after 14 days", []ServiceToken{svcToken("t", tokenDay, 14*tokenDay+1)}, nil},
		{"expires in 15 days", []ServiceToken{svcToken("t", tokenDay, 15*tokenDay)}, nil},
		{"revoked", []ServiceToken{svcToken("t", tokenDay, 13*tokenDay, revoked)}, nil},
		{"revoked and expired after use", []ServiceToken{svcToken("t", 90*tokenDay, -3*tokenDay, used, revoked)}, nil},

		{"expires now, used", []ServiceToken{svcToken("t", 90*tokenDay, 0, used)}, []string{"t"}},
		{"expires now, never used", []ServiceToken{svcToken("t", 90*tokenDay, 0)}, nil},
		{"expired 3 days ago, used", []ServiceToken{svcToken("t", 90*tokenDay, -3*tokenDay, used)}, []string{"t"}},
		{"expired 3 days ago, never used", []ServiceToken{svcToken("t", 90*tokenDay, -3*tokenDay)}, nil},
		{"expired exactly 14 days ago, used", []ServiceToken{svcToken("t", 90*tokenDay, -14*tokenDay, used)}, []string{"t"}},
		{"expired a moment before that, used", []ServiceToken{svcToken("t", 90*tokenDay, -14*tokenDay-1, used)}, nil},
		{"expired 15 days ago, used", []ServiceToken{svcToken("t", 90*tokenDay, -15*tokenDay, used)}, nil},

		{"a newer one of the name lives for a year", []ServiceToken{
			svcToken("old", 80*tokenDay, 10*tokenDay, used), svcToken("new", tokenDay, 365*tokenDay),
		}, nil},
		{"the newer one expires first", []ServiceToken{
			svcToken("new", tokenDay, 7*tokenDay), svcToken("old", 60*tokenDay, 30*tokenDay, used),
		}, []string{"new"}},
		{"expired, a live one of the name", []ServiceToken{
			svcToken("old", 90*tokenDay, -3*tokenDay, used), svcToken("new", 4*tokenDay, 80*tokenDay),
		}, nil},
		{"expired, an older one of the name still lives", []ServiceToken{
			svcToken("short", tokenDay, -time.Hour, used), svcToken("long", 30*tokenDay, 60*tokenDay),
		}, nil},
		{"expired, the replacement is revoked", []ServiceToken{
			svcToken("old", 90*tokenDay, -3*tokenDay, used), svcToken("new", 4*tokenDay, 80*tokenDay, revoked),
		}, []string{"old"}},
		{"two expired: the one that worked longest", []ServiceToken{
			svcToken("late", 90*tokenDay, -2*tokenDay, used), svcToken("early", 60*tokenDay, -5*tokenDay, used),
		}, []string{"late"}},
		{"two expired: only the last one says whether it was used", []ServiceToken{
			svcToken("late", 90*tokenDay, -2*tokenDay), svcToken("early", 60*tokenDay, -5*tokenDay, used),
		}, nil},

		{"another account's token of the name is no replacement", []ServiceToken{
			svcToken("a", 80*tokenDay, 10*tokenDay), svcToken("b", tokenDay, 365*tokenDay, ofB),
		}, []string{"a"}},
		{"another name of the account is no replacement", []ServiceToken{
			svcToken("ci", 80*tokenDay, 10*tokenDay), svcToken("cd", tokenDay, 365*tokenDay, named("cd")),
		}, []string{"ci"}},
		{"by expiry, the earliest first; of equal ones by account, then name", []ServiceToken{
			svcToken("b", tokenDay, 5*tokenDay, ofB), svcToken("z", tokenDay, 5*tokenDay, named("z")),
			svcToken("later", tokenDay, 6*tokenDay, named("a")), svcToken("ci", tokenDay, 5*tokenDay),
			svcToken("gone", tokenDay, -tokenDay, used, named("gone")),
		}, []string{"gone", "ci", "z", "b", "later"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// The order of the input must not matter.
			for _, reverse := range []bool{false, true} {
				in := slices.Clone(c.tokens)
				if reverse {
					slices.Reverse(in)
				}
				got := ExpiringTokens(in, expiringNow)
				ids := make([]string, 0, len(got))
				for _, g := range got {
					ids = append(ids, g.TokenID)
				}
				if !slices.Equal(ids, c.want) {
					t.Errorf("reversed %v: got %v, want %v", reverse, ids, c.want)
				}
			}
		})
	}
}

// The agent may still use the replaced token: the last use is that of every live one of the name.
func TestExpiringTokensLastUse(t *testing.T) {
	old := svcToken("old", 60*tokenDay, tokenDay, usedAgo(time.Hour))
	expired := svcToken("expired", 90*tokenDay, -tokenDay, usedAgo(time.Minute))
	gone := svcToken("revoked", tokenDay, tokenDay, usedAgo(time.Second), revoked)
	for _, c := range []struct {
		name  string
		newer ServiceToken
		want  time.Duration
	}{
		{"the newer one was never used", svcToken("new", tokenDay, 10*tokenDay), time.Hour},
		{"the newer one was used before", svcToken("new", tokenDay, 10*tokenDay, usedAgo(2*time.Hour)), time.Hour},
		{"the newer one was used after", svcToken("new", tokenDay, 10*tokenDay, usedAgo(time.Minute)), time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, in := range [][]ServiceToken{{old, expired, gone, c.newer}, {c.newer, gone, expired, old}} {
				got := ExpiringTokens(in, expiringNow)
				if len(got) != 1 || got[0].TokenID != "new" || got[0].LastUsedAt == nil || !got[0].LastUsedAt.Equal(expiringNow.Add(-c.want)) {
					t.Errorf("got %+v", got)
				}
			}
		})
	}
	if got := ExpiringTokens([]ServiceToken{svcToken("t", tokenDay, tokenDay)}, expiringNow); len(got) != 1 || got[0].LastUsedAt != nil {
		t.Errorf("never used: %+v", got)
	}
}
