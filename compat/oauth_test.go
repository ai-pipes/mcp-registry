//go:build compat

package compat_test

// The gateway as the OAuth authorization server of its own /mcp (decided mcp-oauth, the reference
// behaviour since 2.4.0; MCP_OAUTH): the metadata documents, dynamic client registration, the
// authorization code flow with PKCE and the person's consent through the web API (no browser: the
// session cookie of a link sign-in), the token endpoint, /mcp with an oat_ access token, refresh
// rotation, the reuse of a spent refresh token revoking the whole chain, revocation (RFC 7009) and
// the audit records. MCP_OAUTH=off answers as 2.3.0 did: every one of these paths is the plain 404,
// GET /oauth/* of a browser is the UI shell, and /mcp's challenge is plain Bearer. The browser half
// of the flow is e2e/flows/14-oauth-client.spec.ts.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// oauthRedirect is the client's registered redirect URI; a loopback redirect matches on any port
// (RFC 8252 section 7.3), so the flow sends oauthRedirectPort.
const (
	oauthRedirect     = "http://127.0.0.1/cb"
	oauthRedirectPort = "http://127.0.0.1:7000/cb"
)

func TestMCPOAuth(t *testing.T) {
	s := harness.Shared(t)

	t.Run("the metadata documents", func(t *testing.T) {
		prm := map[string]any{
			"resource": s.BaseURL + "/mcp", "authorization_servers": []any{s.BaseURL}, "scopes_supported": []any{"mcp"},
			"bearer_methods_supported": []any{"header"}, "resource_name": "mcp-registry",
		}
		as := map[string]any{
			"issuer":                                         s.BaseURL,
			"authorization_endpoint":                         s.BaseURL + "/oauth/authorize",
			"token_endpoint":                                 s.BaseURL + "/oauth/token",
			"registration_endpoint":                          s.BaseURL + "/oauth/register",
			"revocation_endpoint":                            s.BaseURL + "/oauth/revoke",
			"response_types_supported":                       []any{"code"},
			"grant_types_supported":                          []any{"authorization_code", "refresh_token"},
			"code_challenge_methods_supported":               []any{"S256"},
			"token_endpoint_auth_methods_supported":          []any{"none"},
			"revocation_endpoint_auth_methods_supported":     []any{"none"},
			"scopes_supported":                               []any{"mcp"},
			"authorization_response_iss_parameter_supported": true,
		}
		if s.Fixed(harness.DevMCP2026) {
			// Client ID Metadata Documents (MCP 2026-07-28), MCP_OAUTH_CIMD=on by default.
			as["client_id_metadata_document_supported"] = true
		}
		for _, c := range []struct {
			path string
			want map[string]any
		}{
			{"/.well-known/oauth-protected-resource/mcp", prm},
			{"/.well-known/oauth-protected-resource", prm},
			{"/.well-known/oauth-authorization-server", as},
		} {
			r := s.Anonymous().Do(t, "GET", c.path, nil)
			var got map[string]any
			r.Decode(t, &got)
			if r.Status != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") ||
				r.Header.Get("Access-Control-Allow-Origin") != "*" || !reflect.DeepEqual(got, c.want) {
				t.Errorf("GET %s: %d %q %q %v, want %v", c.path, r.Status, r.Header.Get("Content-Type"),
					r.Header.Get("Access-Control-Allow-Origin"), got, c.want)
			}
		}
		// The challenge of /mcp points at the first document.
		if r := oauthToolsList(t, s, ""); r.Status != 401 || r.Header.Get("Www-Authenticate") != mcpChallenge(s, "", "") {
			t.Errorf("/mcp without a token: %d %q", r.Status, r.Header.Get("Www-Authenticate"))
		}
	})

	// A client_id that is the URL of a metadata document on an address of the gateway's own network
	// (host.docker.internal, a private address): the reference knows no such client, the image under
	// test refuses to fetch it (netguard, whatever UPSTREAM_DENY_PRIVATE says). Both answer the error
	// page, neither connects to the address, neither stores a client.
	t.Run("a metadata-document client on a private address", func(t *testing.T) {
		// Every interface, as the fakes listen on Linux: the container reaches the test process
		// through host.docker.internal.
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", ":0")
		if err != nil {
			t.Fatal(err)
		}
		var accepted atomic.Int32
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				accepted.Add(1)
				_ = c.Close()
			}
		}()
		t.Cleanup(func() { _ = ln.Close() })
		port := ln.Addr().(*net.TCPAddr).Port
		docURL := "https://host.docker.internal:" + strconv.Itoa(port) + "/oauth/client.json"
		q := url.Values{
			"response_type": {"code"}, "client_id": {docURL}, "redirect_uri": {oauthRedirectPort}, "state": {"st-cimd"},
			"code_challenge": {oauthChallenge(oauthVerifier)}, "code_challenge_method": {"S256"}, "scope": {"mcp"},
		}
		r := s.Anonymous().Do(t, "GET", "/oauth/authorize?"+q.Encode(), nil, "Accept: text/html")
		if r.Status != 302 || r.Header.Get("Location") != "/consent/error?code=invalid_client" {
			t.Errorf("GET /oauth/authorize: %d %q", r.Status, r.Header.Get("Location"))
		}
		if n := accepted.Load(); n != 0 {
			t.Errorf("the gateway connected to the private address %d time(s)", n)
		}
		if s.Fixed(harness.DevMCP2026) { // 2.4.0 has no metadata_url column (0024)
			var stored int
			if err := s.DB.QueryRow(t.Context(), `select count(*) from identity.oauth_clients where metadata_url = $1`, docURL).Scan(&stored); err != nil || stored != 0 {
				t.Errorf("stored clients of the document: %d %v", stored, err)
			}
		}
	})

	sub := harness.Unique("oauth-person")
	person := s.Member(t, sub)
	personID := whoami(t, person).UserID
	clientID := oauthRegister(t, s, "Compat Client")

	// The first chain: consent, code, tokens, /mcp, refresh, then the spent refresh token again.
	t.Run("authorization code, /mcp, refresh, reuse revokes the chain", func(t *testing.T) {
		code := oauthConsent(t, s, person, clientID, "st-1")
		first := oauthToken(t, s, url.Values{
			"grant_type": {"authorization_code"}, "code": {code}, "client_id": {clientID},
			"redirect_uri": {oauthRedirectPort}, "code_verifier": {oauthVerifier}, "resource": {s.BaseURL + "/mcp"},
		})
		if first.Status != 200 || first.Header.Get("Cache-Control") != "no-store" || first.Header.Get("Pragma") != "no-cache" {
			t.Fatalf("token: %d %q %q %s", first.Status, first.Header.Get("Cache-Control"), first.Header.Get("Pragma"), first.Body)
		}
		pair1 := oauthPair(t, first)

		// A code is good once.
		if r := oauthToken(t, s, url.Values{
			"grant_type": {"authorization_code"}, "code": {code}, "client_id": {clientID},
			"redirect_uri": {oauthRedirectPort}, "code_verifier": {oauthVerifier},
		}); r.Status != 400 || oauthError(t, r) != "invalid_grant" {
			t.Errorf("the code a second time: %d %s", r.Status, r.Body)
		}

		oauthOpensMCP(t, s, pair1.Access)
		chain1 := oauthGrantOf(t, person, "Compat Client")

		// Refresh rotates both tokens.
		r := oauthToken(t, s, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {pair1.Refresh}, "client_id": {clientID}})
		if r.Status != 200 {
			t.Fatalf("refresh: %d %s", r.Status, r.Body)
		}
		pair2 := oauthPair(t, r)
		if pair2.Refresh == pair1.Refresh || pair2.Access == pair1.Access {
			t.Fatal("refresh did not rotate the tokens")
		}
		oauthOpensMCP(t, s, pair2.Access)

		// The spent refresh token again: refused, and the whole chain with it.
		if r := oauthToken(t, s, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {pair1.Refresh}, "client_id": {clientID}}); r.Status != 400 || oauthError(t, r) != "invalid_grant" {
			t.Fatalf("the spent refresh token: %d %s", r.Status, r.Body)
		}
		if r := oauthToken(t, s, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {pair2.Refresh}, "client_id": {clientID}}); r.Status != 400 || oauthError(t, r) != "invalid_grant" {
			t.Errorf("the chain's current refresh token after the reuse: %d %s", r.Status, r.Body)
		}
		oauthRefusedOnMCP(t, s, "the chain's current access token after the reuse", pair2.Access)
		if got := auditRows(t, s, "where action = 'oauth.refresh_reuse' and target = $1", chain1); len(got) != 1 ||
			got[0].ActorID != nil || got[0].Meta["clientId"] != clientID || got[0].Meta["userId"] != personID {
			t.Errorf("oauth.refresh_reuse records: %+v", got)
		}
		if len(oauthGrants(t, person)) != 0 {
			t.Error("the revoked chain is still listed")
		}
	})

	t.Run("the revocation endpoint", func(t *testing.T) {
		code := oauthConsent(t, s, person, clientID, "st-2")
		r := oauthToken(t, s, url.Values{
			"grant_type": {"authorization_code"}, "code": {code}, "client_id": {clientID},
			"redirect_uri": {oauthRedirectPort}, "code_verifier": {oauthVerifier},
		})
		if r.Status != 200 {
			t.Fatalf("token: %d %s", r.Status, r.Body)
		}
		pair := oauthPair(t, r)
		oauthOpensMCP(t, s, pair.Access)
		chain := oauthGrantOf(t, person, "Compat Client")

		// An unknown token is 200 too and revokes nothing.
		if r := oauthForm(t, s, "/oauth/revoke", url.Values{"token": {"oat_unknown"}, "client_id": {clientID}}); r.Status != 200 {
			t.Errorf("revoke an unknown token: %d %s", r.Status, r.Body)
		}
		oauthOpensMCP(t, s, pair.Access)
		if r := oauthForm(t, s, "/oauth/revoke", url.Values{"token": {pair.Access}, "client_id": {clientID}}); r.Status != 200 || len(r.Body) != 0 {
			t.Fatalf("revoke: %d %s", r.Status, r.Body)
		}
		oauthRefusedOnMCP(t, s, "a revoked access token", pair.Access)
		if r := oauthToken(t, s, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {pair.Refresh}, "client_id": {clientID}}); r.Status != 400 || oauthError(t, r) != "invalid_grant" {
			t.Errorf("the revoked chain's refresh token: %d %s", r.Status, r.Body)
		}
		if got := auditRows(t, s, "where action = 'oauth.revoke' and target = $1", chain); len(got) != 1 ||
			got[0].ActorID != nil || got[0].Meta["reason"] != "client" || got[0].Meta["clientId"] != clientID || got[0].Meta["userId"] != personID {
			t.Errorf("oauth.revoke records: %+v", got)
		}
	})

	t.Run("deny and the consent records", func(t *testing.T) {
		to := oauthDecide(t, s, person, clientID, "st-3", false)
		if to.Query().Get("error") != "access_denied" || to.Query().Get("state") != "st-3" || to.Query().Get("iss") != s.BaseURL || to.Query().Has("code") {
			t.Errorf("deny redirects to %s", to.Redacted())
		}
		grants := auditRows(t, s, "where action = 'oauth.grant' and actor_id::text = $1 order by id", personID)
		// The consent names the client; the chain exists only once the code is redeemed.
		if len(grants) != 2 {
			t.Fatalf("oauth.grant records: %+v", grants)
		}
		for _, g := range grants {
			if g.Target == nil || *g.Target != clientID || g.Meta["clientId"] != clientID || g.Meta["clientName"] != "Compat Client" {
				t.Errorf("oauth.grant record: %+v", g)
			}
		}
		denies := auditRows(t, s, "where action = 'oauth.deny' and actor_id::text = $1", personID)
		if len(denies) != 1 || denies[0].Target == nil || *denies[0].Target != clientID ||
			denies[0].Meta["clientId"] != clientID || denies[0].Meta["clientName"] != "Compat Client" {
			t.Errorf("oauth.deny records: %+v", denies)
		}
		// A consent record goes with the person's session; no record carries a token or a code.
		var via string
		if err := s.DB.QueryRow(t.Context(), `select coalesce(via, '') from platform.audit_log where action = 'oauth.grant' and id = $1::bigint`, grants[0].ID).Scan(&via); err != nil || via != "session" {
			t.Errorf("oauth.grant via %q (%v), want session", via, err)
		}
		var leaks int
		if err := s.DB.QueryRow(t.Context(), `select count(*) from platform.audit_log where action like 'oauth.%' and meta::text ~ '(oat|ort|oac)_'`).Scan(&leaks); err != nil || leaks != 0 {
			t.Errorf("%d oauth records carry a token or code (%v)", leaks, err)
		}
	})

	t.Run("MCP_OAUTH=off answers as 2.3.0", func(t *testing.T) {
		off := harness.Start(t, harness.Options{Env: map[string]string{"MCP_OAUTH": "off"}})
		oauthAbsent(t, off)
	})
}

// oauthAbsent asserts the answers of MCP_OAUTH=off (those of 2.3.0): every OAuth path is the
// plain 404 except a browser's GET of /oauth/*, which is the UI shell, no CORS anywhere, and /mcp's
// challenge is plain Bearer.
func oauthAbsent(t *testing.T, s *harness.Stack) {
	t.Helper()
	anon := s.Anonymous()
	form := "Content-Type: application/x-www-form-urlencoded"
	for _, c := range []struct {
		method, path string
		body         any
		hdr          []string
	}{
		{"GET", "/.well-known/oauth-protected-resource/mcp", nil, nil},
		{"GET", "/.well-known/oauth-protected-resource/mcp", nil, []string{"Accept: text/html"}},
		{"GET", "/.well-known/oauth-protected-resource", nil, nil},
		{"GET", "/.well-known/oauth-authorization-server", nil, nil},
		{"GET", "/.well-known/oauth-authorization-server", nil, []string{"Accept: text/html"}},
		{"OPTIONS", "/.well-known/oauth-authorization-server", nil, nil},
		{"POST", "/oauth/register", map[string]any{"client_name": "x", "redirect_uris": []string{oauthRedirect}}, nil},
		{"GET", "/oauth/authorize?response_type=code&client_id=x", nil, nil},
		{"POST", "/oauth/token", "grant_type=refresh_token&refresh_token=ort_x", []string{form}},
		{"POST", "/oauth/revoke", "token=ort_x", []string{form}},
	} {
		r := anon.Do(t, c.method, c.path, c.body, c.hdr...)
		if r.Status != 404 || r.Header.Get("Content-Type") != "text/plain; charset=utf-8" || string(r.Body) != "Not found" ||
			r.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s %s %v: %d %q %q %.80q, want the plain 404", c.method, c.path, c.hdr, r.Status,
				r.Header.Get("Content-Type"), r.Header.Get("Access-Control-Allow-Origin"), r.Body)
		}
	}
	r := anon.Do(t, "GET", "/oauth/authorize?response_type=code&client_id=x", nil, "Accept: text/html")
	if r.Status != 200 || r.Header.Get("Content-Type") != "text/html; charset=utf-8" || !strings.HasPrefix(string(r.Body), "<!doctype html>") {
		t.Errorf("GET /oauth/authorize of a browser: %d %q %.80q, want the UI shell", r.Status, r.Header.Get("Content-Type"), r.Body)
	}
	if r := oauthToolsList(t, s, ""); r.Status != 401 || r.Header.Get("Www-Authenticate") != "Bearer" {
		t.Errorf("/mcp without a token: %d %q, want the plain Bearer challenge", r.Status, r.Header.Get("Www-Authenticate"))
	}
}

// oauthVerifier is the PKCE verifier of every authorization in the scenario.
var oauthVerifier = func() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}()

func oauthChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// oauthRegister registers a public client with oauthRedirect and returns its id.
func oauthRegister(t *testing.T, s *harness.Stack, name string) string {
	t.Helper()
	r := s.Anonymous().Do(t, "POST", "/oauth/register", map[string]any{
		"client_name": name, "redirect_uris": []string{oauthRedirect}, "token_endpoint_auth_method": "none",
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
	})
	var got map[string]any
	r.Decode(t, &got)
	id, _ := got["client_id"].(string)
	want := map[string]any{
		"client_id": id, "client_id_issued_at": got["client_id_issued_at"], "client_name": name,
		"redirect_uris": []any{oauthRedirect}, "application_type": "native",
		"grant_types": []any{"authorization_code", "refresh_token"}, "response_types": []any{"code"},
		"token_endpoint_auth_method": "none",
	}
	if _, isNumber := got["client_id_issued_at"].(float64); r.Status != 201 || id == "" || !isNumber ||
		r.Header.Get("Cache-Control") != "no-store" || !reflect.DeepEqual(got, want) {
		t.Fatalf("POST /oauth/register: %d %q %s", r.Status, r.Header.Get("Cache-Control"), r.Body)
	}
	return id
}

// oauthDecide starts an authorization for clientID, reads the consent request as person and
// decides it; it returns the redirect the consent API answers with.
func oauthDecide(t *testing.T, s *harness.Stack, person *harness.Client, clientID, state string, allow bool) *url.URL {
	t.Helper()
	q := url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {oauthRedirectPort}, "state": {state},
		"code_challenge": {oauthChallenge(oauthVerifier)}, "code_challenge_method": {"S256"}, "scope": {"mcp"},
		"resource": {s.BaseURL + "/mcp"},
	}
	r := person.Do(t, "GET", "/oauth/authorize?"+q.Encode(), nil, "Accept: text/html")
	loc, _ := url.Parse(r.Header.Get("Location"))
	if r.Status != 302 || loc == nil || loc.Path != "/consent" || loc.Query().Get("request") == "" {
		t.Fatalf("GET /oauth/authorize: %d %q", r.Status, r.Header.Get("Location"))
	}
	id := loc.Query().Get("request")

	if r := s.Anonymous().Do(t, "POST", "/api/oauth/authorization", map[string]string{"request": id}); r.Status != 401 {
		t.Errorf("the consent request without a session: %d", r.Status)
	}
	r = person.Do(t, "POST", "/api/oauth/authorization", map[string]string{"request": id})
	var view struct {
		ClientName   string  `json:"clientName"`
		ClientURI    *string `json:"clientUri"`
		RedirectHost string  `json:"redirectHost"`
		Scope        string  `json:"scope"`
	}
	if r.Status != 200 || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("POST /api/oauth/authorization: %d %s", r.Status, r.Body)
	}
	r.JSON(t, "AuthorizationView", &view)
	if view.RedirectHost != "127.0.0.1:7000" || view.Scope != "mcp" || view.ClientURI != nil || view.ClientName == "" {
		t.Errorf("the consent request: %+v", view)
	}

	r = person.Do(t, "POST", "/api/oauth/authorization/decision", map[string]any{"request": id, "allow": allow})
	if r.Status != 200 || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("POST /api/oauth/authorization/decision: %d %s", r.Status, r.Body)
	}
	var dec struct {
		RedirectTo string `json:"redirectTo"`
	}
	r.JSON(t, "DecisionResponse", &dec)
	to, err := url.Parse(dec.RedirectTo)
	if err != nil || to.Scheme+"://"+to.Host+to.Path != oauthRedirectPort {
		t.Fatalf("the decision redirects to %q", strings.SplitN(dec.RedirectTo, "?", 2)[0])
	}
	// A decided request is gone.
	if r := person.Do(t, "POST", "/api/oauth/authorization/decision", map[string]any{"request": id, "allow": allow}); r.Status != 404 {
		t.Errorf("the same request decided again: %d", r.Status)
	}
	return to
}

// oauthConsent allows an authorization and returns the code of the redirect, checking state and iss.
func oauthConsent(t *testing.T, s *harness.Stack, person *harness.Client, clientID, state string) string {
	t.Helper()
	to := oauthDecide(t, s, person, clientID, state, true)
	code := to.Query().Get("code")
	if !strings.HasPrefix(code, "oac_") || to.Query().Get("state") != state || to.Query().Get("iss") != s.BaseURL {
		t.Fatalf("the code redirect: state %q iss %q code %s", to.Query().Get("state"), to.Query().Get("iss"), harness.Redact(code))
	}
	return code
}

// oauthForm posts a form to path, anonymously and without Origin, as a native client does.
func oauthForm(t *testing.T, s *harness.Stack, path string, v url.Values) harness.Response {
	t.Helper()
	return s.Anonymous().Do(t, "POST", path, v.Encode(), "Content-Type: application/x-www-form-urlencoded", "Origin:")
}

func oauthToken(t *testing.T, s *harness.Stack, v url.Values) harness.Response {
	t.Helper()
	return oauthForm(t, s, "/oauth/token", v)
}

type oauthTokens struct{ Access, Refresh string }

// oauthPair checks a token response by value and returns its tokens.
func oauthPair(t *testing.T, r harness.Response) oauthTokens {
	t.Helper()
	var got map[string]any
	r.Decode(t, &got)
	keys := make([]string, 0, len(got))
	for k := range got {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	access, _ := got["access_token"].(string)
	refresh, _ := got["refresh_token"].(string)
	if !slices.Equal(keys, []string{"access_token", "expires_in", "refresh_token", "scope", "token_type"}) ||
		!strings.HasPrefix(access, "oat_") || !strings.HasPrefix(refresh, "ort_") ||
		got["token_type"] != "Bearer" || got["expires_in"] != float64(3600) || got["scope"] != "mcp" {
		t.Fatalf("token response: keys %v type %v expires %v scope %v", keys, got["token_type"], got["expires_in"], got["scope"])
	}
	return oauthTokens{access, refresh}
}

// oauthError is the error member of an OAuth error answer, which has exactly error and
// error_description.
func oauthError(t *testing.T, r harness.Response) string {
	t.Helper()
	var got map[string]string
	if err := json.Unmarshal(r.Body, &got); err != nil || len(got) != 2 || got["error_description"] == "" {
		t.Errorf("not an OAuth error answer: %s", r.Body)
	}
	return got["error"]
}

// oauthToolsList posts tools/list to /mcp with token ("" = none) and returns the answer.
func oauthToolsList(t *testing.T, s *harness.Stack, token string) harness.Response {
	t.Helper()
	hdr := []string{"Content-Type: application/json", "Accept: application/json, text/event-stream"}
	if token != "" {
		hdr = append(hdr, "Authorization: Bearer "+token)
	}
	return s.Anonymous().Do(t, "POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, hdr...)
}

// oauthOpensMCP opens an MCP session with an oat_ token and lists the meta-tools (the four, and
// with artifacts-mcp the artifacts' three after them).
func oauthOpensMCP(t *testing.T, s *harness.Stack, access string) {
	t.Helper()
	res, err := s.MCP(t, access).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("tools/list with an oat_ token: %v", err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	if !slices.Equal(names, mcpExpectedTools(s)) {
		t.Fatalf("tools/list with an oat_ token: %v", names)
	}
}

// oauthRefusedOnMCP asserts /mcp refuses the oat_ token with the invalid_token challenge.
func oauthRefusedOnMCP(t *testing.T, s *harness.Stack, what, access string) {
	t.Helper()
	r := oauthToolsList(t, s, access)
	if r.Status != http.StatusUnauthorized || r.Header.Get("Www-Authenticate") != mcpChallenge(s, "invalid_token", "") {
		t.Errorf("%s on /mcp: %d %q", what, r.Status, r.Header.Get("Www-Authenticate"))
	}
}

type oauthGrantBody struct {
	ID         string `json:"id"`
	ClientName string `json:"clientName"`
}

func oauthGrants(t *testing.T, person *harness.Client) []oauthGrantBody {
	t.Helper()
	r := person.Do(t, "GET", "/api/oauth/grants", nil)
	if r.Status != 200 {
		t.Fatalf("GET /api/oauth/grants: %d %s", r.Status, r.Body)
	}
	var list []oauthGrantBody
	r.JSON(t, "OAuthGrantList", &list)
	return list
}

// oauthGrantOf returns the id of the person's one live chain, which must be the named client's.
func oauthGrantOf(t *testing.T, person *harness.Client, client string) string {
	t.Helper()
	list := oauthGrants(t, person)
	if len(list) != 1 || list[0].ClientName != client {
		t.Fatalf("the person's connected clients: %+v", list)
	}
	return list[0].ID
}
