//go:build compat

package compat_test

// GET /api/users/expiring-tokens: administrators read which tokens of service accounts expire soon
// or have just expired.
// Decided (both branches asserted): expiring-service-tokens; the reference has no such route.

import (
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/compat/harness"
)

type expiringToken struct {
	TokenID, UserID, UserName, Name, ExpiresAt string
	LastUsedAt                                 *string
}

func TestIdentityExpiringServiceTokens(t *testing.T) {
	const path = "/api/users/expiring-tokens"
	s := harness.Shared(t)
	admin := s.Admin(t)
	if !s.Fixed(harness.DevExpiringServiceTokens) {
		if r := admin.Do(t, "GET", path, nil); r.Status != 404 {
			t.Fatalf("reference: GET %s: %d %.200s", path, r.Status, r.Body)
		}
		return
	}

	type token struct{ ID, Token string }
	account := func(name string) string {
		t.Helper()
		r := admin.Do(t, "POST", "/api/users/service-accounts", map[string]any{"name": name, "groups": []string{}})
		if r.Status != 201 {
			t.Fatalf("create %s: %d %.300s", name, r.Status, r.Body)
		}
		var created struct{ ID string }
		r.JSON(t, "UserSummary", &created)
		return created.ID
	}
	issue := func(what, path string, body map[string]any) token {
		t.Helper()
		r := admin.Do(t, "POST", path, body)
		if r.Status != 201 {
			t.Fatalf("%s: %d %.300s", what, r.Status, r.Body)
		}
		var created token
		r.JSON(t, "CreateTokenResponse", &created)
		return created
	}
	create := func(user, name string, days int) token {
		t.Helper()
		return issue("create "+name, "/api/users/"+user+"/tokens", map[string]any{"name": name, "days": days})
	}
	// expired moves the expiry of a token into the past, and its last use before that.
	expired := func(id string, ago time.Duration, used bool) {
		t.Helper()
		at := time.Now().Add(-ago)
		execSQL(t, s, `update identity.tokens set expires_at = $2, last_used_at = case when $3 then $2::timestamptz - interval '1 hour' end where id = $1::uuid`, id, at, used)
	}
	const day = 24 * time.Hour

	name := harness.Unique("Expiring Bot")
	bot, other, off := account(name), account(harness.Unique("Other Bot")), account(harness.Unique("Disabled Bot"))
	// list is what the route says of the accounts of this scenario: the stack is shared.
	list := func() []expiringToken {
		t.Helper()
		r := admin.Do(t, "GET", path, nil)
		if r.Status != 200 {
			t.Fatalf("GET %s: %d %.300s", path, r.Status, r.Body)
		}
		var all []expiringToken
		r.JSON(t, "ExpiringServiceTokens", &all)
		return slices.DeleteFunc(all, func(e expiringToken) bool { return !slices.Contains([]string{bot, other, off}, e.UserID) })
	}
	want := func(what string, ids ...string) []expiringToken {
		t.Helper()
		got := list()
		gotIDs := []string{}
		for _, e := range got {
			gotIDs = append(gotIDs, e.TokenID)
		}
		if !slices.Equal(gotIDs, ids) {
			t.Fatalf("%s: got %+v, want %v", what, got, ids)
		}
		return got
	}

	soon := create(bot, "soon", 13)
	create(bot, "later", 15)
	create(other, "soon", 60) // another account's: no replacement
	gone := create(bot, "gone", 60)
	expired(gone.ID, 3*day, true)
	unused := create(bot, "unused", 60)
	expired(unused.ID, 3*day, false)
	longAgo := create(bot, "long ago", 60)
	expired(longAgo.ID, 15*day, true)
	create(off, "soon", 3)
	if r := admin.Do(t, "POST", "/api/users/"+off+"/disabled", map[string]any{"disabled": true}); r.Status != 204 {
		t.Fatalf("disable: %d %.300s", r.Status, r.Body)
	}

	t.Run("expiring within 14 days, or expired within 14 days after use", func(t *testing.T) {
		got := want("the list", gone.ID, soon.ID)
		if got[0].UserName != name || got[0].Name != "gone" || got[0].UserID != bot || got[0].LastUsedAt == nil || got[1].LastUsedAt != nil {
			t.Errorf("%+v", got)
		}
	})

	t.Run("a rotated token needs nobody, a revoked replacement does not count", func(t *testing.T) {
		next := issue("rotate", "/api/tokens/"+soon.ID+"/rotate", map[string]any{"days": 60})
		want("after the rotation", gone.ID)
		if r := admin.Do(t, "DELETE", "/api/tokens/"+next.ID, nil); r.Status != 204 {
			t.Fatalf("revoke: %d %.300s", r.Status, r.Body)
		}
		want("the new one revoked", gone.ID, soon.ID)
		create(bot, "gone", 60)
		want("a live one in place of the expired", soon.ID)
	})

	t.Run("nobody else reads it", func(t *testing.T) {
		if r := s.Member(t, harness.Unique("expiring-member")).Do(t, "GET", path, nil); r.Status != 403 || errorCode(t, r) != "forbidden|admin only" {
			t.Errorf("a member: %d %.200s", r.Status, r.Body)
		}
		if r := s.Anonymous().Do(t, "GET", path, nil); r.Status != 401 {
			t.Errorf("anonymous: %d %.200s", r.Status, r.Body)
		}
		if r := s.Anonymous().Do(t, "GET", path, nil, "Authorization: Bearer "+soon.Token); r.Status != 401 {
			t.Errorf("a token: %d %.200s", r.Status, r.Body)
		}
	})
}
