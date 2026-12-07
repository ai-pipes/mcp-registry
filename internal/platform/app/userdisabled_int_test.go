//go:build integration

package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	condomain "github.com/ai-pipes/mcp-registry/internal/modules/connections/domain"
	coninfra "github.com/ai-pipes/mcp-registry/internal/modules/connections/infra"
	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	iddomain "github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	idinfra "github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

// The time a disabling is dated with (the event's at) and the time a connection is dated with
// (connections.created_at) come from one clock, the database's, whatever the processes' clocks say:
// a connection stored before the disabling is at or before at, one stored after it is after at,
// even when the process that stores it runs years behind or ahead.
func TestDisablingAndConnectingAreDatedOnTheDatabaseClock(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	ctx := context.Background()
	ahead := kernel.FixedClock{T: time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)}
	ids := idinfra.NewPg(pool, ahead)
	email := "dana@example.com"
	upserted, err := ids.Users.UpsertFromLogin(ctx, idapp.UpsertLogin{
		Claims: iddomain.OIDCClaims{Sub: "dana", Name: "Dana", Email: &email}, Role: iddomain.RoleMember, At: ahead.T,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	dana := upserted.User
	store := coninfra.NewPg(pool).Connections
	connect := func(server string, processNow time.Time) {
		c := condomain.ConnectPAT(condomain.PATConnect{UserID: dana.ID, Server: server, Token: condomain.NewSealed([]byte("sealed")), IssuedFor: "fp", Now: processNow})
		if err := store.WithLock(ctx, dana.ID, server, func(context.Context, *condomain.Connection) (*condomain.Connection, []kernel.AuditEntry, error) {
			return c, nil, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	connect("before", ahead.T) // a process clock years ahead of the database's
	if found, err := ids.Users.DisableTx(ctx, dana.ID, "admin", ahead.T, nil); err != nil || !found {
		t.Fatalf("DisableTx = %v, %v", found, err)
	}
	connect("after", time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)) // a process clock years behind
	var payload map[string]any
	if err := pool.QueryRow(ctx, `select payload from platform.outbox where type = 'identity.user_disabled'`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339Nano, payload["at"].(string))
	if err != nil {
		t.Fatal(err)
	}
	before, _ := store.Get(ctx, dana.ID, "before")
	after, _ := store.Get(ctx, dana.ID, "after")
	if !before.CreatedUpTo(at) || after.CreatedUpTo(at) {
		t.Fatalf("created %v / %v, disabled at %v: not on one clock", before.CreatedAt(), after.CreatedAt(), at)
	}
	// And so the handler of a person enabled again removes only the earlier one.
	removed, err := store.DeleteCreatedUpTo(ctx, dana.ID, at, nil)
	if err != nil || len(removed) != 1 || removed[0].Server() != "before" {
		t.Fatalf("removed %v, %v", removed, err)
	}
}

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

// The directory deactivating a linked person (SCIM) is the same disable with nobody of the gateway
// as its actor: identity.user_disabled carries no by, connections accepts it, deletes the person's
// connection and audits its removal without an actor.
func TestDirectoryDeactivationDeletesTheirConnections(t *testing.T) {
	ctx := context.Background()
	url := pgtest.StartURL(t)
	rs := startReal(t, url, newKey(t), catalogConfig)
	e := &conEnv{t: t, rs: rs, url: url}
	root := e.admin("root")
	patAuth := map[string]any{"kind": "pat_user", "header": "Authorization", "template": "Token {secret}"}
	if status, _, raw := root.do("POST", "/api/servers", serverBody("dirpat", newMCPFake(t, "alpha").url(), patAuth)); status != 201 {
		t.Fatalf("create the PAT server: %d %s", status, raw)
	}
	bob := e.member("bob")
	const pat = "PAT-MARKER-DIR"
	if status, _, raw := bob.do("PUT", "/api/connections/dirpat/pat", map[string]any{"token": pat}); status != 204 {
		t.Fatalf("save PAT: %d %s", status, raw)
	}
	bobID := queryText(t, url, `select id::text from identity.users where oidc_sub = 'bob'`)
	if _, err := idapp.ProvisionDirectoryPerson(ctx, rs.deps, idapp.DirectoryPerson{Sub: "bob", Name: "Bob", Active: true}); err != nil {
		t.Fatal(err)
	}
	if err := idapp.SetDirectoryActive(ctx, rs.deps, bobID, false); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for queryInt(t, url, `select count(*)::int from connections.connections where user_id = $1`, bobID) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("after 30 s bob still has connections")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if n := queryInt(t, url, `select count(*)::int from platform.outbox where type = 'identity.user_disabled' and processed_at is not null
	    and not payload ? 'by' and payload->>'userId' = $1`, bobID); n != 1 {
		t.Fatalf("processed events without by: %d", n)
	}
	if n := queryInt(t, url, `select count(*)::int from platform.audit_log where action = 'connection.disconnect'
	    and actor_id is null and meta->>'via' = 'user_disabled' and meta->>'userId' = $1 and target = 'dirpat'`, bobID); n != 1 {
		t.Fatalf("connection.disconnect records: %d", n)
	}
}
