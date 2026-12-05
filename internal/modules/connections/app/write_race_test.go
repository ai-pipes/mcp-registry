package app_test

import (
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/domain"
)

// disableAndHandleBeforeTheWrite makes the disable commit, and its event be handled (finding
// nothing to delete), after the connect's check and before its write: the store runs it once the
// write's lock is taken, before the row is read.
func (h *harness) disableAndHandleBeforeTheWrite() {
	// The handler stands for another process: its calls while this write's lock is held are not
	// this connect's (the context tag still applies).
	h.v.setStrict(false)
	var once sync.Once
	h.store.beforeRead = func(string, string) {
		once.Do(func() {
			h.people.disable("alice")
			if err := app.OnUserDisabled(ctx, h.d, disabledPayload("alice", at(1000))); err != nil {
				h.t.Error(err)
			}
		})
	}
}

// removedByCheck is the audit trail of a connect whose check after the write removed its row: the
// connect's own record (written with the row) and the removal's (written with the delete).
func removedByCheck(action, server string) string {
	return "alice|" + action + "|" + server + "|null\n" +
		"|connection.disconnect|" + server + `|{"userId":"alice","via":"connect_check"}` + "\n"
}

// The check after the write sees the disable: the row it wrote is removed, the grant revoked, the
// answer unauthenticated; the trail shows the connect and its removal.
func TestAConnectWrittenAfterTheEventWasHandledIsRemoved(t *testing.T) {
	t.Run("OAuth", func(t *testing.T) {
		h := newHarness(t)
		h.withRevokeURL()
		url, _ := app.StartConnect(ctx, h.d, app.StartConnectCommand{Principal: alice, Server: "gitea"})
		h.disableAndHandleBeforeTheWrite()
		_, err := app.CompleteConnect(ctx, h.d, app.CompleteConnectCommand{Principal: alice, State: kernel.NewSecret(stateOf(url)), Code: kernel.NewSecret("the-code")})
		if code(err) != "unauthenticated" || h.store.size() != 0 {
			t.Fatalf("err = %v, rows %d", err, h.store.size())
		}
		if got := h.oauth.revoked(); !reflect.DeepEqual(got, []string{"R1"}) || h.audit.text() != removedByCheck("connection.connect", "gitea") {
			t.Fatalf("revoked %v, audit %s", got, h.audit.text())
		}
	})
	t.Run("PAT", func(t *testing.T) {
		h := newHarness(t)
		h.disableAndHandleBeforeTheWrite()
		err := app.SavePAT(ctx, h.d, app.SavePATCommand{Principal: alice, Server: "yt", Token: kernel.NewSecret("perm:xyz")})
		if code(err) != "unauthenticated" || h.store.size() != 0 || h.audit.text() != removedByCheck("connection.pat_saved", "yt") {
			t.Fatalf("err = %v, rows %d, audit %s", err, h.store.size(), h.audit.text())
		}
	})
	t.Run("the check after the write fails: fail closed", func(t *testing.T) {
		h := newHarness(t)
		h.withRevokeURL()
		url, _ := app.StartConnect(ctx, h.d, app.StartConnectCommand{Principal: alice, Server: "gitea"})
		var once sync.Once
		h.store.afterOp = func() { once.Do(func() { h.people.err = errors.New("identity down") }) }
		_, err := app.CompleteConnect(ctx, h.d, app.CompleteConnectCommand{Principal: alice, State: kernel.NewSecret(stateOf(url)), Code: kernel.NewSecret("the-code")})
		if err == nil || code(err) == "unauthenticated" || h.store.size() != 0 {
			t.Fatalf("err = %v, rows %d", err, h.store.size())
		}
		if got := h.oauth.revoked(); !reflect.DeepEqual(got, []string{"R1"}) || h.audit.text() != removedByCheck("connection.connect", "gitea") {
			t.Fatalf("revoked %v, audit %s", got, h.audit.text())
		}
	})
}

// The same connection was renewed (new sealed tokens, its creation time kept) between the write
// and the check after it: it is still this connect's row, and it is removed.
func TestTheCheckAfterTheWriteRemovesItsRowAfterARenewal(t *testing.T) {
	h := newHarness(t)
	h.withRevokeURL()
	url, _ := app.StartConnect(ctx, h.d, app.StartConnectCommand{Principal: alice, Server: "gitea"})
	var once sync.Once
	h.store.afterOp = func() {
		once.Do(func() {
			snap, _ := h.store.snap("alice", "gitea")
			c := domain.Restore(snap)
			c.Refreshed(domain.SealedTokens{Access: mustSeal(t, h.box, "A2"), Refresh: mustSeal(t, h.box, "R2")}, at(10))
			h.store.putSnap(c.Snapshot())
			h.people.disable("alice")
		})
	}
	_, err := app.CompleteConnect(ctx, h.d, app.CompleteConnectCommand{Principal: alice, State: kernel.NewSecret(stateOf(url)), Code: kernel.NewSecret("the-code")})
	if code(err) != "unauthenticated" || h.store.size() != 0 {
		t.Fatalf("err = %v, rows %d", err, h.store.size())
	}
	// The grant is revoked with the tokens the renewal stored.
	if got := h.oauth.revoked(); !reflect.DeepEqual(got, []string{"R2"}) {
		t.Fatalf("revoked %v, want the renewed refresh token", got)
	}
}

// Another connect of the same person and server replaced the row (a reconnect: a new creation
// time) before the check after the write: that row is not this connect's to remove (its own check
// after its write judges it); this connect's grant is still revoked.
func TestTheCheckAfterTheWriteRemovesOnlyItsOwnRow(t *testing.T) {
	h := newHarness(t)
	h.withRevokeURL()
	url, _ := app.StartConnect(ctx, h.d, app.StartConnectCommand{Principal: alice, Server: "gitea"})
	var once sync.Once
	h.store.afterOp = func() {
		once.Do(func() {
			snap, _ := h.store.snap("alice", "gitea")
			snap.Access = mustSeal(t, h.box, "A-other")
			snap.CreatedAt = snap.CreatedAt.Add(time.Second)
			h.store.putSnap(snap)
			h.people.disable("alice")
		})
	}
	_, err := app.CompleteConnect(ctx, h.d, app.CompleteConnectCommand{Principal: alice, State: kernel.NewSecret(stateOf(url)), Code: kernel.NewSecret("the-code")})
	if code(err) != "unauthenticated" {
		t.Fatalf("err = %v", err)
	}
	if _, ok := h.store.snap("alice", "gitea"); !ok {
		t.Fatal("the other connect's row was removed")
	}
	if got := h.oauth.revoked(); !reflect.DeepEqual(got, []string{"R1"}) {
		t.Fatalf("revoked %v, want this connect's grant", got)
	}
}

// The person check before the write fails: the grant just issued is revoked, nothing stored.
func TestAFailedPersonCheckRevokesTheIssuedGrant(t *testing.T) {
	h := newHarness(t)
	h.withRevokeURL()
	url, _ := app.StartConnect(ctx, h.d, app.StartConnectCommand{Principal: alice, Server: "gitea"})
	h.people.err = errors.New("identity down")
	_, err := app.CompleteConnect(ctx, h.d, app.CompleteConnectCommand{Principal: alice, State: kernel.NewSecret(stateOf(url)), Code: kernel.NewSecret("the-code")})
	if err == nil || h.store.size() != 0 {
		t.Fatalf("err = %v, rows %d", err, h.store.size())
	}
	if got := h.oauth.revoked(); !reflect.DeepEqual(got, []string{"R1"}) {
		t.Fatalf("revoked %v", got)
	}
}

// The write itself fails (the lock, the upsert or the commit) after the provider issued the
// grant: nothing is stored, so the grant is revoked as a refused write's would be.
func TestAFailedWriteRevokesTheIssuedGrant(t *testing.T) {
	h := newHarness(t)
	h.withRevokeURL()
	url, _ := app.StartConnect(ctx, h.d, app.StartConnectCommand{Principal: alice, Server: "gitea"})
	h.store.failLock = errors.New("commit failed")
	_, err := app.CompleteConnect(ctx, h.d, app.CompleteConnectCommand{Principal: alice, State: kernel.NewSecret(stateOf(url)), Code: kernel.NewSecret("the-code")})
	if !errors.Is(err, h.store.failLock) || h.store.size() != 0 || len(h.audit.all()) != 0 {
		t.Fatalf("err = %v, rows %d, audit %s", err, h.store.size(), h.audit.text())
	}
	if got := h.oauth.revoked(); !reflect.DeepEqual(got, []string{"R1"}) {
		t.Fatalf("revoked %v, want the issued grant", got)
	}
}
