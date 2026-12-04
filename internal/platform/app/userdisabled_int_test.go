//go:build integration

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

// Disabling a person through the admin API writes identity.user_disabled in the disabling
// transaction; the outbox worker delivers it to connections, which deletes the person's OAuth and
// PAT connections, revokes the OAuth grant at the provider and audits each removal. Another
// person's connection to the same server stays.
func TestDisablingAPersonDeletesTheirConnections(t *testing.T) {
	url := pgtest.StartURL(t)
	rs := startReal(t, url, newKey(t), catalogConfig)
	e := &conEnv{t: t, rs: rs, url: url}
	root := e.admin("root")
	prov, up := e.provider("dis"), newMCPFake(t, "alpha")
	e.oauthServer(root, "dis", prov, up)
	patAuth := map[string]any{"kind": "pat_user", "header": "Authorization", "template": "Token {secret}"}
	if status, _, raw := root.do("POST", "/api/servers", serverBody("dispat", newMCPFake(t, "alpha").url(), patAuth)); status != 201 {
		t.Fatalf("create the PAT server: %d %s", status, raw)
	}

	bob, carol := e.member("bob"), e.member("carol")
	e.connect(bob, "dis", prov)
	var bobRefresh string
	prov.set(func(p *oauthProvider) {
		for _, s := range p.issued {
			if strings.HasPrefix(s, "RT-MARKER-") {
				bobRefresh = s
			}
		}
	})
	const pat = "PAT-MARKER-DIS"
	if status, _, raw := bob.do("PUT", "/api/connections/dispat/pat", map[string]any{"token": pat}); status != 204 {
		t.Fatalf("save PAT: %d %s", status, raw)
	}
	e.connect(carol, "dis", prov)
	bobID := queryText(t, url, `select id::text from identity.users where oidc_sub = 'bob'`)
	rootID := queryText(t, url, `select id::text from identity.users where oidc_sub = 'root'`)
	if n := queryInt(t, url, `select count(*)::int from connections.connections where user_id = $1`, bobID); n != 2 {
		t.Fatalf("bob has %d connections before", n)
	}

	if status, _, raw := root.do("POST", "/api/users/"+bobID+"/disabled", map[string]any{"disabled": true}); status != 204 {
		t.Fatalf("disable: %d %s", status, raw)
	}
	deadline := time.Now().Add(30 * time.Second)
	for queryInt(t, url, `select count(*)::int from connections.connections where user_id = $1`, bobID) != 0 ||
		len(prov.tokensSeen("/revoke")) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("after 30 s: bob's rows %d, revocations %v", queryInt(t, url, `select count(*)::int from connections.connections where user_id = $1`, bobID), prov.tokensSeen("/revoke"))
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := prov.tokensSeen("/revoke"); len(got) != 1 || got[0] != bobRefresh || !strings.HasPrefix(got[0], "RT-MARKER-") {
		t.Fatalf("revoked %v, want bob's refresh token %s", got, bobRefresh)
	}
	if n := queryInt(t, url, `select count(*)::int from connections.connections where server = 'dis'`); n != 1 {
		t.Fatalf("carol's connection: %d rows on dis", n)
	}
	if n := queryInt(t, url, `select count(*)::int from platform.audit_log where action = 'connection.disconnect'
	    and actor_id = $1::uuid and meta->>'via' = 'user_disabled' and meta->>'userId' = $2 and target in ('dis', 'dispat')`, rootID, bobID); n != 2 {
		t.Fatalf("connection.disconnect records: %d", n)
	}
	if n := queryInt(t, url, `select count(*)::int from platform.outbox where type = 'identity.user_disabled' and processed_at is not null`); n != 1 {
		t.Fatalf("processed identity.user_disabled events: %d", n)
	}
}
