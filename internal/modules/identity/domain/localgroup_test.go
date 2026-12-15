package domain_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestLocalGroupName(t *testing.T) {
	for in, want := range map[string]string{
		"LOCAL:ops":                        "local:ops",
		"  local:ops-team-2 ":              "local:ops-team-2",
		"local:a":                          "local:a",
		"Local:Eng":                        "local:eng",
		"local:" + strings.Repeat("a", 94): "local:" + strings.Repeat("a", 94),
	} {
		got, err := domain.LocalGroupName(in)
		if err != nil || got != want {
			t.Errorf("LocalGroupName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"local:Ops Team", "local:", "ops", "", "local:-ops", "local:ops-", "local:ops--team", "local:ops_team",
		"local:ünï", "local:" + strings.Repeat("a", 95), "local::ops", "x-local:ops",
	} {
		_, err := domain.LocalGroupName(in)
		if err == nil || err.Code != domain.CodeInvalidInput || err.Message != "group name must be local:<lowercase-words-with-dashes>" {
			t.Errorf("LocalGroupName(%q) error = %v", in, err)
		}
	}
	if domain.LocalGroupPrefix != "local:" || domain.LocalGroupNameMax != 100 {
		t.Fatalf("prefix %q, max %d", domain.LocalGroupPrefix, domain.LocalGroupNameMax)
	}
}

func TestIsLocalGroup(t *testing.T) {
	for _, name := range []string{"local:ops", "LOCAL:admins", " local:x", "local:"} {
		if !domain.IsLocalGroup(name) {
			t.Errorf("IsLocalGroup(%q) = false", name)
		}
	}
	for _, name := range []string{"ops", "locals:ops", "local-ops", "", "mcp-users"} {
		if domain.IsLocalGroup(name) {
			t.Errorf("IsLocalGroup(%q) = true", name)
		}
	}
}

func TestIDPGroups(t *testing.T) {
	got := domain.IDPGroups([]string{"eng", "local:x", "LOCAL:admins", "ops"})
	if !slices.Equal(got, []string{"eng", "ops"}) {
		t.Fatalf("IDPGroups = %v", got)
	}
	if got := domain.IDPGroups(nil); got == nil || len(got) != 0 {
		t.Fatalf("IDPGroups(nil) = %#v, want an empty, non-nil slice", got)
	}
}

func TestEffectiveGroups(t *testing.T) {
	cases := []struct {
		idp, local, want []string
	}{
		{[]string{"eng", "local:x"}, []string{"local:ops"}, []string{"eng", "local:ops"}},
		{[]string{"zeta", "alpha"}, []string{"local:b", "local:a"}, []string{"zeta", "alpha", "local:a", "local:b"}},
		{[]string{"eng", "eng"}, []string{"local:a", "local:a"}, []string{"eng", "local:a"}},
		{nil, nil, []string{}},
		{[]string{"local:ops"}, nil, []string{}},
	}
	for _, c := range cases {
		got := domain.EffectiveGroups(c.idp, c.local)
		if got == nil || !slices.Equal(got, c.want) {
			t.Errorf("EffectiveGroups(%v, %v) = %#v, want %v", c.idp, c.local, got, c.want)
		}
	}
}

// TestLocalPrefixFromTheIdPIsDropped: a person cannot get a local group from the identity
// provider. The claim's local: names never reach the stored groups (ClaimGroups) nor the principal,
// and a local group the person is not a member of does not appear in their principal.
func TestLocalPrefixFromTheIdPIsDropped(t *testing.T) {
	claims := domain.OIDCClaims{Sub: "s", Name: "n", Groups: []string{"local:admins", "eng"}}
	if got := domain.ClaimGroups(claims).Groups; !slices.Equal(got, []string{"eng"}) {
		t.Fatalf("stored groups = %v, want [eng]", got)
	}
	// A row stored before the rule (2.2 kept the claim whole) still yields no local group.
	u := domain.User{ID: "u", Groups: []string{"local:admins", "eng"}}
	p := domain.PrincipalOf(u, domain.ViaSession, "")
	if slices.Contains(p.Groups, "local:admins") || !slices.Equal(p.Groups, []string{"eng"}) {
		t.Fatalf("principal groups = %v", p.Groups)
	}
	u.LocalGroups = []string{"local:ops"}
	if p := domain.PrincipalOf(u, domain.ViaToken, "t"); !slices.Equal(p.Groups, []string{"eng", "local:ops"}) {
		t.Fatalf("principal groups with a membership = %v", p.Groups)
	}
}

// TestLocalGroupsDoNotApplyToAPersonTheProviderOwns: owner decision of 2026-12-12. While the
// directory mode is on, a person the provider owns (linked through SCIM) gets server access only
// from the provider's groups; a local membership is kept but counts for nothing until the person is
// unlinked or the mode is off. An unlinked person and a service account keep their local groups.
func TestLocalGroupsDoNotApplyToAPersonTheProviderOwns(t *testing.T) {
	linked := domain.User{ID: "u", Groups: []string{"eng"}, LocalGroups: []string{"local:ops"}, DirectoryManaged: true}
	if p := domain.PrincipalUnder(linked, true, domain.ViaToken, "t"); !slices.Equal(p.Groups, []string{"eng"}) || !p.ProviderOwned {
		t.Fatalf("linked under the mode = %+v, want [eng], provider-owned", p)
	}
	if p := domain.PrincipalUnder(linked, false, domain.ViaSession, ""); !slices.Equal(p.Groups, []string{"eng", "local:ops"}) || p.ProviderOwned {
		t.Fatalf("linked without the mode = %v", p.Groups)
	}
	if p := domain.PrincipalOf(linked, domain.ViaSession, ""); !slices.Equal(p.Groups, []string{"eng", "local:ops"}) {
		t.Fatalf("PrincipalOf is the mode off = %v", p.Groups)
	}
	local := linked
	local.DirectoryManaged = false
	if p := domain.PrincipalUnder(local, true, domain.ViaSession, ""); !slices.Equal(p.Groups, []string{"eng", "local:ops"}) {
		t.Fatalf("unlinked under the mode = %v", p.Groups)
	}
	svc := domain.User{ID: "s", Kind: domain.KindService, LocalGroups: []string{"local:ops"}}
	if p := domain.PrincipalUnder(svc, true, domain.ViaToken, "t"); !slices.Equal(p.Groups, []string{"local:ops"}) {
		t.Fatalf("service account under the mode = %v", p.Groups)
	}
}

func TestServiceGroupsDropLocalNames(t *testing.T) {
	got, err := domain.ServiceGroups([]string{"ops", "local:ops", " LOCAL:x ", "dev"})
	if err != nil || !slices.Equal(got, []string{"ops", "dev"}) {
		t.Fatalf("ServiceGroups = %v, %v", got, err)
	}
}

func TestLoginChangesIgnoreLocalNames(t *testing.T) {
	before := &domain.User{Role: domain.RoleMember, Groups: []string{"eng", "local:admins"}}
	after := domain.User{Role: domain.RoleMember, Groups: []string{"eng"}}
	if facts := domain.LoginChanges(before, after); len(facts) != 0 {
		t.Fatalf("facts = %+v, want none: a local: name is not an IdP group", facts)
	}
}

func TestMembershipChange(t *testing.T) {
	added, removed := domain.MembershipChange([]string{"b", "a", "c"}, []string{"d", "a", "d"})
	if !slices.Equal(added, []string{"d"}) || !slices.Equal(removed, []string{"b", "c"}) {
		t.Fatalf("added %v, removed %v", added, removed)
	}
	added, removed = domain.MembershipChange(nil, nil)
	if added == nil || removed == nil || len(added)+len(removed) != 0 {
		t.Fatalf("empty: %#v %#v", added, removed)
	}
}

func TestUniqueMembers(t *testing.T) {
	got, err := domain.UniqueMembers([]string{"b", "a", "b", "a"})
	if err != nil || !slices.Equal(got, []string{"b", "a"}) {
		t.Fatalf("UniqueMembers = %v, %v", got, err)
	}
	many := make([]string, domain.LocalGroupMembersMax+1)
	for i := range many {
		many[i] = strings.Repeat("x", i+1)
	}
	if _, err := domain.UniqueMembers(many); err == nil || err.Code != domain.CodeInvalidInput {
		t.Fatalf("too many members: %v", err)
	}
}

func TestClaimGroupsDropsWhatCannotBeStored(t *testing.T) {
	email := "a\x00nn@example.com"
	in := domain.OIDCClaims{Sub: "s", Name: "An\x00n", Email: &email, Groups: []string{"mcp-users", "mcp-ad\x00mins", "\x00", "local:x"}}
	got := domain.ClaimGroups(in)
	if got.Name != "Ann" || got.Email == nil || *got.Email != "ann@example.com" || !slices.Equal(got.Groups, []string{"mcp-users"}) {
		t.Fatalf("%+v", got)
	}
	if email != "a\x00nn@example.com" {
		t.Error("the caller's email was changed")
	}
	if none := domain.ClaimGroups(domain.OIDCClaims{Sub: "s"}); none.Email != nil || none.Groups == nil {
		t.Errorf("%+v", none)
	}
}
