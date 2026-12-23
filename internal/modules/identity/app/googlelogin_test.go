package app_test

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func googleClaims(email, hd string) *domain.OIDCClaims {
	return &domain.OIDCClaims{Sub: "123", Name: "Anna", Email: &email, EmailVerified: true, HostedDomain: hd}
}

func googleFixture() *fixture {
	f := newFixture()
	f.Deps.Google = &domain.GooglePolicy{Domains: []string{"company.com"}, Admins: []string{"boss@company.com"}}
	return f
}

func TestGoogleSignInGivesTheRoleOfThePolicy(t *testing.T) {
	for email, role := range map[string]domain.Role{"anna@company.com": domain.RoleMember, "boss@company.com": domain.RoleAdmin} {
		f := googleFixture()
		if _, _, err := oidcLogin(t, f, googleClaims(email, "company.com"), "/"); err != nil {
			t.Fatal(err)
		}
		if u := onlyUser(t, f); u.OIDCSub != "google:123" || u.Role != role {
			t.Fatalf("%s: user = %+v", email, u)
		}
	}
}

func TestGoogleSignInOutsideThePolicyIsRefusedAndCreatesNobody(t *testing.T) {
	f := googleFixture()
	_, _, err := oidcLogin(t, f, googleClaims("anna@company.com", ""), "/")
	if e, ok := domain.AsError(err); !ok || e.Code != domain.CodeNotAllowed {
		t.Fatalf("err = %v", err)
	}
	if len(f.Store.users) != 0 || len(f.Store.sessions) != 0 {
		t.Fatalf("users = %d, sessions = %d", len(f.Store.users), len(f.Store.sessions))
	}
}

// Someone taken off the policy is suspended at their next attempt, as a person who lost their group
// at an identity provider is.
func TestGoogleSignInOfAPersonTakenOffThePolicySuspendsThem(t *testing.T) {
	f := googleFixture()
	c := googleClaims("anna@company.com", "company.com")
	if _, _, err := oidcLogin(t, f, c, "/"); err != nil {
		t.Fatal(err)
	}
	f.Deps.Google.Domains = nil
	if _, _, err := oidcLogin(t, f, c, "/"); err == nil {
		t.Fatal("signed in")
	}
	if !domain.IsAccessSuspended(onlyUser(t, f)) {
		t.Fatal("not suspended")
	}
}
