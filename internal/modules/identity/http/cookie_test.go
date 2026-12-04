package http_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	idhttp "github.com/ai-pipes/mcp-registry/internal/modules/identity/http"
)

// reqCookie is a cookie as a browser sends it back: a name and a value only.
func reqCookie(name, value string) *http.Cookie {
	return &http.Cookie{Name: name, Value: value} //nolint:gosec // G124: a request cookie carries no attributes
}

// sessionName is the session cookie of the environments built with COOKIE_SECURE on (most tests).
var sessionName = identity.SessionCookieName(true)

// loginName is the binding cookie of the environments built with COOKIE_SECURE on.
var loginName = idhttp.LoginCookieName(true)

func TestCookieNames(t *testing.T) {
	for _, c := range []struct {
		secure         bool
		session, login string
	}{
		{true, "__Host-mcp_session", "__Secure-mcp_login"},
		{false, "mcp_session", "mcp_login"},
	} {
		if got := identity.SessionCookieName(c.secure); got != c.session {
			t.Errorf("SessionCookieName(%v) = %q, want %q", c.secure, got, c.session)
		}
		if got := idhttp.LoginCookieName(c.secure); got != c.login {
			t.Errorf("LoginCookieName(%v) = %q, want %q", c.secure, got, c.login)
		}
	}
}

// setCookieLine is the raw Set-Cookie header that starts with name=.
func setCookieLine(r *http.Response, name string) string {
	for _, line := range r.Header.Values("Set-Cookie") {
		if strings.HasPrefix(line, name+"=") {
			return line
		}
	}
	return ""
}

// The __Host- prefix needs Secure, Path=/ and no Domain; __Secure- needs Secure. A browser drops
// a prefixed cookie that breaks its rule, so the raw headers are checked, not only the parsed ones.
func TestSecureCookiesArePrefixed(t *testing.T) {
	e := newEnv(t, false, true)
	code := e.newLinkCode("ann")
	r := e.do("POST", "/api/auth/link", `{"code":"`+code+`"}`)
	line := setCookieLine(r, "__Host-mcp_session")
	if r.StatusCode != 204 || line == "" {
		t.Fatalf("%d Set-Cookie %q", r.StatusCode, r.Header.Values("Set-Cookie"))
	}
	if !strings.Contains(line, "; Secure") || !strings.Contains(line, "; Path=/;") || strings.Contains(strings.ToLower(line), "domain=") {
		t.Errorf("session Set-Cookie %q", line)
	}
	if setCookieLine(r, "mcp_session") != "" {
		t.Error("the unprefixed name was set too")
	}
	out := e.do("POST", "/api/auth/logout", "", withCookie(reqCookie("__Host-mcp_session", cookieNamed(r, "__Host-mcp_session").Value)))
	if cl := setCookieLine(out, "__Host-mcp_session"); !strings.Contains(cl, "; Secure") || !strings.Contains(cl, "Max-Age=0") || !strings.Contains(cl, "; Path=/;") {
		t.Errorf("clearing Set-Cookie %q", cl)
	}

	o := newEnv(t, true, true)
	lr := o.do("GET", "/api/auth/login", "")
	bl := setCookieLine(lr, "__Secure-mcp_login")
	if bl == "" || !strings.Contains(bl, "; Secure") || !strings.Contains(bl, "Path=/api/auth") || strings.Contains(strings.ToLower(bl), "domain=") {
		t.Errorf("binding Set-Cookie %q (all: %q)", bl, lr.Header.Values("Set-Cookie"))
	}
}

func TestSecureRefusesTheUnprefixedSessionCookie(t *testing.T) {
	e := newEnv(t, false, true)
	c, _ := e.signIn("ann", false)
	if got := e.do("GET", "/api/auth/me", "", withCookie(reqCookie("__Host-mcp_session", c.Value))).StatusCode; got != 200 {
		t.Fatalf("prefixed name: %d", got)
	}
	if got := e.do("GET", "/api/auth/me", "", withCookie(reqCookie("mcp_session", c.Value))).StatusCode; got != 401 {
		t.Errorf("the old name with COOKIE_SECURE on: %d, want 401", got)
	}
}

func TestSecureCallbackIgnoresTheUnprefixedBinding(t *testing.T) {
	e := newEnv(t, true, true)
	state, bind := e.startLogin("/")
	r := e.do("GET", "/api/auth/callback?code=c1&state="+state, "", withCookie(reqCookie("mcp_login", bind.Value)))
	if r.StatusCode != 302 || r.Header.Get("Location") != "/?loginError=invalid_state" {
		t.Errorf("callback with the old binding name: %d %q", r.StatusCode, r.Header.Get("Location"))
	}
}

func TestInsecureKeepsTheOldNames(t *testing.T) {
	e := newEnv(t, false, false)
	code := e.newLinkCode("ann")
	r := e.do("POST", "/api/auth/link", `{"code":"`+code+`"}`)
	c := cookieNamed(r, "mcp_session")
	if r.StatusCode != 204 || c == nil || c.Secure || setCookieLine(r, "__Host-mcp_session") != "" {
		t.Fatalf("%d %q", r.StatusCode, r.Header.Values("Set-Cookie"))
	}
	if got := e.do("GET", "/api/auth/me", "", withCookie(reqCookie("__Host-mcp_session", c.Value))).StatusCode; got != 401 {
		t.Errorf("the prefixed name with COOKIE_SECURE off: %d, want 401", got)
	}
	if got := e.do("GET", "/api/auth/me", "", withCookie(reqCookie("mcp_session", c.Value))).StatusCode; got != 200 {
		t.Errorf("the old name: %d", got)
	}
	o := newEnv(t, true, false)
	if b := cookieNamed(o.do("GET", "/api/auth/login", ""), "mcp_login"); b == nil || b.Secure {
		t.Errorf("binding cookie = %+v", b)
	}
}
