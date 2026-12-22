package http_test

import (
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

func names(n int) string { return "[" + strings.TrimSuffix(strings.Repeat(`"a",`, n), ",") + "]" }

func TestSetToolsAccessRoute(t *testing.T) {
	e := newEnv(t)
	e.addServer("gitea", nil, "a", "b.dotted")
	const path = "/api/servers/gitea/tools/access"
	list := func() string { return e.admin("GET", "/api/servers/gitea/tools", nil).Body }

	wantReply(t, e.admin("PUT", path, `{"tools":["a","b.dotted"],"access":{"kind":"groups","groups":["dev"]}}`), 204, "")
	if got := list(); strings.Count(got, `"hidden":false,"access":{"kind":"groups","groups":["dev"]}`) != 2 {
		t.Fatalf("admin list %s", got)
	}
	if got := e.do("member", "GET", "/api/catalog", nil).Body; !strings.Contains(got, `"tools":[]`) || strings.Contains(got, "access") {
		t.Fatalf("member's catalogue %s", got)
	}
	if got := e.do("dev", "GET", "/api/catalog", nil).Body; !strings.Contains(got, "gitea.a") || strings.Contains(got, "access") {
		t.Fatalf("dev's catalogue %s", got)
	}
	wantReply(t, e.admin("PUT", path, `{"tools":["a"],"access":null}`), 204, "")
	wantReply(t, e.admin("PUT", path, `{"tools":["b.dotted"],"access":{"kind":"all"}}`), 204, "")
	if got := list(); strings.Contains(got, `"access"`) {
		t.Fatalf("a removed rule is shown: %s", got)
	}
	// 500 is the most, a repeated name counts and is changed once.
	wantReply(t, e.admin("PUT", path, `{"tools":`+names(500)+`,"access":{"kind":"groups","groups":["dev"]}}`), 204, "")

	for _, c := range []struct {
		name, body string
		status     int
		code, msg  string
	}{
		{"no tools", `{"tools":[],"access":null}`, 422, "invalid_request", "tools: must have 1-500 items"},
		{"501 tools", `{"tools":` + names(501) + `,"access":null}`, 422, "invalid_request", "tools: must have 1-500 items"},
		{"tools missing", `{"access":null}`, 422, "invalid_request", "tools: is required"},
		{"a name of the wrong type", `{"tools":["a",1],"access":null}`, 422, "invalid_request", "tools.1: expected a string"},
		{"a NUL in a name", `{"tools":["a\u0000"],"access":null}`, 422, "invalid_request", "tools.0: must not contain a NUL character"},
		{"access missing", `{"tools":["a"]}`, 422, "invalid_request", "access: is required"},
		{"nobody named", `{"tools":["a"],"access":{"kind":"groups","groups":[]}}`, 422, "invalid_request", "access.groups: must have 1-100 items"},
		{"an unknown kind", `{"tools":["a"],"access":{"kind":"deny"}}`, 422, "invalid_request", "access.kind: must be one of all, groups"},
		{"a blank group", `{"tools":["a"],"access":{"kind":"groups","groups":[" "]}}`, 422, "invalid_access", "list at least one non-empty group"},
		{"an unknown tool", `{"tools":["b.dotted","nope"],"access":{"kind":"groups","groups":["dev"]}}`, 404, "not_found", `tool "gitea.nope" not found`},
	} {
		if r := e.admin("PUT", path, c.body); r.Status != c.status || r.Body != errBody(c.code, c.msg) {
			t.Errorf("%s: %d %s", c.name, r.Status, r.Body)
		}
	}
	wantReply(t, e.admin("PUT", "/api/servers/nope-x/tools/access", `{"tools":["a"],"access":null}`), 404, errBody("not_found", `server "nope-x" not found`))
	wantReply(t, e.admin("PUT", "/api/servers/a%00b/tools/access", `{"tools":["a"],"access":null}`), 404, errBody("not_found", "server \"a\x00b\" not found"))
	if tool, _ := e.tools.Find(t.Context(), "gitea", "b.dotted"); tool.Access() != nil {
		t.Fatal("a refused batch changed a tool")
	}
}

func TestSetToolsHiddenRoute(t *testing.T) {
	e := newEnv(t)
	e.addServer("gitea", nil, "a", "b", "hidden")
	const path = "/api/servers/gitea/tools/hidden"
	hidden := func(name string) bool {
		tool, err := e.tools.Find(t.Context(), "gitea", name)
		if err != nil {
			t.Fatal(err)
		}
		return tool.Hidden()
	}
	wantReply(t, e.admin("PUT", path, `{"tools":["a","b"],"hidden":true}`), 204, "")
	// The route of one tool stays, also for a tool that is named like the batch route.
	wantReply(t, e.admin("PUT", "/api/servers/gitea/tools/hidden/hidden", `{"hidden":true}`), 204, "")
	wantReply(t, e.admin("PUT", path, `{"tools":["b"],"hidden":false}`), 204, "")
	if !hidden("a") || hidden("b") || !hidden("hidden") {
		t.Fatalf("a %v b %v hidden %v", hidden("a"), hidden("b"), hidden("hidden"))
	}
	wantReply(t, e.admin("PUT", path, `{"tools":["b"]}`), 422, errBody("invalid_request", "hidden: is required"))
	wantReply(t, e.admin("PUT", path, `{"tools":[],"hidden":true}`), 422, errBody("invalid_request", "tools: must have 1-500 items"))
	wantReply(t, e.admin("PUT", path, `{"tools":["b","nope"],"hidden":true}`), 404, errBody("not_found", `tool "gitea.nope" not found`))
	wantReply(t, e.admin("PUT", "/api/servers/nope-x/tools/hidden", `{"tools":["b"],"hidden":true}`), 404, errBody("not_found", `server "nope-x" not found`))
	wantReply(t, e.admin("PUT", "/api/servers/a%00b/tools/hidden", `{"tools":["b"],"hidden":true}`), 404, errBody("not_found", "server \"a\x00b\" not found"))
	if hidden("b") {
		t.Fatal("a refused batch changed a tool")
	}
}

// The two routes answer unknown people as the server form's route does.
func TestToolAccessNamesAnUnknownPerson(t *testing.T) {
	e := newEnv(t)
	e.addServer("gitea", nil, "a")
	id := "11111111-2222-4333-8444-555555555555"
	wantReply(t, e.admin("PUT", "/api/servers/gitea/tools/access", `{"tools":["a"],"access":{"kind":"groups","groups":[],"users":["`+id+`"]}}`),
		422, errBody(domain.CodeInvalidAccess, "unknown user "+id))
}

func TestNewToolsOverREST(t *testing.T) {
	e := newEnv(t)
	const fields = `"name":"Gitea","description":"","url":"https://x.example","auth":{"kind":"none"},"access":{"kind":"all"}`
	view := func(r reply, status int, want string) {
		t.Helper()
		if r.Status != status || !strings.Contains(r.Body, `"newTools":"`+want+`"`) {
			t.Fatalf("%d %s, want %s", r.Status, r.Body, want)
		}
	}
	view(e.admin("POST", "/api/servers", `{"slug":"plain",`+fields+`}`), 201, "show")
	view(e.admin("POST", "/api/servers", `{"slug":"gitea","newTools":"hide",`+fields+`}`), 201, "hide")
	view(e.admin("PUT", "/api/servers/gitea", `{`+fields+`}`), 200, "hide")
	view(e.admin("PUT", "/api/servers/gitea", `{"newTools":"show",`+fields+`}`), 200, "show")
	for value, msg := range map[string]string{
		`"ask"`: "newTools: must be one of show, hide",
		`""`:    "newTools: must be one of show, hide",
		`null`:  "newTools: expected a string",
	} {
		wantReply(t, e.admin("PUT", "/api/servers/gitea", `{"newTools":`+value+`,`+fields+`}`), 422, errBody("invalid_request", msg))
	}
}
