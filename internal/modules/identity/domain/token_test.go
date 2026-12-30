package domain_test

import (
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestLooksLikeToken(t *testing.T) {
	cases := map[string]bool{
		"sk_abc":                         true,
		"abc":                            false,
		"":                               false,
		"sk_" + strings.Repeat("a", 97):  true,
		"sk_" + strings.Repeat("a", 98):  false,
		"sk_" + strings.Repeat("a", 200): false,
		"SK_abc":                         false,
		// Length counts UTF-16 units like JavaScript: an astral rune is two.
		"sk_" + strings.Repeat("\U0001F600", 48): true,  // 3 + 96 = 99
		"sk_" + strings.Repeat("\U0001F600", 49): false, // 3 + 98 = 101
	}
	for in, want := range cases {
		if got := domain.LooksLikeToken(in); got != want {
			t.Errorf("LooksLikeToken(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestTokenValueAndPrefix(t *testing.T) {
	if got := domain.NewTokenValue("abc"); got != "sk_abc" {
		t.Fatalf("NewTokenValue = %q", got)
	}
	if got := domain.TokenPrefix("sk_0123456789abcdef"); got != "sk_0123456" {
		t.Fatalf("TokenPrefix = %q", got)
	}
	if got := domain.TokenPrefix("sk_a"); got != "sk_a" {
		t.Fatalf("short prefix = %q", got)
	}
}

func TestShouldTouchLastUsed(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 10, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }
	if !domain.ShouldTouchLastUsed(nil, now) {
		t.Error("never used")
	}
	if !domain.ShouldTouchLastUsed(ago(60*time.Second), now) {
		t.Error("exactly 60s old")
	}
	if domain.ShouldTouchLastUsed(ago(60*time.Second-time.Millisecond), now) {
		t.Error("59.999s old")
	}
	if domain.ShouldTouchLastUsed(ago(-time.Hour), now) {
		t.Error("a future lastUsedAt is fresh")
	}
}

func TestTokenUsable(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	yesterday := now.Add(-24 * time.Hour)
	upgrade := "upgrade"
	cases := []struct {
		name   string
		state  domain.TokenState
		ok     bool
		reason domain.RejectReason
	}{
		{"live", domain.TokenState{ExpiresAt: now.Add(time.Second)}, true, ""},
		{"expires now", domain.TokenState{ExpiresAt: now}, false, domain.RejectExpired},
		{"expired", domain.TokenState{ExpiresAt: yesterday}, false, domain.RejectExpired},
		{"revoked", domain.TokenState{RevokedAt: &yesterday, ExpiresAt: now.Add(time.Hour)}, false, domain.RejectRevoked},
		{"revoked and expired", domain.TokenState{RevokedAt: &yesterday, ExpiresAt: yesterday}, false, domain.RejectRevoked},
		{"revoked by the upgrade", domain.TokenState{RevokedAt: &now, RevokedReason: &upgrade, ExpiresAt: now.Add(time.Hour)}, false, domain.RejectRevokedByUpgrade},
		{"revoked by the upgrade, expired too", domain.TokenState{RevokedAt: &now, RevokedReason: &upgrade, ExpiresAt: yesterday}, false, domain.RejectRevokedByUpgrade},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, reason := domain.TokenUsable(tc.state, now)
			if ok != tc.ok || reason != tc.reason {
				t.Fatalf("TokenUsable = %v, %q; want %v, %q", ok, reason, tc.ok, tc.reason)
			}
		})
	}
}

func TestRejectText(t *testing.T) {
	const url = "https://mcp.example/tokens"
	cases := map[domain.RejectReason]string{
		domain.RejectExpired:          "token expired",
		domain.RejectRevokedByUpgrade: "token revoked by the upgrade to 2.2: create a new one at https://mcp.example/tokens",
		domain.RejectRevoked:          "",
		domain.RejectSuspended:        "access suspended: sign in to the web UI to restore it",
		"":                            "",
	}
	for r, want := range cases {
		if got := domain.RejectText(r, url); got != want {
			t.Errorf("RejectText(%q) = %q, want %q", r, got, want)
		}
	}
}

func TestTokenExpiry(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		days, max int
		want      time.Time
		err       string
	}{
		{0, 90, now.Add(90 * 24 * time.Hour), ""},
		{1, 90, now.Add(24 * time.Hour), ""},
		{90, 90, now.Add(90 * 24 * time.Hour), ""},
		{0, 30, now.Add(30 * 24 * time.Hour), ""},
		{91, 90, time.Time{}, "days must be from 1 to 90"},
		{-1, 90, time.Time{}, "days must be from 1 to 90"},
	}
	for _, tc := range cases {
		got, err := domain.TokenExpiry(now, tc.days, tc.max)
		if tc.err == "" {
			if err != nil || !got.Equal(tc.want) {
				t.Errorf("TokenExpiry(%d, %d) = %v, %v; want %v", tc.days, tc.max, got, err, tc.want)
			}
			continue
		}
		if err == nil || err.Code != domain.CodeInvalidInput || err.Message != tc.err {
			t.Errorf("TokenExpiry(%d, %d) error = %v; want invalid_input %q", tc.days, tc.max, err, tc.err)
		}
	}
}

func TestTokenDaysRange(t *testing.T) {
	if lo, hi := domain.TokenDaysRange(90); lo != 1 || hi != 90 {
		t.Fatalf("TokenDaysRange(90) = %d, %d", lo, hi)
	}
	if domain.DefaultTokenMaxDays != 90 {
		t.Fatalf("DefaultTokenMaxDays = %d", domain.DefaultTokenMaxDays)
	}
}

func TestErrTokenRefused(t *testing.T) {
	e := domain.ErrTokenRefused("token expired")
	if e.Code != domain.CodeInvalidToken || e.Message != "token expired" || e.Challenge != "token expired" {
		t.Fatalf("ErrTokenRefused = %+v", e)
	}
}

func TestLoginTooOld(t *testing.T) {
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	at := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }
	for _, tc := range []struct {
		name string
		last *time.Time
		max  time.Duration
		want bool
	}{
		{"off", at(1000 * day), 0, false},
		{"off, never signed in", nil, 0, false},
		{"never signed in", nil, day, true},
		{"recent", at(time.Hour), day, false},
		{"exactly the limit", at(day), day, false},
		{"one nanosecond over", at(day + 1), day, true},
	} {
		if got := domain.LoginTooOld(tc.last, now, tc.max); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestRotationDeadline(t *testing.T) {
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	grace := 24 * time.Hour
	if got := domain.RotationDeadline(now.Add(time.Hour), now, grace); !got.Equal(now.Add(time.Hour)) {
		t.Errorf("an old token expiring within the window keeps its expiry: %v", got)
	}
	if got := domain.RotationDeadline(now.Add(48*time.Hour), now, grace); !got.Equal(now.Add(grace)) {
		t.Errorf("a later expiry is cut to now+grace: %v", got)
	}
	if got := domain.RotationDeadline(now.Add(48*time.Hour), now, 0); !got.Equal(now) {
		t.Errorf("grace 0 stops the old token now: %v", got)
	}
}

func TestRotationGrace(t *testing.T) {
	if domain.DefaultRotationGrace != 24*time.Hour || domain.MaxRotationGraceHours != 720 {
		t.Fatal("constants changed")
	}
	if lo, hi := domain.RotationGraceHoursRange(); lo != 0 || hi != 720 {
		t.Fatalf("range %d..%d", lo, hi)
	}
	for _, ok := range []time.Duration{0, time.Hour, 720 * time.Hour} {
		if err := domain.CheckRotationGrace(ok); err != nil {
			t.Errorf("%v refused: %v", ok, err)
		}
	}
	for _, bad := range []time.Duration{-time.Hour, 721 * time.Hour} {
		err := domain.CheckRotationGrace(bad)
		if err == nil || err.Code != domain.CodeInvalidInput || err.Message != "graceHours must be from 0 to 720" {
			t.Errorf("%v: %+v", bad, err)
		}
	}
}

func TestCanRotateToken(t *testing.T) {
	member := domain.Principal{UserID: "a", Role: domain.RoleMember}
	admin := domain.Principal{UserID: "root", Role: domain.RoleAdmin}
	person := &domain.User{ID: "b", Kind: domain.KindPerson}
	bot := &domain.User{ID: "svc", Kind: domain.KindService}
	if !domain.CanRotateToken(member, "a", &domain.User{ID: "a"}) {
		t.Error("the owner may rotate")
	}
	if domain.CanRotateToken(member, "svc", bot) {
		t.Error("a member may not rotate a service account's token")
	}
	if !domain.CanRotateToken(admin, "svc", bot) {
		t.Error("an admin may rotate a service account's token")
	}
	if domain.CanRotateToken(admin, "b", person) {
		t.Error("an admin may not rotate another person's token")
	}
	if domain.CanRotateToken(admin, "gone", nil) {
		t.Error("no owner, no rotation")
	}
}

func TestRejectTextOfALoginTooOld(t *testing.T) {
	if got := domain.RejectText(domain.RejectLoginTooOld, "https://x/tokens"); got != "sign in to the web UI to keep your tokens working" {
		t.Fatalf("text = %q", got)
	}
}

func TestRejectTextUnknownPerson(t *testing.T) {
	want := "the person this token acts for has not signed in to this gateway yet: they sign in to the web UI once"
	if got := domain.RejectText(domain.RejectUnknownPerson, ""); got != want {
		t.Fatalf("text = %q", got)
	}
}
