//go:build integration

package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

// What an administrator is told a person can use, over the composed server in the directory mode:
// identity's groups and its refusals reach the answer. A person without access now is answered as if
// it were back; a group the gateway keeps counts for everybody but a person the directory owns.
func TestPersonServersOverREST(t *testing.T) {
	url := pgtest.StartURL(t)
	rs := startRealWith(t, url, newKey(t), catalogConfig, withDirectoryMode)
	defer rs.stop("SIGTERM")
	admin := person{rs, rs.person("root", idapp.RoleAdmin)}
	ann := person{rs, rs.person("ann", idapp.RoleMember)}
	id := map[string]string{"root": adminID(t, rs, "root"), "ann": adminID(t, rs, "ann")}
	for _, sub := range []string{"off", "suspended", "managed"} {
		id[sub] = adminID(t, rs, sub) // provisions them
	}
	ok := func(method, path string, body any) string {
		t.Helper()
		status, _, raw := admin.do(method, path, body)
		if status >= 300 {
			t.Fatalf("%s %s: %d %s", method, path, status, raw)
		}
		return raw
	}

	const group = "local:ops"
	var made struct{ ID string }
	if err := json.Unmarshal([]byte(ok("POST", "/api/groups", map[string]any{"name": group})), &made); err != nil {
		t.Fatal(err)
	}
	ok("PUT", "/api/groups/"+made.ID+"/members", map[string]any{"userIds": []string{id["ann"], id["off"], id["suspended"], id["managed"]}})
	up := newMCPFake(t, "alpha", "beta")
	closed := serverBody("files", up.url(), map[string]any{"kind": "none"})
	closed["access"] = map[string]any{"kind": "groups", "groups": []string{group}, "users": []string{id["managed"]}}
	ok("POST", "/api/servers", closed)
	ok("POST", "/api/users/"+id["off"]+"/disabled", map[string]any{"disabled": true})
	exec(t, url, `update identity.users set access_suspended_at = now() where oidc_sub = 'suspended'`)
	exec(t, url, `update identity.users set directory_managed = true, directory_groups_set = true where oidc_sub = 'managed'`)

	path := func(who string) string { return "/api/users/" + id[who] + "/servers" }
	through := `"allowed":true,"reasons":[{"kind":"group","group":"` + group + `"}],"tools":2,"toolCount":2`
	for who, want := range map[string]string{
		"root": `"allowed":true,"reasons":[{"kind":"admin"}],"tools":2,"toolCount":2`,
		"ann":  through, "off": through, "suspended": through,
		"managed": `"allowed":false,"reasons":[],"tools":0,"toolCount":2`,
	} {
		raw := ok("GET", path(who), nil)
		schemaCheck(t, "PersonServers", []byte(raw))
		if !strings.Contains(raw, want) {
			t.Errorf("%s: no %s in %s", who, want, raw)
		}
	}
	if raw := ok("GET", "/api/users/"+strings.ToUpper(id["ann"])+"/servers", nil); !strings.Contains(raw, through) {
		t.Errorf("an id in upper case: %s", raw)
	}

	for _, unknown := range []string{"00000000-0000-4000-8000-999999999999", "not-a-uuid", "a%00b"} {
		if status, _, raw := admin.do("GET", "/api/users/"+unknown+"/servers", nil); status != 404 || !strings.Contains(raw, `"user not found"`) {
			t.Errorf("%s: %d %s", unknown, status, raw)
		}
	}
	if status, _, raw := ann.do("GET", path("ann"), nil); status != 403 || !strings.Contains(raw, `"admin only"`) {
		t.Errorf("a member: %d %s", status, raw)
	}
	created, err := idapp.CreateToken(context.Background(), rs.deps, domain.Principal{UserID: id["root"], Role: domain.RoleAdmin, Groups: []string{}, Via: domain.ViaSession}, idapp.CreateTokenInput{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	status, raw, _ := call(t, "GET", rs.base+path("ann"), "", nil, "Authorization", "Bearer "+created.Token.Reveal())
	if status != 401 || !strings.Contains(string(raw), "tokens do not work on the web API") {
		t.Errorf("an administrator's token: %d %s", status, raw)
	}
}
