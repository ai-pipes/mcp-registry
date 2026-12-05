//go:build compat

package compat_test

// Local groups (decided local-groups): groups the gateway keeps itself, named local:<words>, whose
// members get the name among their groups, so server access lists name it like a provider group.
// Admins manage them under /api/groups, the operator adds a person with create-user --group, and a
// local: name from the identity provider's claim or among a service account's groups is not a
// group (it could otherwise be forged at the provider). The reference (2.2.1) knows none of it:
// /api/groups is an unknown path, --group a bad invocation, and a local: name from the claim is a
// group like any other.

import (
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

type localGroupBody struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Members []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Kind string `json:"kind"`
	} `json:"members"`
	CreatedAt string `json:"createdAt"`
}

// TestLocalGroups: the subtests are steps of one scenario (one group, one member); run the test as
// a whole.
func TestLocalGroups(t *testing.T) {
	idp := fakes.StartIdP(t)
	s := harness.Start(t, harness.Options{OIDC: idp})
	admin := s.Admin(t)
	adminID := whoami(t, admin).UserID
	fixed := s.Fixed(harness.DevLocalGroups)

	up := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo")})
	slug := harness.Unique("lg")
	catalogRegister(t, admin, fakes.ServerInput(up, slug, "none", fakes.WithGroups("local:ops")))
	ref := slug + ".echo"

	memberSub := harness.Unique("lg-member")
	member := s.Member(t, memberSub)
	memberID := whoami(t, member).UserID
	// visible reports whether the person of token sees the server in list_servers, and checks that
	// call_tool agrees (a refusal is the usual "not available" text).
	visible := func(t *testing.T, who string, token string) bool {
		t.Helper()
		sess := s.MCP(t, token)
		listed := catalogListedHas(catalogListServers(t, sess), slug)
		res := catalogCallMCP(t, sess, "call_tool", map[string]any{"tool": ref, "arguments": map[string]any{}})
		if listed == res.IsError {
			t.Fatalf("%s: list_servers lists the server %v, call_tool refused %v (%s)", who, listed, res.IsError, catalogText(res))
		}
		if res.IsError && catalogText(res) != catalogNotAvailable(ref) {
			t.Fatalf("%s: call_tool refusal %q", who, catalogText(res))
		}
		return listed
	}
	memberToken := member.Token(t, "lg")
	var groupID string

	t.Run("an admin creates a local group and makes the member a member: the server opens to them", func(t *testing.T) {
		r := admin.Do(t, "POST", "/api/groups", map[string]string{"name": " LOCAL:Ops "})
		if !fixed {
			if r.Status != 404 {
				t.Fatalf("POST /api/groups on the reference: %d %s", r.Status, r.Body)
			}
			if visible(t, "the member", memberToken) {
				t.Fatal("the reference opened a local: group's server to a member")
			}
			return
		}
		if r.Status != 201 {
			t.Fatalf("POST /api/groups: %d %s", r.Status, r.Body)
		}
		var g localGroupBody
		r.JSON(t, "LocalGroup", &g)
		if g.Name != "local:ops" || g.ID == "" || len(g.Members) != 0 {
			t.Fatalf("created: %s", r.Body)
		}
		groupID = g.ID
		if again := admin.Do(t, "POST", "/api/groups", map[string]string{"name": "local:ops"}); again.Status != 409 ||
			errorCode(t, again) != `group_exists|a group named "local:ops" already exists` {
			t.Fatalf("a repeat: %d %s", again.Status, again.Body)
		}
		if bad := admin.Do(t, "POST", "/api/groups", map[string]string{"name": "ops"}); bad.Status != 422 ||
			errorCode(t, bad) != "invalid_input|group name must be local:<lowercase-words-with-dashes>" {
			t.Fatalf("a bad name: %d %s", bad.Status, bad.Body)
		}
		if visible(t, "the member before joining", memberToken) {
			t.Fatal("the server is open to a member outside the group")
		}
		if r := admin.Do(t, "PUT", "/api/groups/"+groupID+"/members", map[string]any{"userIds": []string{memberID}}); r.Status != 204 {
			t.Fatalf("PUT members: %d %s", r.Status, r.Body)
		}
		if !visible(t, "the member", memberToken) {
			t.Fatal("the group's member does not see the server")
		}
		if me := whoami(t, member); !slices.Contains(me.Groups, "local:ops") {
			t.Fatalf("/api/auth/me groups %v", me.Groups)
		}
		var list []localGroupBody
		admin.Do(t, "GET", "/api/groups", nil).JSON(t, "LocalGroupList", &list)
		if len(list) != 1 || list[0].ID != groupID || len(list[0].Members) != 1 || list[0].Members[0].ID != memberID || list[0].Members[0].Kind != "person" {
			t.Fatalf("GET /api/groups: %+v", list)
		}
		var known []string
		admin.Do(t, "GET", "/api/groups/known", nil).JSON(t, "KnownGroups", &known)
		if !slices.Contains(known, "local:ops") || !slices.IsSorted(known) {
			t.Fatalf("known groups %v", known)
		}
		if e := cliAudit(t, s, "group.create", groupID); len(e) != 1 || !ptrIs(e[0].ActorID, adminID) {
			t.Fatalf("group.create audit %+v", e)
		} else {
			cliMetaIs(t, e[0], `{"name":"local:ops"}`)
		}
		if e := cliAudit(t, s, "group.members", groupID); len(e) != 1 || !ptrIs(e[0].ActorID, adminID) {
			t.Fatalf("group.members audit %+v", e)
		} else {
			cliMetaIs(t, e[0], `{"added":["`+memberID+`"],"name":"local:ops","removed":[]}`)
		}
	})

	t.Run("a member is refused on every route", func(t *testing.T) {
		for _, c := range []struct{ method, path string }{
			{"GET", "/api/groups"}, {"POST", "/api/groups"}, {"GET", "/api/groups/known"},
		} {
			r := member.Do(t, c.method, c.path, map[string]string{"name": "local:x"})
			if fixed && (r.Status != 403 || errorCode(t, r) != "forbidden|admin only") {
				t.Fatalf("%s %s: %d %s", c.method, c.path, r.Status, r.Body)
			}
			if !fixed && r.Status != 404 {
				t.Fatalf("%s %s on the reference: %d %s", c.method, c.path, r.Status, r.Body)
			}
		}
	})

	t.Run("create-user --group adds the person to a local group", func(t *testing.T) {
		sub := harness.Unique("lg-cli")
		r := s.CLI(t, "", "create-user", "--sub", sub, "--name", "Cli Person", "--group", "local:ops")
		if !fixed {
			cliExpectUsage(t, "create-user --group on the reference", r)
			if r.Code != 2 {
				t.Fatalf("create-user --group: %+v", r)
			}
			return
		}
		if r.Code != 0 || !strings.HasPrefix(r.Stdout, "created member \"Cli Person\" (sub "+sub+", id ") {
			t.Fatalf("create-user --group: %+v", r)
		}
		person := cliSignIn(t, s, sub, "Cli Person", false) // a run without --group leaves the membership
		if !visible(t, "the person create-user added", person.Token(t, "cli")) {
			t.Fatal("create-user --group did not open the group's server")
		}
		if bad := s.CLI(t, "", "create-user", "--sub", sub, "--name", "Cli Person", "--group", "ops"); bad.Code != 2 ||
			!strings.HasPrefix(bad.Stderr, "error: --group must be local:<lowercase-words-with-dashes>\n") {
			t.Fatalf("a bad --group: %+v", bad)
		}
	})

	t.Run("a local: name in the provider's claim is not a group", func(t *testing.T) {
		sub := harness.Unique("lg-idp")
		first := loginViaIDP(t, s, idp, identityLoginPerson(sub, "Ida", "mcp-users"))
		id := whoami(t, first).UserID
		c := loginViaIDP(t, s, idp, identityLoginPerson(sub, "Ida", "mcp-users", "local:ops"))
		me := whoami(t, c)
		var stored []string
		if err := s.DB.QueryRow(t.Context(), `select groups from identity.users where id = $1::uuid`, id).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		seen := visible(t, "the person whose claim names local:ops", c.Token(t, "idp"))
		if fixed {
			if slices.Contains(me.Groups, "local:ops") || slices.Contains(stored, "local:ops") || seen {
				t.Fatalf("the claim's local:ops counted: me %v, stored %v, sees the server %v", me.Groups, stored, seen)
			}
		} else if !slices.Contains(me.Groups, "local:ops") || !slices.Contains(stored, "local:ops") || !seen {
			t.Fatalf("on the reference the claim's local:ops is a group: me %v, stored %v, sees the server %v", me.Groups, stored, seen)
		}
		// The dropped name is no change of the person's groups (audit-login-changes).
		if e := cliAudit(t, s, "user.groups_changed", id); fixed && len(e) != 0 {
			t.Fatalf("user.groups_changed for a dropped local: name: %+v", e)
		}
	})

	t.Run("a service account's groups take no local: name", func(t *testing.T) {
		name := harness.Unique("Lg Bot")
		sub := "svc-" + strings.ReplaceAll(strings.ToLower(name), " ", "-")
		cliOK(t, s, "", "create-service-account", "--name", name, "--group", "ops", "--group", "local:ops")
		var id string
		var groups []string
		if err := s.DB.QueryRow(t.Context(), `select id::text, groups from identity.users where oidc_sub = $1`, sub).Scan(&id, &groups); err != nil {
			t.Fatal(err)
		}
		r := admin.Do(t, "PUT", "/api/users/"+id+"/groups", map[string]any{"groups": []string{"dev", "local:ops"}})
		if fixed {
			if !slices.Equal(groups, []string{"ops"}) {
				t.Fatalf("create-service-account stored %v", groups)
			}
			if r.Status != 422 || errorCode(t, r) != "invalid_request|groups: local groups are managed under /admin/groups" {
				t.Fatalf("PUT groups with a local: name: %d %s", r.Status, r.Body)
			}
			return
		}
		if !slices.Equal(groups, []string{"ops", "local:ops"}) || r.Status != 204 {
			t.Fatalf("on the reference: stored %v, PUT groups %d %s", groups, r.Status, r.Body)
		}
	})

	t.Run("leaving the group, and deleting it, closes the server", func(t *testing.T) {
		if !fixed {
			return
		}
		if r := admin.Do(t, "PUT", "/api/groups/"+groupID+"/members", map[string]any{"userIds": []string{}}); r.Status != 204 {
			t.Fatalf("PUT members: %d %s", r.Status, r.Body)
		}
		if visible(t, "the member after leaving", memberToken) {
			t.Fatal("a member removed from the group still sees the server")
		}
		if r := admin.Do(t, "PUT", "/api/groups/"+groupID+"/members", map[string]any{"userIds": []string{memberID}}); r.Status != 204 {
			t.Fatalf("PUT members: %d %s", r.Status, r.Body)
		}
		if r := admin.Do(t, "DELETE", "/api/groups/"+groupID, nil); r.Status != 204 {
			t.Fatalf("DELETE: %d %s", r.Status, r.Body)
		}
		if visible(t, "the member after the delete", memberToken) {
			t.Fatal("a deleted group still opens the server")
		}
		if r := admin.Do(t, "DELETE", "/api/groups/"+groupID, nil); r.Status != 404 || errorCode(t, r) != "not_found|group not found" {
			t.Fatalf("DELETE again: %d %s", r.Status, r.Body)
		}
		if e := cliAudit(t, s, "group.delete", groupID); len(e) != 1 {
			t.Fatalf("group.delete audit %+v", e)
		} else {
			cliMetaIs(t, e[0], `{"name":"local:ops"}`)
		}
	})
}
