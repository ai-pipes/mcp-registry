package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	idhttp "github.com/ai-pipes/mcp-registry/internal/modules/identity/http"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx/schematest"
)

// The OAuth authorization server of /mcp over HTTP: the metadata documents, registration,
// authorization, the token and revocation endpoints, and the session API of the consent page.

// pkceHasher keeps the PKCE transform inside the unreserved alphabet, so a challenge it makes is
// well formed (the real one is SHA-256 in infra).
type pkceHasher struct{ fakeHasher }

func (pkceHasher) Base64URL(s string) string { return "b-" + s }

// countingLimiter allows limit hits per key, then refuses with a 60 s delay.
type countingLimiter struct {
	limit int
	hits  map[string]int
}

func (l *countingLimiter) Hit(_ context.Context, key string) (bool, int, bool, error) {
	if l.hits == nil {
		l.hits = map[string]int{}
	}
	l.hits[key]++
	if l.hits[key] > l.limit {
		return false, 60, l.hits[key] == l.limit+1, nil
	}
	return true, 0, false, nil
}

const verifier = "verifier-0123456789-0123456789-0123456789-abcdef"

type oauthEnv struct {
	*env
	oauth    *fakeOAuth
	register *countingLimiter
	token    *countingLimiter
}

// newOAuthEnv is the identity routes with MCP_OAUTH on and PUBLIC_URL publicURL.
func newOAuthEnv(t *testing.T, publicURL string) *oauthEnv {
	t.Helper()
	e := &env{t: t, f: newFixture(), logs: &bytes.Buffer{}}
	o := &oauthEnv{env: e, oauth: newFakeOAuth(e.f.Store, e.f.Clock), register: &countingLimiter{limit: 20}, token: &countingLimiter{limit: 30}}
	d := &e.f.Deps
	d.Hasher = pkceHasher{}
	d.OAuth, d.OAuthEnabled = o.oauth, true
	d.OAuthIssuer, d.OAuthResource = publicURL, publicURL+"/mcp"
	d.RegisterLimiter, d.TokenEndpointLimiter = o.register, o.token
	e.rebuild(false, true)
	return o
}

func jsonOf(t *testing.T, r *http.Response) map[string]any {
	t.Helper()
	var m map[string]any
	b := bodyOf(t, r)
	if err := json.Unmarshal([]byte(b), &m); err != nil {
		t.Fatalf("not a JSON object: %q", b)
	}
	return m
}

func (e *oauthEnv) form(path string, v url.Values, opts ...reqOpt) *http.Response {
	e.t.Helper()
	return e.do("POST", path, v.Encode(), append([]reqOpt{withHeader("Content-Type", "application/x-www-form-urlencoded")}, opts...)...)
}

// registerClient registers a client with redirect and returns its id.
func (e *oauthEnv) registerClient(redirect string) string {
	e.t.Helper()
	r := e.do("POST", "/oauth/register", `{"client_name":"Code","redirect_uris":["`+redirect+`"]}`)
	if r.StatusCode != http.StatusCreated {
		e.t.Fatalf("register: %d %s", r.StatusCode, bodyOf(e.t, r))
	}
	return jsonOf(e.t, r)["client_id"].(string)
}

// authorize starts an authorization and returns the request id of the consent page.
func (e *oauthEnv) authorize(clientID, redirect string) string {
	e.t.Helper()
	q := url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect}, "state": {"st-1"},
		"code_challenge": {"b-" + verifier}, "code_challenge_method": {"S256"},
	}
	r := e.do("GET", "/oauth/authorize?"+q.Encode(), "")
	loc := r.Header.Get("Location")
	if r.StatusCode != http.StatusFound || !strings.HasPrefix(loc, "/consent?request=") {
		e.t.Fatalf("authorize: %d %q", r.StatusCode, loc)
	}
	u, _ := url.Parse(loc)
	return u.Query().Get("request")
}

// codeFor runs registration, authorization and the person's consent and returns the code.
func (e *oauthEnv) codeFor(redirect string, session *http.Cookie) (clientID, code string) {
	e.t.Helper()
	clientID = e.registerClient(redirect)
	id := e.authorize(clientID, redirect)
	r := e.do("POST", "/api/oauth/authorization/decision", `{"request":"`+id+`","allow":true}`, withCookie(session))
	if r.StatusCode != http.StatusOK {
		e.t.Fatalf("decision: %d %s", r.StatusCode, bodyOf(e.t, r))
	}
	to, _ := url.Parse(jsonOf(e.t, r)["redirectTo"].(string))
	return clientID, to.Query().Get("code")
}

func TestWellKnownMetadata(t *testing.T) {
	for _, c := range []struct{ publicURL, path string }{
		{"https://mcp.example.com", ""},
		{"https://mcp.example.com/gw", "/gw"},
	} {
		t.Run(c.publicURL, func(t *testing.T) {
			e := newOAuthEnv(t, c.publicURL)
			iss := c.publicURL
			prm := map[string]any{
				"resource": iss + "/mcp", "authorization_servers": []any{iss}, "scopes_supported": []any{"mcp"},
				"bearer_methods_supported": []any{"header"}, "resource_name": "mcp-registry",
			}
			for _, p := range []string{"/.well-known/oauth-protected-resource" + c.path, "/.well-known/oauth-protected-resource" + c.path + "/mcp"} {
				r := e.do("GET", p, "")
				if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
					t.Fatalf("%s: %d %q", p, r.StatusCode, r.Header.Get("Content-Type"))
				}
				if got := jsonOf(t, r); !equalJSON(got, prm) {
					t.Errorf("%s: %v, want %v", p, got, prm)
				}
			}
			as := map[string]any{
				"issuer":                                         iss,
				"authorization_endpoint":                         iss + "/oauth/authorize",
				"token_endpoint":                                 iss + "/oauth/token",
				"registration_endpoint":                          iss + "/oauth/register",
				"revocation_endpoint":                            iss + "/oauth/revoke",
				"response_types_supported":                       []any{"code"},
				"grant_types_supported":                          []any{"authorization_code", "refresh_token"},
				"code_challenge_methods_supported":               []any{"S256"},
				"token_endpoint_auth_methods_supported":          []any{"none"},
				"revocation_endpoint_auth_methods_supported":     []any{"none"},
				"scopes_supported":                               []any{"mcp"},
				"authorization_response_iss_parameter_supported": true,
			}
			p := "/.well-known/oauth-authorization-server" + c.path
			r := e.do("GET", p, "")
			if got := jsonOf(t, r); r.StatusCode != 200 || !equalJSON(got, as) {
				t.Errorf("%s: %d %v, want %v", p, r.StatusCode, got, as)
			}
			if c.path != "" {
				for _, p := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-authorization-server"} {
					if r := e.do("GET", p, ""); r.StatusCode != http.StatusNotFound {
						t.Errorf("%s without the path: %d, want 404 (the documents are at the inserted path)", p, r.StatusCode)
					}
				}
			}
		})
	}
}

func equalJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestRegisterAnswersRFC7591(t *testing.T) {
	e := newOAuthEnv(t, "https://mcp.example.com")
	r := e.do("POST", "/oauth/register", `{"client_name":"Claude Code","redirect_uris":["http://localhost:4567/callback"],"grant_types":["authorization_code","refresh_token"],"response_types":["code"],"token_endpoint_auth_method":"none","scope":"mcp","logo_uri":"https://x.example/l.png"}`)
	if r.StatusCode != http.StatusCreated || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("register: %d %q", r.StatusCode, r.Header.Get("Cache-Control"))
	}
	got := jsonOf(t, r)
	id, _ := got["client_id"].(string)
	if id == "" {
		t.Fatalf("no client_id: %v", got)
	}
	if issued, ok := got["client_id_issued_at"].(float64); !ok || int64(issued) != e.f.Clock.Now().Unix() {
		t.Errorf("client_id_issued_at %v", got["client_id_issued_at"])
	}
	want := map[string]any{
		"client_id": id, "client_id_issued_at": got["client_id_issued_at"], "client_name": "Claude Code",
		"redirect_uris": []any{"http://localhost:4567/callback"}, "grant_types": []any{"authorization_code", "refresh_token"},
		"response_types": []any{"code"}, "token_endpoint_auth_method": "none", "application_type": "native",
	}
	if !equalJSON(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
	r = e.do("POST", "/oauth/register", `{"redirect_uris":["https://vscode.dev/redirect"],"application_type":"web","client_uri":"https://code.visualstudio.com"}`)
	got = jsonOf(t, r)
	if r.StatusCode != http.StatusCreated || got["application_type"] != "web" || got["client_uri"] != "https://code.visualstudio.com" || got["client_name"] != "MCP client" {
		t.Errorf("web client: %d %v", r.StatusCode, got)
	}
}

func TestRegisterRefusalsAreRFC7591(t *testing.T) {
	e := newOAuthEnv(t, "https://mcp.example.com")
	for _, c := range []struct{ name, body, code string }{
		{"no redirect", `{"client_name":"x"}`, "invalid_redirect_uri"},
		{"a foreign scheme", `{"redirect_uris":["cursor://cb"]}`, "invalid_redirect_uri"},
		{"redirects of the wrong type", `{"redirect_uris":"http://localhost/cb"}`, "invalid_client_metadata"},
		{"a client secret method", `{"redirect_uris":["http://localhost/cb"],"token_endpoint_auth_method":"client_secret_basic"}`, "invalid_client_metadata"},
		{"not JSON", `{`, "invalid_client_metadata"},
		{"implicit grant", `{"redirect_uris":["http://localhost/cb"],"grant_types":["implicit"]}`, "invalid_client_metadata"},
	} {
		r := e.do("POST", "/oauth/register", c.body)
		got := jsonOf(t, r)
		if r.StatusCode != http.StatusBadRequest || got["error"] != c.code || got["error_description"] == "" || r.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %v %q", c.name, r.StatusCode, got, r.Header.Get("Cache-Control"))
		}
	}
	if len(e.oauth.clients) != 0 {
		t.Errorf("%d clients stored by refused registrations", len(e.oauth.clients))
	}
}

func TestRegisterIsRateLimitedPerIP(t *testing.T) {
	e := newOAuthEnv(t, "https://mcp.example.com")
	body := `{"redirect_uris":["http://127.0.0.1/cb"]}`
	for i := 1; i <= 20; i++ {
		if r := e.do("POST", "/oauth/register", body, fromAddr("203.0.113.5:1000")); r.StatusCode != http.StatusCreated {
			t.Fatalf("registration %d: %d", i, r.StatusCode)
		}
	}
	r := e.do("POST", "/oauth/register", body, fromAddr("203.0.113.5:1000"))
	got := jsonOf(t, r)
	if r.StatusCode != http.StatusTooManyRequests || r.Header.Get("Retry-After") != "60" || got["error"] != "rate_limited" {
		t.Fatalf("21st: %d %q %v", r.StatusCode, r.Header.Get("Retry-After"), got)
	}
	if r := e.do("POST", "/oauth/register", body, fromAddr("203.0.113.6:1000")); r.StatusCode != http.StatusCreated {
		t.Fatalf("another address: %d", r.StatusCode)
	}
}

func TestAuthorizeNeverRedirectsToAnUnknownURI(t *testing.T) {
	e := newOAuthEnv(t, "https://mcp.example.com")
	id := e.registerClient("http://127.0.0.1/cb")
	good := func() url.Values {
		return url.Values{
			"response_type": {"code"}, "client_id": {id}, "redirect_uri": {"http://127.0.0.1:5555/cb"}, "state": {"s"},
			"code_challenge": {"b-" + verifier}, "code_challenge_method": {"S256"},
		}
	}
	errorPage := func(name string, q string, code string) {
		t.Helper()
		r := e.do("GET", "/oauth/authorize?"+q, "")
		if loc := r.Header.Get("Location"); r.StatusCode != http.StatusFound || loc != "/consent/error?code="+code {
			t.Errorf("%s: %d %q, want the error page with %s", name, r.StatusCode, loc, code)
		}
	}
	q := good()
	q.Set("client_id", "00000000-0000-4000-8000-399999999999")
	errorPage("unknown client", q.Encode(), "invalid_client")
	q = good()
	q.Del("client_id")
	errorPage("no client", q.Encode(), "invalid_client")
	for _, evil := range []string{"http://127.0.0.1.evil.com/cb", "https://evil.com/cb", "http://localhost@evil.com/cb", "http://127.0.0.1:8080/cb/../x"} {
		q = good()
		q.Set("redirect_uri", evil)
		errorPage("redirect "+evil, q.Encode(), "invalid_redirect_uri")
	}
	errorPage("a repeated redirect_uri", good().Encode()+"&redirect_uri=https%3A%2F%2Fevil.com%2Fcb", "invalid_request")
	errorPage("a repeated state", good().Encode()+"&state=again", "invalid_request")
	errorPage("a malformed query", good().Encode()+"&%zz", "invalid_request")

	// Once the client and its redirect URI are known, a refusal goes back to the client.
	q = good()
	q.Set("code_challenge_method", "plain")
	r := e.do("GET", "/oauth/authorize?"+q.Encode(), "")
	loc, _ := url.Parse(r.Header.Get("Location"))
	if r.StatusCode != http.StatusFound || loc.Host != "127.0.0.1:5555" || loc.Query().Get("error") != "invalid_request" ||
		loc.Query().Get("state") != "s" || loc.Query().Get("iss") != "https://mcp.example.com" {
		t.Errorf("plain PKCE: %d %v", r.StatusCode, loc)
	}
	if len(e.oauth.requests) != 0 {
		t.Errorf("%d requests stored by refusals", len(e.oauth.requests))
	}
}

func TestTheFlowOverHTTP(t *testing.T) {
	e := newOAuthEnv(t, "https://mcp.example.com")
	ann, _ := e.signIn("ann", false)
	clientID := e.registerClient("http://127.0.0.1/cb")
	id := e.authorize(clientID, "http://127.0.0.1:7000/cb")

	r := e.do("POST", "/api/oauth/authorization", `{"request":"`+id+`"}`, withCookie(ann))
	b := bodyOf(t, r)
	if r.StatusCode != 200 || r.Header.Get("Cache-Control") != "no-store" || b != `{"clientName":"Code","clientUri":null,"redirectHost":"127.0.0.1:7000","scope":"mcp","clientHost":null,"loopbackRedirect":false}` {
		t.Fatalf("view: %d %s", r.StatusCode, b)
	}
	schematest.Valid(t, "AuthorizationView", b)
	if r := e.do("POST", "/api/oauth/authorization", `{"request":"`+id+`"}`); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("view without a session: %d", r.StatusCode)
	}
	for _, body := range []string{`{"request":"nope"}`, `{"request":"` + strings.Repeat("x", 200) + `"}`} {
		if r := e.do("POST", "/api/oauth/authorization", body, withCookie(ann)); r.StatusCode != http.StatusNotFound {
			t.Errorf("unknown request %.20s: %d", body, r.StatusCode)
		}
	}
	if r := e.do("POST", "/api/oauth/authorization/decision", `{"request":"nope","allow":true}`, withCookie(ann)); r.StatusCode != http.StatusNotFound {
		t.Errorf("decision on an unknown request: %d", r.StatusCode)
	}
	for _, body := range []string{`{}`, `{"allow":true}`, `{"request":"` + id + `"}`} {
		if r := e.do("POST", "/api/oauth/authorization/decision", body, withCookie(ann)); r.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("decision %s: %d", body, r.StatusCode)
		}
	}
	if r := e.do("POST", "/api/oauth/authorization", `{}`, withCookie(ann)); r.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("view without a request: %d", r.StatusCode)
	}
	r = e.do("POST", "/api/oauth/authorization/decision", `{"request":"`+id+`","allow":true}`, withCookie(ann))
	b = bodyOf(t, r)
	schematest.Valid(t, "DecisionResponse", b)
	var dec struct {
		RedirectTo string `json:"redirectTo"`
	}
	_ = json.Unmarshal([]byte(b), &dec)
	to, _ := url.Parse(dec.RedirectTo)
	code := to.Query().Get("code")
	if r.StatusCode != 200 || r.Header.Get("Cache-Control") != "no-store" || to.Host != "127.0.0.1:7000" || !strings.HasPrefix(code, "oac_") || to.Query().Get("state") != "st-1" {
		t.Fatalf("decision: %d %s", r.StatusCode, b)
	}

	r = e.form("/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "client_id": {clientID},
		"redirect_uri": {"http://127.0.0.1:7000/cb"}, "code_verifier": {verifier}, "resource": {"https://mcp.example.com/mcp"},
	})
	if r.StatusCode != 200 || r.Header.Get("Cache-Control") != "no-store" || r.Header.Get("Pragma") != "no-cache" {
		t.Fatalf("token: %d %q %q %s", r.StatusCode, r.Header.Get("Cache-Control"), r.Header.Get("Pragma"), bodyOf(t, r))
	}
	tok := jsonOf(t, r)
	keys := []string{}
	for k := range tok {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	access, _ := tok["access_token"].(string)
	refresh, _ := tok["refresh_token"].(string)
	if !slices.Equal(keys, []string{"access_token", "expires_in", "refresh_token", "scope", "token_type"}) ||
		!strings.HasPrefix(access, "oat_") || !strings.HasPrefix(refresh, "ort_") ||
		tok["token_type"] != "Bearer" || tok["expires_in"] != float64(3600) || tok["scope"] != "mcp" {
		t.Fatalf("token response %v", tok)
	}

	r = e.form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {clientID}})
	next := jsonOf(t, r)
	if r.StatusCode != 200 || next["refresh_token"] == refresh || !strings.HasPrefix(next["refresh_token"].(string), "ort_") {
		t.Fatalf("refresh: %d %v", r.StatusCode, next)
	}

	r = e.do("GET", "/api/oauth/grants", "", withCookie(ann))
	b = bodyOf(t, r)
	schematest.Valid(t, "OAuthGrantList", b)
	var grants []map[string]any
	_ = json.Unmarshal([]byte(b), &grants)
	if r.StatusCode != 200 || len(grants) != 1 || grants[0]["clientName"] != "Code" || grants[0]["startedAt"] != "2026-01-01T00:00:00.000Z" {
		t.Fatalf("grants: %d %s", r.StatusCode, b)
	}
	gid := grants[0]["id"].(string)

	// Revocation: 200 whatever the token.
	for _, v := range []url.Values{
		{"token": {"oat_unknown"}, "client_id": {clientID}},
		{"token": {"garbage"}, "client_id": {clientID}},
		{"token": {next["access_token"].(string)}, "client_id": {"00000000-0000-4000-8000-399999999999"}},
	} {
		if r := e.form("/oauth/revoke", v); r.StatusCode != 200 {
			t.Errorf("revoke %v: %d", v, r.StatusCode)
		}
	}
	if e.oauth.liveGrants() != 1 {
		t.Fatal("a foreign or unknown token revoked the chain")
	}
	bob, _ := e.signIn("bob", false)
	if r := e.do("DELETE", "/api/oauth/grants/"+gid, "", withCookie(bob)); r.StatusCode != http.StatusNotFound {
		t.Errorf("another person's grant: %d", r.StatusCode)
	}
	if r := e.do("DELETE", "/api/oauth/grants/not-a-uuid", "", withCookie(ann)); r.StatusCode != http.StatusNotFound {
		t.Errorf("a malformed id: %d", r.StatusCode)
	}
	if r := e.do("DELETE", "/api/oauth/grants/"+gid, "", withCookie(ann)); r.StatusCode != http.StatusNoContent {
		t.Fatalf("revoke own grant: %d %s", r.StatusCode, bodyOf(t, r))
	}
	if e.oauth.liveGrants() != 0 {
		t.Fatal("the grant is still live")
	}
	if r := e.form("/oauth/revoke", url.Values{"token": {next["refresh_token"].(string)}, "client_id": {clientID}}); r.StatusCode != 200 {
		t.Errorf("revoke of a revoked chain: %d", r.StatusCode)
	}
}

// The consent API is the web UI's: a sk_ bearer and a missing session are refused.
func TestConsentAPINeedsASession(t *testing.T) {
	e := newOAuthEnv(t, "https://mcp.example.com")
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/api/oauth/authorization", `{"request":"x"}`},
		{"POST", "/api/oauth/authorization/decision", `{"request":"x","allow":true}`},
		{"GET", "/api/oauth/grants", ""},
		{"DELETE", "/api/oauth/grants/00000000-0000-4000-8000-400000000001", ""},
		{"GET", "/api/oauth/unknown", ""},
	} {
		if r := e.do(c.method, c.path, c.body, withHeader("Authorization", "Bearer sk_x")); r.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s: %d", c.method, c.path, r.StatusCode)
		}
	}
}

func TestTokenErrorsAreRFC6749(t *testing.T) {
	e := newOAuthEnv(t, "https://mcp.example.com")
	ann, _ := e.signIn("ann", false)
	clientID, code := e.codeFor("http://localhost/cb", ann)
	form := "application/x-www-form-urlencoded"
	cases := []struct {
		name, body, contentType string
		status                  int
		code                    string
	}{
		{"no grant type", "client_id=" + clientID, form, 400, "invalid_request"},
		{"another grant type", "grant_type=client_credentials&client_id=" + clientID, form, 400, "unsupported_grant_type"},
		{"JSON instead of a form", `{"grant_type":"authorization_code"}`, "application/json", 400, "invalid_request"},
		{"no content type", "grant_type=authorization_code", "", 400, "invalid_request"},
		{"a repeated parameter", "grant_type=authorization_code&code=" + code + "&code=" + code + "&client_id=" + clientID + "&code_verifier=" + verifier, form, 400, "invalid_request"},
		{"a malformed form", "grant_type=authorization_code&%zz", form, 400, "invalid_request"},
		{"an unknown client", "grant_type=authorization_code&code=oac_x&code_verifier=" + verifier + "&client_id=00000000-0000-4000-8000-399999999999", form, 401, "invalid_client"},
		{"a wrong verifier", "grant_type=authorization_code&code=" + code + "&client_id=" + clientID + "&code_verifier=" + strings.Repeat("v", 43), form, 400, "invalid_grant"},
		{"the code again", "grant_type=authorization_code&code=" + code + "&client_id=" + clientID + "&code_verifier=" + verifier, form, 400, "invalid_grant"},
		{"a foreign resource", "grant_type=refresh_token&refresh_token=ort_x&client_id=" + clientID + "&resource=https%3A%2F%2Fother.example%2Fmcp", form, 400, "invalid_target"},
		{"a bad scope", "grant_type=refresh_token&refresh_token=ort_x&client_id=" + clientID + "&scope=admin", form, 400, "invalid_scope"},
		{"an unknown refresh token", "grant_type=refresh_token&refresh_token=ort_x&client_id=" + clientID, form, 400, "invalid_grant"},
	}
	for _, c := range cases {
		setType := withHeader("Content-Type", c.contentType)
		if c.contentType == "" {
			// e.do sets JSON for a body; take it away.
			setType = func(r *http.Request) { r.Header.Del("Content-Type") }
		}
		r := e.do("POST", "/oauth/token", c.body, setType)
		got := jsonOf(t, r)
		desc, _ := got["error_description"].(string)
		if r.StatusCode != c.status || got["error"] != c.code || desc == "" || len(got) != 2 ||
			r.Header.Get("Cache-Control") != "no-store" || r.Header.Get("Pragma") != "no-cache" ||
			!strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			t.Errorf("%s: %d %v %q", c.name, r.StatusCode, got, r.Header.Get("Cache-Control"))
		}
		if strings.Contains(desc, code) || strings.Contains(desc, verifier) {
			t.Errorf("%s: the description repeats a value: %q", c.name, desc)
		}
	}
	// The failures spend the address's budget; past it the answer is 429 with Retry-After.
	for range 30 {
		e.form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"ort_x"}, "client_id": {clientID}})
	}
	r := e.form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"ort_x"}, "client_id": {clientID}})
	if got := jsonOf(t, r); r.StatusCode != http.StatusTooManyRequests || r.Header.Get("Retry-After") != "60" || got["error"] != "rate_limited" {
		t.Errorf("past the budget: %d %q %v", r.StatusCode, r.Header.Get("Retry-After"), got)
	}
}

func TestRevokeRefusesOnlyAMalformedRequest(t *testing.T) {
	e := newOAuthEnv(t, "https://mcp.example.com")
	for _, c := range []struct {
		name, body, contentType string
	}{
		{"no token", "client_id=x", "application/x-www-form-urlencoded"},
		{"JSON", `{"token":"oat_x"}`, "application/json"},
		{"a repeated token", "token=oat_a&token=oat_b", "application/x-www-form-urlencoded"},
		{"no client_id", "token=oat_x", "application/x-www-form-urlencoded"},
		{"an empty client_id", "token=oat_x&client_id=", "application/x-www-form-urlencoded"},
	} {
		r := e.do("POST", "/oauth/revoke", c.body, withHeader("Content-Type", c.contentType))
		if got := jsonOf(t, r); r.StatusCode != 400 || got["error"] != "invalid_request" {
			t.Errorf("%s: %d %v", c.name, r.StatusCode, got)
		}
	}
	r := e.form("/oauth/revoke", url.Values{"token": {"oat_x"}})
	if got := jsonOf(t, r); got["error_description"] != "client_id is required" {
		t.Errorf("no client_id: %v", got)
	}
}

// CORS (decision 6): on the metadata documents, registration, token and revocation only; never
// on the authorization endpoint (a navigation) or the web UI's API.
func TestCORSOnlyWhereDecided(t *testing.T) {
	e := newOAuthEnv(t, "https://mcp.example.com")
	open := []string{
		"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp",
		"/.well-known/oauth-authorization-server", "/oauth/register", "/oauth/token", "/oauth/revoke",
	}
	for _, p := range open {
		r := e.do("OPTIONS", p, "", withHeader("Origin", "http://localhost:6274"), withHeader("Access-Control-Request-Method", "POST"))
		h := r.Header
		if r.StatusCode != http.StatusNoContent || h.Get("Access-Control-Allow-Origin") != "*" ||
			h.Get("Access-Control-Allow-Methods") != "GET, POST" || h.Get("Access-Control-Allow-Headers") != "Content-Type, MCP-Protocol-Version" ||
			h.Get("Access-Control-Allow-Credentials") != "" {
			t.Errorf("OPTIONS %s: %d %v", p, r.StatusCode, h)
		}
	}
	for _, p := range open[:3] {
		if r := e.do("GET", p, "", withHeader("Origin", "http://localhost:6274")); r.Header.Get("Access-Control-Allow-Origin") != "*" {
			t.Errorf("GET %s: no Access-Control-Allow-Origin", p)
		}
	}
	for _, p := range open[3:] {
		r := e.do("POST", p, "x=1", withHeader("Content-Type", "application/x-www-form-urlencoded"))
		if r.Header.Get("Access-Control-Allow-Origin") != "*" {
			t.Errorf("POST %s (refused): no Access-Control-Allow-Origin", p)
		}
	}
	ann, _ := e.signIn("ann", false)
	for _, c := range []struct{ method, path string }{
		{"GET", "/oauth/authorize?client_id=x"},
		{"OPTIONS", "/oauth/authorize"},
		{"GET", "/api/oauth/grants"},
		{"OPTIONS", "/api/oauth/grants"},
		{"OPTIONS", "/api/oauth/authorization/decision"},
	} {
		r := e.do(c.method, c.path, "", withCookie(ann), withHeader("Origin", "http://localhost:6274"))
		if r.Header.Get("Access-Control-Allow-Origin") != "" || r.Header.Get("Access-Control-Allow-Methods") != "" {
			t.Errorf("%s %s: CORS headers %v", c.method, c.path, r.Header)
		}
	}
}

// MCP_OAUTH=off: not one OAuth route exists, so every path is the router's not-found.
func TestOAuthOffRegistersNothing(t *testing.T) {
	f := newFixture()
	f.Deps.OAuth = newFakeOAuth(f.Store, f.Clock)
	f.Deps.OAuthIssuer, f.Deps.OAuthResource = "https://mcp.example.com", "https://mcp.example.com/mcp"
	routes, prefixes := idhttp.Routes(identity.New(f.Deps, identity.Options{}), f.Deps, idhttp.Options{})
	for _, r := range routes {
		if strings.HasPrefix(r.Path, "/oauth") || strings.HasPrefix(r.Path, "/.well-known") || strings.HasPrefix(r.Path, "/api/oauth") {
			t.Errorf("route %s %s with OAuth off", r.Method, r.Path)
		}
	}
	for _, p := range prefixes {
		if strings.HasPrefix(p.Path, "/api/oauth") {
			t.Errorf("prefix %s with OAuth off", p.Path)
		}
	}
	e := &env{t: t, f: f, logs: &bytes.Buffer{}}
	e.rebuild(false, true)
	for _, p := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-authorization-server", "/oauth/authorize"} {
		if r := e.do("GET", p, ""); r.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: %d", p, r.StatusCode)
		}
	}
	if r := e.do("POST", "/oauth/register", `{}`); r.StatusCode != http.StatusNotFound {
		t.Errorf("POST /oauth/register: %d", r.StatusCode)
	}
}

// The consent request id is a secret (stored hashed): it travels in the body, never in a path or
// query, so the access log (which records the path) never holds it.
func TestConsentRequestIDNeverReachesTheAccessLog(t *testing.T) {
	e := newOAuthEnv(t, "https://mcp.example.com")
	ann, _ := e.signIn("ann", false)
	clientID := e.registerClient("http://127.0.0.1/cb")
	id := e.authorize(clientID, "http://127.0.0.1/cb")
	e.logs.Reset()
	if r := e.do("POST", "/api/oauth/authorization", `{"request":"`+id+`"}`, withCookie(ann)); r.StatusCode != 200 {
		t.Fatalf("view: %d", r.StatusCode)
	}
	if r := e.do("POST", "/api/oauth/authorization/decision", `{"request":"`+id+`","allow":false}`, withCookie(ann)); r.StatusCode != 200 {
		t.Fatalf("decision: %d", r.StatusCode)
	}
	logs := e.logs.String()
	if n := strings.Count(logs, `"msg":"request"`); n != 2 {
		t.Fatalf("%d access records, want 2:\n%s", n, logs)
	}
	if strings.Contains(logs, id) {
		t.Errorf("the request id is in the log:\n%s", logs)
	}
}

// HEAD of the authorization endpoint is refused (405, Allow: GET) and stores no request.
func TestHeadAuthorizeStoresNothing(t *testing.T) {
	e := newOAuthEnv(t, "https://mcp.example.com")
	clientID := e.registerClient("http://127.0.0.1/cb")
	q := url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {"http://127.0.0.1/cb"},
		"code_challenge": {"b-" + verifier}, "code_challenge_method": {"S256"},
	}
	r := e.do("HEAD", "/oauth/authorize?"+q.Encode(), "")
	if r.StatusCode != http.StatusMethodNotAllowed || r.Header.Get("Allow") != "GET" || r.Header.Get("Location") != "" {
		t.Errorf("HEAD: %d %v", r.StatusCode, r.Header)
	}
	if len(e.oauth.requests) != 0 {
		t.Errorf("HEAD stored %d requests", len(e.oauth.requests))
	}
}

// A PUBLIC_URL path with a percent-escape: the router matches the escaped request path, so the
// document is found at the inserted path as a client writes it from the issuer.
func TestWellKnownWithAnEscapedPath(t *testing.T) {
	e := newOAuthEnv(t, "https://mcp.example.com/g%20w")
	r := e.do("GET", "/.well-known/oauth-authorization-server/g%20w", "")
	if got := jsonOf(t, r); r.StatusCode != 200 || got["issuer"] != "https://mcp.example.com/g%20w" {
		t.Errorf("%d %v", r.StatusCode, got)
	}
}
