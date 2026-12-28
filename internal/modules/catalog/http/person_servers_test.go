package http_test

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx/schematest"
)

func TestPersonServersRoute(t *testing.T) {
	e := newEnv(t)
	e.addServer("gitea", nil, "a", "b")
	e.addServer("off", nil, "a")
	e.addServer("priv", nil, "a")
	wantReply(t, e.admin("POST", "/api/servers/off/status", `{"status":"disabled"}`), 204, "")
	closed := validServer("priv")
	closed["access"] = map[string]any{"kind": "groups", "groups": []string{"dev"}, "users": []string{people["member"].UserID}}
	if r := e.admin("PUT", "/api/servers/priv", closed); r.Status != 200 {
		t.Fatalf("PUT: %d %s", r.Status, r.Body)
	}
	wantReply(t, e.admin("PUT", "/api/servers/gitea/tools/access", `{"tools":["b"],"access":{"kind":"groups","groups":["ops"]}}`), 204, "")
	path := func(id string) string { return "/api/users/" + id + "/servers" }

	const (
		open   = `"access":{"kind":"all"},"allowed":true,"reasons":[{"kind":"everyone"}],"tools":1,"toolCount":2}`
		off    = `{"slug":"off","name":"Gitea","status":"disabled","access":{"kind":"all"},"allowed":false,"reasons":[{"kind":"everyone"}],"tools":0,"toolCount":1}`
		access = `"access":{"kind":"groups","groups":["dev"],"users":["00000000-0000-4000-8000-000000000002"]}`
	)
	for id, reasons := range map[string]string{"dev": `{"kind":"group","group":"dev"}`, "member": `{"kind":"named"}`} {
		r := e.admin("GET", path(people[id].UserID), nil)
		wantReply(t, r, 200, `[{"slug":"gitea","name":"Gitea","status":"active",`+open+`,`+off+
			`,{"slug":"priv","name":"Gitea","status":"active",`+access+`,"allowed":true,"reasons":[`+reasons+`],"tools":1,"toolCount":1}]`)
		schematest.Valid(t, "PersonServers", r.Body)
	}
	closed["access"] = map[string]any{"kind": "groups", "groups": []string{"ops"}}
	if r := e.admin("PUT", "/api/servers/priv", closed); r.Status != 200 {
		t.Fatalf("PUT: %d %s", r.Status, r.Body)
	}
	wantReply(t, e.admin("GET", path(people["dev"].UserID), nil), 200, `[{"slug":"gitea","name":"Gitea","status":"active",`+open+`,`+off+
		`,{"slug":"priv","name":"Gitea","status":"active","access":{"kind":"groups","groups":["ops"]},"allowed":false,"reasons":[],"tools":0,"toolCount":1}]`)

	for _, id := range []string{"not-a-uuid", "a%00b", "00000000-0000-4000-8000-999999999999"} {
		wantReply(t, e.admin("GET", path(id), nil), 404, errBody("not_found", "user not found"))
	}
	wantReply(t, e.do("", "GET", path(people["dev"].UserID), nil), 401, unauthenticated)
	wantReply(t, e.do("admin", "GET", path(people["dev"].UserID), nil, "Authorization", "Bearer x"), 401, bearerRefused)
	wantReply(t, e.do("member", "GET", path(people["member"].UserID), nil), 403, adminOnly)
}

func TestPersonServersIsAnEmptyArrayWithoutServers(t *testing.T) {
	e := newEnv(t)
	wantReply(t, e.admin("GET", "/api/users/"+people["dev"].UserID+"/servers", nil), 200, "[]")
}
