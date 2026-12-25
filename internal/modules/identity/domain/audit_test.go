package domain_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestLoginChanges(t *testing.T) {
	person := func(role domain.Role, groups ...string) domain.User {
		return domain.User{ID: "u1", OIDCSub: "alice", Role: role, Groups: groups}
	}
	sixty := make([]string, 60)
	for i := range sixty {
		sixty[i] = fmt.Sprintf("g%02d", i)
	}
	cases := []struct {
		name   string
		before *domain.User
		after  domain.User
		want   []domain.AuditFact
	}{
		{
			"a new person", nil, person(domain.RoleMember, "mcp-users"),
			[]domain.AuditFact{{Action: "user.create", Meta: map[string]any{"sub": "alice", "via": "oidc"}}},
		},
		{"nothing changed", ptr(person(domain.RoleMember, "a", "b")), person(domain.RoleMember, "a", "b"), nil},
		{"the same groups in another order, repeated", ptr(person(domain.RoleMember, "b", "a")), person(domain.RoleMember, "a", "b", "a"), nil},
		{
			"member to admin", ptr(person(domain.RoleMember, "a")), person(domain.RoleAdmin, "a"),
			[]domain.AuditFact{{Action: "user.role_changed", Meta: map[string]any{"from": "member", "to": "admin"}}},
		},
		{
			"groups changed", ptr(person(domain.RoleMember, "a", "b")), person(domain.RoleMember, "b", "c"),
			[]domain.AuditFact{{Action: "user.groups_changed", Meta: map[string]any{"added": []string{"c"}, "removed": []string{"a"}}}},
		},
		{
			"only added", ptr(person(domain.RoleMember)), person(domain.RoleMember, "z", "y"),
			[]domain.AuditFact{{Action: "user.groups_changed", Meta: map[string]any{"added": []string{"y", "z"}, "removed": []string{}}}},
		},
		{
			"role and groups", ptr(person(domain.RoleAdmin, "admins", "a")), person(domain.RoleMember, "a"),
			[]domain.AuditFact{
				{Action: "user.role_changed", Meta: map[string]any{"from": "admin", "to": "member"}},
				{Action: "user.groups_changed", Meta: map[string]any{"added": []string{}, "removed": []string{"admins"}}},
			},
		},
		{
			"sixty new groups", ptr(person(domain.RoleMember)), person(domain.RoleMember, sixty...),
			[]domain.AuditFact{{Action: "user.groups_changed", Meta: map[string]any{"added": sixty[:50], "removed": []string{}, "truncated": true}}},
		},
		{
			"sixty removed groups", ptr(person(domain.RoleMember, sixty...)), person(domain.RoleMember),
			[]domain.AuditFact{{Action: "user.groups_changed", Meta: map[string]any{"added": []string{}, "removed": sixty[:50], "truncated": true}}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := domain.LoginChanges(c.before, c.after)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("LoginChanges = %#v, want %#v", got, c.want)
			}
		})
	}
}

func TestLoginChangesDoesNotShareTheGroupSlices(t *testing.T) {
	before := domain.User{Role: domain.RoleMember, Groups: []string{"b", "a"}}
	after := domain.User{Role: domain.RoleMember, Groups: []string{"c"}}
	domain.LoginChanges(&before, after)
	if !reflect.DeepEqual(before.Groups, []string{"b", "a"}) || !reflect.DeepEqual(after.Groups, []string{"c"}) {
		t.Fatalf("the inputs were changed: %v %v", before.Groups, after.Groups)
	}
}

func TestTokenLockAuditBudget(t *testing.T) {
	if domain.TokenLockAuditLimit != 60 || domain.TokenLockAuditWindowSec != 60 {
		t.Fatalf("token lock audit budget %d per %d s, want 60 per 60 s", domain.TokenLockAuditLimit, domain.TokenLockAuditWindowSec)
	}
	if got := domain.TokenIPLockedFact(60); !reflect.DeepEqual(got, domain.AuditFact{Action: "auth.token_ip_locked", Meta: map[string]any{"retryAfterSec": 60}}) {
		t.Fatalf("TokenIPLockedFact = %#v", got)
	}
}

func ptr[T any](v T) *T { return &v }

func TestManagedAgentFactCutsLongGroupLists(t *testing.T) {
	names := func(prefix string) []string {
		out := []string{}
		for i := range domain.MaxAuditGroupNames + 1 {
			out = append(out, fmt.Sprintf("ar:%s%03d", prefix, i))
		}
		return out
	}
	before, after := names("a"), names("b")
	for _, step := range []domain.ManagedAgentStep{domain.AgentCreate, domain.AgentAdopt} {
		fact := domain.ManagedAgentFact(step, "svc-agent-x", "x", nil, after)
		if got := fact.Meta["groups"]; !reflect.DeepEqual(got, after[:domain.MaxAuditGroupNames]) || fact.Meta["truncated"] != true {
			t.Errorf("%s: %v", step, fact.Meta)
		}
		short := domain.ManagedAgentFact(step, "svc-agent-x", "x", nil, after[:domain.MaxAuditGroupNames])
		if _, ok := short.Meta["truncated"]; ok {
			t.Errorf("%s: %v", step, short.Meta)
		}
	}
	for _, c := range []struct{ before, after, added, removed []string }{
		{before, after, after[:domain.MaxAuditGroupNames], before[:domain.MaxAuditGroupNames]},
		{nil, after, after[:domain.MaxAuditGroupNames], []string{}},
		{before, nil, []string{}, before[:domain.MaxAuditGroupNames]},
	} {
		meta := domain.ManagedAgentFact(domain.AgentRegroup, "svc-agent-x", "x", c.before, c.after).Meta
		if !reflect.DeepEqual(meta["added"], c.added) || !reflect.DeepEqual(meta["removed"], c.removed) || meta["truncated"] != true {
			t.Errorf("regroup: %v", meta)
		}
	}
}
