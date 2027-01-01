package http_test

import (
	"strings"
	"testing"
)

func TestAnEditNamesTheVersionItWasMadeFrom(t *testing.T) {
	e := newEnv(t)
	e.addServer("gitea", nil, "a")
	put := func(version any) reply {
		b := validServer("gitea")
		delete(b, "slug")
		if version != nil {
			b["version"] = version
		}
		return e.admin("PUT", "/api/servers/gitea", b)
	}
	has := func(r reply, status int, part string) {
		t.Helper()
		if r.Status != status || !strings.Contains(r.Body, part) {
			t.Fatalf("got %d %s\nwant %d with %s", r.Status, r.Body, status, part)
		}
	}
	has(e.admin("GET", "/api/servers/gitea", nil), 200, `"version":0}`)
	has(e.admin("GET", "/api/servers", nil), 200, `"version":0}`)
	has(put(0), 200, `"version":1}`)
	wantReply(t, put(0), 409, errBody("server_conflict", `server "gitea" was changed meanwhile; reload it and try again`))
	has(put(1), 200, `"version":2}`)
	has(put(nil), 200, `"version":3}`)
	has(e.admin("GET", "/api/servers/gitea", nil), 200, `"version":3}`)
}

func TestAVersionThatIsNoneIsRefused(t *testing.T) {
	e := newEnv(t)
	e.addServer("gitea", nil)
	body := func(rest string) string {
		return `{"name":"G","description":"","url":"https://x.example/m","auth":{"kind":"none"},"access":{"kind":"all"}` + rest + `}`
	}
	for value, message := range map[string]string{
		`-1`:   "version: must be an integer from 0",
		`"1"`:  "version: expected a number",
		`1.5`:  "version: expected an integer",
		`null`: "version: expected a number",
	} {
		wantReply(t, e.admin("PUT", "/api/servers/gitea", body(`,"version":`+value)), 422, errBody("invalid_request", message))
	}
	// The version is the last of the editable fields: an earlier field's problem is the answer.
	wantReply(t, e.admin("PUT", "/api/servers/gitea", body(`,"version":-1,"timeoutMs":"x"`)), 422, errBody("invalid_request", "timeoutMs: expected a number"))
	if st, _ := e.servers.row("gitea"); st.Version != 0 {
		t.Fatalf("a refused request changed the server: version %d", st.Version)
	}
	// A creation has no version: the member is ignored like any unknown one.
	b := validServer("other")
	b["version"] = "nonsense"
	if r := e.admin("POST", "/api/servers", b); r.Status != 201 || !strings.Contains(r.Body, `"version":0}`) {
		t.Fatalf("POST: %d %s", r.Status, r.Body)
	}
}
