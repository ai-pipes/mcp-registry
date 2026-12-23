package domain_test

import (
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestGoogleClaims(t *testing.T) {
	policy := domain.GooglePolicy{
		Domains: []string{"company.com"},
		Emails:  []string{"guest@gmail.com", "partner@partner.com", "guest@notgmail.com"},
		Admins:  []string{"boss@company.com", "owner@gmail.com"},
	}
	groups := domain.GroupPolicy{LoginGroup: "users", AdminGroup: "admins"}
	for _, tc := range []struct {
		name     string
		email    string
		verified bool
		hd       string
		want     []string
	}{
		{"a person of the domain", "anna@company.com", true, "company.com", []string{"users"}},
		{"the domain in another case", "anna@company.com", true, "Company.COM", []string{"users"}},
		{"a secondary address of the domain's account", "anna@other.com", true, "company.com", []string{"users"}},
		{"an address of the domain on a personal account", "anna@company.com", true, "", nil},
		{"another domain", "eve@evil.com", true, "evil.com", nil},
		{"a subdomain is another domain", "eve@sub.company.com", true, "sub.company.com", nil},
		{"a listed address", "guest@gmail.com", true, "", []string{"users"}},
		{"a listed address in another case", "Guest@Gmail.com", true, "", []string{"users"}},
		{"a listed address Google did not verify", "guest@gmail.com", false, "", nil},
		{"an admin", "boss@company.com", true, "company.com", []string{"admins"}},
		{"an admin address on a personal account", "boss@company.com", true, "", nil},
		{"an admin with Gmail", "owner@gmail.com", true, "", []string{"admins"}},
		{"a listed address of another Workspace", "partner@partner.com", true, "partner.com", []string{"users"}},
		{"a listed address Google does not host", "partner@partner.com", true, "", nil},
		{"a lookalike of Gmail", "guest@notgmail.com", true, "", nil},
		{"an unverified admin address of the domain is a member", "boss@company.com", false, "company.com", []string{"users"}},
		{"no address", "", false, "", nil},
		{"any other Gmail account", "eve@gmail.com", true, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := domain.OIDCClaims{Sub: "123", Name: "N", EmailVerified: tc.verified, HostedDomain: tc.hd, Groups: []string{"admins", "dev"}}
			if tc.email != "" {
				in.Email = &tc.email
			}
			got := domain.GoogleClaims(in, policy, groups)
			if !slices.Equal(got.Groups, tc.want) {
				t.Fatalf("groups = %v, want %v", got.Groups, tc.want)
			}
			if got.Sub != "google:123" || got.Name != "N" || got.Email != in.Email {
				t.Fatalf("claims = %+v", got)
			}
		})
	}
}

func TestGoogleClaimsWithAnEmptyPolicyLetsNobodyIn(t *testing.T) {
	email := ""
	got := domain.GoogleClaims(domain.OIDCClaims{Sub: "1", Email: &email, EmailVerified: true}, domain.GooglePolicy{Domains: []string{""}, Emails: []string{""}, Admins: []string{""}}, domain.GroupPolicy{LoginGroup: "users", AdminGroup: "admins"})
	if len(got.Groups) != 0 {
		t.Fatalf("groups = %v", got.Groups)
	}
}
