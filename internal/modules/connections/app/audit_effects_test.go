package app_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/domain"
)

// Every audit record of this module goes with the write it describes, in that write's transaction:
// the store writes it (the fake's audit table), between the write and the end of the lock or with
// the delete. There is no kernel.AuditLog in Deps to call.

// journalFrom is the journal from the first entry equal to first on.
func journalFrom(h *harness, first string) []string {
	all := h.j.all()
	i := slices.Index(all, first)
	if i < 0 {
		return nil
	}
	return all[i:]
}

func TestTheWritesHandTheirRecordsToTheStore(t *testing.T) {
	t.Run("connect", func(t *testing.T) {
		h := newHarness(t)
		h.connect(alice, "gitea")
		want := []string{"lock.begin", "lock.write", "audit:connection.connect", "lock.end"}
		if got := journalFrom(h, "lock.begin"); !slices.Equal(got, want) {
			t.Fatalf("journal %v, want %v", got, want)
		}
		if got := h.audit.text(); got != "alice|connection.connect|gitea|null\n" {
			t.Fatalf("audit %s", got)
		}
	})
	t.Run("pat", func(t *testing.T) {
		h := newHarness(t)
		if err := app.SavePAT(ctx, h.d, app.SavePATCommand{Principal: alice, Server: "yt", Token: kernel.NewSecret("perm:x")}); err != nil {
			t.Fatal(err)
		}
		want := []string{"lock.begin", "lock.write", "audit:connection.pat_saved", "lock.end"}
		if got := journalFrom(h, "lock.begin"); !slices.Equal(got, want) {
			t.Fatalf("journal %v, want %v", got, want)
		}
	})
	t.Run("pat for a service account", func(t *testing.T) {
		h := newHarness(t)
		if err := app.SavePAT(ctx, h.d, app.SavePATCommand{Principal: svc, Server: "yt", Token: kernel.NewSecret("perm:x"), Actor: "root"}); err != nil {
			t.Fatal(err)
		}
		if got := h.audit.text(); got != `root|connection.pat_saved|yt|{"userId":"svc"}`+"\n" {
			t.Fatalf("audit %s", got)
		}
	})
	t.Run("disconnect", func(t *testing.T) {
		h := newHarness(t)
		h.seedPAT("alice", t0)
		h.j.reset()
		if err := app.Disconnect(ctx, h.d, app.DisconnectCommand{Principal: alice, Server: "yt"}); err != nil {
			t.Fatal(err)
		}
		if got, want := h.j.all(), []string{"store.delete", "audit:connection.disconnect"}; !slices.Equal(got, want) {
			t.Fatalf("journal %v, want %v", got, want)
		}
	})
	t.Run("mark expired", func(t *testing.T) {
		h := newHarness(t)
		h.seedPAT("alice", t0)
		h.j.reset()
		if err := app.MarkExpired(ctx, h.d, app.MarkExpiredCommand{UserID: "alice", Server: "yt"}); err != nil {
			t.Fatal(err)
		}
		if got, want := h.j.all(), []string{"lock.begin", "lock.write", "audit:connection.expired", "lock.end"}; !slices.Equal(got, want) {
			t.Fatalf("journal %v, want %v", got, want)
		}
		if got := h.audit.text(); got != `alice|connection.expired|yt|{"reason":"rejected_upstream"}`+"\n" {
			t.Fatalf("audit %s", got)
		}
	})
	t.Run("user disabled", func(t *testing.T) {
		h := newHarness(t)
		h.seedPAT("alice", t0)
		h.seedOAuth(nil, "R1", "alice")
		h.people.disable("alice")
		h.j.reset()
		if err := app.OnUserDisabled(ctx, h.d, disabledPayload("alice", at(1000))); err != nil {
			t.Fatal(err)
		}
		if got, want := h.j.all(), []string{"store.delete_for_user", "audit:connection.disconnect", "audit:connection.disconnect"}; !slices.Equal(got[:3], want) {
			t.Fatalf("journal %v, want %v first", got, want)
		}
		want := `admin-1|connection.disconnect|gitea|{"userId":"alice","via":"user_disabled"}` + "\n" +
			`admin-1|connection.disconnect|yt|{"userId":"alice","via":"user_disabled"}` + "\n"
		if got := h.audit.text(); got != want {
			t.Fatalf("audit %s, want %s", got, want)
		}
	})
}

// A write that changes nothing writes no record.
func TestNoChangeNoRecord(t *testing.T) {
	h := newHarness(t)
	if err := app.Disconnect(ctx, h.d, app.DisconnectCommand{Principal: alice, Server: "yt"}); err != nil {
		t.Fatal(err)
	}
	if err := app.MarkExpired(ctx, h.d, app.MarkExpiredCommand{UserID: "alice", Server: "yt"}); err != nil {
		t.Fatal(err)
	}
	if err := app.OnUserDisabled(ctx, h.d, disabledPayload("alice", at(1000))); err != nil {
		t.Fatal(err)
	}
	h.seedPAT("alice", t0)
	if err := app.MarkExpired(ctx, h.d, app.MarkExpiredCommand{UserID: "alice", Server: "yt"}); err != nil {
		t.Fatal(err)
	}
	if err := app.MarkExpired(ctx, h.d, app.MarkExpiredCommand{UserID: "alice", Server: "yt"}); err != nil {
		t.Fatal(err)
	}
	if got := h.audit.actions(); !slices.Equal(got, []string{"connection.expired"}) {
		t.Fatalf("audit %v", got)
	}
}

// A failed audit insert rolls the write back and is the use case's error.
func TestAFailedAuditInsertUndoesTheWrite(t *testing.T) {
	t.Run("pat", func(t *testing.T) {
		h := newHarness(t)
		h.audit.err = errors.New("audit down")
		if err := app.SavePAT(ctx, h.d, app.SavePATCommand{Principal: alice, Server: "yt", Token: kernel.NewSecret("perm:x")}); err == nil {
			t.Fatal("no error")
		}
		if h.store.size() != 0 {
			t.Fatal("stored without its record")
		}
	})
	t.Run("connect revokes the grant it could not store", func(t *testing.T) {
		h := newHarness(t)
		h.withRevokeURL()
		state := stateOf(startURL(t, h, "gitea"))
		h.audit.err = errors.New("audit down")
		if _, err := app.CompleteConnect(ctx, h.d, app.CompleteConnectCommand{Principal: alice, State: kernel.NewSecret(state), Code: kernel.NewSecret("c")}); err == nil {
			t.Fatal("no error")
		}
		if h.store.size() != 0 || !reflect.DeepEqual(h.oauth.revoked(), []string{"R1"}) {
			t.Fatalf("rows %d, revoked %v", h.store.size(), h.oauth.revoked())
		}
	})
	t.Run("disconnect keeps the row and revokes nothing", func(t *testing.T) {
		h := newHarness(t)
		h.withRevokeURL()
		h.seedOAuth(nil, "R1", "alice")
		h.audit.err = errors.New("audit down")
		if err := app.Disconnect(ctx, h.d, app.DisconnectCommand{Principal: alice, Server: "gitea"}); err == nil {
			t.Fatal("no error")
		}
		if h.store.size() != 1 || len(h.oauth.revoked()) != 0 {
			t.Fatalf("rows %d, revoked %v", h.store.size(), h.oauth.revoked())
		}
	})
	t.Run("mark expired", func(t *testing.T) {
		h := newHarness(t)
		h.seedPAT("alice", t0)
		h.audit.err = errors.New("audit down")
		if err := app.MarkExpired(ctx, h.d, app.MarkExpiredCommand{UserID: "alice", Server: "yt"}); err == nil {
			t.Fatal("no error")
		}
		if h.status("alice", "yt") != domain.StatusReady {
			t.Fatal("expired without its record")
		}
	})
}

// A renewal whose provider refuses the refresh token expires the row and writes connection.expired
// in the settling lock's transaction; a failed insert keeps the row as it was.
func TestARefusedRenewalExpiresWithItsRecordOrNotAtAll(t *testing.T) {
	for _, failing := range []bool{false, true} {
		h := newHarness(t)
		h.seedOAuth(tp(at(-1000)), "R1", "alice")
		h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) {
			return app.TokenSet{}, &app.TokenEndpointError{Status: 400, Code: "invalid_grant"}
		}
		if failing {
			h.audit.err = errors.New("audit down")
		}
		r, err := h.resolve("alice", "gitea")
		switch {
		case failing && (err == nil || h.status("alice", "gitea") != domain.StatusReady):
			t.Fatalf("failing insert: err %v, status %s", err, h.status("alice", "gitea"))
		case !failing && (err != nil || r.Failure != app.FailureExpired || h.status("alice", "gitea") != domain.StatusExpired):
			t.Fatalf("err %v, failure %s, status %s", err, r.Failure, h.status("alice", "gitea"))
		case !failing && h.audit.text() != `alice|connection.expired|gitea|{"reason":"refresh_rejected"}`+"\n":
			t.Fatalf("audit %s", h.audit.text())
		}
	}
}
