//go:build compat

package compat_test

// GET /api/users/{id}/servers: administrators read which servers a person or a service account can
// use, and why. Decided (both branches asserted): person-servers; the reference has no such route.

import (
	"reflect"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

type personServer struct {
	Slug, Name, Status string
	Allowed            bool
	Reasons            []struct{ Kind, Group string }
	Tools, ToolCount   int
}

func (p personServer) why() []string {
	out := []string{}
	for _, r := range p.Reasons {
		out = append(out, r.Kind+":"+r.Group)
	}
	return out
}

func TestCatalogPersonServers(t *testing.T) {
	s := harness.Shared(t)
	admin := s.Admin(t)
	team := harness.Unique("ps-team")
	r := admin.Do(t, "POST", "/api/users/service-accounts", map[string]any{"name": harness.Unique("PS Bot"), "groups": []string{team}})
	if r.Status != 201 {
		t.Fatalf("create the account: %d %.300s", r.Status, r.Body)
	}
	var bot struct{ ID string }
	r.JSON(t, "UserSummary", &bot)
	path := "/api/users/" + bot.ID + "/servers"
	r = admin.Do(t, "GET", path, nil)
	if !s.Fixed(harness.DevPersonServers) {
		if r.Status != 404 {
			t.Fatalf("reference: GET %s: %d %.200s", path, r.Status, r.Body)
		}
		return
	}
	if r.Status != 200 {
		t.Fatalf("GET %s: %d %.300s", path, r.Status, r.Body)
	}

	up := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("alpha", "beta")})
	closedTo := func(groups []string, users ...string) map[string]any {
		return map[string]any{"kind": "groups", "groups": groups, "users": append([]string{}, users...)}
	}
	everyone, other := map[string]any{"kind": "all"}, []string{"ps-nobody"}
	register := func(prefix string, access map[string]any) string {
		t.Helper()
		slug := harness.Unique(prefix)
		catalogRegister(t, admin, fakes.ServerInput(up, slug, "none", catalogSet("access", access)))
		return slug
	}
	open, grouped, named := register("ps-open", everyone), register("ps-group", closedTo([]string{team})), register("ps-named", closedTo(other, bot.ID))
	closed, off := register("ps-closed", closedTo(other)), register("ps-off", everyone)
	mine := []string{open, grouped, named, closed, off}
	put := func(method, path string, body map[string]any) {
		t.Helper()
		if r := admin.Do(t, method, path, body); r.Status != 204 {
			t.Fatalf("%s %s: %d %.300s", method, path, r.Status, r.Body)
		}
	}
	put("POST", "/api/servers/"+off+"/status", map[string]any{"status": "disabled"})
	put("PUT", "/api/servers/"+grouped+"/tools/access", map[string]any{"tools": []string{"beta"}, "access": closedTo(other)})

	r = admin.Do(t, "POST", "/api/users/"+bot.ID+"/tokens", map[string]any{"name": "ci"})
	if r.Status != 201 {
		t.Fatalf("its token: %d %s", r.Status, harness.Redact(string(r.Body)))
	}
	var created struct{ Token string }
	r.JSON(t, "CreateTokenResponse", &created)

	// told is what the route says of the servers of this scenario: the stack is shared.
	told := func(t *testing.T) map[string]personServer {
		t.Helper()
		r := admin.Do(t, "GET", path, nil)
		if r.Status != 200 {
			t.Fatalf("GET %s: %d %.300s", path, r.Status, r.Body)
		}
		var all []personServer
		r.JSON(t, "PersonServers", &all)
		out := map[string]personServer{}
		for _, p := range all {
			if slices.Contains(mine, p.Slug) {
				out[p.Slug] = p
			}
		}
		return out
	}

	t.Run("the servers it can use, with their tools, are those its agent gets from list_servers", func(t *testing.T) {
		usable, listed := map[string]int{}, map[string]int{}
		for slug, p := range told(t) {
			if p.Allowed {
				usable[slug] = p.Tools
			}
		}
		for _, l := range catalogListServers(t, s.MCP(t, created.Token)) {
			if slices.Contains(mine, l.Slug) {
				listed[l.Slug] = l.Tools
			}
		}
		if want := map[string]int{open: 2, grouped: 1, named: 2}; !reflect.DeepEqual(listed, want) || !reflect.DeepEqual(usable, want) {
			t.Fatalf("the route %v, list_servers %v, want %v", usable, listed, want)
		}
	})

	t.Run("why, and the servers it cannot use", func(t *testing.T) {
		got := told(t)
		for slug, want := range map[string]struct {
			status string
			why    []string
		}{
			open: {"active", []string{"everyone:"}}, grouped: {"active", []string{"group:" + team}}, named: {"active", []string{"named:"}},
			closed: {"active", []string{}}, off: {"disabled", []string{"everyone:"}},
		} {
			p := got[slug]
			if p.Status != want.status || !slices.Equal(p.why(), want.why) || p.ToolCount != 2 || (!p.Allowed && p.Tools != 0) {
				t.Errorf("%s: %+v, want %+v", slug, p, want)
			}
		}
	})

	t.Run("a disabled account is answered as if it were back", func(t *testing.T) {
		before := told(t)
		put("POST", "/api/users/"+bot.ID+"/disabled", map[string]any{"disabled": true})
		if after := told(t); !reflect.DeepEqual(after, before) {
			t.Errorf("disabled: %+v, before %+v", after, before)
		}
	})

	t.Run("nobody else reads it, and an unknown id is not found", func(t *testing.T) {
		person := s.Member(t, harness.Unique("ps-member"))
		if r := person.Do(t, "GET", "/api/users/"+whoami(t, person).UserID+"/servers", nil); r.Status != 403 || errorCode(t, r) != "forbidden|admin only" {
			t.Errorf("a member about themselves: %d %.200s", r.Status, r.Body)
		}
		if r := s.Anonymous().Do(t, "GET", path, nil); r.Status != 401 {
			t.Errorf("anonymous: %d %.200s", r.Status, r.Body)
		}
		if r := s.Anonymous().Do(t, "GET", path, nil, "Authorization: Bearer "+admin.Token(t, "ps")); r.Status != 401 {
			t.Errorf("an administrator's token: %d %.200s", r.Status, r.Body)
		}
		for _, id := range []string{"00000000-0000-4000-8000-999999999999", "not-a-uuid", "a%00b"} {
			if r := admin.Do(t, "GET", "/api/users/"+id+"/servers", nil); r.Status != 404 || errorCode(t, r) != "not_found|user not found" {
				t.Errorf("%s: %d %.200s", id, r.Status, r.Body)
			}
		}
	})
}
