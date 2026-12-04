package app_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/app"
)

// A connect that started while the person was enabled and completes after they were disabled (the
// session guard let the callback in before the disable committed) stores nothing: the just-issued
// grant is revoked where Disconnect would revoke it, nothing is audited, and the answer is the
// session guard's.
func TestCompleteConnectAfterTheDisableStoresNothing(t *testing.T) {
	t.Run("with a revoke URL: the issued refresh token is revoked", func(t *testing.T) {
		h := newHarness(t)
		h.withRevokeURL()
		url, err := app.StartConnect(ctx, h.d, app.StartConnectCommand{Principal: alice, Server: "gitea"})
		if err != nil {
			t.Fatal(err)
		}
		h.people.disable("alice")
		_, err = app.CompleteConnect(ctx, h.d, app.CompleteConnectCommand{Principal: alice, State: kernel.NewSecret(stateOf(url)), Code: kernel.NewSecret("the-code")})
		if code(err) != "unauthenticated" {
			t.Fatalf("err = %v", err)
		}
		if h.store.size() != 0 || len(h.audit.all()) != 0 {
			t.Fatalf("rows %d, audit %s", h.store.size(), h.audit.text())
		}
		if got := h.oauth.revoked(); !reflect.DeepEqual(got, []string{"R1"}) {
			t.Fatalf("revoked %v, want the issued refresh token", got)
		}
		h.noLockViolations()
	})
	t.Run("without a revoke URL: nothing is sent", func(t *testing.T) {
		h := newHarness(t)
		url, _ := app.StartConnect(ctx, h.d, app.StartConnectCommand{Principal: alice, Server: "gitea"})
		h.people.disable("alice")
		_, err := app.CompleteConnect(ctx, h.d, app.CompleteConnectCommand{Principal: alice, State: kernel.NewSecret(stateOf(url)), Code: kernel.NewSecret("the-code")})
		if code(err) != "unauthenticated" || h.store.size() != 0 || len(h.oauth.revoked()) != 0 {
			t.Fatalf("err = %v, rows %d, revoked %v", err, h.store.size(), h.oauth.revoked())
		}
	})
	t.Run("the check fails: an error, nothing stored", func(t *testing.T) {
		h := newHarness(t)
		h.withRevokeURL()
		url, _ := app.StartConnect(ctx, h.d, app.StartConnectCommand{Principal: alice, Server: "gitea"})
		h.people.err = errors.New("identity down")
		_, err := app.CompleteConnect(ctx, h.d, app.CompleteConnectCommand{Principal: alice, State: kernel.NewSecret(stateOf(url)), Code: kernel.NewSecret("the-code")})
		if err == nil || h.store.size() != 0 || len(h.audit.all()) != 0 {
			t.Fatalf("err = %v, rows %d", err, h.store.size())
		}
	})
}

func TestSavePATAfterTheDisableStoresNothing(t *testing.T) {
	h := newHarness(t)
	h.people.disable("alice")
	err := app.SavePAT(ctx, h.d, app.SavePATCommand{Principal: alice, Server: "yt", Token: kernel.NewSecret("perm:xyz")})
	if code(err) != "unauthenticated" || h.store.size() != 0 || len(h.audit.all()) != 0 {
		t.Fatalf("err = %v, rows %d, audit %s", err, h.store.size(), h.audit.text())
	}
	h.people.err = errors.New("identity down")
	if err := app.SavePAT(ctx, h.d, app.SavePATCommand{Principal: alice, Server: "yt", Token: kernel.NewSecret("perm:xyz")}); err == nil || h.store.size() != 0 {
		t.Fatalf("err = %v, rows %d", err, h.store.size())
	}
}

// While the person is still disabled when the event is handled, every connection of theirs goes,
// one stored after the event's time included (a connect that slipped past the disable).
func TestOnUserDisabledDeletesEverythingWhileThePersonIsDisabled(t *testing.T) {
	h := newHarness(t)
	h.withRevokeURL()
	h.seedOAuth(tp(at(3_600_000)), "R1", "alice") // stored at t0
	h.seedPAT("alice", at(5000))                  // stored after the event
	h.seedOAuth(tp(at(3_600_000)), "R-bob", "bob")
	h.people.disable("alice")
	if err := app.OnUserDisabled(ctx, h.d, disabledPayload("alice", at(-1000))); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.store.snap("alice", "gitea"); ok {
		t.Fatal("alice's OAuth connection made after the event survived")
	}
	if _, ok := h.store.snap("alice", "yt"); ok {
		t.Fatal("alice's PAT connection made after the event survived")
	}
	if _, ok := h.store.snap("bob", "gitea"); !ok {
		t.Fatal("bob's connection was deleted")
	}
	if got := h.oauth.revoked(); !reflect.DeepEqual(got, []string{"R1"}) || len(h.disconnectAudits()) != 2 {
		t.Fatalf("revoked %v, audits %v", got, h.disconnectAudits())
	}
}

// A person enabled again before the event is handled keeps what they connected after it.
func TestOnUserDisabledKeepsAReenabledPersonsLaterConnection(t *testing.T) {
	h := newHarness(t)
	h.seedPAT("alice", at(5000))
	h.people.disable("alice")
	h.people.enable("alice")
	if err := app.OnUserDisabled(ctx, h.d, disabledPayload("alice", at(1000))); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.store.snap("alice", "yt"); !ok {
		t.Fatal("the reconnection after the re-enable was deleted")
	}
}

func TestOnUserDisabledReturnsAFailedPersonCheck(t *testing.T) {
	h := newHarness(t)
	h.seedPAT("alice", t0)
	h.people.err = errors.New("identity down")
	if err := app.OnUserDisabled(ctx, h.d, disabledPayload("alice", at(1000))); err == nil {
		t.Fatal("no error")
	}
	if h.store.size() != 1 {
		t.Fatal("deleted without knowing whether the person is disabled")
	}
}
