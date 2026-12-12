// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

func TestTokenNameIsTrimmedAndBounded(t *testing.T) {
	got, err := TokenName("  entra id \t")
	if err != nil || got != "entra id" {
		t.Fatalf("TokenName = %q, %v", got, err)
	}
	if got, err := TokenName(strings.Repeat("é", TokenNameMax)); err != nil || got == "" {
		t.Fatalf("100 characters refused: %v", err)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("a", TokenNameMax+1)} {
		_, err := TokenName(bad)
		de, ok := kernel.AsDomainError(err)
		if !ok || de.Code != CodeInvalidInput || de.Message != "SCIM token name must be 1 to 100 characters" {
			t.Errorf("TokenName(%d chars) = %v", len(bad), err)
		}
	}
}

func TestNewTokenValueCarriesThePrefix(t *testing.T) {
	v := NewTokenValue("abc")
	if v != "scim_abc" || !IsToken(v) {
		t.Fatalf("NewTokenValue = %q", v)
	}
	for _, other := range []string{"sk_abc", "oat_abc", "scim", "SCIM_abc", ""} {
		if IsToken(other) {
			t.Errorf("IsToken(%q) = true", other)
		}
	}
}

func TestLastUsedIsTouchedAtMostOnceAMinute(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-59 * time.Second)
	old := now.Add(-time.Minute)
	if !ShouldTouchLastUsed(nil, now) || ShouldTouchLastUsed(&recent, now) || !ShouldTouchLastUsed(&old, now) {
		t.Fatal("the last-used rule is not once a minute")
	}
}

func TestAuthErrors(t *testing.T) {
	if e := Unauthorized("invalid token"); e.Status != 401 || e.Detail != "invalid token" || e.ScimType != "" {
		t.Errorf("Unauthorized = %+v", e)
	}
	if e := TooManyAttempts(0); e.Status != 429 || e.RetryAfterSec != 1 || e.Detail != "too many failed attempts" {
		t.Errorf("TooManyAttempts(0) = %+v", e)
	}
	if e := TooManyAttempts(42); e.RetryAfterSec != 42 {
		t.Errorf("TooManyAttempts(42) = %+v", e)
	}
}

func TestTokenErrors(t *testing.T) {
	de, _ := kernel.AsDomainError(ErrTokenNameTaken("entra"))
	if de.Code != CodeTokenExists || de.Message != `a SCIM token named "entra" already exists` {
		t.Errorf("taken = %+v", de)
	}
	de, _ = kernel.AsDomainError(ErrNoLiveToken("entra"))
	if de.Code != CodeNotFound || de.Message != `no live SCIM token named "entra"` {
		t.Errorf("no live = %+v", de)
	}
}

// Once the licence no longer allows scim, every request is a 403 saying so; the lockout record
// carries the lock's length.
func TestLicenceRefusalAndLockFact(t *testing.T) {
	if e := FeatureNotLicensed(); e.Status != 403 || e.Detail != "the licence does not include scim" || e.ScimType != "" {
		t.Errorf("licence refusal %+v", e)
	}
	if a, m := TokenIPLockedFact(42); a != "scim.token_ip_locked" || len(m) != 1 || m["retryAfterSec"] != 42 {
		t.Errorf("lock fact %s %v", a, m)
	}
}
