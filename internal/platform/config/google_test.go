package config_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

func googleEnv(t *testing.T, pairs ...string) env {
	t.Helper()
	return baseEnv(t).without("OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET").
		with("GOOGLE_CLIENT_ID", "cid", "GOOGLE_CLIENT_SECRET", "ZZ-secret", "GOOGLE_ADMIN_EMAILS", "Boss@Company.com").with(pairs...)
}

func TestLoadGoogle(t *testing.T) {
	c, err := config.Load(googleEnv(t, "GOOGLE_ALLOWED_DOMAINS", "Company.com, other.org company.com", "GOOGLE_ALLOWED_EMAILS", "guest@gmail.com", "LOGIN_LINKS", "off"), noFiles)
	if err != nil {
		t.Fatal(err)
	}
	g := c.Google
	if g == nil || c.OIDC != nil || !c.HasSignInProvider() || g.ClientID != "cid" || g.ClientSecret.Reveal() != "ZZ-secret" ||
		!slices.Equal(g.AdminEmails, []string{"boss@company.com"}) || !slices.Equal(g.AllowedDomains, []string{"company.com", "other.org"}) ||
		!slices.Equal(g.AllowedEmails, []string{"guest@gmail.com"}) {
		t.Fatalf("google = %+v", g)
	}
}

func TestLoadGoogleSecretFromAFile(t *testing.T) {
	c, err := config.Load(googleEnv(t, "GOOGLE_CLIENT_SECRET", "", "GOOGLE_CLIENT_SECRET_FILE", "/s"), func(string) (string, error) { return "from-file", nil })
	if err != nil || c.Google.ClientSecret.Reveal() != "from-file" {
		t.Fatalf("%v", err)
	}
}

func TestLoadWithoutGoogle(t *testing.T) {
	c, err := config.Load(baseEnv(t).with("GOOGLE_CLIENT_ID", ""), noFiles)
	if err != nil || c.Google != nil || !c.HasSignInProvider() {
		t.Fatalf("%v %+v", err, c.Google)
	}
}

func TestLoadGoogleRefuses(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  env
		want string
	}{
		{"an identity provider too", googleEnv(t, "OIDC_ISSUER", "https://id.example.com", "OIDC_CLIENT_ID", "a", "OIDC_CLIENT_SECRET", "b"), "GOOGLE_CLIENT_ID"},
		{"no admin", googleEnv(t, "GOOGLE_ADMIN_EMAILS", "", "GOOGLE_ALLOWED_DOMAINS", "company.com"), "GOOGLE_ADMIN_EMAILS"},
		{"only separators as admins", googleEnv(t, "GOOGLE_ADMIN_EMAILS", " , "), "GOOGLE_ADMIN_EMAILS"},
		{"an admin that is no address", googleEnv(t, "GOOGLE_ADMIN_EMAILS", "ZZ-boss"), "GOOGLE_ADMIN_EMAILS"},
		{"no client ID", googleEnv(t, "GOOGLE_CLIENT_ID", ""), "GOOGLE_CLIENT_ID"},
		{"no secret", googleEnv(t, "GOOGLE_CLIENT_SECRET", ""), "GOOGLE_CLIENT_SECRET"},
		{"a wildcard domain", googleEnv(t, "GOOGLE_ALLOWED_DOMAINS", "*.company.com"), "GOOGLE_ALLOWED_DOMAINS"},
		{"an address as a domain", googleEnv(t, "GOOGLE_ALLOWED_DOMAINS", "a@company.com"), "GOOGLE_ALLOWED_DOMAINS"},
		{"gmail.com as a domain", googleEnv(t, "GOOGLE_ALLOWED_DOMAINS", "gmail.com"), "GOOGLE_ALLOWED_DOMAINS"},
		{"a domain as an address", googleEnv(t, "GOOGLE_ALLOWED_EMAILS", "@company.com"), "GOOGLE_ALLOWED_EMAILS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(tc.env, noFiles)
			var ce *config.Error
			if !errors.As(err, &ce) || len(ce.Issues) != 1 || ce.Issues[0].Name != tc.want {
				t.Fatalf("err = %v, want one issue of %s", err, tc.want)
			}
			if strings.Contains(err.Error(), "ZZ-") {
				t.Fatalf("a value in the error: %v", err)
			}
		})
	}
}
