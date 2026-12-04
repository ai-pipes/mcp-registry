//go:build compat

package compat_test

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// TestConnectionsForAServiceAccount: an admin connects an oauth_user and a pat_user server for a
// service account (decided service-accounts, 2.2.0): the OAuth round trip runs in the admin's
// browser (the fake provider, the same site as flow 08), the connection is the account's, and the
// account's API token reaches the upstream with the account's own credential. The reference has
// no such routes: 404 under the admin guard.
func TestConnectionsForAServiceAccount(t *testing.T) {
	s := harness.Shared(t)
	admin := s.Admin(t)
	adminID := whoami(t, admin).UserID

	if !s.Fixed(harness.DevServiceAccounts) {
		for _, c := range []struct{ method, path string }{
			{"GET", "/api/users/" + adminID + "/connections"},
			{"POST", "/api/users/" + adminID + "/connections/x/start"},
			{"PUT", "/api/users/" + adminID + "/connections/x/pat"},
			{"DELETE", "/api/users/" + adminID + "/connections/x"},
		} {
			r := admin.Do(t, c.method, c.path, map[string]string{"token": "x"})
			if r.Status != 404 || !strings.HasPrefix(errorCode(t, r), "not_found|") {
				t.Fatalf("reference %s %s: %d %s", c.method, c.path, r.Status, r.Body)
			}
		}
		return
	}

	connLeakCheck(t, s, admin)
	env := connNewOAuth(t, s, admin, connOpts{})
	patEnv := connNewPAT(t, s, admin)

	r := admin.Do(t, "POST", "/api/users/service-accounts", map[string]any{"name": harness.Unique("Conn Bot"), "groups": []string{}})
	if r.Status != 201 {
		t.Fatalf("create the service account: %d %s", r.Status, r.Body)
	}
	var acct struct {
		ID string `json:"id"`
	}
	r.JSON(t, "UserSummary", &acct)
	r = admin.Do(t, "POST", "/api/users/"+acct.ID+"/tokens", map[string]any{"name": "ci"})
	if r.Status != 201 {
		t.Fatalf("its token: %d %s", r.Status, harness.Redact(string(r.Body)))
	}
	var tok struct {
		Token string `json:"token"`
	}
	r.JSON(t, "CreateTokenResponse", &tok)
	connNote(tok.Token)
	bot := connPerson{id: acct.ID, lazy: &lazyMCP{s: s, token: tok.Token, owner: t}}
	base := "/api/users/" + acct.ID + "/connections"

	list := func(t *testing.T) map[string]string {
		t.Helper()
		r := admin.Do(t, "GET", base, nil)
		if r.Status != 200 {
			t.Fatalf("GET %s: %d %s", base, r.Status, r.Body)
		}
		var rows []struct {
			Server, Status string
		}
		r.JSON(t, "ConnectionSummary[]", &rows)
		out := map[string]string{}
		for _, row := range rows {
			out[row.Server] = row.Status
		}
		return out
	}

	t.Run("before: missing, and the account's call needs a connection", func(t *testing.T) {
		if got := list(t); got[env.slug] != "missing" || got[patEnv.slug] != "missing" {
			t.Fatalf("list: %v", got)
		}
		connExpectText(t, "call", bot.call(t, env), connTextNotConnected(s, env.slug))
	})

	t.Run("the admin connects OAuth for the account; the account's token reaches the upstream", func(t *testing.T) {
		before := len(env.provider.Issued())
		r := admin.Do(t, "POST", base+"/"+env.slug+"/start", nil)
		if r.Status != 200 {
			t.Fatalf("start: %d %s", r.Status, r.Body)
		}
		var b struct {
			URL string `json:"url"`
		}
		r.JSON(t, "StartConnectResponse", &b)
		u, err := url.Parse(b.URL)
		if err != nil {
			t.Fatal(err)
		}
		var owner, startedBy string
		if err := s.DB.QueryRow(t.Context(), `select user_id::text, started_by::text from connections.pending where server = $1`, env.slug).Scan(&owner, &startedBy); err != nil {
			t.Fatal(err)
		}
		if owner != acct.ID || startedBy != adminID {
			t.Fatalf("pending: user %s started by %s", owner, startedBy)
		}
		back := connAuthorize(t, s, u)
		// Another admin's session gets nothing and leaves the attempt for the starter.
		other := s.Admin(t)
		if loc := connCallback(t, other, back); loc != "/connections?error=invalid_state" {
			t.Fatalf("another admin's callback: %q", loc)
		}
		if loc := connCallback(t, admin, back); loc != "/admin/service-accounts/"+acct.ID+"?connected="+url.QueryEscape(env.slug) {
			t.Fatalf("callback Location %q", loc)
		}
		issued := env.provider.Issued()
		if len(issued) != before+1 {
			t.Fatalf("issued %d token sets, want %d", len(issued), before+1)
		}
		got := issued[len(issued)-1]
		connNote(got.AccessToken)
		if got.RefreshToken != "" {
			connNote(got.RefreshToken)
		}
		if _, ok := connGetRow(t, s, acct.ID, env.slug); !ok {
			t.Fatal("the account has no connection")
		}
		if e := cliAudit(t, s, "connection.connect", env.slug); len(e) == 0 || e[len(e)-1].ActorID == nil || *e[len(e)-1].ActorID != adminID {
			t.Fatalf("audit: %+v", e)
		} else {
			cliMetaIs(t, e[len(e)-1], fmt.Sprintf(`{"userId":%q}`, acct.ID))
		}
		if st := list(t)[env.slug]; st != "ready" {
			t.Fatalf("status %q", st)
		}
		env.up.Reset()
		connExpectOK(t, "the account's call", bot.call(t, env))
		connEqual(t, "upstream Authorization", connAuths(env.up, "Authorization"), connBearer(got.AccessToken))
	})

	t.Run("a PAT for the account, then its removal", func(t *testing.T) {
		pat := harness.Unique("bot-pat")
		connNote(pat)
		if r := admin.Do(t, "PUT", base+"/"+patEnv.slug+"/pat", map[string]string{"token": pat}); r.Status != 204 {
			t.Fatalf("PUT pat: %d %s", r.Status, r.Body)
		}
		if st := list(t)[patEnv.slug]; st != "ready" {
			t.Fatalf("status %q", st)
		}
		patEnv.up.Reset()
		connExpectOK(t, "the account's call", bot.callRef(t, patEnv.ref))
		connEqual(t, "upstream X-Token", connAuths(patEnv.up, "X-Token"), []string{"pat " + pat})
		if r := admin.Do(t, "DELETE", base+"/"+patEnv.slug, nil); r.Status != 204 {
			t.Fatalf("DELETE: %d %s", r.Status, r.Body)
		}
		if st := list(t)[patEnv.slug]; st != "missing" {
			t.Fatalf("status after removal %q", st)
		}
	})

	t.Run("a member is 403 and a person's id is 404", func(t *testing.T) {
		member := s.Member(t, harness.Unique("conn-svc-member"))
		if r := member.Do(t, "GET", base, nil); r.Status != 403 || errorCode(t, r) != "forbidden|admin only" {
			t.Fatalf("member: %d %s", r.Status, r.Body)
		}
		if r := admin.Do(t, "GET", "/api/users/"+adminID+"/connections", nil); r.Status != 404 || errorCode(t, r) != "not_found|service account not found" {
			t.Fatalf("a person's id: %d %s", r.Status, r.Body)
		}
	})
}
