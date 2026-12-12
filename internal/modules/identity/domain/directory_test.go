package domain_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

var dirPolicy = domain.GroupPolicy{LoginGroup: "mcp-users", AdminGroup: "mcp-admins"}

func TestEffectiveDisabled(t *testing.T) {
	for _, c := range []struct {
		blocked, active, disabled bool
	}{
		{false, true, false},
		{false, false, true},
		{true, true, true},
		{true, false, true},
	} {
		if got := domain.EffectiveDisabled(c.blocked, c.active); got != c.disabled {
			t.Errorf("EffectiveDisabled(blocked %v, active %v) = %v", c.blocked, c.active, got)
		}
	}
}

func admin(id string) domain.User {
	return domain.User{ID: id, Role: domain.RoleAdmin, Kind: domain.KindPerson, DirectoryActive: true}
}

func member(u domain.User) domain.User {
	u.Role = domain.RoleMember
	return u
}

func TestWouldLeaveNoAdmin(t *testing.T) {
	at := time.Now()
	suspended := admin("s")
	suspended.AccessSuspendedAt = &at
	blocked := admin("b")
	blocked.Blocked = true
	blocked.Disabled = true
	a, b := admin("a"), admin("b2")
	for name, c := range map[string]struct {
		before, after []domain.User
		want          bool
	}{
		"the last admin demoted":           {[]domain.User{a}, []domain.User{member(a)}, true},
		"one of two demoted":               {[]domain.User{a, b}, []domain.User{member(a), b}, false},
		"both of two demoted":              {[]domain.User{a, b}, []domain.User{member(a), member(b)}, true},
		"a suspended admin does not count": {[]domain.User{a, suspended}, []domain.User{member(a), suspended}, true},
		"a blocked admin does not count":   {[]domain.User{a, blocked}, []domain.User{member(a), blocked}, true},
		"no admin before stays allowed":    {[]domain.User{member(a)}, []domain.User{member(a)}, false},
		"nothing at all":                   {nil, nil, false},
	} {
		if got := domain.WouldLeaveNoAdmin(c.before, c.after); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	disabled := a
	disabled.Disabled = true
	if !domain.WouldLeaveNoAdmin([]domain.User{a}, []domain.User{disabled}) {
		t.Fatal("disabling the last admin")
	}
}

func TestDirectoryGroupNames(t *testing.T) {
	got, err := domain.DirectoryGroupNames([]string{" a ", "", "b", "a", "\t"})
	if err != nil || !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := domain.DirectoryGroupNames(nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("nil: %v %v", got, err)
	}
	_, err = domain.DirectoryGroupNames([]string{"a", " LOCAL:ops"})
	if err == nil || err.Code != domain.CodeInvalidInput {
		t.Fatalf("local: %v", err)
	}
}

func TestDirectoryProfile(t *testing.T) {
	if _, _, err := domain.DirectoryProfile("  ", nil); err == nil || err.Code != domain.CodeInvalidInput {
		t.Fatalf("blank: %v", err)
	}
	name, email, err := domain.DirectoryProfile(" Ann ", nil)
	if err != nil || name != "Ann" || email != nil {
		t.Fatalf("%q %v %v", name, email, err)
	}
	blank := "  "
	if _, email, _ := domain.DirectoryProfile("Ann", &blank); email != nil {
		t.Fatalf("blank email: %v", *email)
	}
	addr := " ann@example.com "
	if _, email, _ := domain.DirectoryProfile("Ann", &addr); email == nil || *email != "ann@example.com" {
		t.Fatalf("email %v", email)
	}
}

func TestDirectoryFacts(t *testing.T) {
	if f := domain.DirectoryCreated("s", true); f.Action != "user.create" || !reflect.DeepEqual(f.Meta, map[string]any{"sub": "s", "via": "scim", "active": true}) {
		t.Fatalf("%+v", f)
	}
	if f := domain.DirectoryLinked("s"); f.Action != "user.directory_linked" || !reflect.DeepEqual(f.Meta, map[string]any{"sub": "s"}) {
		t.Fatalf("%+v", f)
	}
}

func TestPlanDirectoryProfile(t *testing.T) {
	old := "a@x"
	u := domain.User{Name: "Ann", Email: &old}
	same := "a@x"
	if after, facts := domain.PlanDirectoryProfile(u, "Ann", &same); facts != nil || after.Name != "Ann" {
		t.Fatalf("unchanged: %+v", facts)
	}
	after, facts := domain.PlanDirectoryProfile(u, "Anna", nil)
	if after.Name != "Anna" || after.Email != nil || len(facts) != 1 || facts[0].Action != "user.profile_changed" ||
		!reflect.DeepEqual(facts[0].Meta["fields"], []string{"name", "email"}) {
		t.Fatalf("%+v %+v", after, facts)
	}
	_, facts = domain.PlanDirectoryProfile(domain.User{Name: "Ann"}, "Ann", &same)
	if !reflect.DeepEqual(facts[0].Meta["fields"], []string{"email"}) {
		t.Fatalf("%+v", facts)
	}
}

func actions(facts []domain.AuditFact) []string {
	out := []string{}
	for _, f := range facts {
		out = append(out, f.Action)
	}
	return out
}

func TestPlanDirectoryGroups(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	u := domain.User{ID: "u", Role: domain.RoleMember, Groups: []string{"mcp-users", "dev"}}

	// Losing the login group suspends, with the role kept member.
	lost, facts := domain.PlanDirectoryGroups(u, []string{"dev"}, dirPolicy, now)
	if lost.AccessSuspendedAt == nil || !lost.AccessSuspendedAt.Equal(now) || lost.Role != domain.RoleMember ||
		!reflect.DeepEqual(actions(facts), []string{"user.groups_changed", "auth.access_suspended"}) ||
		facts[1].Meta["reason"] != "scim" {
		t.Fatalf("lost: %+v %+v", lost, facts)
	}
	// Losing it again (still suspended) writes nothing more.
	if again, facts := domain.PlanDirectoryGroups(lost, []string{"dev"}, dirPolicy, now.Add(time.Hour)); facts != nil || !again.AccessSuspendedAt.Equal(now) {
		t.Fatalf("again: %+v", facts)
	}
	// Regaining it lifts the suspension; the admin group makes an admin.
	back, facts := domain.PlanDirectoryGroups(lost, []string{"mcp-admins"}, dirPolicy, now)
	if back.AccessSuspendedAt != nil || back.Role != domain.RoleAdmin ||
		!reflect.DeepEqual(actions(facts), []string{"user.role_changed", "user.groups_changed", "auth.access_restored"}) ||
		facts[2].Meta["via"] != "scim" {
		t.Fatalf("back: %+v %+v", back, facts)
	}
	// Someone who never had access is not suspended for still having none.
	none, facts := domain.PlanDirectoryGroups(domain.User{Role: domain.RoleMember, Groups: []string{}}, []string{"dev"}, dirPolicy, now)
	if none.AccessSuspendedAt != nil || !reflect.DeepEqual(actions(facts), []string{"user.groups_changed"}) {
		t.Fatalf("none: %+v %+v", none, facts)
	}
	// The same set changes nothing for a person who is not suspended.
	if _, facts := domain.PlanDirectoryGroups(u, []string{"dev", "mcp-users"}, dirPolicy, now); facts != nil {
		t.Fatalf("same: %+v", facts)
	}
	// Suspended before the link (a refused sign-in) while the stored groups already give access: a
	// set that gives access lifts it, though no access was gained (no stuck suspension).
	earlier := now.Add(-time.Hour)
	stuck := domain.User{ID: "s", Role: domain.RoleMember, Groups: []string{"mcp-users"}, AccessSuspendedAt: &earlier}
	for _, groups := range [][]string{{"mcp-users"}, {"mcp-users", "dev"}} {
		lifted, facts := domain.PlanDirectoryGroups(stuck, groups, dirPolicy, now)
		got := actions(facts)
		if lifted.AccessSuspendedAt != nil || len(got) == 0 || got[len(got)-1] != "auth.access_restored" || facts[len(facts)-1].Meta["via"] != "scim" {
			t.Fatalf("stuck %v: %+v %+v", groups, lifted, facts)
		}
	}
}

func TestPlanDirectoryActive(t *testing.T) {
	u := domain.User{DirectoryActive: true}
	off, change, facts := domain.PlanDirectoryActive(u, false)
	if change != domain.ActiveDisables || !off.Disabled || off.DirectoryActive ||
		!reflect.DeepEqual(actions(facts), []string{"user.disable"}) || facts[0].Meta["via"] != "scim" {
		t.Fatalf("off: %+v %v %+v", off, change, facts)
	}
	on, change, facts := domain.PlanDirectoryActive(off, true)
	if change != domain.ActiveEnables || on.Disabled || !on.DirectoryActive ||
		!reflect.DeepEqual(actions(facts), []string{"user.enable"}) || facts[0].Meta["via"] != "scim" {
		t.Fatalf("on: %+v %v %+v", on, change, facts)
	}
	if _, change, facts := domain.PlanDirectoryActive(on, true); change != domain.ActiveUnchanged || facts != nil {
		t.Fatalf("repeat: %v %+v", change, facts)
	}
	// A block holds: the directory's true does not enable, its false changes nothing visible.
	blocked := domain.User{Blocked: true, Disabled: true, DirectoryActive: false}
	if after, change, _ := domain.PlanDirectoryActive(blocked, true); change != domain.ActiveUnchanged || !after.Disabled || !after.DirectoryActive {
		t.Fatalf("blocked: %+v %v", after, change)
	}
}

func TestPlanDirectoryLink(t *testing.T) {
	// An enabled person linked as inactive is disabled now.
	off, change, facts := domain.PlanDirectoryLink(domain.User{DirectoryActive: true}, false)
	if change != domain.ActiveDisables || !off.Disabled || off.DirectoryActive || !off.DirectoryManaged || off.Blocked ||
		!reflect.DeepEqual(actions(facts), []string{"user.disable"}) {
		t.Fatalf("inactive: %+v %v %+v", off, change, facts)
	}
	// An admin's earlier disable becomes a block: linking as active does not enable.
	kept, change, facts := domain.PlanDirectoryLink(domain.User{Disabled: true, DirectoryActive: true}, true)
	if change != domain.ActiveUnchanged || !kept.Disabled || !kept.Blocked || facts != nil {
		t.Fatalf("disabled: %+v %v %+v", kept, change, facts)
	}
	// An enabled person linked as active stays as they are.
	on, change, _ := domain.PlanDirectoryLink(domain.User{DirectoryActive: true}, true)
	if change != domain.ActiveUnchanged || on.Disabled || on.Blocked || !on.DirectoryManaged {
		t.Fatalf("active: %+v %v", on, change)
	}
}

func TestPlanBlock(t *testing.T) {
	// Blocking an enabled person disables them; unblocking lifts only the block.
	on := domain.User{DirectoryManaged: true, DirectoryActive: true}
	blocked, change := domain.PlanBlock(on, true)
	if change != domain.ActiveDisables || !blocked.Blocked || !blocked.Disabled {
		t.Fatalf("block: %+v %v", blocked, change)
	}
	if again, change := domain.PlanBlock(blocked, true); change != domain.ActiveUnchanged || !again.Disabled {
		t.Fatalf("repeat: %+v %v", again, change)
	}
	if lifted, change := domain.PlanBlock(blocked, false); change != domain.ActiveEnables || lifted.Blocked || lifted.Disabled {
		t.Fatalf("unblock: %+v %v", lifted, change)
	}
	// The directory deactivated them too: each source lifts only itself.
	both := domain.User{DirectoryManaged: true, DirectoryActive: false, Disabled: true}
	both, change = domain.PlanBlock(both, true)
	if change != domain.ActiveUnchanged || !both.Blocked || !both.Disabled {
		t.Fatalf("block a deactivated person: %+v %v", both, change)
	}
	still, change := domain.PlanBlock(both, false)
	if change != domain.ActiveUnchanged || still.Blocked || !still.Disabled {
		t.Fatalf("unblock while deactivated: %+v %v", still, change)
	}
	if _, change, _ := domain.PlanDirectoryActive(both, true); change != domain.ActiveUnchanged {
		t.Fatalf("directory active while blocked: %v", change)
	}
}

func TestDirectoryManagedRefusal(t *testing.T) {
	e := domain.ErrDirectoryManaged()
	if e.Code != "directory_managed" || e.Message != "managed by the identity provider: change it there" {
		t.Fatalf("%+v", e.DomainError)
	}
}

func TestSignInAccess(t *testing.T) {
	claim := []string{"mcp-admins"}
	// Unknown and unlinked people: the claim decides.
	if role, ok := domain.SignInAccess(nil, claim, dirPolicy, true); !ok || role != domain.RoleAdmin {
		t.Fatalf("unknown: %v %v", role, ok)
	}
	plain := &domain.User{Groups: []string{"mcp-users"}, Role: domain.RoleMember}
	if role, ok := domain.SignInAccess(plain, claim, dirPolicy, true); !ok || role != domain.RoleAdmin {
		t.Fatalf("unlinked: %v %v", role, ok)
	}
	// A linked person: the stored groups decide, whatever the claim says, and give the role.
	linked := &domain.User{DirectoryManaged: true, DirectoryGroupsSet: true, Groups: []string{"mcp-users"}, Role: domain.RoleMember}
	if role, ok := domain.SignInAccess(linked, claim, dirPolicy, true); !ok || role != domain.RoleMember {
		t.Fatalf("linked: %v %v", role, ok)
	}
	// The role follows the stored groups under the current policy, never a stale stored role.
	stale := &domain.User{DirectoryManaged: true, DirectoryGroupsSet: true, Groups: []string{"mcp-users", "old-admins"}, Role: domain.RoleAdmin}
	if role, ok := domain.SignInAccess(stale, claim, dirPolicy, true); !ok || role != domain.RoleMember {
		t.Fatalf("stale admin: %v %v", role, ok)
	}
	promoted := &domain.User{DirectoryManaged: true, DirectoryGroupsSet: true, Groups: []string{"mcp-admins"}, Role: domain.RoleMember}
	if role, ok := domain.SignInAccess(promoted, nil, dirPolicy, true); !ok || role != domain.RoleAdmin {
		t.Fatalf("admin group: %v %v", role, ok)
	}
	outside := &domain.User{DirectoryManaged: true, DirectoryGroupsSet: true, Groups: []string{"dev"}, Role: domain.RoleMember}
	if _, ok := domain.SignInAccess(outside, claim, dirPolicy, true); ok {
		t.Fatal("linked outside the login group let in by the claim")
	}
	// With the directory mode off a linked person is judged on the claim, as anyone; a suspension
	// is the sign-in's to lift.
	if role, ok := domain.SignInAccess(outside, claim, dirPolicy, false); !ok || role != domain.RoleAdmin {
		t.Fatalf("mode off: %v %v", role, ok)
	}
	at := time.Unix(0, 0)
	suspended := &domain.User{DirectoryManaged: true, DirectoryGroupsSet: true, Groups: []string{"mcp-users"}, AccessSuspendedAt: &at}
	if _, ok := domain.SignInAccess(suspended, claim, dirPolicy, true); ok {
		t.Fatal("mode on: a suspended linked person let in")
	}
	if role, ok := domain.SignInAccess(suspended, claim, dirPolicy, false); !ok || role != domain.RoleAdmin {
		t.Fatalf("mode off, suspended: %v %v", role, ok)
	}
}

func TestSignInAccessBeforeTheFirstGroupPush(t *testing.T) {
	// An adopted person whose groups the directory has not set yet: the claim decides, as for an
	// unlinked person, so an admin who left the admin group is demoted at the next sign-in.
	adopted := &domain.User{DirectoryManaged: true, Groups: []string{"mcp-admins"}, Role: domain.RoleAdmin}
	if role, ok := domain.SignInAccess(adopted, []string{"mcp-users"}, dirPolicy, true); !ok || role != domain.RoleMember {
		t.Fatalf("adopted, claim without the admin group: %v %v", role, ok)
	}
	if _, ok := domain.SignInAccess(adopted, []string{"dev"}, dirPolicy, true); ok {
		t.Fatal("adopted, claim outside the login group let in")
	}
	at := time.Unix(0, 0)
	suspended := &domain.User{DirectoryManaged: true, Groups: []string{"dev"}, AccessSuspendedAt: &at}
	if role, ok := domain.SignInAccess(suspended, []string{"mcp-users"}, dirPolicy, true); !ok || role != domain.RoleMember {
		t.Fatalf("adopted, suspended by a sign-in: %v %v", role, ok)
	}
	if domain.DirectoryOwnsGroups(adopted, true) {
		t.Fatal("groups owned before the first push")
	}
	pushed := &domain.User{DirectoryManaged: true, DirectoryGroupsSet: true}
	if !domain.DirectoryOwnsGroups(pushed, true) || domain.DirectoryOwnsGroups(pushed, false) || domain.DirectoryOwnsGroups(nil, true) {
		t.Fatal("DirectoryOwnsGroups")
	}
	if domain.DirectoryOwnsGroups(&domain.User{DirectoryGroupsSet: true}, true) {
		t.Fatal("an unlinked person's groups owned by the directory")
	}
}

func TestTheGroupMarker(t *testing.T) {
	// Setting the groups (also to none) marks them the directory's; linking starts unmarked.
	u := domain.User{DirectoryManaged: true, Role: domain.RoleMember, Groups: []string{}}
	if got, _ := domain.PlanDirectoryGroups(u, []string{}, dirPolicy, time.Unix(0, 0)); !got.DirectoryGroupsSet {
		t.Fatal("an empty push left the marker unset")
	}
	linked, _, _ := domain.PlanDirectoryLink(domain.User{DirectoryActive: true, DirectoryGroupsSet: true}, true)
	if linked.DirectoryGroupsSet {
		t.Fatal("a link kept the marker")
	}
}

func TestIDPOwns(t *testing.T) {
	linked := &domain.User{DirectoryManaged: true}
	plain := &domain.User{}
	for _, c := range []struct {
		name string
		u    *domain.User
		mode bool
		want bool
	}{
		{"nobody, mode on", nil, true, false},
		{"nobody, mode off", nil, false, false},
		{"unlinked, mode on", plain, true, false},
		{"unlinked, mode off", plain, false, false},
		{"linked, mode on", linked, true, true},
		{"linked, mode off", linked, false, false},
	} {
		if got := domain.IDPOwns(c.u, c.mode); got != c.want {
			t.Errorf("%s: IDPOwns = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDirectoryUnlinked(t *testing.T) {
	f := domain.DirectoryUnlinked("oid-1")
	if f.Action != "user.directory_unlinked" || len(f.Meta) != 1 || f.Meta["sub"] != "oid-1" {
		t.Fatalf("%+v", f)
	}
	if domain.NotLinkedMessage != "user is not linked to the identity provider" {
		t.Fatal(domain.NotLinkedMessage)
	}
}
