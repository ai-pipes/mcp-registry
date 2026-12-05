package app_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/domain"
)

// A renewal is three steps: the decision under a short row lock, the provider's request with no
// lock (and no database connection) held, and the write under a second short lock, where a row
// another process changed in between wins over this process's answer.

var errInvalidGrant = &app.TokenEndpointError{Status: 400, Code: "invalid_grant"}

// storeElsewhere writes alice's gitea row as another process would while this one waits on the
// provider: a renewal stored at `updated` (by the tests' clock, after the seeded t0).
func (h *harness) storeElsewhere(access, refresh string, updated time.Time, issuedFor string) {
	h.t.Helper()
	s, ok := h.store.snap("alice", "gitea")
	if !ok {
		h.t.Fatal("no row to renew elsewhere")
	}
	s.Access = mustSeal(h.t, h.box, access)
	s.Refresh = mustSeal(h.t, h.box, refresh)
	s.ExpiresAt = tp(at(3_600_000))
	s.Status = domain.StatusReady
	s.UpdatedAt = updated
	if issuedFor != "" {
		s.IssuedFor = issuedFor
	}
	h.store.put(domain.Restore(s))
}

func (h *harness) storedPlain(sealed domain.Sealed) string {
	h.t.Helper()
	p, err := h.box.Open(sealed.Bytes())
	if err != nil {
		h.t.Fatal(err)
	}
	return p
}

func TestRenewalDoesNotHoldTheLockWhileAskingTheProvider(t *testing.T) {
	h := newHarness(t)
	h.seedOAuth(tp(at(-1000)), "R1", "alice")
	held := true
	h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) {
		held = h.store.isLocked("alice", "gitea")
		return app.TokenSet{AccessToken: kernel.NewSecret("A2"), ExpiresAt: tp(at(3_600_000))}, nil
	}
	r, err := h.resolve("alice", "gitea")
	wantOK(t, r, err, "A2")
	if held {
		t.Fatal("the row lock was held while the provider was asked")
	}
	want := []string{"store.get", "servers.config", "servers.client_secret", "lock.begin", "lock.end", "oauth.refresh", "lock.begin", "lock.write", "lock.end"}
	if got := h.j.all(); !slices.Equal(got, want) {
		t.Fatalf("sequence:\n got %v\nwant %v", got, want)
	}
	h.noLockViolations()
}

func TestRenewalTakesTheTokenAnotherProcessStoredMeanwhile(t *testing.T) {
	h := newHarness(t)
	h.seedOAuth(tp(at(-1000)), "R1", "alice")
	h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) {
		h.storeElsewhere("A-other", "R-other", at(500), "")
		return app.TokenSet{AccessToken: kernel.NewSecret("A-mine"), RefreshToken: kernel.NewSecret("R-mine"), ExpiresAt: tp(at(3_600_000))}, nil
	}
	h.clock.set(at(1000))
	r, err := h.resolve("alice", "gitea")
	wantOK(t, r, err, "A-other")
	row, _ := h.store.snap("alice", "gitea")
	if a, rt := h.storedPlain(row.Access), h.storedPlain(row.Refresh); a != "A-other" || rt != "R-other" {
		t.Fatalf("stored %q/%q: this process's answer overwrote the other one", a, rt)
	}
	if !row.UpdatedAt.Equal(at(500)) || slices.Contains(h.j.all(), "lock.write") {
		t.Fatalf("written: %v", h.j.all())
	}
	if len(h.audit.all()) != 0 {
		t.Fatalf("audit: %s", h.audit.text())
	}
}

func TestRejectedRefreshDoesNotExpireARowRenewedMeanwhile(t *testing.T) {
	h := newHarness(t)
	h.seedOAuth(tp(at(-1000)), "R1", "alice")
	// A provider with one-time refresh tokens: another replica used R1 first.
	h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) {
		h.storeElsewhere("A-other", "R-other", at(500), "")
		return app.TokenSet{}, errInvalidGrant
	}
	h.clock.set(at(1000))
	r, err := h.resolve("alice", "gitea")
	wantOK(t, r, err, "A-other")
	if h.status("alice", "gitea") != domain.StatusReady || len(h.audit.expired()) != 0 {
		t.Fatalf("the renewed row was expired: %s", h.audit.text())
	}
}

func TestRejectedRefreshExpiresAnUnchangedRow(t *testing.T) {
	h := newHarness(t)
	h.seedOAuth(tp(at(-1000)), "R1", "alice")
	h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) { return app.TokenSet{}, errInvalidGrant }
	r, err := h.resolve("alice", "gitea")
	wantFailure(t, r, err, app.FailureExpired)
	if h.status("alice", "gitea") != domain.StatusExpired {
		t.Fatal("not expired")
	}
	if recs := h.audit.expired(); len(recs) != 1 || recs[0].Meta["reason"] != "refresh_rejected" {
		t.Fatalf("audit: %s", h.audit.text())
	}
}

func TestProviderDownUsesTheCurrentRow(t *testing.T) {
	t.Run("unchanged: the still-valid token serves", func(t *testing.T) {
		h := newHarness(t)
		h.seedOAuth(tp(at(30_000)), "R1", "alice")
		h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) { return app.TokenSet{}, errors.New("fetch failed") }
		r, err := h.resolve("alice", "gitea")
		wantOK(t, r, err, "A1")
	})
	t.Run("expired meanwhile: the row as it is now decides, not the one read before", func(t *testing.T) {
		h := newHarness(t)
		h.seedOAuth(tp(at(30_000)), "R1", "alice")
		h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) {
			s, _ := h.store.snap("alice", "gitea")
			c := domain.Restore(s)
			c.Expire(at(500)) // e.g. MarkExpired in another process
			h.store.put(c)
			return app.TokenSet{}, errors.New("fetch failed")
		}
		h.clock.set(at(1000))
		r, err := h.resolve("alice", "gitea")
		wantFailure(t, r, err, app.FailureExpired)
		if len(h.audit.expired()) != 0 || slices.Contains(h.j.all(), "lock.write") {
			t.Fatalf("written or audited: %v %s", h.j.all(), h.audit.text())
		}
	})
	t.Run("renewed meanwhile: the other process's token", func(t *testing.T) {
		h := newHarness(t)
		h.seedOAuth(tp(at(-1000)), "R1", "alice")
		h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) {
			h.storeElsewhere("A-other", "R-other", at(500), "")
			return app.TokenSet{}, errors.New("fetch failed")
		}
		h.clock.set(at(1000))
		r, err := h.resolve("alice", "gitea")
		wantOK(t, r, err, "A-other")
	})
}

func TestDisconnectedDuringTheRequestStoresNothing(t *testing.T) {
	for name, answer := range map[string]error{"provider answered": nil, "provider rejected": errInvalidGrant} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.seedOAuth(tp(at(-1000)), "R1", "alice")
			h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) {
				if _, err := h.store.Delete(context.Background(), "alice", "gitea", nil); err != nil {
					t.Fatal(err)
				}
				if answer != nil {
					return app.TokenSet{}, answer
				}
				return app.TokenSet{AccessToken: kernel.NewSecret("A2"), ExpiresAt: tp(at(3_600_000))}, nil
			}
			r, err := h.resolve("alice", "gitea")
			wantFailure(t, r, err, app.FailureNeedsConnection)
			if h.store.size() != 0 || len(h.audit.all()) != 0 {
				t.Fatalf("stored or audited: %d rows, %s", h.store.size(), h.audit.text())
			}
		})
	}
}

func TestAResealDuringTheRequestIsNotAChange(t *testing.T) {
	h := newHarness(t)
	h.seedOAuth(tp(at(-1000)), "R1", "alice")
	// SECRETS_KEY rotation re-seals the row while the provider is asked: other bytes, the same
	// tokens, the same updatedAt.
	newKey := newBox(2)
	resealed := mustSeal(t, newKey, "R1").Bytes()
	h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) {
		s, _ := h.store.snap("alice", "gitea")
		c := domain.Restore(s)
		if err := c.ReplaceSealed(mustSeal(t, newKey, "A1"), domain.NewSealed(resealed)); err != nil {
			t.Fatal(err)
		}
		h.store.put(c)
		// The provider does not rotate the refresh token: the stored (re-sealed) one is kept.
		return app.TokenSet{AccessToken: kernel.NewSecret("A2"), ExpiresAt: tp(at(3_600_000))}, nil
	}
	h.clock.set(at(1000))
	r, err := h.resolve("alice", "gitea")
	wantOK(t, r, err, "A2")
	row, _ := h.store.snap("alice", "gitea")
	if a := h.storedPlain(row.Access); a != "A2" {
		t.Fatalf("stored access %q: the answer was not written", a)
	}
	if !bytes.Equal(row.Refresh.Bytes(), resealed) {
		t.Fatal("the re-sealed refresh token was replaced by the bytes read before the re-seal")
	}
	if !row.UpdatedAt.Equal(at(1000)) {
		t.Fatalf("updatedAt %v", row.UpdatedAt)
	}
}

func TestARowChangedMeanwhileIsJudgedAgain(t *testing.T) {
	t.Run("issued for another configuration: unavailable, nothing written (this view may be the stale one)", func(t *testing.T) {
		h := newHarness(t)
		h.seedOAuth(tp(at(-1000)), "R1", "alice")
		var stored domain.Snapshot
		h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) {
			h.storeElsewhere("A-other", "R-other", at(500), `["elsewhere"]`)
			stored, _ = h.store.snap("alice", "gitea")
			return app.TokenSet{AccessToken: kernel.NewSecret("A2"), ExpiresAt: tp(at(3_600_000))}, nil
		}
		h.clock.set(at(1000))
		r, err := h.resolve("alice", "gitea")
		wantFailure(t, r, err, app.FailureUnavailable)
		after, _ := h.store.snap("alice", "gitea")
		if !snapshotsEqual(stored, after) || len(h.audit.all()) != 0 {
			t.Fatalf("written or audited: %s", h.audit.text())
		}
	})
	t.Run("renewed meanwhile but due again: no second request, the token serves while valid", func(t *testing.T) {
		h := newHarness(t)
		h.seedOAuth(tp(at(-1000)), "R1", "alice")
		h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) {
			h.storeElsewhere("A-other", "R-other", at(500), "")
			s, _ := h.store.snap("alice", "gitea")
			s.ExpiresAt = tp(at(20_000)) // inside the refresh-ahead window
			h.store.put(domain.Restore(s))
			return app.TokenSet{AccessToken: kernel.NewSecret("A2"), ExpiresAt: tp(at(3_600_000))}, nil
		}
		h.clock.set(at(1000))
		r, err := h.resolve("alice", "gitea")
		wantOK(t, r, err, "A-other")
		if got := h.oauth.refreshed(); len(got) != 1 {
			t.Fatalf("provider calls: %v", got)
		}
	})
	t.Run("renewed meanwhile, due again and run out: unavailable", func(t *testing.T) {
		h := newHarness(t)
		h.seedOAuth(tp(at(-1000)), "R1", "alice")
		h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) {
			h.storeElsewhere("A-other", "R-other", at(500), "")
			s, _ := h.store.snap("alice", "gitea")
			s.ExpiresAt = tp(at(900))
			h.store.put(domain.Restore(s))
			return app.TokenSet{AccessToken: kernel.NewSecret("A2"), ExpiresAt: tp(at(3_600_000))}, nil
		}
		h.clock.set(at(1000))
		r, err := h.resolve("alice", "gitea")
		wantFailure(t, r, err, app.FailureUnavailable)
	})
}

// expireElsewhere expires alice's gitea row as the losing replica of a one-time refresh token does
// (its invalid_grant settled first), optionally after a reconnect that stored another refresh token.
func (h *harness) expireElsewhere(reconnectedWith string, updated time.Time) {
	h.t.Helper()
	if reconnectedWith != "" {
		h.storeElsewhere("A-reconnected", reconnectedWith, updated.Add(-100*time.Millisecond), "")
	}
	s, _ := h.store.snap("alice", "gitea")
	c := domain.Restore(s)
	c.Expire(updated)
	h.store.put(c)
}

func TestASuccessfulRenewalRevivesARowTheLoserExpiredWithTheSameRefreshToken(t *testing.T) {
	h := newHarness(t)
	h.seedOAuth(tp(at(-1000)), "R1", "alice")
	// Two replicas redeemed R1 at a provider with one-time refresh tokens: this one won, the other
	// got invalid_grant, settled first and expired the row.
	h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) {
		h.expireElsewhere("", at(500))
		return app.TokenSet{AccessToken: kernel.NewSecret("A-mine"), RefreshToken: kernel.NewSecret("R-mine"), ExpiresAt: tp(at(3_600_000))}, nil
	}
	h.clock.set(at(1000))
	r, err := h.resolve("alice", "gitea")
	wantOK(t, r, err, "A-mine")
	row, _ := h.store.snap("alice", "gitea")
	if row.Status != domain.StatusReady || h.storedPlain(row.Access) != "A-mine" || h.storedPlain(row.Refresh) != "R-mine" || !row.UpdatedAt.Equal(at(1000)) {
		t.Fatalf("not revived with this answer: %s", row.Status)
	}
	// A revival writes what a normal renewal writes: no audit record (the loser's expiry record stays).
	if len(h.audit.all()) != 0 {
		t.Fatalf("audit: %s", h.audit.text())
	}
}

func TestASuccessfulRenewalDoesNotReviveARowExpiredAfterAReconnect(t *testing.T) {
	h := newHarness(t)
	h.seedOAuth(tp(at(-1000)), "R1", "alice")
	var stored domain.Snapshot
	h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) {
		h.expireElsewhere("R-reconnected", at(500)) // another grant, then expired: not this renewal's to revive
		stored, _ = h.store.snap("alice", "gitea")
		return app.TokenSet{AccessToken: kernel.NewSecret("A-mine"), RefreshToken: kernel.NewSecret("R-mine"), ExpiresAt: tp(at(3_600_000))}, nil
	}
	h.clock.set(at(1000))
	r, err := h.resolve("alice", "gitea")
	wantFailure(t, r, err, app.FailureExpired)
	after, _ := h.store.snap("alice", "gitea")
	if !snapshotsEqual(stored, after) || len(h.audit.all()) != 0 {
		t.Fatalf("written or audited: %s", h.audit.text())
	}
}

func TestARefusedRenewalDoesNotReviveAnExpiredRow(t *testing.T) {
	h := newHarness(t)
	h.seedOAuth(tp(at(-1000)), "R1", "alice")
	h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) {
		h.expireElsewhere("", at(500))
		return app.TokenSet{}, errInvalidGrant
	}
	h.clock.set(at(1000))
	r, err := h.resolve("alice", "gitea")
	wantFailure(t, r, err, app.FailureExpired)
	if h.status("alice", "gitea") != domain.StatusExpired || len(h.audit.all()) != 0 {
		t.Fatalf("revived or audited: %s", h.audit.text())
	}
}

func TestARevivalNeedsARefreshTokenThatOpens(t *testing.T) {
	h := newHarness(t)
	h.seedOAuth(tp(at(-1000)), "R1", "alice")
	h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) {
		h.expireElsewhere("", at(500))
		h.box.failOpenOf("R1") // the stored refresh token can no longer be opened: no revival
		return app.TokenSet{AccessToken: kernel.NewSecret("A-mine"), ExpiresAt: tp(at(3_600_000))}, nil
	}
	h.clock.set(at(1000))
	r, err := h.resolve("alice", "gitea")
	wantFailure(t, r, err, app.FailureExpired)
}
