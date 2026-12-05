package domain_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

func groupsAccess(g ...string) domain.Access {
	return domain.Access{Kind: domain.AccessGroups, Groups: g}
}

func member(g ...string) domain.Actor { return domain.Actor{Role: domain.RoleMember, Groups: g} }

var admin = domain.Actor{Role: domain.RoleAdmin}

func TestCanUse(t *testing.T) {
	all := domain.Access{Kind: domain.AccessAll}
	dev := groupsAccess("dev")
	cases := []struct {
		name   string
		access domain.Access
		status domain.ServerStatus
		actor  domain.Actor
		want   bool
	}{
		{"listed group", dev, domain.StatusActive, member("dev"), true},
		{"other group", dev, domain.StatusActive, member("mcp-users"), false},
		{"no groups", dev, domain.StatusActive, member(), false},
		{"admin any active", dev, domain.StatusActive, admin, true},
		{"all-access member", all, domain.StatusActive, member(), true},
		{"disabled groups member", dev, domain.StatusDisabled, member("dev"), false},
		{"disabled admin", dev, domain.StatusDisabled, admin, false},
		{"disabled all", all, domain.StatusDisabled, member(), false},
		{"unknown status is not active", all, domain.ServerStatus("x"), admin, false},
	}
	for _, c := range cases {
		if got := domain.CanUse(c.access, c.status, c.actor); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestParseAccess(t *testing.T) {
	got, err := domain.ParseAccess(domain.Access{Kind: domain.AccessAll, Groups: []string{"ignored"}})
	if err != nil || !reflect.DeepEqual(got, domain.Access{Kind: domain.AccessAll}) {
		t.Fatalf("all: %+v %v", got, err)
	}
	got, err = domain.ParseAccess(groupsAccess(" dev ", "dev", "ops", "\u00a0ops\ufeff"))
	if err != nil || !reflect.DeepEqual(got, groupsAccess("dev", "ops")) {
		t.Fatalf("trim and dedupe: %+v %v", got, err)
	}
	for _, g := range [][]string{nil, {}} {
		_, err := domain.ParseAccess(groupsAccess(g...))
		wantMsg(t, err, "invalid_access", "list at least one group or person")
	}
	for _, g := range [][]string{{" "}, {"dev", ""}} {
		_, err := domain.ParseAccess(groupsAccess(g...))
		wantMsg(t, err, "invalid_access", "list at least one non-empty group")
	}
	_, err = domain.ParseAccess(domain.Access{Kind: "x"})
	wantMsg(t, err, "invalid_access", "unknown access kind")
}

func TestIsAdmin(t *testing.T) {
	if !domain.IsAdmin(admin) || domain.IsAdmin(member()) {
		t.Fatal("only the admin role is admin")
	}
}

func TestAccessEqual(t *testing.T) {
	if !groupsAccess("a", "b").Equal(groupsAccess("a", "b")) {
		t.Fatal("same")
	}
	if groupsAccess("a", "b").Equal(groupsAccess("b", "a")) {
		t.Fatal("group order is significant")
	}
	if (domain.Access{Kind: domain.AccessAll}).Equal(groupsAccess("a")) {
		t.Fatal("kinds differ")
	}
	if !(domain.Access{Kind: domain.AccessAll}).Equal(domain.Access{Kind: domain.AccessAll}) {
		t.Fatal("all equals all")
	}
}

func TestParseAccessCopies(t *testing.T) {
	in := []string{"b", "a"}
	got, err := domain.ParseAccess(domain.Access{Kind: domain.AccessGroups, Groups: in})
	if err != nil {
		t.Fatal(err)
	}
	in[0] = "changed"
	if got.Groups[0] != "b" {
		t.Fatal("shares the input slice")
	}
}

const (
	alice = "0b9f7c1e-2d4a-4c6b-9e8f-1a2b3c4d5e6f"
	bob   = "7d3e5f60-1a2b-4c3d-8e4f-5a6b7c8d9e0f"
)

func usersAccess(groups []string, users ...string) domain.Access {
	return domain.Access{Kind: domain.AccessGroups, Groups: groups, Users: users}
}

// A server may be granted to named people: people alone are enough, repeats are dropped (the
// first kept, ids in lower case), and an id that is not a UUID or a list over 100 is refused.
func TestParseAccessWithUsers(t *testing.T) {
	got, err := domain.ParseAccess(usersAccess(nil, alice))
	if err != nil || !reflect.DeepEqual(got, usersAccess([]string{}, alice)) {
		t.Fatalf("people alone: %+v %v", got, err)
	}
	got, err = domain.ParseAccess(usersAccess([]string{"dev"}, bob, " "+alice+" ", strings.ToUpper(bob)))
	if err != nil || !reflect.DeepEqual(got, usersAccess([]string{"dev"}, bob, alice)) {
		t.Fatalf("dedupe: %+v %v", got, err)
	}
	_, err = domain.ParseAccess(usersAccess([]string{}))
	wantMsg(t, err, "invalid_access", "list at least one group or person")
	for _, bad := range []string{"", "alice", "0b9f7c1e2d4a4c6b9e8f1a2b3c4d5e6f", alice + "0", "0b9f7c1e-2d4a-4c6b-9e8f-1a2b3c4d5e6g"} {
		_, err = domain.ParseAccess(usersAccess([]string{"dev"}, alice, bad))
		wantMsg(t, err, "invalid_access", "invalid user id \""+bad+"\"")
	}
	many := make([]string, 101)
	for i := range many {
		many[i] = fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
	}
	_, err = domain.ParseAccess(usersAccess(nil, many...))
	wantMsg(t, err, "invalid_access", "list at most 100 people")
	if got, err := domain.ParseAccess(usersAccess(nil, many[:100]...)); err != nil || len(got.Users) != 100 {
		t.Fatalf("100 people: %d %v", len(got.Users), err)
	}
	// Access to all keeps no people.
	got, err = domain.ParseAccess(domain.Access{Kind: domain.AccessAll, Users: []string{alice}})
	if err != nil || !reflect.DeepEqual(got, domain.Access{Kind: domain.AccessAll}) {
		t.Fatalf("all: %+v %v", got, err)
	}
	// No people is nil, so an access without them compares and stores as before.
	got, err = domain.ParseAccess(usersAccess([]string{"dev"}))
	if err != nil || got.Users != nil {
		t.Fatalf("no people: %+v %v", got, err)
	}
}

func TestCanUseByUserID(t *testing.T) {
	named := usersAccess([]string{"dev"}, alice)
	cases := []struct {
		name   string
		access domain.Access
		status domain.ServerStatus
		actor  domain.Actor
		want   bool
	}{
		{"named person", named, domain.StatusActive, domain.Actor{Role: domain.RoleMember, UserID: alice}, true},
		{"named person, people only", usersAccess(nil, alice), domain.StatusActive, domain.Actor{Role: domain.RoleMember, UserID: alice}, true},
		{"another person", named, domain.StatusActive, domain.Actor{Role: domain.RoleMember, UserID: bob}, false},
		{"by group still", named, domain.StatusActive, domain.Actor{Role: domain.RoleMember, UserID: bob, Groups: []string{"dev"}}, true},
		{"no id", usersAccess(nil, alice), domain.StatusActive, domain.Actor{Role: domain.RoleMember}, false},
		{"named but disabled server", named, domain.StatusDisabled, domain.Actor{Role: domain.RoleMember, UserID: alice}, false},
	}
	for _, c := range cases {
		if got := domain.CanUse(c.access, c.status, c.actor); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestAccessEqualSeesUsers(t *testing.T) {
	if !usersAccess([]string{"a"}, alice).Equal(usersAccess([]string{"a"}, alice)) {
		t.Fatal("same")
	}
	if usersAccess([]string{"a"}, alice).Equal(usersAccess([]string{"a"})) {
		t.Fatal("people differ")
	}
	if usersAccess(nil, alice, bob).Equal(usersAccess(nil, bob, alice)) {
		t.Fatal("order is significant, as for groups")
	}
	if !usersAccess([]string{"a"}).Equal(usersAccess([]string{"a"}, []string{}...)) {
		t.Fatal("nil and empty people are the same")
	}
	in := usersAccess([]string{"a"}, alice)
	c := in.Clone()
	in.Users[0] = bob
	if c.Users[0] != alice {
		t.Fatal("Clone shares the people")
	}
}
