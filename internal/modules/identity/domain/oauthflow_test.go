package domain_test

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestViaOAuth(t *testing.T) {
	if domain.ViaOAuth != "oauth" {
		t.Fatalf("ViaOAuth = %q", domain.ViaOAuth)
	}
}

// OAuthMaxSession 0 means no age limit: a chain of any age rotates.
func TestJudgeRefreshWithoutAMaxSession(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	old := now.Add(-10 * 365 * 24 * time.Hour)
	if got := domain.JudgeRefresh(domain.RefreshState{ChainStartedAt: old}, now); got != domain.RefreshRotate {
		t.Fatalf("got %q, want rotate", got)
	}
	if got := domain.JudgeRefresh(domain.RefreshState{ChainStartedAt: old, MaxSession: -1}, now); got != domain.RefreshRotate {
		t.Fatalf("negative: got %q, want rotate", got)
	}
}

func TestOAuthErrorCodesAreTheRFCs(t *testing.T) {
	got := []string{
		domain.CodeInvalidRequest, domain.CodeInvalidGrant, domain.CodeInvalidClient,
		domain.CodeUnsupportedGrantType, domain.CodeUnsupportedResponseType, domain.CodeAccessDenied,
	}
	want := []string{
		"invalid_request", "invalid_grant", "invalid_client", "unsupported_grant_type",
		"unsupported_response_type", "access_denied",
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("%d: %q want %q", i, got[i], want[i])
		}
	}
}

func TestPickRedirect(t *testing.T) {
	one := []string{"http://127.0.0.1/cb"}
	two := []string{"https://a.example/cb", "http://localhost:9/cb"}
	for name, c := range map[string]struct {
		registered []string
		presented  string
		want       string
		ok         bool
	}{
		"exact":                    {two, "https://a.example/cb", "https://a.example/cb", true},
		"loopback other port":      {one, "http://127.0.0.1:5555/cb", "http://127.0.0.1:5555/cb", true},
		"second registered":        {two, "http://localhost:7/cb", "http://localhost:7/cb", true},
		"omitted with one":         {one, "", "http://127.0.0.1/cb", true},
		"omitted with two":         {two, "", "", false},
		"unknown":                  {two, "https://evil.example/cb", "", false},
		"loopback lookalike":       {one, "http://127.0.0.1.evil.com/cb", "", false},
		"userinfo lookalike":       {one, "http://localhost@evil.com/cb", "", false},
		"none registered":          {nil, "https://a.example/cb", "", false},
		"none registered, omitted": {nil, "", "", false},
	} {
		got, ok := domain.PickRedirect(c.registered, c.presented)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: got (%q, %v) want (%q, %v)", name, got, ok, c.want, c.ok)
		}
	}
}

func TestValidateAuthorizeParams(t *testing.T) {
	challenge := strings.Repeat("A", 43)
	if err := domain.ValidateAuthorizeParams("code", challenge, "S256", "st"); err != nil {
		t.Fatalf("valid: %v", err)
	}
	for name, c := range map[string]struct {
		responseType, challenge, method, state, code string
	}{
		"token response":     {"token", challenge, "S256", "", domain.CodeUnsupportedResponseType},
		"no response type":   {"", challenge, "S256", "", domain.CodeUnsupportedResponseType},
		"plain":              {"code", challenge, "plain", "", domain.CodeInvalidRequest},
		"no method":          {"code", challenge, "", "", domain.CodeInvalidRequest},
		"no challenge":       {"code", "", "S256", "", domain.CodeInvalidRequest},
		"short challenge":    {"code", strings.Repeat("A", 42), "S256", "", domain.CodeInvalidRequest},
		"long challenge":     {"code", strings.Repeat("A", 129), "S256", "", domain.CodeInvalidRequest},
		"challenge alphabet": {"code", strings.Repeat("A", 42) + "+", "S256", "", domain.CodeInvalidRequest},
		"state too long":     {"code", challenge, "S256", strings.Repeat("s", 2001), domain.CodeInvalidRequest},
	} {
		if got := codeOf(domain.ValidateAuthorizeParams(c.responseType, c.challenge, c.method, c.state)); got != c.code {
			t.Errorf("%s: code %q want %q", name, got, c.code)
		}
	}
	if err := domain.ValidateAuthorizeParams("code", challenge, "S256", strings.Repeat("s", 2000)); err != nil {
		t.Errorf("2000-byte state refused: %v", err)
	}
}

// The parameters are added to the redirect URI's own query, which is kept as it is.
func TestAuthorizationRedirect(t *testing.T) {
	p := url.Values{}
	p.Set("code", "c1")
	p.Set("iss", "https://gw.example")
	if got := domain.AuthorizationRedirect("http://127.0.0.1:9/cb", p); got != "http://127.0.0.1:9/cb?code=c1&iss=https%3A%2F%2Fgw.example" {
		t.Errorf("got %q", got)
	}
	if got := domain.AuthorizationRedirect("https://a.example/cb?b=2&a=1", p); got != "https://a.example/cb?b=2&a=1&code=c1&iss=https%3A%2F%2Fgw.example" {
		t.Errorf("own query: got %q", got)
	}
	if got := domain.AuthorizationRedirect("https://a.example/cb?", p); got != "https://a.example/cb?code=c1&iss=https%3A%2F%2Fgw.example" {
		t.Errorf("empty query: got %q", got)
	}
}

func TestOAuthHolderRefusal(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-time.Hour)
	long := now.Add(-100 * 24 * time.Hour)
	maxAge := 30 * 24 * time.Hour
	for name, c := range map[string]struct {
		u    *domain.User
		want string
	}{
		"gone":          {nil, domain.HolderGone},
		"disabled":      {&domain.User{Disabled: true, LastLoginAt: &recent}, domain.HolderDisabled},
		"suspended":     {&domain.User{AccessSuspendedAt: &recent, LastLoginAt: &recent}, domain.HolderSuspended},
		"login too old": {&domain.User{LastLoginAt: &long}, domain.HolderLoginTooOld},
		"service":       {&domain.User{Kind: domain.KindService}, domain.HolderServiceAccount},
		"fine":          {&domain.User{LastLoginAt: &recent}, ""},
	} {
		if got := domain.OAuthHolderRefusal(c.u, now, maxAge); got != c.want {
			t.Errorf("%s: %q want %q", name, got, c.want)
		}
	}
	if got := domain.OAuthHolderRefusal(&domain.User{LastLoginAt: &long}, now, 0); got != "" {
		t.Errorf("max age off: %q", got)
	}
}

func TestLooksLikeOAuthValue(t *testing.T) {
	if !domain.LooksLikeOAuthValue("oat_abc", domain.AccessTokenPrefix) {
		t.Error("oat_ refused")
	}
	if domain.LooksLikeOAuthValue("ort_abc", domain.AccessTokenPrefix) || domain.LooksLikeOAuthValue("sk_abc", domain.AccessTokenPrefix) {
		t.Error("another kind accepted")
	}
	if domain.LooksLikeOAuthValue("oat_"+strings.Repeat("a", domain.MaxTokenLength), domain.AccessTokenPrefix) {
		t.Error("over-long value accepted")
	}
}
