package domain_test

import (
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const agentID = "6f1c2a3b-4d5e-4f60-8a7b-9c0d1e2f3a4b"

var callTokenNow = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func validCallToken() domain.CallTokenClaims {
	return domain.CallTokenClaims{
		Subject:       agentID,
		ClientID:      agentID,
		JTI:           "j1",
		KeyThumbprint: "abcdefghijklmnopqrstuvwxyzABCDEFGH0123456-_",
		IssuedAt:      callTokenNow.Add(-time.Minute),
		ExpiresAt:     callTokenNow.Add(4 * time.Minute),
	}
}

func TestCallTokenSubBindsTheServiceAccount(t *testing.T) {
	want := "svc-agent-" + agentID
	sub, ok := domain.CallTokenSub(validCallToken(), callTokenNow)
	if sub != want || !ok {
		t.Fatalf("CallTokenSub = %q, %v, want %q, true", sub, ok, want)
	}
	byName, err := domain.ServiceSub("agent-" + agentID)
	if err != nil || byName != want {
		t.Fatalf("ServiceSub = %q, %v, want %q", byName, err, want)
	}
}

func TestCallTokenSubRefuses(t *testing.T) {
	subject := func(s string) func(*domain.CallTokenClaims) {
		return func(c *domain.CallTokenClaims) { c.Subject, c.ClientID = s, s }
	}
	jkt := func(s string) func(*domain.CallTokenClaims) {
		return func(c *domain.CallTokenClaims) { c.KeyThumbprint = s }
	}
	base := validCallToken().KeyThumbprint
	cases := map[string]func(*domain.CallTokenClaims){
		"uppercase UUID":          subject("6F1C2A3B-4D5E-4F60-8A7B-9C0D1E2F3A4B"),
		"urn prefix":              subject("urn:uuid:" + agentID),
		"braces":                  subject("{" + agentID + "}"),
		"no hyphens":              subject("6f1c2a3b4d5e4f608a7b9c0d1e2f3a4b"),
		"hex in a hyphen's place": subject("6f1c2a3b04d5e-4f60-8a7b-9c0d1e2f3a4b"),
		"hyphen in a hex place":   subject("6f1c2a3b-4d5e-4f60-8a7b-9c0d1e2f3a-b"),
		"not hex":                 subject("6f1c2a3b-4d5e-4f60-8a7b-9c0d1e2f3a4g"),
		"empty sub":               subject(""),
		"client_id differs": func(c *domain.CallTokenClaims) {
			c.ClientID = "00000000-0000-0000-0000-000000000000"
		},
		"empty jti":       func(c *domain.CallTokenClaims) { c.JTI = "" },
		"jkt of 42":       jkt(base[:42]),
		"jkt of 44":       jkt(base + "a"),
		"jkt with plus":   jkt(base[:42] + "+"),
		"jkt with equals": jkt(base[:42] + "="),
		"iat too far ahead": func(c *domain.CallTokenClaims) {
			c.IssuedAt = callTokenNow.Add(31 * time.Second)
		},
		"lifetime too long": func(c *domain.CallTokenClaims) {
			c.ExpiresAt = c.IssuedAt.Add(60*time.Minute + time.Second)
		},
		"exp equals iat": func(c *domain.CallTokenClaims) { c.ExpiresAt = c.IssuedAt },
		"exp before iat": func(c *domain.CallTokenClaims) { c.ExpiresAt = c.IssuedAt.Add(-time.Second) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			c := validCallToken()
			change(&c)
			if sub, ok := domain.CallTokenSub(c, callTokenNow); sub != "" || ok {
				t.Fatalf("CallTokenSub = %q, %v, want a refusal", sub, ok)
			}
		})
	}
}

func TestCallTokenSubAcceptsTheBounds(t *testing.T) {
	cases := map[string]func(*domain.CallTokenClaims){
		"iat at the leeway": func(c *domain.CallTokenClaims) {
			c.IssuedAt = callTokenNow.Add(30 * time.Second)
		},
		"longest lifetime": func(c *domain.CallTokenClaims) {
			c.ExpiresAt = c.IssuedAt.Add(60 * time.Minute)
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			c := validCallToken()
			change(&c)
			if _, ok := domain.CallTokenSub(c, callTokenNow); !ok {
				t.Fatal("CallTokenSub refused")
			}
		})
	}
}

func TestCallTokenSubWithoutCnfNeedsAJTI(t *testing.T) {
	c := validCallToken()
	c.KeyThumbprint = ""
	if _, ok := domain.CallTokenSub(c, callTokenNow); !ok {
		t.Fatal("a token without cnf is refused")
	}
	if got := domain.CallTokenID(c); got != c.JTI {
		t.Fatalf("CallTokenID = %q, want the jti", got)
	}
	for _, jti := range []string{"", strings.Repeat("a", 129), "a b", "é"} {
		c.JTI = jti
		if _, ok := domain.CallTokenSub(c, callTokenNow); ok {
			t.Errorf("jti %q accepted", jti)
		}
	}
	c = validCallToken()
	c.KeyThumbprint = "short"
	if _, ok := domain.CallTokenSub(c, callTokenNow); ok {
		t.Fatal("a malformed cnf.jkt is accepted")
	}
}

// The jti is judged whether or not the token has a cnf, up to its bounds.
func TestCallTokenSubJTIBounds(t *testing.T) {
	c := validCallToken()
	for _, jti := range []string{"!", "~", strings.Repeat("a", domain.CallTokenJTIMax)} {
		c.JTI = jti
		if _, ok := domain.CallTokenSub(c, callTokenNow); !ok {
			t.Errorf("jti %q refused", jti)
		}
	}
	for _, jti := range []string{"a\x7f", "a\n"} {
		c.JTI = jti
		if _, ok := domain.CallTokenSub(c, callTokenNow); ok {
			t.Errorf("jti %q accepted", jti)
		}
	}
}

func TestCallTokenIDPrefersTheKey(t *testing.T) {
	c := validCallToken()
	if got := domain.CallTokenID(c); got != c.KeyThumbprint {
		t.Fatalf("CallTokenID = %q, want the cnf.jkt", got)
	}
}

func TestCallTokenExpired(t *testing.T) {
	cases := map[time.Duration]bool{
		-31 * time.Second: true,
		-30 * time.Second: false,
		time.Second:       false,
	}
	for offset, want := range cases {
		c := validCallToken()
		c.ExpiresAt = callTokenNow.Add(offset)
		if got := domain.CallTokenExpired(c, callTokenNow); got != want {
			t.Errorf("CallTokenExpired(exp = now%+v) = %v, want %v", offset, got, want)
		}
	}
}

func TestViaCallTokenValue(t *testing.T) {
	if got := string(domain.ViaCallToken); got != "call_token" {
		t.Fatalf("ViaCallToken = %q", got)
	}
}
