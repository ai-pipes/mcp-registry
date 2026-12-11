package domain_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// redirectAllowed is the rule ValidateRedirectURI must keep, written independently of it: no
// fragment and no userinfo, and https, or http to a loopback host only (RFC 8252).
func redirectAllowed(raw string) bool {
	if strings.Contains(raw, "#") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		switch strings.ToLower(u.Hostname()) {
		case "127.0.0.1", "::1", "localhost":
			return true
		}
	}
	return false
}

// The registration endpoint is anonymous: whatever an MCP client sends as a redirect address, an
// accepted one is https or loopback http, and a presented address that matches an accepted one is
// itself acceptable, so a code is never sent anywhere the validation would refuse.
func FuzzRedirectURI(f *testing.F) {
	for _, seed := range [][2]string{
		{"https://client.example/cb", "https://client.example/cb"},
		{"http://127.0.0.1:8080/cb", "http://127.0.0.1:9999/cb"},
		{"http://[::1]/cb", "http://[::1]:5/cb"},
		{"http://localhost/cb", "http://LOCALHOST:1/cb"},
		{"https://a.example/cb#x", "https://a.example/cb"},
		{"https://u:p@a.example/", "https://a.example/"},
		{"myapp://cb", "myapp://cb"},
		{"http://example.com/cb", "http://example.com/cb"},
	} {
		f.Add(seed[0], seed[1])
	}
	f.Fuzz(func(t *testing.T, registered, presented string) {
		for _, raw := range []string{registered, presented} {
			if domain.ValidateRedirectURI(raw) == nil && !redirectAllowed(raw) {
				t.Fatalf("ValidateRedirectURI accepted %q, which is neither https nor loopback http without fragment and userinfo", raw)
			}
		}
		if !domain.RedirectMatches(registered, presented) {
			return
		}
		if err := domain.ValidateRedirectURI(registered); err != nil {
			t.Fatalf("RedirectMatches(%q, %q) with a registered address ValidateRedirectURI refuses: %v", registered, presented, err)
		}
		if err := domain.ValidateRedirectURI(presented); err != nil {
			t.Fatalf("RedirectMatches(%q, %q) with a presented address ValidateRedirectURI refuses: %v", registered, presented, err)
		}
	})
}

// An accepted registration holds only redirect addresses ValidateRedirectURI accepts.
func FuzzClientRegistration(f *testing.F) {
	f.Add("Claude Code", "https://claude.ai/cb", "http://127.0.0.1/cb", "https://claude.ai", "")
	f.Add("x", "http://example.com/cb", "https://a.example/cb", "", "web")
	f.Add("x", "https://a.example/cb", "https://a.example/cb", "http://a.example", "native")
	f.Add("x", "https://a.example/cb", "https://a.example/cb", "", "desktop")
	f.Fuzz(func(t *testing.T, name, redirect1, redirect2, clientURI, applicationType string) {
		r, err := domain.NewClientRegistration(name, []string{redirect1, redirect2}, clientURI, applicationType)
		if err != nil {
			return
		}
		for _, uri := range r.RedirectURIs {
			if err := domain.ValidateRedirectURI(uri); err != nil {
				t.Fatalf("NewClientRegistration accepted the redirect %q, which ValidateRedirectURI refuses: %v", uri, err)
			}
		}
	})
}
