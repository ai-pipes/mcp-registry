package domain_test

import (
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

func TestIsAdmin(t *testing.T) {
	if !domain.IsAdmin(admin) || domain.IsAdmin(member()) {
		t.Fatal("only the admin role is admin")
	}
}

const (
	alice = "0b9f7c1e-2d4a-4c6b-9e8f-1a2b3c4d5e6f"
	bob   = "7d3e5f60-1a2b-4c3d-8e4f-5a6b7c8d9e0f"
)

func usersAccess(groups []string, users ...string) domain.Access {
	return domain.Access{Kind: domain.AccessGroups, Groups: groups, Users: users}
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
