package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

// MCP_OAUTH and OAUTH_MAX_SESSION_DAYS reach the identity use cases; with auto the authorization
// server's paths are never the web UI, with off the image is the 2.3.0 one.

const uiShell = `<!doctype html><div id="root"></div>`

func uiRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte(uiShell), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

func oauthOn(publicURL string) func(*config.Config) {
	return func(c *config.Config) {
		c.PublicURL, c.MCPOAuth, c.OAuthMaxSessionDays = publicURL, "auto", 7
	}
}

func TestOAuthSettingsReachTheUseCases(t *testing.T) {
	d := newWiringEnvWith(t, oauthOn("https://gateway.example/gw//"), t.TempDir()).w.deps
	if !d.OAuthEnabled || d.OAuth == nil || d.OAuthIssuer != "https://gateway.example/gw" ||
		d.OAuthResource != "https://gateway.example/gw/mcp" || d.OAuthMaxSession != 7*24*time.Hour {
		t.Fatalf("deps: enabled %v store %v issuer %q resource %q max %v", d.OAuthEnabled, d.OAuth != nil, d.OAuthIssuer, d.OAuthResource, d.OAuthMaxSession)
	}
	all := []idapp.RateLimiter{d.TokenLimiter, d.LinkLimiter, d.CallbackLimiter, d.TokenLockAuditLimiter, d.RegisterLimiter, d.TokenEndpointLimiter}
	for i := range all {
		if all[i] == nil {
			t.Fatalf("limiter %d is not wired", i)
		}
		for j := i + 1; j < len(all); j++ {
			if all[i] == all[j] {
				t.Fatalf("limiters %d and %d are one instance", i, j)
			}
		}
	}
	off := newWiringEnvWith(t, func(c *config.Config) { c.MCPOAuth = "off" }, t.TempDir()).w.deps
	if off.OAuthEnabled {
		t.Fatal("MCP_OAUTH=off leaves OAuth on")
	}
}

// The address the web UI gives to agents is the OAuth resource, whatever PUBLIC_URL ends with, and
// it is there with MCP_OAUTH off too: an agent with a token needs it.
func TestMeTellsTheAddressOfTheOAuthMetadata(t *testing.T) {
	addressOf := func(t *testing.T, e *wiringEnv) string {
		t.Helper()
		var me struct{ MCPURL string }
		r := e.do("GET", "/api/auth/me", "", "198.51.100.1", cookie(sessionCookie, memberCookie))
		if err := json.Unmarshal(r.Body.Bytes(), &me); r.Code != http.StatusOK || err != nil {
			t.Fatalf("/api/auth/me: %d %s", r.Code, r.Body)
		}
		return me.MCPURL
	}
	for _, c := range []struct{ publicURL, path, want string }{
		{"https://a.example", "", "https://a.example/mcp"},
		{"https://a.example/", "", "https://a.example/mcp"},
		{"https://a.example/reg/", "/reg", "https://a.example/reg/mcp"},
	} {
		t.Run(c.publicURL, func(t *testing.T) {
			e := newWiringEnvWith(t, oauthOn(c.publicURL), t.TempDir())
			var metadata struct{ Resource string }
			r := e.do("GET", "/.well-known/oauth-protected-resource"+c.path+"/mcp", "", "198.51.100.1", nil)
			if err := json.Unmarshal(r.Body.Bytes(), &metadata); r.Code != http.StatusOK || err != nil {
				t.Fatalf("metadata: %d %s", r.Code, r.Body)
			}
			if got := addressOf(t, e); got != c.want || got != metadata.Resource {
				t.Errorf("mcpUrl %q, the metadata say %q, want %q", got, metadata.Resource, c.want)
			}
			off := newWiringEnvWith(t, func(cfg *config.Config) { cfg.PublicURL, cfg.MCPOAuth = c.publicURL, "off" }, t.TempDir())
			if got := addressOf(t, off); got != c.want {
				t.Errorf("with MCP_OAUTH=off: %q, want %q", got, c.want)
			}
		})
	}
}

// MCP_OAUTH_CIMD reaches the use cases only with MCP_OAUTH on; the fetcher and its per-URL budget
// are wired whatever it says (cheap: no I/O until a fetch).
func TestCIMDFollowsMCPOAuth(t *testing.T) {
	for _, c := range []struct {
		oauth, cimd string
		want        bool
	}{{"auto", "on", true}, {"auto", "off", false}, {"off", "on", false}} {
		d := newWiringEnvWith(t, func(cfg *config.Config) {
			oauthOn("https://gateway.example")(cfg)
			cfg.MCPOAuth, cfg.MCPOAuthCIMD = c.oauth, c.cimd
		}, t.TempDir()).w.deps
		if d.OAuthCIMD != c.want || d.ClientMetadata == nil || d.CIMDURLLimiter == nil || d.CIMDURLLimiter == d.RegisterLimiter || d.Logger == nil {
			t.Errorf("%s/%s: cimd %v fetcher %v URL limiter %v", c.oauth, c.cimd, d.OAuthCIMD, d.ClientMetadata != nil, d.CIMDURLLimiter != nil)
		}
	}
}

// The real registration limiter: 20 per address and minute, the 21st is 429 with Retry-After.
func TestRegisterIsRateLimitedPerIPWithTheRealLimiter(t *testing.T) {
	e := newWiringEnvWith(t, oauthOn(wiringOrigin), t.TempDir())
	body := `{"redirect_uris":["http://127.0.0.1/cb"]}`
	for i := 1; i <= 20; i++ {
		// The in-memory wiring has no OAuth store: the limiter answers before it is needed.
		if got := e.do("POST", "/oauth/register", body, "203.0.113.70", nil).Code; got == http.StatusTooManyRequests {
			t.Fatalf("registration %d refused", i)
		}
	}
	r := e.do("POST", "/oauth/register", body, "203.0.113.70", nil)
	if r.Code != http.StatusTooManyRequests || r.Header().Get("Retry-After") != "60" {
		t.Fatalf("21st: %d %q", r.Code, r.Header().Get("Retry-After"))
	}
}

func TestWellKnownIsNeverTheSPAShell(t *testing.T) {
	e := newWiringEnvWith(t, oauthOn(wiringOrigin), uiRoot(t))
	html := func(r *http.Request) { r.Header.Set("Accept", "text/html") }
	for _, p := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-authorization-server"} {
		r := e.do("GET", p, "", "198.51.100.1", html)
		if r.Code != http.StatusOK || !strings.HasPrefix(r.Header().Get("Content-Type"), "application/json") || strings.Contains(r.Body.String(), "root") {
			t.Errorf("%s: %d %q %.60s", p, r.Code, r.Header().Get("Content-Type"), r.Body)
		}
	}
	for _, p := range []string{"/.well-known/unknown", "/oauth/unknown", "/oauth", "/oauth/token"} {
		if r := e.do("GET", p, "", "198.51.100.1", html); r.Code != http.StatusNotFound || strings.Contains(r.Body.String(), "root") {
			t.Errorf("%s: %d %.60s, want the not-found answer", p, r.Code, r.Body)
		}
	}
	if r := e.do("GET", "/consent", "", "198.51.100.1", html); r.Code != http.StatusOK || r.Body.String() != uiShell {
		t.Errorf("/consent: %d, want the shell", r.Code)
	}
}

// MCP_OAUTH=off: no metadata, no endpoint, and /oauth is the web UI's again, as in 2.3.0.
func TestOAuthOffRegistersNothingOnTheServer(t *testing.T) {
	e := newWiringEnvWith(t, func(c *config.Config) { c.MCPOAuth = "off" }, uiRoot(t))
	html := func(r *http.Request) { r.Header.Set("Accept", "text/html") }
	for _, p := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-authorization-server"} {
		if r := e.do("GET", p, "", "198.51.100.1", html); r.Code != http.StatusNotFound || strings.Contains(r.Body.String(), "root") {
			t.Errorf("%s: %d %.60s", p, r.Code, r.Body)
		}
	}
	for _, p := range []string{"/oauth/register", "/oauth/token", "/oauth/revoke"} {
		if r := e.do("POST", p, "x=1", "198.51.100.1", nil); r.Code != http.StatusNotFound {
			t.Errorf("POST %s: %d", p, r.Code)
		}
	}
	if r := e.do("GET", "/api/oauth/grants", "", "198.51.100.1", cookie(sessionCookie, memberCookie)); r.Code != http.StatusNotFound {
		t.Errorf("/api/oauth/grants: %d", r.Code)
	}
	if r := e.do("GET", "/oauth/authorize", "", "198.51.100.1", html); r.Code != http.StatusOK || r.Body.String() != uiShell {
		t.Errorf("/oauth/authorize with OAuth off: %d, want the shell as in 2.3.0", r.Code)
	}
}

// CORS is the OAuth server's alone: /mcp and the web UI's API carry none.
func TestNoCORSOnMCPOrTheAPI(t *testing.T) {
	e := newWiringEnvWith(t, oauthOn(wiringOrigin), t.TempDir())
	foreign := func(r *http.Request) { r.Header.Set("Origin", "http://localhost:6274") }
	for _, c := range []struct{ method, path string }{
		{"OPTIONS", "/mcp"}, {"POST", "/mcp"}, {"OPTIONS", "/api/oauth/grants"}, {"GET", "/api/auth/methods"},
	} {
		if r := e.do(c.method, c.path, "", "198.51.100.1", foreign); r.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s %s: Access-Control-Allow-Origin %q", c.method, c.path, r.Header().Get("Access-Control-Allow-Origin"))
		}
	}
	if r := e.do("OPTIONS", "/oauth/token", "", "198.51.100.1", foreign); r.Code != http.StatusNoContent || r.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("OPTIONS /oauth/token: %d %v", r.Code, r.Header())
	}
}

// The wired /mcp guard's 401 names the protected-resource metadata the same server serves, with
// PUBLIC_URL's path inserted after the well-known name; with MCP_OAUTH=off it is the plain Bearer.
func TestMCPChallengeNamesTheServedMetadata(t *testing.T) {
	e := newWiringEnvWith(t, oauthOn("https://gateway.example/gw"), t.TempDir())
	guard := func(e *wiringEnv) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		e.w.service.RequireBearerToken()(http.NotFoundHandler()).ServeHTTP(w, httptest.NewRequest("POST", "/mcp", nil))
		return w
	}
	r := guard(e)
	const want = `Bearer resource_metadata="https://gateway.example/.well-known/oauth-protected-resource/gw/mcp", scope="mcp"`
	if r.Code != http.StatusUnauthorized || r.Header().Get("WWW-Authenticate") != want {
		t.Fatalf("/mcp: %d %q, want %q", r.Code, r.Header().Get("WWW-Authenticate"), want)
	}
	doc := e.do("GET", "/.well-known/oauth-protected-resource/gw/mcp", "", "198.51.100.1", nil)
	if doc.Code != http.StatusOK || !strings.Contains(doc.Body.String(), `"resource":"https://gateway.example/gw/mcp"`) {
		t.Fatalf("metadata: %d %s", doc.Code, doc.Body)
	}
	off := newWiringEnvWith(t, func(c *config.Config) { c.MCPOAuth = "off" }, t.TempDir())
	if r := guard(off); r.Code != http.StatusUnauthorized || r.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Fatalf("off: %d %q", r.Code, r.Header().Get("WWW-Authenticate"))
	}
}
