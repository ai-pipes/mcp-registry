package kernel_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

const (
	alice = "0b9f7c1e-2d4a-4c6b-9e8f-1a2b3c4d5e6f"
	bob   = "7d3e5f60-1a2b-4c3d-8e4f-5a6b7c8d9e0f"
)

func groupsAccess(g ...string) kernel.Access {
	return kernel.Access{Kind: kernel.AccessGroups, Groups: g}
}

func usersAccess(groups []string, users ...string) kernel.Access {
	return kernel.Access{Kind: kernel.AccessGroups, Groups: groups, Users: users}
}

func wantMsg(t *testing.T, err error, code, msg string) {
	t.Helper()
	var de *kernel.DomainError
	if !errors.As(err, &de) || de.Code != code || de.Message != msg {
		t.Fatalf("got %v, want %s: %s", err, code, msg)
	}
}

func TestParseAccess(t *testing.T) {
	got, err := kernel.ParseAccess(kernel.Access{Kind: kernel.AccessAll, Groups: []string{"ignored"}})
	if err != nil || !reflect.DeepEqual(got, kernel.Access{Kind: kernel.AccessAll}) {
		t.Fatalf("all: %+v %v", got, err)
	}
	got, err = kernel.ParseAccess(groupsAccess(" dev ", "dev", "ops", "\u00a0ops\ufeff"))
	if err != nil || !reflect.DeepEqual(got, groupsAccess("dev", "ops")) {
		t.Fatalf("trim and dedupe: %+v %v", got, err)
	}
	for _, g := range [][]string{nil, {}} {
		_, err := kernel.ParseAccess(groupsAccess(g...))
		wantMsg(t, err, "invalid_access", "list at least one group or person")
	}
	for _, g := range [][]string{{" "}, {"dev", ""}} {
		_, err := kernel.ParseAccess(groupsAccess(g...))
		wantMsg(t, err, "invalid_access", "list at least one non-empty group")
	}
	_, err = kernel.ParseAccess(kernel.Access{Kind: "x"})
	wantMsg(t, err, "invalid_access", "unknown access kind")
}

func TestParseAccessRefusesNUL(t *testing.T) {
	_, err := kernel.ParseAccess(groupsAccess("dev\x00ops"))
	wantMsg(t, err, "invalid_access", "group names must not contain a NUL character")
	// A NUL after trimming is still a NUL; a lone NUL is not blank, so the NUL message wins.
	_, err = kernel.ParseAccess(groupsAccess(" \x00 "))
	wantMsg(t, err, "invalid_access", "group names must not contain a NUL character")
}

func TestAccessEqual(t *testing.T) {
	if !groupsAccess("a", "b").Equal(groupsAccess("a", "b")) {
		t.Fatal("same")
	}
	if groupsAccess("a", "b").Equal(groupsAccess("b", "a")) {
		t.Fatal("group order is significant")
	}
	if (kernel.Access{Kind: kernel.AccessAll}).Equal(groupsAccess("a")) {
		t.Fatal("kinds differ")
	}
	if !(kernel.Access{Kind: kernel.AccessAll}).Equal(kernel.Access{Kind: kernel.AccessAll}) {
		t.Fatal("all equals all")
	}
}

func TestParseAccessCopies(t *testing.T) {
	in := []string{"b", "a"}
	got, err := kernel.ParseAccess(kernel.Access{Kind: kernel.AccessGroups, Groups: in})
	if err != nil {
		t.Fatal(err)
	}
	in[0] = "changed"
	if got.Groups[0] != "b" {
		t.Fatal("shares the input slice")
	}
}

// A server may be granted to named people: people alone are enough, repeats are dropped (the
// first kept, ids in lower case), and an id that is not a UUID or a list over 100 is refused.
func TestParseAccessWithUsers(t *testing.T) {
	got, err := kernel.ParseAccess(usersAccess(nil, alice))
	if err != nil || !reflect.DeepEqual(got, usersAccess([]string{}, alice)) {
		t.Fatalf("people alone: %+v %v", got, err)
	}
	got, err = kernel.ParseAccess(usersAccess([]string{"dev"}, bob, " "+alice+" ", strings.ToUpper(bob)))
	if err != nil || !reflect.DeepEqual(got, usersAccess([]string{"dev"}, bob, alice)) {
		t.Fatalf("dedupe: %+v %v", got, err)
	}
	_, err = kernel.ParseAccess(usersAccess([]string{}))
	wantMsg(t, err, "invalid_access", "list at least one group or person")
	for _, bad := range []string{"", "alice", "0b9f7c1e2d4a4c6b9e8f1a2b3c4d5e6f", alice + "0", "0b9f7c1e-2d4a-4c6b-9e8f-1a2b3c4d5e6g"} {
		_, err = kernel.ParseAccess(usersAccess([]string{"dev"}, alice, bad))
		wantMsg(t, err, "invalid_access", "invalid user id \""+bad+"\"")
	}
	many := make([]string, 101)
	for i := range many {
		many[i] = fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
	}
	_, err = kernel.ParseAccess(usersAccess(nil, many...))
	wantMsg(t, err, "invalid_access", "list at most 100 people")
	if got, err := kernel.ParseAccess(usersAccess(nil, many[:100]...)); err != nil || len(got.Users) != 100 {
		t.Fatalf("100 people: %d %v", len(got.Users), err)
	}
	// Access to all keeps no people.
	got, err = kernel.ParseAccess(kernel.Access{Kind: kernel.AccessAll, Users: []string{alice}})
	if err != nil || !reflect.DeepEqual(got, kernel.Access{Kind: kernel.AccessAll}) {
		t.Fatalf("all: %+v %v", got, err)
	}
	// No people is nil, so an access without them compares and stores as before.
	got, err = kernel.ParseAccess(usersAccess([]string{"dev"}))
	if err != nil || got.Users != nil {
		t.Fatalf("no people: %+v %v", got, err)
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

func TestAccessAllows(t *testing.T) {
	cases := []struct {
		name  string
		a     kernel.Access
		actor kernel.Actor
		want  bool
	}{
		{"admin", usersAccess([]string{"x"}), kernel.Actor{Admin: true}, true},
		{"all", kernel.Access{Kind: kernel.AccessAll}, kernel.Actor{UserID: "u"}, true},
		{"group", groupsAccess("dev"), kernel.Actor{Groups: []string{"ops", "dev"}}, true},
		{"user", usersAccess(nil, alice), kernel.Actor{UserID: alice}, true},
		{"none", groupsAccess("dev"), kernel.Actor{UserID: "u", Groups: []string{"ops"}}, false},
		{"empty user id never matches", usersAccess(nil, ""), kernel.Actor{}, false},
	}
	for _, c := range cases {
		if got := c.a.Allows(c.actor); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestAccessReasons(t *testing.T) {
	reason := func(k kernel.AccessReasonKind) kernel.AccessReason { return kernel.AccessReason{Kind: k} }
	group := func(g string) kernel.AccessReason {
		return kernel.AccessReason{Kind: kernel.ReasonGroup, Group: g}
	}
	cases := []struct {
		name  string
		a     kernel.Access
		actor kernel.Actor
		want  []kernel.AccessReason
	}{
		{"an admin outside the lists", groupsAccess("dev"), kernel.Actor{UserID: "u", Admin: true}, []kernel.AccessReason{reason(kernel.ReasonAdmin)}},
		{"an admin in a listed group", groupsAccess("dev"), kernel.Actor{Groups: []string{"dev"}, Admin: true}, []kernel.AccessReason{reason(kernel.ReasonAdmin), group("dev")}},
		{"open to all", kernel.Access{Kind: kernel.AccessAll}, kernel.Actor{UserID: "u", Groups: []string{"dev"}}, []kernel.AccessReason{reason(kernel.ReasonEveryone)}},
		{"every matching group, once", groupsAccess("dev", "ops", "qa"), kernel.Actor{Groups: []string{"ops", "x", "dev", "ops"}}, []kernel.AccessReason{group("ops"), group("dev")}},
		{"by name and by group", usersAccess([]string{"dev"}, alice), kernel.Actor{UserID: alice, Groups: []string{"dev"}}, []kernel.AccessReason{reason(kernel.ReasonNamed), group("dev")}},
		{"nobody", groupsAccess("dev"), kernel.Actor{UserID: "u", Groups: []string{"ops"}}, nil},
		{"an empty user id is never named", usersAccess(nil, ""), kernel.Actor{}, nil},
	}
	for _, c := range cases {
		if got := c.a.Reasons(c.actor); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
		if c.a.Allows(c.actor) != (len(c.want) > 0) {
			t.Errorf("%s: Allows disagrees with its reasons", c.name)
		}
	}
}
