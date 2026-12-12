// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

type setup struct {
	d       Deps
	store   *fakeStore
	random  *fakeRandom
	limiter *fakeLimiter
	metrics *countingMetrics
	now     time.Time
}

func newSetup() *setup {
	s := &setup{
		store: newStore(), random: &fakeRandom{}, limiter: &fakeLimiter{allowed: true}, metrics: &countingMetrics{Metrics: kernel.NoMetrics},
		now: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC),
	}
	s.d = Deps{Tokens: s.store, Hasher: fakeHasher{}, Random: s.random, AuthLimiter: s.limiter, Clock: kernel.FixedClock{T: s.now}, Metrics: s.metrics}
	return s
}

func domainCode(t *testing.T, err error) string {
	t.Helper()
	de, ok := kernel.AsDomainError(err)
	if !ok {
		t.Fatalf("not a domain error: %v", err)
	}
	return de.Code
}

func TestCreateTokenStoresOnlyTheHashAndAudits(t *testing.T) {
	s := newSetup()
	tok, err := CreateToken(context.Background(), s.d, "  entra ")
	if err != nil {
		t.Fatal(err)
	}
	v := tok.Reveal()
	if !strings.HasPrefix(v, "scim_") || len(s.random.asks) != 1 || s.random.asks[0] != 32 {
		t.Fatalf("token %q from %v", v, s.random.asks)
	}
	row := s.store.rows["entra"]
	if row == nil || row.Hash != (fakeHasher{}).Hex(v) || strings.Contains(row.Hash, v) {
		t.Fatalf("stored %+v", row)
	}
	if len(s.store.audit) != 1 {
		t.Fatalf("audit %+v", s.store.audit)
	}
	a := s.store.audit[0]
	if a.Action != "scim.token_create" || a.ActorID != nil || a.Target == nil || *a.Target != row.ID || fmt.Sprint(a.Meta) != "map[name:entra]" {
		t.Errorf("audit %+v", a)
	}
	if strings.Contains(fmt.Sprintf("%+v", s.store.audit), v) {
		t.Error("the audit record carries the token")
	}
}

func TestCreateTokenRefusals(t *testing.T) {
	s := newSetup()
	if _, err := CreateToken(context.Background(), s.d, " "); domainCode(t, err) != domain.CodeInvalidInput {
		t.Errorf("blank name: %v", err)
	}
	if _, err := CreateToken(context.Background(), s.d, "entra"); err != nil {
		t.Fatal(err)
	}
	_, err := CreateToken(context.Background(), s.d, "entra")
	if domainCode(t, err) != domain.CodeTokenExists || len(s.store.audit) != 1 {
		t.Errorf("taken name: %v, audit %d", err, len(s.store.audit))
	}
	if len(s.random.asks) != 2 {
		t.Errorf("random asked %d times, want 2 (none for the blank name)", len(s.random.asks))
	}

	s.random.err = errors.New("no entropy")
	if _, err := CreateToken(context.Background(), s.d, "okta"); !errors.Is(err, s.random.err) {
		t.Errorf("random failure: %v", err)
	}
	s.random.err = nil
	s.store.err = errors.New("db down")
	if _, err := CreateToken(context.Background(), s.d, "okta"); !errors.Is(err, s.store.err) {
		t.Errorf("store failure: %v", err)
	}
}

func TestListTokensLeavesTheHashOut(t *testing.T) {
	s := newSetup()
	_, _ = CreateToken(context.Background(), s.d, "okta")
	_, _ = CreateToken(context.Background(), s.d, "entra")
	if err := RevokeToken(context.Background(), s.d, "okta"); err != nil {
		t.Fatal(err)
	}
	got, err := ListTokens(context.Background(), s.d)
	if err != nil || len(got) != 2 || got[0].Name != "entra" || got[1].Name != "okta" || got[0].RevokedAt != nil || got[1].RevokedAt == nil || got[0].ID == "" {
		t.Fatalf("ListTokens = %+v, %v", got, err)
	}
	s.store.err = errors.New("db down")
	if _, err := ListTokens(context.Background(), s.d); err == nil {
		t.Error("a store failure was swallowed")
	}
}

func TestRevokeToken(t *testing.T) {
	s := newSetup()
	_, _ = CreateToken(context.Background(), s.d, "entra")
	if err := RevokeToken(context.Background(), s.d, " entra "); err != nil {
		t.Fatal(err)
	}
	row := s.store.rows["entra"]
	if row.RevokedAt == nil || !row.RevokedAt.Equal(s.now) {
		t.Fatalf("revoked %+v", row)
	}
	a := s.store.audit[len(s.store.audit)-1]
	if a.Action != "scim.token_revoke" || a.Target == nil || *a.Target != row.ID || fmt.Sprint(a.Meta) != "map[name:entra]" {
		t.Errorf("audit %+v", a)
	}
	// Again, or an unknown name: not_found, nothing audited.
	n := len(s.store.audit)
	for _, name := range []string{"entra", "okta"} {
		if err := RevokeToken(context.Background(), s.d, name); domainCode(t, err) != domain.CodeNotFound {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := RevokeToken(context.Background(), s.d, ""); domainCode(t, err) != domain.CodeInvalidInput {
		t.Errorf("blank: %v", err)
	}
	if len(s.store.audit) != n {
		t.Error("a refused revoke was audited")
	}
	// The revoked name is free again; the old token stays refused.
	old := row.Hash
	if _, err := CreateToken(context.Background(), s.d, "entra"); err != nil {
		t.Fatalf("name of a revoked token: %v", err)
	}
	if s.store.rows["entra"].Hash == old || s.store.rows["entra"].RevokedAt != nil {
		t.Errorf("new token %+v", s.store.rows["entra"])
	}
	s.store.err = errors.New("db down")
	if err := RevokeToken(context.Background(), s.d, "entra"); !errors.Is(err, s.store.err) {
		t.Errorf("store failure: %v", err)
	}
}

func scimErr(t *testing.T, err error) domain.Error {
	t.Helper()
	var e domain.Error
	if !errors.As(err, &e) {
		t.Fatalf("not a SCIM error: %v", err)
	}
	return e
}

func TestAuthenticateAcceptsALiveToken(t *testing.T) {
	s := newSetup()
	tok, _ := CreateToken(context.Background(), s.d, "entra")
	c, err := Authenticate(context.Background(), s.d, tok, "2001:db8::1")
	if err != nil || c.TokenID != s.store.rows["entra"].ID || c.Name != "entra" {
		t.Fatalf("Authenticate = %+v, %v", c, err)
	}
	if len(s.limiter.hits) != 0 {
		t.Errorf("a success was counted: %v", s.limiter.hits)
	}
	// The last use is written once a minute at most.
	if len(s.store.touched) != 1 {
		t.Fatalf("touched %v", s.store.touched)
	}
	if _, err := Authenticate(context.Background(), s.d, tok, "2001:db8::1"); err != nil || len(s.store.touched) != 1 {
		t.Errorf("touched again within the minute: %v %v", s.store.touched, err)
	}
	s.d.Clock = kernel.FixedClock{T: s.now.Add(time.Minute)}
	if _, err := Authenticate(context.Background(), s.d, tok, "2001:db8::1"); err != nil || len(s.store.touched) != 2 {
		t.Errorf("not touched after a minute: %v %v", s.store.touched, err)
	}
}

func TestAuthenticateRefusesAndCounts(t *testing.T) {
	s := newSetup()
	tok, _ := CreateToken(context.Background(), s.d, "entra")
	_ = RevokeToken(context.Background(), s.d, "entra")
	for _, v := range []kernel.Secret{
		tok, // revoked
		kernel.NewSecret("scim_unknown"),
		kernel.NewSecret("sk_" + strings.Repeat("a", 43)),
		kernel.NewSecret("oat_" + strings.Repeat("a", 43)),
	} {
		_, err := Authenticate(context.Background(), s.d, v, "2001:db8::1")
		if e := scimErr(t, err); e.Status != 401 || e.Detail != "invalid token" {
			t.Errorf("refusal %+v", e)
		}
	}
	if len(s.limiter.hits) != 4 || s.limiter.hits[0] != "2001:db8::1" {
		t.Errorf("hits %v", s.limiter.hits)
	}
	if len(s.metrics.limiters) != 0 || len(s.store.touched) != 0 {
		t.Errorf("metrics %v touched %v", s.metrics.limiters, s.store.touched)
	}
}

func TestAuthenticateLockedOut(t *testing.T) {
	s := newSetup()
	tok, _ := CreateToken(context.Background(), s.d, "entra")
	s.limiter.allowed, s.limiter.retry = false, 37
	_, err := Authenticate(context.Background(), s.d, kernel.NewSecret("scim_bad"), "2001:db8::1")
	if e := scimErr(t, err); e.Status != 429 || e.RetryAfterSec != 37 {
		t.Errorf("locked: %+v", e)
	}
	if len(s.metrics.limiters) != 1 || s.metrics.limiters[0] != kernel.LimiterSCIMAuth {
		t.Errorf("metrics %v", s.metrics.limiters)
	}
	// A valid token from a locked-out address is still accepted (the limiter counts failures only).
	if _, err := Authenticate(context.Background(), s.d, tok, "2001:db8::1"); err != nil {
		t.Errorf("valid token refused: %v", err)
	}
}

func TestAuthenticateStoreFailures(t *testing.T) {
	s := newSetup()
	tok, _ := CreateToken(context.Background(), s.d, "entra")
	s.limiter.err = errors.New("limiter down")
	if _, err := Authenticate(context.Background(), s.d, kernel.NewSecret("scim_bad"), "2001:db8::1"); !errors.Is(err, s.limiter.err) {
		t.Errorf("limiter failure: %v", err)
	}
	s.store.err = errors.New("db down")
	if _, err := Authenticate(context.Background(), s.d, tok, "2001:db8::1"); !errors.Is(err, s.store.err) {
		t.Errorf("lookup failure: %v", err)
	}
}

func TestAuthenticateTouchFailure(t *testing.T) {
	s := newSetup()
	tok, _ := CreateToken(context.Background(), s.d, "entra")
	s.d.Tokens = touchFails{s.store}
	if _, err := Authenticate(context.Background(), s.d, tok, "2001:db8::1"); !errors.Is(err, errTouch) {
		t.Errorf("touch failure: %v", err)
	}
}

type touchFails struct{ *fakeStore }

func (touchFails) Touch(context.Context, string, time.Time) error { return errTouch }

// The failure that locks an address out records scim.token_ip_locked (no actor or target, the
// address as the record's IP, the lock's length), at most as often as LockAuditLimiter lets it;
// a failure that does not lock, and one past the cap, record nothing.
func TestAuthenticateRecordsTheLockout(t *testing.T) {
	s := newSetup()
	audit := &fakeAudit{}
	s.d.Audit = audit
	if _, err := Authenticate(context.Background(), s.d, kernel.NewSecret("scim_bad"), "2001:db8::1"); err == nil {
		t.Fatal("accepted")
	}
	if len(audit.entries) != 0 {
		t.Fatalf("recorded a failure that did not lock: %+v", audit.entries)
	}
	s.limiter.allowed, s.limiter.retry, s.limiter.lockedNow = false, 60, true
	if _, err := Authenticate(context.Background(), s.d, kernel.NewSecret("scim_bad"), "2001:db8::1"); scimErr(t, err).Status != 429 {
		t.Fatalf("lock: %v", err)
	}
	if len(audit.entries) != 1 {
		t.Fatalf("entries %+v", audit.entries)
	}
	e := audit.entries[0]
	if e.Action != "scim.token_ip_locked" || e.IP != "2001:db8::1" || e.ActorID != nil || e.Target != nil || e.Meta["retryAfterSec"] != 60 {
		t.Errorf("record %+v", e)
	}

	capLimiter := &fakeLimiter{allowed: false}
	s.d.LockAuditLimiter = capLimiter
	if _, err := Authenticate(context.Background(), s.d, kernel.NewSecret("scim_bad"), "2001:db8::2"); scimErr(t, err).Status != 429 {
		t.Fatalf("lock past the cap: %v", err)
	}
	if len(audit.entries) != 1 || len(capLimiter.hits) != 1 || capLimiter.hits[0] != "lockouts" {
		t.Errorf("past the cap: entries %d, cap hits %v", len(audit.entries), capLimiter.hits)
	}

	capLimiter.allowed = true
	audit.err = errors.New("audit down")
	if _, err := Authenticate(context.Background(), s.d, kernel.NewSecret("scim_bad"), "2001:db8::3"); !errors.Is(err, audit.err) {
		t.Errorf("audit failure: %v", err)
	}
	capLimiter.err = errors.New("cap down")
	if _, err := Authenticate(context.Background(), s.d, kernel.NewSecret("scim_bad"), "2001:db8::3"); !errors.Is(err, capLimiter.err) {
		t.Errorf("cap failure: %v", err)
	}
}

// The lockout's record is written whatever happened to the request (the client may have gone).
func TestTheLockoutRecordOutlivesTheRequest(t *testing.T) {
	s := newSetup()
	audit := &fakeAudit{}
	s.d.Audit = audit
	s.limiter.allowed, s.limiter.retry, s.limiter.lockedNow = false, 60, true
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Authenticate(ctx, s.d, kernel.NewSecret("scim_bad"), "2001:db8::9"); scimErr(t, err).Status != 429 {
		t.Fatalf("lock: %v", err)
	}
	if len(audit.entries) != 1 {
		t.Fatalf("entries %+v", audit.entries)
	}
	wantDetachedRecord(t, audit)
}
