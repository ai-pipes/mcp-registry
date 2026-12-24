package app

import (
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

func TestGoogleWiring(t *testing.T) {
	cfg := config.Config{PublicURL: "https://mcp.example.com", OIDCMaxLoginAgeDays: 2, Google: &config.GoogleClient{
		ClientID: "cid", ClientSecret: config.NewSecret("s"),
		AllowedDomains: []string{"company.com"}, AllowedEmails: []string{"guest@gmail.com"}, AdminEmails: []string{"boss@company.com"},
	}}
	c := googleConfigFor(cfg, nil)
	if c.Issuer != "https://accounts.google.com" || c.ClientID != "cid" || c.ClientSecret.Reveal() != "s" ||
		c.RedirectURI != "https://mcp.example.com/api/auth/callback" || c.Scopes != "openid profile email" || !c.NoGroups || c.SubjectClaim != "" {
		t.Fatalf("config = %+v", c)
	}
	p := googlePolicy(cfg)
	if p == nil || p.Domains[0] != "company.com" || p.Emails[0] != "guest@gmail.com" || p.Admins[0] != "boss@company.com" {
		t.Fatalf("policy = %+v", p)
	}
	if maxLoginAge(cfg) != 48*time.Hour {
		t.Fatal("OIDC_MAX_LOGIN_AGE_DAYS does not apply")
	}
	if googlePolicy(config.Config{}) != nil {
		t.Fatal("a policy without GOOGLE_*")
	}
}
