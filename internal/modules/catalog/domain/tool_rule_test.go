package domain_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

func ruled(a *domain.Access) func(*domain.ToolState) {
	return func(s *domain.ToolState) { s.Access = a }
}

func TestToolCanBeUsedBy(t *testing.T) {
	dev := usersAccess([]string{"dev"}, alice)
	person := func(id string, g ...string) domain.Actor {
		return domain.Actor{Role: domain.RoleMember, UserID: id, Groups: g}
	}
	for _, c := range []struct {
		name  string
		tool  *domain.Tool
		actor domain.Actor
		want  bool
	}{
		{"no rule", stored("a"), member(), true},
		{"in the group", stored("a", ruled(&dev)), person(bob, "dev"), true},
		{"by name", stored("a", ruled(&dev)), person(alice), true},
		{"neither", stored("a", ruled(&dev)), person(bob, "ops"), false},
		// actorOf gives a person the identity provider owns no id: groups only.
		{"provider-owned, named", stored("a", ruled(&dev)), person(""), false},
		{"provider-owned, in the group", stored("a", ruled(&dev)), person("", "dev"), true},
		{"admin passes the rule", stored("a", ruled(&dev)), admin, true},
		{"hidden beats no rule", stored("a", hiddenState(true)), member(), false},
		{"hidden beats an allowing rule", stored("a", hiddenState(true), ruled(&dev)), person(alice), false},
		{"hidden beats the admin", stored("a", hiddenState(true), ruled(&dev)), admin, false},
		{"removed", stored("a", func(s *domain.ToolState) { s.RemovedAt = &t0 }), admin, false},
	} {
		if got := c.tool.CanBeUsedBy(c.actor); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestParseToolRule(t *testing.T) {
	for name, in := range map[string]*domain.Access{"none": nil, "open to all": {Kind: domain.AccessAll}} {
		if got, err := domain.ParseToolRule(in); err != nil || got != nil {
			t.Errorf("%s: %v %v, want no rule", name, got, err)
		}
	}
	in := groupsAccess(" dev ", "dev", "ops")
	got, err := domain.ParseToolRule(&in)
	if err != nil || !reflect.DeepEqual(*got, groupsAccess("dev", "ops")) {
		t.Fatalf("rule = %+v %v", got, err)
	}
	empty := groupsAccess()
	_, err = domain.ParseToolRule(&empty)
	wantCode(t, err, "invalid_access")
}

func TestSetAccess(t *testing.T) {
	tool := stored("a")
	rule := groupsAccess("dev")
	set := func(r *domain.Access, want bool) {
		t.Helper()
		if ok, err := tool.SetAccess(r); err != nil || ok != want {
			t.Fatalf("SetAccess(%v) = %v %v, want %v", r, ok, err, want)
		}
	}
	set(nil, false)
	set(&rule, true)
	same := groupsAccess("dev")
	set(&same, false)
	rule.Groups[0] = "changed by the caller"
	if got := tool.Access(); !reflect.DeepEqual(*got, groupsAccess("dev")) {
		t.Fatalf("the tool shares the caller's list: %+v", got)
	}
	if len(tool.PullEvents()) != 0 {
		t.Fatal("a rule raised an event: the index holds no rights")
	}
	set(nil, true)
	if tool.Access() != nil {
		t.Fatal("the rule stayed")
	}
	_, err := stored("a", func(s *domain.ToolState) { s.RemovedAt = &t0 }).SetAccess(&rule)
	wantMsg(t, err, "not_found", `tool "gitea.a" not found`)
}

// The rule stays with the tool's name through a change, a removal and a return; a new name has none.
func TestReconcileKeepsTheRule(t *testing.T) {
	rule := groupsAccess("dev")
	tool := stored("a", ruled(&rule))
	step := func(name string, snaps ...domain.ToolSnapshot) {
		t.Helper()
		r := domain.ReconcileTools("gitea", domain.ShowNewTools, []*domain.Tool{tool}, snaps, t1)
		if len(r.Upserts) != 1 || r.Upserts[0].Access() == nil || !r.Upserts[0].Access().Equal(rule) {
			t.Fatalf("%s: %+v", name, r.Upserts)
		}
		tool = r.Upserts[0]
	}
	step("changed", snap("a", func(s *domain.ToolSnapshot) { s.Description = "other" }))
	step("removed")
	step("returned", snap("a"))
	r := domain.ReconcileTools("gitea", domain.ShowNewTools, []*domain.Tool{tool}, []domain.ToolSnapshot{snap("a2")}, t1)
	for _, u := range r.Upserts {
		if u.Name() == "a2" && u.Access() != nil {
			t.Fatal("a renamed tool is a new one: it has no rule")
		}
	}
}

func TestAuditToolRule(t *testing.T) {
	if got := domain.AuditToolRule(nil); got != nil {
		t.Fatalf("no rule = %v", got)
	}
	few := usersAccess([]string{"dev"}, alice)
	if got, want := domain.AuditToolRule(&few), (map[string]any{"kind": "groups", "groups": []string{"dev"}, "users": []string{alice}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("few = %v", got)
	}
	many := make([]string, 51)
	for i := range many {
		many[i] = fmt.Sprint("g", i)
	}
	long := groupsAccess(many...)
	got := domain.AuditToolRule(&long).(map[string]any)
	if len(got["groups"].([]string)) != 50 || got["truncated"] != true || got["users"] != nil {
		t.Fatalf("long = %v", got)
	}
}
