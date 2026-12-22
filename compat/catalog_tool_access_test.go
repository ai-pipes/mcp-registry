//go:build compat

package compat_test

// Access rules of single tools and the setting for new tools (deviation tool-access). The reference
// knows neither: its routes for several tools do not exist and it drops the field newTools.

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// TestCatalogToolAccess: the subtests are steps of one scenario; run the test as a whole.
func TestCatalogToolAccess(t *testing.T) {
	s := harness.Start(t, harness.Options{})
	admin := s.Admin(t)
	up := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("alpha", "beta", "gamma")})
	slug := harness.Unique("ta")
	catalogRegister(t, admin, fakes.ServerInput(up, slug, "none"))
	catalogWaitDocs(t, s, slug, 3)
	base := "/api/servers/" + slug + "/tools"
	rule := map[string]any{"kind": "groups", "groups": []string{"ta-ops"}, "users": []string{}}

	if !s.Fixed(harness.DevToolAccess) {
		for _, path := range []string{base + "/access", base + "/hidden"} {
			if r := admin.Do(t, "PUT", path, map[string]any{"tools": []string{"alpha"}, "access": rule, "hidden": true}); r.Status != 404 {
				t.Fatalf("reference: PUT %s: %d %s", path, r.Status, r.Body)
			}
		}
		r := admin.Do(t, "PUT", "/api/servers/"+slug, catalogPutBody(catalogGet(t, admin, slug), func(b map[string]any) { b["newTools"] = "hide" }))
		if r.Status != 200 || strings.Contains(string(r.Body), "newTools") {
			t.Fatalf("reference: PUT with newTools: %d %s", r.Status, r.Body)
		}
		up.SetTools(fakes.Tools("alpha", "beta", "gamma", "delta"))
		catalogSyncOK(t, admin, slug)
		if _, tools := catalogTools(t, admin, slug); slices.ContainsFunc(tools, func(tl catalogAdminTool) bool { return tl.Hidden }) {
			t.Fatalf("reference: a tool is hidden: %+v", tools)
		}
		return
	}

	named, other := s.Member(t, harness.Unique("ta-named")), s.Member(t, harness.Unique("ta-other"))
	rule["users"] = []string{whoami(t, named).UserID}
	bot := harness.Unique("ta-bot")
	cliOK(t, s, "", "create-service-account", "--name", bot, "--group", "ta-ops")
	botToken, _, _ := strings.Cut(cliOK(t, s, "", "create-token", "svc-"+bot, "--name", "ci").Stdout, "\n")
	tokens := map[string]string{
		"the administrator": admin.Token(t, "ta"), "the named member": named.Token(t, "ta"),
		"the service account in the group": botToken, "another member": other.Token(t, "ta"),
	}

	// sees checks every way a person meets a tool: the count, the search, describe_tool and call_tool.
	sees := func(t *testing.T, who string, want ...string) {
		t.Helper()
		sess := s.MCP(t, tokens[who])
		listed := catalogListServers(t, sess)
		i := slices.IndexFunc(listed, func(l catalogListed) bool { return l.Slug == slug })
		if i < 0 || listed[i].Tools != len(want) {
			t.Fatalf("%s: list_servers %+v, want %d tools of %s", who, listed, len(want), slug)
		}
		refs := []string{}
		for _, name := range want {
			refs = append(refs, slug+"."+name)
		}
		hits := catalogHitRefs(catalogSearch(t, sess, "test tool", 10, []string{slug}))
		slices.Sort(hits)
		if !slices.Equal(hits, refs) {
			t.Fatalf("%s: search_tools %v, want %v", who, hits, refs)
		}
		for _, name := range []string{"alpha", "beta", "gamma", "delta", "nope"} {
			ref, open := slug+"."+name, slices.Contains(want, name)
			for tool, args := range map[string]map[string]any{
				"describe_tool": {"tool": ref},
				"call_tool":     {"tool": ref, "arguments": map[string]any{}},
			} {
				res := catalogCallMCP(t, sess, tool, args)
				if res.IsError == open || (!open && catalogText(res) != catalogNotAvailable(ref)) {
					t.Fatalf("%s: %s of %s: error %v %q, want it open: %v", who, tool, name, res.IsError, catalogText(res), open)
				}
			}
		}
	}
	everyone := []string{"the administrator", "the named member", "the service account in the group", "another member"}
	put := func(t *testing.T, route string, body map[string]any, status int) harness.Response {
		t.Helper()
		r := admin.Do(t, "PUT", base+route, body)
		if r.Status != status {
			t.Fatalf("PUT %s: %d %s", route, r.Status, r.Body)
		}
		return r
	}

	t.Run("a rule closes two tools to everyone it does not name, administrators excepted", func(t *testing.T) {
		put(t, "/access", map[string]any{"tools": []string{"beta", "gamma"}, "access": rule}, 204)
		for _, who := range everyone[:3] {
			sees(t, who, "alpha", "beta", "gamma")
		}
		sees(t, "another member", "alpha")
		if got := catalogRefs(catalogCatalog(t, other), slug); !slices.Equal(got, []string{slug + ".alpha"}) {
			t.Fatalf("another member's catalogue: %v", got)
		}
		if n := catalogGet(t, admin, slug).ToolCount; n != 3 {
			t.Fatalf("the administrator's count is of all visible tools: %d", n)
		}
		n := 0
		for _, c := range up.Calls() {
			if c.Tool == "beta" {
				n++
			}
		}
		if n != 3 {
			t.Fatalf("the upstream got %d calls of beta, want the 3 allowed ones", n)
		}
	})

	t.Run("a refused batch changes nothing", func(t *testing.T) {
		before, _ := catalogTools(t, admin, slug)
		r := put(t, "/access", map[string]any{"tools": []string{"alpha", "nope"}, "access": rule}, 404)
		catalogExpectError(t, "an unknown tool", r, 404, `not_found|tool "`+slug+`.nope" not found`)
		put(t, "/access", map[string]any{"tools": []string{"alpha"}}, 422)
		put(t, "/hidden", map[string]any{"tools": []string{}, "hidden": true}, 422)
		if r := other.Do(t, "PUT", base+"/access", map[string]any{"tools": []string{"alpha"}, "access": nil}); r.Status != 403 {
			t.Fatalf("a member set a rule: %d %s", r.Status, r.Body)
		}
		if after, _ := catalogTools(t, admin, slug); string(after) != string(before) {
			t.Fatalf("tools changed:\n%s\n%s", before, after)
		}
	})

	t.Run("hidden beats the rule for everyone, and the rule is back with the tool", func(t *testing.T) {
		put(t, "/hidden", map[string]any{"tools": []string{"alpha", "beta"}, "hidden": true}, 204)
		catalogWaitDocs(t, s, slug, 1)
		sees(t, "the administrator", "gamma")
		sees(t, "the named member", "gamma")
		sees(t, "another member")
		put(t, "/hidden", map[string]any{"tools": []string{"alpha", "beta"}, "hidden": false}, 204)
		catalogWaitDocs(t, s, slug, 3)
		sees(t, "another member", "alpha")
	})

	t.Run("a rule never opens the server", func(t *testing.T) {
		before := catalogGet(t, admin, slug)
		closed := catalogPutBody(before, func(b map[string]any) {
			b["access"] = map[string]any{"kind": "groups", "groups": []string{"ta-nobody"}}
		})
		if r := admin.Do(t, "PUT", "/api/servers/"+slug, closed); r.Status != 200 {
			t.Fatalf("PUT: %d %s", r.Status, r.Body)
		}
		if catalogListedHas(catalogListServers(t, s.MCP(t, tokens["the named member"])), slug) {
			t.Fatal("the member a rule names sees the closed server")
		}
		open := catalogPutBody(catalogGet(t, admin, slug), func(b map[string]any) { b["access"] = map[string]any{"kind": "all"} })
		if r := admin.Do(t, "PUT", "/api/servers/"+slug, open); r.Status != 200 {
			t.Fatalf("PUT: %d %s", r.Status, r.Body)
		}
	})

	t.Run("without a rule the server's access applies again; each change is audited", func(t *testing.T) {
		put(t, "/access", map[string]any{"tools": []string{"beta", "gamma"}, "access": nil}, 204)
		sees(t, "another member", "alpha", "beta", "gamma")
		var targets []string
		rows, err := s.DB.Query(t.Context(), "select target from platform.audit_log where action = 'tool.access' order by id")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var target string
			if err := rows.Scan(&target); err != nil {
				t.Fatal(err)
			}
			targets = append(targets, target)
		}
		slices.Sort(targets)
		if want := []string{slug + ".beta", slug + ".beta", slug + ".gamma", slug + ".gamma"}; !reflect.DeepEqual(targets, want) {
			t.Fatalf("audited %v, want %v", targets, want)
		}
	})

	t.Run("newTools hide: a name the server never had is stored hidden", func(t *testing.T) {
		newTools := func() string {
			var v struct{ NewTools string }
			admin.Do(t, "GET", "/api/servers/"+slug, nil).JSON(t, "ServerView", &v)
			return v.NewTools
		}
		before := catalogGet(t, admin, slug)
		if got := newTools(); got != "show" {
			t.Fatalf("newTools of a server made without the field: %q", got)
		}
		if r := admin.Do(t, "PUT", "/api/servers/"+slug, catalogPutBody(before, func(b map[string]any) { b["newTools"] = "hide" })); r.Status != 200 {
			t.Fatalf("PUT: %d %s", r.Status, r.Body)
		}
		// An edit by a client that does not know the field keeps it.
		if r := admin.Do(t, "PUT", "/api/servers/"+slug, catalogPutBody(before, nil)); r.Status != 200 {
			t.Fatalf("PUT: %d %s", r.Status, r.Body)
		}
		if got := newTools(); got != "hide" {
			t.Fatalf("newTools after an edit without it: %q", got)
		}
		up.SetTools(fakes.Tools("alpha", "beta", "delta"))
		catalogSyncOK(t, admin, slug)
		catalogWaitDocs(t, s, slug, 2)
		sees(t, "the administrator", "alpha", "beta")
		put(t, "/hidden", map[string]any{"tools": []string{"delta"}, "hidden": false}, 204)
		up.SetTools(fakes.Tools("alpha", "beta", "delta", "gamma"))
		catalogSyncOK(t, admin, slug)
		catalogWaitDocs(t, s, slug, 4)
		// gamma came back as it was: visible.
		sees(t, "another member", "alpha", "beta", "delta", "gamma")
	})
}
