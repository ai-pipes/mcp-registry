package app_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// loginAudit is the audit of one sign-in: the records the upsert's transaction carried.
func loginAudit(t *testing.T, f *fixture, c *domain.OIDCClaims) (*sequence, []kernel.AuditEntry) {
	t.Helper()
	f.OIDC.Next = c
	state := start(t, f, "/").Query().Get("state")
	before := len(f.Audit.Entries)
	seq := f.record()
	if _, err := callback(f, state, "1.1.1.1"); err != nil {
		t.Fatal(err)
	}
	return seq, f.Audit.Entries[before:]
}

func actionsOf(entries []kernel.AuditEntry) []string {
	out := []string{}
	for _, e := range entries {
		out = append(out, e.Action)
	}
	return out
}

// A first sign-in records user.create, a later one what it changed (role, groups), each by the
// person about themselves and in the upsert's transaction, before auth.login.
func TestOIDCLoginAuditsWhatTheSignInChanged(t *testing.T) {
	f := newFixture()
	seq, got := loginAudit(t, f, claims("mcp-users"))
	if want := []string{"user.create", "auth.login"}; !slices.Equal(actionsOf(got), want) {
		t.Fatalf("first sign-in: %v, want %v", actionsOf(got), want)
	}
	u := onlyUser(t, f)
	create := got[0]
	if create.ActorID == nil || *create.ActorID != u.ID || create.Target == nil || *create.Target != u.ID ||
		!reflect.DeepEqual(create.Meta, map[string]any{"sub": "sub-1", "via": "oidc"}) {
		t.Fatalf("user.create = %+v", create)
	}
	if want := []string{"pending.consume", "oidc.exchange", "users.findBySub", "users.upsertFromLogin", "tx:user.create", "sessions.insert", "tx:auth.login"}; !slices.Equal(seq.Calls, want) {
		t.Fatalf("calls = %v, want %v", seq.Calls, want)
	}
	if len(f.Audit.Recorded) != 0 {
		t.Fatalf("written outside a transaction: %v", f.Audit.recordedActions())
	}

	f = newFixture()
	loginAudit(t, f, claims("mcp-users", "a", "b"))
	_, got = loginAudit(t, f, claims("mcp-admins", "b", "c"))
	if want := []string{"user.role_changed", "user.groups_changed", "auth.login"}; !slices.Equal(actionsOf(got), want) {
		t.Fatalf("second sign-in: %v, want %v", actionsOf(got), want)
	}
	u = onlyUser(t, f)
	for _, e := range got[:2] {
		if e.ActorID == nil || *e.ActorID != u.ID || e.Target == nil || *e.Target != u.ID {
			t.Fatalf("%s: actor %v target %v, want the person", e.Action, e.ActorID, e.Target)
		}
	}
	if !reflect.DeepEqual(got[0].Meta, map[string]any{"from": "member", "to": "admin"}) {
		t.Fatalf("user.role_changed meta = %v", got[0].Meta)
	}
	if !reflect.DeepEqual(got[1].Meta, map[string]any{"added": []string{"c", "mcp-admins"}, "removed": []string{"a", "mcp-users"}}) {
		t.Fatalf("user.groups_changed meta = %v", got[1].Meta)
	}

	_, got = loginAudit(t, f, claims("c", "b", "mcp-admins"))
	if want := []string{"auth.login"}; !slices.Equal(actionsOf(got), want) {
		t.Fatalf("a sign-in that changed nothing: %v, want %v", actionsOf(got), want)
	}
}

// The changes go before auth.access_restored in the same transaction.
func TestOIDCLoginRecordsTheChangesBeforeTheRestore(t *testing.T) {
	f := newFixture()
	loginAudit(t, f, claims("mcp-users"))
	now := f.Clock.Now()
	onlyUser(t, f).AccessSuspendedAt = &now
	_, got := loginAudit(t, f, claims("mcp-users", "x"))
	if want := []string{"user.groups_changed", "auth.access_restored", "auth.login"}; !slices.Equal(actionsOf(got), want) {
		t.Fatalf("audit = %v, want %v", actionsOf(got), want)
	}
}

// insertedElsewhere answers an upsert as if a concurrent first sign-in had inserted the row after
// this one's read: an update of a person the read did not see.
type insertedElsewhere struct{ app.UserRepository }

func (u insertedElsewhere) FindBySub(context.Context, string) (*domain.User, error) { return nil, nil }

func (u insertedElsewhere) UpsertFromLogin(c context.Context, in app.UpsertLogin, audit app.AuditFor[app.UpsertedUser]) (app.UpsertedUser, error) {
	return u.UserRepository.UpsertFromLogin(c, in, func(s app.UpsertedUser) []kernel.AuditEntry {
		s.Inserted = false
		return audit(s)
	})
}

// insertedDespiteTheRead answers as if the person read before had gone and the upsert inserted them
// again: the insert decides, a creation.
type insertedDespiteTheRead struct{ app.UserRepository }

func (u insertedDespiteTheRead) UpsertFromLogin(c context.Context, in app.UpsertLogin, audit app.AuditFor[app.UpsertedUser]) (app.UpsertedUser, error) {
	return u.UserRepository.UpsertFromLogin(c, in, func(s app.UpsertedUser) []kernel.AuditEntry {
		s.Inserted = true
		return audit(s)
	})
}

func TestOIDCLoginTrustsTheUpsertOverTheRead(t *testing.T) {
	t.Run("updated a person the read did not see: nothing to compare, nothing recorded", func(t *testing.T) {
		f := newFixture()
		loginAudit(t, f, claims("mcp-users"))
		f.Deps.Users = insertedElsewhere{f.Deps.Users}
		_, got := loginAudit(t, f, claims("mcp-admins"))
		if want := []string{"auth.login"}; !slices.Equal(actionsOf(got), want) {
			t.Fatalf("audit = %v, want %v", actionsOf(got), want)
		}
	})
	t.Run("inserted although the read saw a person: a creation", func(t *testing.T) {
		f := newFixture()
		loginAudit(t, f, claims("mcp-users"))
		f.Deps.Users = insertedDespiteTheRead{f.Deps.Users}
		_, got := loginAudit(t, f, claims("mcp-admins"))
		if want := []string{"user.create", "auth.login"}; !slices.Equal(actionsOf(got), want) {
			t.Fatalf("audit = %v, want %v", actionsOf(got), want)
		}
	})
}

// A failed record of the changes rolls the sign-in back: no session, no auth.login.
func TestAFailedChangeRecordFailsTheSignIn(t *testing.T) {
	f := newFixture()
	f.Audit.FailAction = "user.create"
	f.OIDC.Next = claims("mcp-users")
	state := start(t, f, "/").Query().Get("state")
	if _, err := callback(f, state, "1.1.1.1"); err == nil {
		t.Fatal("sign-in succeeded although its audit failed")
	}
	if len(f.Store.users) != 0 || len(f.Store.sessions) != 0 || len(f.Audit.Entries) != 0 {
		t.Fatalf("users %d, sessions %d, audit %v", len(f.Store.users), len(f.Store.sessions), actionsOf(f.Audit.Entries))
	}
}

// create-user records only user.provision, as before: the change records are the sign-in's.
func TestProvisionRecordsNoSignInChanges(t *testing.T) {
	f := newFixture()
	if _, err := app.ProvisionUser(ctx, f.Deps, app.ProvisionInput{Sub: "op", Name: "Op", Role: domain.ChooseAdmin}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"user.provision"}; !slices.Equal(actionsOf(f.Audit.Entries), want) {
		t.Fatalf("audit = %v, want %v", actionsOf(f.Audit.Entries), want)
	}
}

// lockingLimiter is a limiter with a budget per key: the hit past it locks the key (lockedNow),
// later hits are refused until release.
type lockingLimiter struct {
	limit  int
	counts map[string]int
}

func newLockingLimiter(limit int) *lockingLimiter {
	return &lockingLimiter{limit: limit, counts: map[string]int{}}
}

func (l *lockingLimiter) Hit(key string) (bool, int, bool) {
	if l.counts[key] > l.limit {
		return false, 42, false
	}
	l.counts[key]++
	if l.counts[key] > l.limit {
		return false, 60, true
	}
	return true, 0, false
}

func (l *lockingLimiter) Check(key string) (bool, int) { return l.counts[key] <= l.limit, 0 }

func (l *lockingLimiter) release() { l.counts = map[string]int{} }

func tokenFailures(t *testing.T, f *fixture, ip string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if _, err := app.AuthenticateToken(ctx, f.Deps, "sk_bogus", ip); err == nil {
			t.Fatal("a bogus token was accepted")
		}
	}
}

func TestTokenIPLockIsAuditedOncePerLock(t *testing.T) {
	f := newFixture()
	limiter := newLockingLimiter(30)
	f.Deps.TokenLimiter = limiter
	tokenFailures(t, f, "203.0.113.9", 35)
	locks := f.Audit.Actions("auth.token_ip_locked")
	if len(locks) != 1 {
		t.Fatalf("%d auth.token_ip_locked records after 35 failures, want 1", len(locks))
	}
	got := locks[0]
	if got.ActorID != nil || got.Target != nil || got.IP != "203.0.113.9" || !reflect.DeepEqual(got.Meta, map[string]any{"retryAfterSec": 60}) {
		t.Fatalf("record = %+v", got)
	}
	if len(f.Audit.Recorded) != 1 {
		t.Fatalf("recorded %v, want only the lock (no write goes with it)", f.Audit.recordedActions())
	}
	limiter.release()
	tokenFailures(t, f, "203.0.113.9", 31)
	if n := len(f.Audit.Actions("auth.token_ip_locked")); n != 2 {
		t.Fatalf("%d records after the second lock, want 2", n)
	}
}

func TestTokenLockAuditIsCappedAcrossAddresses(t *testing.T) {
	f := newFixture()
	f.Deps.TokenLimiter = newLockingLimiter(1)
	budget := newLockingLimiter(domain.TokenLockAuditLimit)
	f.Deps.TokenLockAuditLimiter = budget
	for i := 0; i < 100; i++ {
		tokenFailures(t, f, fmt.Sprintf("198.51.100.%d", i), 3)
	}
	if n := len(f.Audit.Actions("auth.token_ip_locked")); n != domain.TokenLockAuditLimit {
		t.Fatalf("%d records for 100 locked addresses, want %d", n, domain.TokenLockAuditLimit)
	}
	if len(budget.counts) != 1 {
		t.Fatalf("the cap counts %d keys, want one for the whole process", len(budget.counts))
	}
	// Past the cap a lock still refuses.
	_, err := app.AuthenticateToken(ctx, f.Deps, "sk_bogus", "198.51.100.99")
	_ = wantCode(t, err, domain.CodeRateLimited)
}

func TestAFailedTokenLockRecordIsTheError(t *testing.T) {
	f := newFixture()
	f.Deps.TokenLimiter = newLockingLimiter(0)
	f.Audit.FailAction = "auth.token_ip_locked"
	if _, err := app.AuthenticateToken(ctx, f.Deps, "sk_bogus", "203.0.113.1"); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v, want the audit's", err)
	}
	// The address stays locked: the next failure is refused as rate limited, without a record.
	f.Audit.FailAction = ""
	_, err := app.AuthenticateToken(ctx, f.Deps, "sk_bogus", "203.0.113.1")
	_ = wantCode(t, err, domain.CodeRateLimited)
	if n := len(f.Audit.Actions("auth.token_ip_locked")); n != 0 {
		t.Fatalf("%d records, want 0", n)
	}
}

// A valid token from a locked-out address is accepted and records nothing.
func TestAValidTokenFromALockedAddressRecordsNoLock(t *testing.T) {
	f := newFixture()
	p, _ := signIn(t, f, "anna", []string{"mcp-users"})
	tok, err := app.CreateToken(ctx, f.Deps, p, app.CreateTokenInput{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	f.Deps.TokenLimiter = &fakeLimiter{Deny: true, LockNow: true}
	if _, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "203.0.113.2"); err != nil {
		t.Fatal(err)
	}
	if n := len(f.Audit.Actions("auth.token_ip_locked")); n != 0 {
		t.Fatalf("%d records, want 0", n)
	}
}
