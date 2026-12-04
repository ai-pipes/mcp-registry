package app_test

import (
	"errors"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/domain"
)

// startFor is an admin starting a connect of the service account id to server.
func startFor(t *testing.T, h *harness, admin, account string, server string) (string, error) {
	t.Helper()
	p, err := app.ServiceAccountFor(ctx, h.d, adminWho(admin), account)
	if err != nil {
		return "", err
	}
	return app.StartConnect(ctx, h.d, app.StartConnectCommand{Principal: p, Server: server, Actor: admin})
}

func completeBy(h *harness, caller string, admin bool, state string) (app.ConnectResult, error) {
	p := who(caller)
	if admin {
		p = adminWho(caller)
	}
	return app.CompleteConnect(ctx, h.d, app.CompleteConnectCommand{Principal: p, State: kernel.NewSecret(state), Code: kernel.NewSecret("the-code")})
}

func TestAdminStartsAConnectForAServiceAccount(t *testing.T) {
	t.Run("the attempt belongs to the account and names the admin as its starter", func(t *testing.T) {
		h := newHarness(t)
		if _, err := startFor(t, h, "root", "svc", "gitea"); err != nil {
			t.Fatal(err)
		}
		pc := h.pending.only()
		if pc.UserID() != "svc" || pc.StartedBy() != "root" || !pc.OnBehalf() || pc.Server() != "gitea" {
			t.Fatalf("pending: user %q, started by %q, server %q", pc.UserID(), pc.StartedBy(), pc.Server())
		}
		if len(h.audit.all()) != 0 {
			t.Fatal("a start is not audited")
		}
	})

	t.Run("the server is judged by the account's groups, not the admin's", func(t *testing.T) {
		h := newHarness(t)
		// "secret" is open to the group ops only: the admin may use it, the account (bots) may not.
		if _, err := app.StartConnect(ctx, h.d, app.StartConnectCommand{Principal: root, Server: "secret"}); err != nil {
			t.Fatalf("the admin's own connect: %v", err)
		}
		h.pending.m = map[string]domain.PendingConnect{}
		_, err := startFor(t, h, "root", "svc", "secret")
		if code(err) != "not_found" || err.Error() != `server "secret" not found` {
			t.Fatalf("closed to the account: %v", err)
		}
		if h.pending.size() != 0 {
			t.Fatal("an attempt was stored")
		}
	})

	t.Run("a member is forbidden and the account is not looked up", func(t *testing.T) {
		h := newHarness(t)
		_, err := app.ServiceAccountFor(ctx, h.d, alice, "svc")
		if code(err) != "forbidden" || err.Error() != "admin only" {
			t.Fatalf("member: %v", err)
		}
		if h.accts.calls != 0 {
			t.Fatal("the account was looked up for a member")
		}
	})

	t.Run("an id that is no enabled service account is not_found", func(t *testing.T) {
		h := newHarness(t)
		if _, err := app.ServiceAccountFor(ctx, h.d, root, "alice"); code(err) != "not_found" || err.Error() != "service account not found" {
			t.Fatalf("a person's id: %v", err)
		}
		h.accts.disable("svc")
		if _, err := app.ServiceAccountFor(ctx, h.d, root, "svc"); code(err) != "not_found" {
			t.Fatalf("a disabled account: %v", err)
		}
		boom := errors.New("identity down")
		h.accts.err = boom
		if _, err := app.ServiceAccountFor(ctx, h.d, root, "svc"); !errors.Is(err, boom) {
			t.Fatalf("a failed lookup: %v", err)
		}
	})

	t.Run("the list is the account's servers and connections", func(t *testing.T) {
		h := newHarness(t)
		p, err := app.ServiceAccountFor(ctx, h.d, root, "svc")
		if err != nil {
			t.Fatal(err)
		}
		h.seedOAuth(nil, "R0", "svc")
		list, err := app.ListConnections(ctx, h.d, app.ListQuery{Principal: p})
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 2 || list[0].Server != "gitea" || list[0].Status != app.SummaryReady || list[1].Server != "yt" || list[1].Status != app.SummaryMissing {
			t.Fatalf("list: %+v", list)
		}
	})
}

func TestOnlyTheStartingAdminCompletes(t *testing.T) {
	t.Run("another admin is invalid_state and the attempt is kept for the starter", func(t *testing.T) {
		h := newHarness(t)
		u, err := startFor(t, h, "root", "svc", "gitea")
		if err != nil {
			t.Fatal(err)
		}
		state := stateOf(u)
		for _, caller := range []struct {
			id    string
			admin bool
		}{{"root2", true}, {"svc", false}, {"alice", false}} {
			if _, err := completeBy(h, caller.id, caller.admin, state); code(err) != "invalid_state" {
				t.Fatalf("%s: %v", caller.id, err)
			}
			if _, ok := h.pending.get(state); !ok {
				t.Fatalf("%s consumed the admin's attempt", caller.id)
			}
		}
		if len(h.oauth.exchanged()) != 0 || h.store.size() != 0 {
			t.Fatal("exchanged or stored")
		}
		res, err := completeBy(h, "root", true, state)
		if err != nil || res.Server != "gitea" || res.Account != "svc" {
			t.Fatalf("the starting admin: %+v %v", res, err)
		}
		row, ok := h.store.snap("svc", "gitea")
		if !ok || row.Status != domain.StatusReady || row.IssuedFor != h.fingerprintOf(h.gitea()) {
			t.Fatalf("the account's connection: %v %v", row, ok)
		}
		if _, ok := h.store.snap("root", "gitea"); ok {
			t.Fatal("the admin got the connection")
		}
		recs := h.audit.all()
		if len(recs) != 1 || recs[0].Action != "connection.connect" || *recs[0].ActorID != "root" || *recs[0].Target != "gitea" || len(recs[0].Meta) != 1 || recs[0].Meta["userId"] != "svc" {
			t.Fatalf("audit: %s", h.audit.text())
		}
	})

	t.Run("the server is judged again by the account's groups at completion", func(t *testing.T) {
		h := newHarness(t)
		u, err := startFor(t, h, "root", "svc", "gitea")
		if err != nil {
			t.Fatal(err)
		}
		h.dir.edit("gitea", func(s *fakeServer) { s.groups = []string{"ops"} })
		res, err := completeBy(h, "root", true, stateOf(u))
		if code(err) != "not_found" || res.Account != "svc" {
			t.Fatalf("%+v %v", res, err)
		}
		if len(h.oauth.exchanged()) != 0 || h.store.size() != 0 {
			t.Fatal("exchanged or stored")
		}
	})

	t.Run("a service account disabled meanwhile gets nothing", func(t *testing.T) {
		h := newHarness(t)
		u, err := startFor(t, h, "root", "svc", "gitea")
		if err != nil {
			t.Fatal(err)
		}
		h.accts.disable("svc")
		res, err := completeBy(h, "root", true, stateOf(u))
		if code(err) != "not_found" || res.Account != "svc" {
			t.Fatalf("%+v %v", res, err)
		}
		if len(h.oauth.exchanged()) != 0 || h.store.size() != 0 || len(h.audit.all()) != 0 {
			t.Fatal("exchanged, stored or audited")
		}
	})

	t.Run("the owner's checks around the write judge the account", func(t *testing.T) {
		h := newHarness(t)
		u, err := startFor(t, h, "root", "svc", "gitea")
		if err != nil {
			t.Fatal(err)
		}
		// Disabled between the account lookup and the write: the store's check finds it.
		h.people.disable("svc")
		if _, err := completeBy(h, "root", true, stateOf(u)); code(err) != "unauthenticated" {
			t.Fatalf("%v", err)
		}
		if h.store.size() != 0 || len(h.audit.all()) != 0 {
			t.Fatal("stored or audited")
		}
	})

	t.Run("an admin who is no longer an enabled admin cannot complete", func(t *testing.T) {
		h := newHarness(t)
		u, err := startFor(t, h, "root", "svc", "gitea")
		if err != nil {
			t.Fatal(err)
		}
		h.people.demote("root")
		res, err := completeBy(h, "root", true, stateOf(u))
		if code(err) != "invalid_state" || res.Account != "svc" {
			t.Fatalf("%+v %v", res, err)
		}
		if _, ok := h.pending.get(stateOf(u)); ok {
			t.Fatal("the attempt is consumed like any refusal of its starter")
		}
		if len(h.oauth.exchanged()) != 0 || h.store.size() != 0 {
			t.Fatal("exchanged or stored")
		}
	})

	t.Run("a failed admin check is an error", func(t *testing.T) {
		h := newHarness(t)
		u, err := startFor(t, h, "root", "svc", "gitea")
		if err != nil {
			t.Fatal(err)
		}
		boom := errors.New("identity down")
		h.people.err = boom
		if _, err := completeBy(h, "root", true, stateOf(u)); !errors.Is(err, boom) {
			t.Fatalf("%v", err)
		}
		if h.store.size() != 0 {
			t.Fatal("stored")
		}
	})

	t.Run("a failed account lookup at completion is an error", func(t *testing.T) {
		h := newHarness(t)
		u, err := startFor(t, h, "root", "svc", "gitea")
		if err != nil {
			t.Fatal(err)
		}
		boom := errors.New("identity down")
		h.accts.err = boom
		if _, err := completeBy(h, "root", true, stateOf(u)); !errors.Is(err, boom) {
			t.Fatalf("%v", err)
		}
	})

	t.Run("an expired attempt is refused and names the account", func(t *testing.T) {
		h := newHarness(t)
		u, err := startFor(t, h, "root", "svc", "gitea")
		if err != nil {
			t.Fatal(err)
		}
		h.clock.set(at(600_000))
		res, err := completeBy(h, "root", true, stateOf(u))
		if code(err) != "invalid_state" || res.Account != "svc" {
			t.Fatalf("%+v %v", res, err)
		}
	})
}

func TestServiceAccountPATByAdmin(t *testing.T) {
	h := newHarness(t)
	p, err := app.ServiceAccountFor(ctx, h.d, root, "svc")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.SavePAT(ctx, h.d, app.SavePATCommand{Principal: p, Server: "yt", Token: kernel.NewSecret(padded), Actor: "root"}); err != nil {
		t.Fatal(err)
	}
	row, ok := h.store.snap("svc", "yt")
	if !ok || row.Kind != domain.KindPAT {
		t.Fatalf("the account's PAT: %v %v", row, ok)
	}
	if _, ok := h.store.snap("root", "yt"); ok {
		t.Fatal("the admin got the PAT")
	}
	recs := h.audit.all()
	if len(recs) != 1 || recs[0].Action != "connection.pat_saved" || *recs[0].ActorID != "root" || *recs[0].Target != "yt" || recs[0].Meta["userId"] != "svc" {
		t.Fatalf("audit: %s", h.audit.text())
	}

	if err := app.Disconnect(ctx, h.d, app.DisconnectCommand{Principal: p, Server: "yt", Actor: "root"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.store.snap("svc", "yt"); ok {
		t.Fatal("not removed")
	}
	recs = h.audit.all()
	if len(recs) != 2 || recs[1].Action != "connection.disconnect" || *recs[1].ActorID != "root" || recs[1].Meta["userId"] != "svc" {
		t.Fatalf("audit: %s", h.audit.text())
	}

	t.Run("a PAT for a disabled account is refused around the write", func(t *testing.T) {
		h := newHarness(t)
		p, _ := app.ServiceAccountFor(ctx, h.d, root, "svc")
		h.people.disable("svc")
		err := app.SavePAT(ctx, h.d, app.SavePATCommand{Principal: p, Server: "yt", Token: kernel.NewSecret("tok"), Actor: "root"})
		if code(err) != "unauthenticated" || h.store.size() != 0 {
			t.Fatalf("%v", err)
		}
	})
}

func TestPersonConnectUnchanged(t *testing.T) {
	h := newHarness(t)
	u := startURL(t, h, "gitea")
	pc := h.pending.only()
	if pc.UserID() != "alice" || pc.StartedBy() != "alice" || pc.OnBehalf() {
		t.Fatalf("pending: user %q, started by %q", pc.UserID(), pc.StartedBy())
	}
	if !pc.CanComplete("alice", t0) || pc.CanComplete("root", t0) {
		t.Fatal("only the person completes their own attempt")
	}
	// An admin's session never completes a person's attempt, and leaves it for the person.
	if _, err := completeBy(h, "root", true, stateOf(u)); code(err) != "invalid_state" {
		t.Fatalf("admin: %v", err)
	}
	res, err := app.CompleteConnect(ctx, h.d, app.CompleteConnectCommand{Principal: alice, State: kernel.NewSecret(stateOf(u)), Code: kernel.NewSecret("c")})
	if err != nil || res.Server != "gitea" || res.Account != "" {
		t.Fatalf("%+v %v", res, err)
	}
	recs := h.audit.all()
	if len(recs) != 1 || *recs[0].ActorID != "alice" || len(recs[0].Meta) != 0 {
		t.Fatalf("audit: %s", h.audit.text())
	}
	if h.accts.calls != 0 {
		t.Fatal("a person's connect looked up a service account")
	}
	// The explicit actor equal to the owner is the same as none.
	if err := app.SavePAT(ctx, h.d, app.SavePATCommand{Principal: alice, Server: "yt", Token: kernel.NewSecret("tok"), Actor: "alice"}); err != nil {
		t.Fatal(err)
	}
	if recs := h.audit.all(); len(recs) != 2 || *recs[1].ActorID != "alice" || len(recs[1].Meta) != 0 {
		t.Fatalf("audit: %s", h.audit.text())
	}
}
