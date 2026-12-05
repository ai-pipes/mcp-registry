//go:build compat

package compat_test

// Access for named people (decided access-users): a server's access may name people by user id
// (access.users) besides groups, so an admin can open a server to one person without a group for
// them. groups may then be empty; an id nobody has is refused. The reference (2.2.1) knows only
// groups: it ignores access.users and refuses groups [].

import (
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// TestCatalogAccessUsers: the subtests are steps of one scenario (one server, two members); run
// the test as a whole.
func TestCatalogAccessUsers(t *testing.T) {
	s := harness.Start(t, harness.Options{})
	admin := s.Admin(t)
	fixed := s.Fixed(harness.DevAccessUsers)
	view := harness.ContractFor(s, "ServerView", harness.DevAccessUsers)

	up := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo")})
	named := s.Member(t, harness.Unique("au-named"))
	namedID := whoami(t, named).UserID
	other := s.Member(t, harness.Unique("au-other"))
	namedToken, otherToken := named.Token(t, "au"), other.Token(t, "au")
	slug := harness.Unique("au")
	ref := slug + ".echo"
	const ghost = "11111111-2222-4333-8444-555555555555"

	// visible reports whether the person of token sees the server in list_servers and in the web
	// catalog, and checks that call_tool agrees (a refusal is the usual "not available" text).
	visible := func(t *testing.T, who string, c *harness.Client, token string) bool {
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
		if inCatalog := catalogHas(catalogCatalog(t, c), slug); inCatalog != listed {
			t.Fatalf("%s: /api/catalog has the server %v, list_servers %v", who, inCatalog, listed)
		}
		return listed
	}
	body := fakes.ServerInput(up, slug, "none")
	body["access"] = map[string]any{"kind": "groups", "groups": []string{}, "users": []string{strings.ToUpper(namedID)}}

	t.Run("a server granted to one person: they see and call it, another member does not", func(t *testing.T) {
		r := admin.Do(t, "POST", "/api/servers", body)
		if !fixed {
			// The reference reads only groups: [] is refused by the contract.
			if r.Status != 422 {
				t.Fatalf("POST on the reference: %d %s", r.Status, r.Body)
			}
			if got := errorCode(t, r); got != "invalid_request|access.groups: must have 1-100 items" {
				t.Fatalf("POST on the reference: %s", got)
			}
			// Beside a group, access.users is ignored: the server is created for the group alone.
			body["access"] = map[string]any{"kind": "groups", "groups": []string{"au-nobody"}, "users": []string{namedID}}
			r = admin.Do(t, "POST", "/api/servers", body)
			if r.Status != 201 {
				t.Fatalf("POST with a group on the reference: %d %s", r.Status, r.Body)
			}
			var v catalogView
			r.JSON(t, view, &v)
			if want := map[string]any{"kind": "groups", "groups": []any{"au-nobody"}}; !reflect.DeepEqual(v.Access, want) {
				t.Fatalf("access on the reference: %v", v.Access)
			}
			if visible(t, "the named member on the reference", named, namedToken) {
				t.Fatal("the reference opened the server to a person by id")
			}
			return
		}
		if r.Status != 201 {
			t.Fatalf("POST: %d %s", r.Status, r.Body)
		}
		var v catalogView
		r.JSON(t, view, &v)
		if want := map[string]any{"kind": "groups", "groups": []any{}, "users": []any{namedID}}; !reflect.DeepEqual(v.Access, want) {
			t.Fatalf("access: %v", v.Access)
		}
		if got := catalogGet(t, admin, slug); !reflect.DeepEqual(got.Access, v.Access) {
			t.Fatalf("GET access: %v", got.Access)
		}
		var list []catalogView
		admin.Do(t, "GET", "/api/servers", nil).JSON(t, harness.ContractFor(s, "ServerList", harness.DevAccessUsers), &list)
		if !visible(t, "the named member", named, namedToken) {
			t.Fatal("the named member does not see the server")
		}
		if visible(t, "another member", other, otherToken) {
			t.Fatal("another member sees the server")
		}
	})

	t.Run("an unknown person is refused and changes nothing", func(t *testing.T) {
		if !fixed {
			return // the reference has no people to refuse (the first step proved it ignores them)
		}
		before := catalogGet(t, admin, slug)
		r := admin.Do(t, "PUT", "/api/servers/"+slug, catalogPutBody(before, func(b map[string]any) {
			b["access"] = map[string]any{"kind": "groups", "groups": []string{}, "users": []string{namedID, ghost}}
		}))
		catalogExpectError(t, "PUT with an unknown person", r, 422, "invalid_access|unknown user "+ghost)
		if got := catalogGet(t, admin, slug); !reflect.DeepEqual(got, before) {
			t.Fatalf("a refused update changed the server: %+v", got)
		}
		malformed := fakes.ServerInput(up, harness.Unique("au-bad"), "none")
		malformed["access"] = map[string]any{"kind": "groups", "groups": []string{}, "users": []string{"not-a-uuid"}}
		r = admin.Do(t, "POST", "/api/servers", malformed)
		if r.Status != 422 || !strings.HasPrefix(errorCode(t, r), "invalid_request|access.users.0: ") {
			t.Fatalf("POST with a malformed id: %d %s", r.Status, r.Body)
		}
	})

	t.Run("taking the person off closes the server to them", func(t *testing.T) {
		if !fixed {
			return // the reference granted nobody by id
		}
		before := catalogGet(t, admin, slug)
		r := admin.Do(t, "PUT", "/api/servers/"+slug, catalogPutBody(before, func(b map[string]any) {
			b["access"] = map[string]any{"kind": "groups", "groups": []string{"au-nobody"}, "users": []string{}}
		}))
		if r.Status != 200 {
			t.Fatalf("PUT: %d %s", r.Status, r.Body)
		}
		var v catalogView
		r.JSON(t, view, &v)
		if want := map[string]any{"kind": "groups", "groups": []any{"au-nobody"}}; !reflect.DeepEqual(v.Access, want) {
			t.Fatalf("access without people: %v", v.Access)
		}
		if visible(t, "the member taken off", named, namedToken) {
			t.Fatal("the member taken off still sees the server")
		}
	})
}
