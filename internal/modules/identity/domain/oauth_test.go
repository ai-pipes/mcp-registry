package domain_test

import (
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func codeOf(err error) string {
	if e, ok := domain.AsError(err); ok {
		return e.Code
	}
	return ""
}

func TestValidateRedirectURI(t *testing.T) {
	ok := []string{
		"https://vscode.dev/redirect", "https://a.com/cb", "http://127.0.0.1:33418/", "http://127.0.0.1/cb",
		"http://[::1]:9/cb", "http://localhost:8080/callback", "https://a.com/cb?x=1",
	}
	for _, u := range ok {
		if err := domain.ValidateRedirectURI(u); err != nil {
			t.Errorf("ValidateRedirectURI(%q) = %v; want ok", u, err)
		}
	}
	bad := []string{
		"", "http://example.com/cb", "https://a.com/cb#f", "https://a.com/cb#", "https://u:p@a.com/cb",
		"https://u@a.com/cb", "cursor://anysphere/cb", "myapp:/cb", "https:///cb", "https://", "/relative",
		"http://127.0.0.2/cb", "ftp://a.com/cb", "https://a.com/" + strings.Repeat("a", 2000), "https://a.com/%zz", "://x",
		"http://localhost.evil.com/cb",
	}
	for _, u := range bad {
		err := domain.ValidateRedirectURI(u)
		if codeOf(err) != domain.CodeInvalidRedirectURI {
			t.Errorf("ValidateRedirectURI(%q) = %v; want invalid_redirect_uri", u, err)
		}
	}
	if err := domain.ValidateRedirectURI("https://a.com/" + strings.Repeat("a", 1986)); err != nil { // exactly 2000
		t.Errorf("2000 characters must pass: %v", err)
	}
}

func TestRedirectMatches(t *testing.T) {
	cases := []struct {
		reg, got string
		want     bool
	}{
		{"https://a.com/cb", "https://a.com/cb", true},
		{"https://a.com/cb", "https://a.com/cb?x=1", false},
		{"https://a.com/cb", "https://a.com/cb/", false},
		{"https://a.com/cb", "https://a.com:444/cb", false},
		{"https://a.com/cb", "http://a.com/cb", false},
		{"https://a.com/cb", "https://b.com/cb", false},
		{"https://a.com:8443/cb", "https://a.com:9443/cb", false},
		{"http://127.0.0.1/cb", "http://127.0.0.1:5555/cb", true},
		{"http://127.0.0.1/", "http://127.0.0.1:33418/", true},
		{"http://127.0.0.1:1000/cb", "http://127.0.0.1:2000/cb", true},
		{"http://127.0.0.1/cb", "http://localhost:1/cb", false},
		{"http://127.0.0.1/cb", "http://127.0.0.1:5555/other", false},
		{"http://127.0.0.1/cb", "http://127.0.0.1:5555/cb?x=1", false},
		{"http://127.0.0.1/cb", "https://127.0.0.1:5555/cb", false},
		{"http://[::1]/cb", "http://[::1]:7/cb", true},
		{"http://[::1]/cb", "http://127.0.0.1:7/cb", false},
		{"http://localhost/cb", "http://localhost:3000/cb", true},
		{"http://localhost/cb", "http://LOCALHOST:3000/cb", true},
		{"https://a.com/cb", "https://A.COM/cb", true},
		{"http://127.0.0.1/cb", "", false},
		{"", "", false},
		{"https://a.com/cb", "%zz", false},
		{"http://127.0.0.1/cb", "http://127.0.0.1:5555/cb#f", false},
		{"http://127.0.0.1/cb", "http://u@127.0.0.1:5555/cb", false},
		{"http://127.0.0.1/cb", "http://127.0.0.1.evil.com:5/cb", false},
		{"http://localhost/cb", "http://localhost@evil.com/cb", false},
		{"http://127.0.0.1/cb", "http://127.0.0.1:5/../cb", false},
		{"http://127.0.0.1/cb", "http://127.0.0.1:5/cb/..", false},
		{"http://127.0.0.1/cb", "http://127.0.0.1:5/cb/", false},
		{"http://127.0.0.1/cb", "HTTP://127.0.0.1:5/cb", true},
	}
	for _, c := range cases {
		if got := domain.RedirectMatches(c.reg, c.got); got != c.want {
			t.Errorf("RedirectMatches(%q, %q) = %v; want %v", c.reg, c.got, got, c.want)
		}
	}
}

func TestNewClientRegistrationLimits(t *testing.T) {
	good := []string{"https://vscode.dev/redirect"}
	r, err := domain.NewClientRegistration("  Claude Code  ", good, "https://claude.ai", "")
	if err != nil || r.Name != "Claude Code" || r.ApplicationType != "native" || r.ClientURI != "https://claude.ai" || len(r.RedirectURIs) != 1 {
		t.Fatalf("got %+v, %v", r, err)
	}
	if r, err := domain.NewClientRegistration("   ", good, "", "web"); err != nil || r.Name != "MCP client" || r.ApplicationType != "web" {
		t.Errorf("empty name: %+v, %v", r, err)
	}
	if _, err := domain.NewClientRegistration(strings.Repeat("я", 100), good, "", "native"); err != nil {
		t.Errorf("100 code points must pass: %v", err)
	}
	if _, err := domain.NewClientRegistration(strings.Repeat("я", 101), good, "", "native"); codeOf(err) != domain.CodeInvalidClientMetadata {
		t.Errorf("101 code points: %v", err)
	}
	if _, err := domain.NewClientRegistration("x", good, "", "mobile"); codeOf(err) != domain.CodeInvalidClientMetadata {
		t.Errorf("application_type: %v", err)
	}
	if _, err := domain.NewClientRegistration("x", nil, "", ""); codeOf(err) != domain.CodeInvalidRedirectURI {
		t.Errorf("no redirects: %v", err)
	}
	if _, err := domain.NewClientRegistration("x", []string{"http://example.com/cb"}, "", ""); codeOf(err) != domain.CodeInvalidRedirectURI {
		t.Errorf("bad redirect: %v", err)
	}
	ten := make([]string, 10)
	for i := range ten {
		ten[i] = "https://a.com/" + string(rune('a'+i))
	}
	if _, err := domain.NewClientRegistration("x", ten, "", ""); err != nil {
		t.Errorf("ten redirects: %v", err)
	}
	if _, err := domain.NewClientRegistration("x", append(ten, "https://a.com/z"), "", ""); codeOf(err) != domain.CodeInvalidRedirectURI {
		t.Errorf("eleven redirects: %v", err)
	}
	if _, err := domain.NewClientRegistration("x", good, "https://a.com/"+strings.Repeat("a", 2000), ""); codeOf(err) != domain.CodeInvalidClientMetadata {
		t.Errorf("long client_uri: %v", err)
	}
	for _, u := range []string{"javascript:alert(1)", "http://a.com", "http://127.0.0.1/", "https://u:p@a.com", "https://a.com/#f", "a.com", "https://", "data:text/html,x", "//a.com"} {
		if _, err := domain.NewClientRegistration("x", good, u, ""); codeOf(err) != domain.CodeInvalidClientMetadata {
			t.Errorf("client_uri %q: %v", u, err)
		}
	}
}

func TestValidateRegistrationMethods(t *testing.T) {
	if err := domain.ValidateRegistrationMethods([]string{"authorization_code", "refresh_token"}, []string{"code"}, "none"); err != nil {
		t.Errorf("good: %v", err)
	}
	if err := domain.ValidateRegistrationMethods(nil, nil, ""); err != nil {
		t.Errorf("all omitted: %v", err)
	}
	for _, c := range []struct {
		g, r []string
		m    string
	}{
		{[]string{"password"}, nil, ""},
		{[]string{"client_credentials"}, nil, "none"},
		{nil, []string{"token"}, ""},
		{nil, nil, "client_secret_basic"},
	} {
		if err := domain.ValidateRegistrationMethods(c.g, c.r, c.m); codeOf(err) != domain.CodeInvalidClientMetadata {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

func TestResolveScope(t *testing.T) {
	for _, in := range []string{"", "mcp"} {
		if got, err := domain.ResolveScope(in); err != nil || got != "mcp" {
			t.Errorf("ResolveScope(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"mcp admin", "openid", "MCP", " mcp"} {
		if _, err := domain.ResolveScope(in); codeOf(err) != domain.CodeInvalidScope {
			t.Errorf("ResolveScope(%q) = %v", in, err)
		}
	}
}

func TestResolveResource(t *testing.T) {
	own := "https://gw.example.com/mcp"
	for in, want := range map[string]string{"": own, own: own, own + "/": own} {
		if got, err := domain.ResolveResource(in, own); err != nil || got != want {
			t.Errorf("ResolveResource(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"https://other.example.com/mcp", own + "//", own + "/x", own + "?a=1"} {
		if _, err := domain.ResolveResource(in, own); codeOf(err) != domain.CodeInvalidTarget {
			t.Errorf("ResolveResource(%q) = %v", in, err)
		}
	}
}

// s256 is a stand-in for the infra hash (domain may not import crypto): the RFC 7636 appendix B
// pair is the real one, any other verifier maps to a value derived from it.
func s256(v string) string {
	if v == "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk" {
		return "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	}
	return "h(" + v + ")"
}

func TestVerifyPKCE(t *testing.T) {
	v := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	c := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if !domain.VerifyPKCE(c, v, s256) {
		t.Fatal("RFC 7636 appendix B vector must verify")
	}
	if domain.VerifyPKCE(c, v+"x", s256) || domain.VerifyPKCE("", v, s256) {
		t.Error("wrong verifier or challenge verified")
	}
	short := strings.Repeat("a", 42)
	if domain.VerifyPKCE(s256(short), short, s256) {
		t.Error("42 characters must be refused")
	}
	long := strings.Repeat("a", 129)
	if domain.VerifyPKCE(s256(long), long, s256) {
		t.Error("129 characters must be refused")
	}
	for _, l := range []int{43, 128} {
		ok := strings.Repeat("aZ0-._~", 19)[:l]
		if !domain.VerifyPKCE(s256(ok), ok, s256) {
			t.Errorf("%d characters must pass", l)
		}
	}
	bad := strings.Repeat("a", 42) + "+"
	if domain.VerifyPKCE(s256(bad), bad, s256) {
		t.Error("character outside the RFC 7636 alphabet verified")
	}
}

func TestJudgeRefreshOrder(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Minute)
	maxSession := 30 * 24 * time.Hour
	fresh := now.Add(-time.Hour)
	for name, c := range map[string]struct {
		st   domain.RefreshState
		want domain.RefreshVerdict
	}{
		"fresh":                  {domain.RefreshState{ChainStartedAt: fresh, MaxSession: maxSession}, domain.RefreshRotate},
		"used":                   {domain.RefreshState{UsedAt: &past, ChainStartedAt: fresh, MaxSession: maxSession}, domain.RefreshReused},
		"revoked":                {domain.RefreshState{RevokedAt: &past, ChainStartedAt: fresh, MaxSession: maxSession}, domain.RefreshRevoked},
		"revoked beats used":     {domain.RefreshState{UsedAt: &past, RevokedAt: &past, ChainStartedAt: fresh, MaxSession: maxSession}, domain.RefreshRevoked},
		"used beats old":         {domain.RefreshState{UsedAt: &past, ChainStartedAt: now.Add(-maxSession), MaxSession: maxSession}, domain.RefreshReused},
		"revoked beats old":      {domain.RefreshState{RevokedAt: &past, ChainStartedAt: now.Add(-maxSession), MaxSession: maxSession}, domain.RefreshRevoked},
		"chain exactly max":      {domain.RefreshState{ChainStartedAt: now.Add(-maxSession), MaxSession: maxSession}, domain.RefreshChainTooOld},
		"chain one ns under max": {domain.RefreshState{ChainStartedAt: now.Add(-maxSession + 1), MaxSession: maxSession}, domain.RefreshRotate},
	} {
		if got := domain.JudgeRefresh(c.st, now); got != c.want {
			t.Errorf("%s: got %q want %q", name, got, c.want)
		}
	}
	for name, c := range map[string]struct {
		started time.Time
		max     time.Duration
		want    bool
	}{
		"fresh":            {fresh, maxSession, false},
		"exactly max":      {now.Add(-maxSession), maxSession, true},
		"one ns under":     {now.Add(-maxSession + 1), maxSession, false},
		"no maximum":       {now.Add(-10 * maxSession), 0, false},
		"negative maximum": {now.Add(-10 * maxSession), -time.Hour, false},
	} {
		if got := domain.ChainTooOld(c.started, now, c.max); got != c.want {
			t.Errorf("ChainTooOld %s: got %v", name, got)
		}
	}
	_ = domain.RefreshExpired // reserved for a stored expiry; JudgeRefresh never returns it
}

func TestOAuthConstants(t *testing.T) {
	if domain.OAuthScope != "mcp" || domain.AccessTokenTTL != time.Hour || domain.AuthCodeTTL != 60*time.Second ||
		domain.AuthRequestTTL != 10*time.Minute || domain.UnusedClientTTL != 24*time.Hour ||
		domain.AccessTokenPrefix != "oat_" || domain.RefreshTokenPrefix != "ort_" || domain.AuthCodePrefix != "oac_" {
		t.Fatal("constants differ from the brief")
	}
}
