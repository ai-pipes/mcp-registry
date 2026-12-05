package http_test

import (
	"encoding/json"
	"strings"
	"testing"
)

// A server granted to a named person: the view lists the people (only when there are some), the
// person sees it in the catalog, another member does not, and an unknown id is invalid_access.
func TestAccessUsersOverREST(t *testing.T) {
	e := newEnv(t)
	member := people["member"].UserID
	body := validServer("named")
	body["access"] = map[string]any{"kind": "groups", "groups": []string{}, "users": []string{strings.ToUpper(member)}}
	r := e.admin("POST", "/api/servers", body)
	if r.Status != 201 {
		t.Fatalf("create: %d %s", r.Status, r.Body)
	}
	var v struct {
		Access json.RawMessage `json:"access"`
	}
	if err := json.Unmarshal([]byte(r.Body), &v); err != nil {
		t.Fatal(err)
	}
	if want := `{"kind":"groups","groups":[],"users":["` + member + `"]}`; string(v.Access) != want {
		t.Fatalf("access %s, want %s", v.Access, want)
	}
	if r := e.do("member", "GET", "/api/catalog", nil); !strings.Contains(r.Body, `"named"`) {
		t.Fatalf("the named person does not see it: %s", r.Body)
	}
	if r := e.do("dev", "GET", "/api/catalog", nil); strings.Contains(r.Body, `"named"`) {
		t.Fatalf("another member sees it: %s", r.Body)
	}

	// Without people the view has no users key.
	plain := validServer("plain")
	plain["access"] = map[string]any{"kind": "groups", "groups": []string{"dev"}, "users": []string{}}
	if r := e.admin("POST", "/api/servers", plain); r.Status != 201 || !strings.Contains(r.Body, `"access":{"kind":"groups","groups":["dev"]}`) {
		t.Fatalf("plain: %d %s", r.Status, r.Body)
	}

	ghost := "11111111-2222-4333-8444-555555555555"
	put := validServer("named")
	delete(put, "slug")
	put["access"] = map[string]any{"kind": "groups", "groups": []string{}, "users": []string{member, ghost}}
	wantReply(t, e.admin("PUT", "/api/servers/named", put), 422, errBody("invalid_access", "unknown user "+ghost))
}
