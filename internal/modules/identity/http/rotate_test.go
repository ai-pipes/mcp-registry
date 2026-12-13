package http_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx/schematest"
)

func TestRotateToken(t *testing.T) {
	e := newEnv(t, false, true)
	member, memberUser := e.signIn("mia", false)
	r := e.do("POST", "/api/tokens", `{"name":"laptop"}`, withCookie(member))
	var created struct{ ID string }
	if err := json.Unmarshal([]byte(bodyOf(t, r)), &created); err != nil || created.ID == "" {
		t.Fatalf("create: %v", err)
	}
	now := e.f.Clock.Now()
	r = e.do("POST", "/api/tokens/"+created.ID+"/rotate", `{"days":7,"graceHours":2}`, withCookie(member))
	b := bodyOf(t, r)
	if r.StatusCode != 201 {
		t.Fatalf("%d %s", r.StatusCode, b)
	}
	schematest.Valid(t, "CreateTokenResponse", b)
	if !strings.Contains(b, `"token":"sk_`) || strings.Contains(b, created.ID) {
		t.Fatalf("body = %s", b)
	}
	tokens := e.f.Store.tokens
	if len(tokens) != 2 || tokens[1].Name != "laptop" || tokens[1].UserID != memberUser.ID ||
		!tokens[0].ExpiresAt.Equal(now.Add(2*time.Hour)) || !tokens[1].ExpiresAt.Equal(now.AddDate(0, 0, 7)) {
		t.Fatalf("tokens = %+v %+v", tokens[0], tokens[1])
	}
	if a := e.f.Audit.Actions("token.rotate"); len(a) != 1 || a[0].Meta["graceHours"] != 2 {
		t.Fatalf("audit = %+v", a)
	}
	// An empty body: the default window of 24 hours, the server's maximum lifetime.
	r = e.do("POST", "/api/tokens/"+tokens[1].ID+"/rotate", `{}`, withCookie(member))
	if r.StatusCode != 201 {
		t.Fatalf("%d %s", r.StatusCode, bodyOf(t, r))
	}
	if !e.f.Store.tokens[1].ExpiresAt.Equal(now.Add(24 * time.Hour)) {
		t.Fatalf("default window: %v", e.f.Store.tokens[1].ExpiresAt)
	}
}

func TestRotateTokenRefusals(t *testing.T) {
	e := newEnv(t, false, true)
	member, _ := e.signIn("mia", false)
	other, _ := e.signIn("olga", false)
	admin, _ := e.signIn("root", true)
	r := e.do("POST", "/api/tokens", `{"name":"laptop"}`, withCookie(member))
	var created struct{ ID string }
	_ = json.Unmarshal([]byte(bodyOf(t, r)), &created)
	path := "/api/tokens/" + created.ID + "/rotate"
	for _, c := range []struct{ body, msg string }{
		{`{"graceHours":721}`, "graceHours: must be from 0 to 720"},
		{`{"graceHours":-1}`, "graceHours: must be from 0 to 720"},
		{`{"graceHours":1.5}`, "graceHours: must be an integer"},
		{`{"days":0}`, "days: must be from 1 to 90"},
	} {
		wantError(t, e.do("POST", path, c.body, withCookie(member)), 422, "invalid_request", c.msg)
	}
	wantError(t, e.do("POST", path, `{}`, withCookie(other)), 404, "not_found", "token not found")
	wantError(t, e.do("POST", path, `{}`, withCookie(admin)), 404, "not_found", "token not found")
	wantError(t, e.do("POST", "/api/tokens/not-a-uuid/rotate", `{}`, withCookie(member)), 404, "not_found", "token not found")
	if r := e.do("POST", path, `{}`); r.StatusCode != 401 {
		t.Fatalf("without a session: %d", r.StatusCode)
	}
	if len(e.f.Store.tokens) != 1 {
		t.Fatalf("a refused rotation stored a token: %d", len(e.f.Store.tokens))
	}
}

func TestRotateServiceAccountTokenByAdmin(t *testing.T) {
	e := newEnv(t, false, true)
	admin, _ := e.signIn("root", true)
	svc := e.serviceAccount("CI Bot")
	r := e.do("POST", "/api/users/"+svc.ID+"/tokens", `{"name":"ci"}`, withCookie(admin))
	var created struct{ ID string }
	_ = json.Unmarshal([]byte(bodyOf(t, r)), &created)
	r = e.do("POST", "/api/tokens/"+created.ID+"/rotate", `{"graceHours":0}`, withCookie(admin))
	if r.StatusCode != 201 {
		t.Fatalf("%d %s", r.StatusCode, bodyOf(t, r))
	}
	if tokens := e.f.Store.tokens; len(tokens) != 2 || tokens[1].UserID != svc.ID || !tokens[0].ExpiresAt.Equal(e.f.Clock.Now()) {
		t.Fatalf("tokens = %+v", tokens)
	}
}
