package http_test

import (
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx/schematest"
)

func TestUserTokens(t *testing.T) {
	e := newEnv(t, false, true)
	member, memberUser := e.signIn("mia", false)
	admin, _ := e.signIn("root", true)
	if r := e.do("POST", "/api/tokens", `{"name":"laptop"}`, withCookie(member)); r.StatusCode != 201 {
		t.Fatalf("create: %d", r.StatusCode)
	}
	wantError(t, e.do("GET", "/api/users/"+memberUser.ID+"/tokens", "", withCookie(member)), 403, "forbidden", "admin only")
	// A member learns nothing about ids: an unknown one or a malformed one is the same 403.
	wantError(t, e.do("GET", "/api/users/00000000-0000-4000-8000-999999999999/tokens", "", withCookie(member)), 403, "forbidden", "admin only")
	wantError(t, e.do("GET", "/api/users/not-a-uuid/tokens", "", withCookie(member)), 403, "forbidden", "admin only")
	wantError(t, e.do("GET", "/api/users/not-a-uuid/tokens", "", withCookie(admin)), 404, "not_found", "user not found")
	wantError(t, e.do("GET", "/api/users/00000000-0000-4000-8000-999999999999/tokens", "", withCookie(admin)), 404, "not_found", "user not found")
	r := e.do("GET", "/api/users/"+memberUser.ID+"/tokens", "", withCookie(admin))
	b := bodyOf(t, r)
	if r.StatusCode != 200 {
		t.Fatalf("%d %s", r.StatusCode, b)
	}
	schematest.ValidList(t, "TokenSummary", b)
	if !strings.Contains(b, `"name":"laptop"`) || strings.Contains(b, `"token"`) || strings.Contains(b, `"hash"`) {
		t.Errorf("list = %s", b)
	}
}
