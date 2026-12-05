package app_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/connections/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

const disablingAdmin = "admin-1"

func disabledPayload(userID string, at time.Time) map[string]any {
	return map[string]any{"userId": userID, "by": disablingAdmin, "at": at.UTC().Format(time.RFC3339Nano)}
}

// seedPAT stores a PAT connection for user/yt made at the time at.
func (h *harness) seedPAT(user string, at time.Time) {
	h.t.Helper()
	snap := domain.ConnectPAT(domain.PATConnect{
		UserID: user, Server: "yt", Token: mustSeal(h.t, h.box, "P1"), IssuedFor: h.fingerprintOf(h.dir.find("yt")), Now: at,
	}).Snapshot()
	snap.CreatedAt = at
	h.store.putSnap(snap)
}

func (h *harness) disconnectAudits() []map[string]any {
	var out []map[string]any
	for _, e := range h.audit.all() {
		if e.Action != "connection.disconnect" {
			continue
		}
		out = append(out, map[string]any{"actor": *e.ActorID, "target": *e.Target, "meta": e.Meta})
	}
	return out
}

func TestOnUserDisabledDeletesAndRevokes(t *testing.T) {
	h := newHarness(t)
	h.withRevokeURL()
	h.seedOAuth(tp(at(3_600_000)), "R1", "alice")
	h.seedPAT("alice", t0)
	h.seedOAuth(tp(at(3_600_000)), "R-bob", "bob")

	handler := app.EventHandlers(h.d)[identity.EventUserDisabled]
	if handler == nil {
		t.Fatal("no handler for identity.user_disabled")
	}
	if err := handler(ctx, disabledPayload("alice", at(1000))); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.store.snap("alice", "gitea"); ok {
		t.Fatal("alice's OAuth connection survived")
	}
	if _, ok := h.store.snap("alice", "yt"); ok {
		t.Fatal("alice's PAT connection survived")
	}
	if _, ok := h.store.snap("bob", "gitea"); !ok {
		t.Fatal("bob's connection was deleted")
	}
	if got := h.oauth.revoked(); !reflect.DeepEqual(got, []string{"R1"}) {
		t.Fatalf("revoked %v, want the refresh token R1", got)
	}
	meta := map[string]any{"via": "user_disabled", "userId": "alice"}
	want := []map[string]any{
		{"actor": disablingAdmin, "target": "gitea", "meta": meta},
		{"actor": disablingAdmin, "target": "yt", "meta": meta},
	}
	if got := h.disconnectAudits(); !reflect.DeepEqual(got, want) {
		t.Fatalf("audit %v, want %v", got, want)
	}
}

func TestOnUserDisabledKeepsAConnectionMadeAfterTheEvent(t *testing.T) {
	h := newHarness(t)
	h.withRevokeURL()
	h.seedOAuth(tp(at(3_600_000)), "R1", "alice") // made at t0
	h.seedPAT("alice", at(-1000))                 // made a second before the event

	// The event says alice was disabled one second before her OAuth connection was made (she was
	// enabled again and reconnected before the event was delivered).
	if err := app.OnUserDisabled(ctx, h.d, disabledPayload("alice", at(-1000))); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.store.snap("alice", "gitea"); !ok {
		t.Fatal("a connection made after the event was deleted")
	}
	if _, ok := h.store.snap("alice", "yt"); ok {
		t.Fatal("a connection made at the event's time survived")
	}
	if len(h.oauth.revoked()) != 0 || len(h.disconnectAudits()) != 1 {
		t.Fatalf("revoked %v, audits %v", h.oauth.revoked(), h.disconnectAudits())
	}
}

func TestOnUserDisabledTwiceIsANoOp(t *testing.T) {
	h := newHarness(t)
	h.withRevokeURL()
	h.seedOAuth(tp(at(3_600_000)), "R1", "alice")
	p := disabledPayload("alice", at(1000))
	for range 2 {
		if err := app.OnUserDisabled(ctx, h.d, p); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.oauth.revoked()) != 1 || len(h.disconnectAudits()) != 1 {
		t.Fatalf("second delivery did something: revoked %v, audits %v", h.oauth.revoked(), h.disconnectAudits())
	}
	// A person with nothing stored: nothing at all.
	if err := app.OnUserDisabled(ctx, h.d, disabledPayload("nobody", at(1000))); err != nil {
		t.Fatal(err)
	}
	if len(h.audit.all()) != 1 {
		t.Fatalf("audits %v", h.audit.all())
	}
}

func TestOnUserDisabledIgnoresRevokeFailures(t *testing.T) {
	t.Run("the provider refuses", func(t *testing.T) {
		h := newHarness(t)
		h.withRevokeURL()
		h.seedOAuth(tp(at(3_600_000)), "R1", "alice")
		h.oauth.revokeErr = errors.New("provider down")
		if err := app.OnUserDisabled(ctx, h.d, disabledPayload("alice", at(1000))); err != nil {
			t.Fatalf("err = %v", err)
		}
		if h.store.size() != 0 || len(h.oauth.revoked()) != 1 {
			t.Fatalf("rows %d, revoked %v", h.store.size(), h.oauth.revoked())
		}
	})
	t.Run("no key opens the stored token", func(t *testing.T) {
		h := newHarness(t)
		h.withRevokeURL()
		h.seedOAuth(tp(at(3_600_000)), "R1", "alice")
		h.box.failOpenOf("R1")
		if err := app.OnUserDisabled(ctx, h.d, disabledPayload("alice", at(1000))); err != nil {
			t.Fatalf("err = %v", err)
		}
		if _, ok := h.store.snap("alice", "gitea"); ok || len(h.oauth.revoked()) != 0 || len(h.disconnectAudits()) != 1 {
			t.Fatalf("revoked %v, audits %v", h.oauth.revoked(), h.disconnectAudits())
		}
	})
	t.Run("the client secret cannot be read", func(t *testing.T) {
		h := newHarness(t)
		h.withRevokeURL()
		h.seedOAuth(tp(at(3_600_000)), "R1", "alice")
		h.dir.secretErr = errors.New("no key opens it")
		if err := app.OnUserDisabled(ctx, h.d, disabledPayload("alice", at(1000))); err != nil {
			t.Fatalf("err = %v", err)
		}
		if h.store.size() != 0 || len(h.oauth.revoked()) != 0 {
			t.Fatalf("rows %d, revoked %v", h.store.size(), h.oauth.revoked())
		}
	})
}

func TestOnUserDisabledReturnsStoreAndAuditFailures(t *testing.T) {
	t.Run("delete", func(t *testing.T) {
		h := newHarness(t)
		h.seedOAuth(tp(at(3_600_000)), "R1", "alice")
		h.store.failDeleteUpTo = errors.New("db down")
		if err := app.OnUserDisabled(ctx, h.d, disabledPayload("alice", at(1000))); err == nil || err.Error() != "db down" {
			t.Fatalf("err = %v", err)
		}
		if h.store.size() != 1 || len(h.audit.all()) != 0 {
			t.Fatal("something happened after a failed delete")
		}
	})
	t.Run("audit", func(t *testing.T) {
		h := newHarness(t)
		h.withRevokeURL()
		h.seedOAuth(tp(at(3_600_000)), "R1", "alice")
		h.seedPAT("alice", t0)
		h.audit.err = errors.New("audit down")
		err := app.OnUserDisabled(ctx, h.d, disabledPayload("alice", at(1000)))
		if err == nil || !strings.Contains(err.Error(), "audit down") {
			t.Fatalf("err = %v", err)
		}
		// The records go in the delete's transaction: a failed insert keeps the rows, nothing is
		// revoked, and the outbox's retry deletes, records and revokes them.
		if h.store.size() != 2 || len(h.oauth.revoked()) != 0 {
			t.Fatalf("rows %d, revoked %v", h.store.size(), h.oauth.revoked())
		}
		h.audit.err = nil
		if err := app.OnUserDisabled(ctx, h.d, disabledPayload("alice", at(1000))); err != nil {
			t.Fatal(err)
		}
		if h.store.size() != 0 || len(h.oauth.revoked()) != 1 || len(h.audit.all()) != 2 {
			t.Fatalf("rows %d, revoked %v, audit %s", h.store.size(), h.oauth.revoked(), h.audit.text())
		}
	})
}

func TestOnUserDisabledWithoutAnAdminAuditsWithoutAnActor(t *testing.T) {
	h := newHarness(t)
	h.seedPAT("alice", t0)
	p := disabledPayload("alice", at(1000))
	delete(p, "by")
	if err := app.OnUserDisabled(ctx, h.d, p); err != nil {
		t.Fatal(err)
	}
	all := h.audit.all()
	if len(all) != 1 || all[0].ActorID != nil || *all[0].Target != "yt" {
		t.Fatalf("audit %+v", all)
	}
}

func TestOnUserDisabledRejectsABadPayload(t *testing.T) {
	h := newHarness(t)
	h.seedPAT("alice", t0)
	good := disabledPayload("alice", at(1000))
	bad := map[string]map[string]any{
		"no userId":       {"by": disablingAdmin, "at": good["at"]},
		"empty userId":    {"userId": "", "by": disablingAdmin, "at": good["at"]},
		"numeric userId":  {"userId": 7.0, "by": disablingAdmin, "at": good["at"]},
		"no at":           {"userId": "alice", "by": disablingAdmin},
		"at not RFC 3339": {"userId": "alice", "by": disablingAdmin, "at": "yesterday"},
		"numeric by":      {"userId": "alice", "by": 1.0, "at": good["at"]},
	}
	for name, p := range bad {
		err := app.OnUserDisabled(ctx, h.d, p)
		if err == nil || err.Error() != "connections: bad identity.user_disabled payload" {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if h.store.size() != 1 || len(h.audit.all()) != 0 {
		t.Fatal("a bad payload deleted something")
	}
}
