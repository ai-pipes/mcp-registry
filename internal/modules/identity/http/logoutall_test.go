package http_test

import (
	"net/http"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

func TestLogoutAll(t *testing.T) {
	t.Run("without a session it is 401", func(t *testing.T) {
		e := newEnv(t, false, true)
		wantError(t, e.do("POST", "/api/auth/logout-all", ""), 401, "unauthenticated", "sign in required")
	})
	t.Run("a token is refused", func(t *testing.T) {
		e := newEnv(t, false, true)
		cookie, _ := e.signIn("ann", false)
		wantError(t, e.do("POST", "/api/auth/logout-all", "", withCookie(cookie), withHeader("Authorization", "Bearer sk_x")),
			401, "unauthenticated", "tokens do not work on the web API")
	})
	t.Run("it ends every session of the person and clears the cookie", func(t *testing.T) {
		e := newEnv(t, false, true)
		first, _ := e.signIn("ann", false)
		second, _ := e.signIn("ann", false)
		other, _ := e.signIn("bob", false)
		r := e.do("POST", "/api/auth/logout-all", "", withCookie(first))
		c := cookieNamed(r, identity.SessionCookieName(true))
		if r.StatusCode != 204 || c == nil || c.Value != "" || c.MaxAge >= 0 {
			t.Fatalf("%d %+v", r.StatusCode, c)
		}
		for _, cookie := range []*http.Cookie{first, second} {
			if e.do("GET", "/api/auth/me", "", withCookie(cookie)).StatusCode != 401 {
				t.Error("a session survived")
			}
		}
		if e.do("GET", "/api/auth/me", "", withCookie(other)).StatusCode != 200 {
			t.Error("another person's session ended")
		}
		if len(e.f.Audit.Actions("auth.logout_all")) != 1 {
			t.Error("not audited once")
		}
	})
}
