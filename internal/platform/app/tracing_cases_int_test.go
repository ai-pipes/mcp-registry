//go:build integration

package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"runtime/pprof"
	"sync"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/infra/oidctest"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/ai-pipes/mcp-registry/internal/platform/tracing/tracingtest"
)

var noAuth = map[string]any{"kind": "none"}

// The acceptance of "every case can be traced": one subtest per kind of work the gateway does (the
// audit export and SCIM are in ee/platform/eeapp). Each runs a server of its own, so that finish
// judges everything the case exported and logged, and then looks for the case's own spans.
func TestEveryCaseIsTraceable(t *testing.T) {
	t.Run("an agent's request, answered and refused", traceAgentRequest)
	t.Run("searches and skills", traceSearches)
	t.Run("an action over REST", traceRESTAction)
	t.Run("sign-in through OIDC", traceOIDCSignIn)
	t.Run("OAuth for MCP clients", traceMCPOAuth)
	t.Run("connecting an account and renewing its token", traceConnection)
	t.Run("an outbox event", traceOutboxEvent)
	t.Run("scheduled jobs and sweeps", traceJobs)
	t.Run("a sync by hand", traceManualSync)
	t.Run("a changed tool list upstream", traceWatcher)
}

func traceAgentRequest(t *testing.T) {
	s := startTraced(t)
	admin, tok := s.adminOf("alice")
	up := newMCPFake(t, "echo")
	serve(up, "done")
	s.register(admin, "files", up, noAuth, "", 5)
	called := s.callTool(tok, "files.echo", `{}`).RequestID
	unknown := s.callTool(tok, "files.nothing", `{}`).RequestID
	listed := s.mcp(tok, "list_servers", `{}`)
	refused, _ := s.expect(401, "POST", "/mcp", "", `{}`, "Authorization", "Bearer sk_unknown")
	spans := s.finish()

	const inCall = "tools/call call_tool > call_tool"
	root := s.request(spans, called, "POST /mcp",
		"SELECT identity.tokens", inCall+" > SELECT catalog.tools", inCall+" > call_tool.validate", inCall+" > call_tool.credentials",
		inCall+" > call_tool.quota > INSERT gateway.quota", inCall+" > tools/call echo > upstream.request [tools/call]", inCall+" > INSERT gateway.calls")
	for key, want := range map[string]any{"mcp_registry.server": "files", "mcp_registry.tool": "echo", "mcp_registry.outcome": "ok"} {
		if got := spans.At(root, inCall)[0].Attrs[key]; got != want {
			t.Errorf("%s of the call: %v, want %v", key, got, want)
		}
	}
	root = s.request(spans, unknown, "POST /mcp", inCall+" > INSERT gateway.calls")
	if call := spans.At(root, inCall)[0]; !call.Failed || call.Attrs["mcp_registry.tool"] != nil || call.Attrs["mcp_registry.outcome"] != "denied:not_found" {
		t.Errorf("the call of an unknown tool: %+v", call)
	}
	s.request(spans, listed, "POST /mcp", "tools/call list_servers > SELECT catalog.servers")
	root = s.request(spans, refused, "POST /mcp", "SELECT identity.tokens")
	if root.Attrs["http.response.status_code"] != int64(401) || len(spans.Children(root).Where(isMCPMethod)) != 0 {
		t.Errorf("the refused request:\n%s", spans.Tree(root))
	}
}

func isMCPMethod(s tracingtest.Span) bool { return s.Attrs["mcp.method.name"] != nil }

func skillUpload(t *testing.T, slug, description, body string) (string, string) {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	_ = w.WriteField("slug", slug)
	f, err := w.CreateFormFile("SKILL.md", "SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write([]byte("---\nname: " + slug + "\ndescription: " + description + "\n---\n" + body))
	_ = w.Close()
	return b.String(), w.FormDataContentType()
}

func traceSearches(t *testing.T) {
	s := startTraced(t, remoteEmbedder(newFakeEmbeddingServer(t)))
	admin, tok := s.adminOf("alice")
	s.register(admin, "files", newMCPFake(t, "echo"), noAuth, "", 0)
	body, form := skillUpload(t, "deploy", "ships containers", "run the script")
	uploaded, _ := s.expect(201, "POST", "/api/artifacts/skill", admin.cookie, body, "Content-Type", form)
	waitCount(t, s.url, 1, artifactVectorsOf, "skill")
	waitCount(t, s.url, 0, unprocessed)
	tools := s.mcp(tok, "search_tools", `{"query":"echo"}`)
	skills := s.mcp(tok, "search_skills", `{"query":"containers"}`)
	skill := s.mcp(tok, "get_skill", `{"slug":"deploy"}`)
	folders := s.mcp(tok, "list_folders", `{}`)
	spans := s.finish()

	for tool, id := range map[string]string{"search_tools": tools, "search_skills": skills} {
		in := "tools/call " + tool
		s.request(spans, id, "POST /mcp",
			in+" > search.fts > WITH search.documents", in+" > search.embed > HTTP POST [embedder]", in+" > search.vector > SELECT search.documents")
	}
	s.request(spans, uploaded, "POST /api/artifacts/{kind}", "artifact.checks", "INSERT artifacts.artifacts")
	s.request(spans, skill, "POST /mcp", "tools/call get_skill > SELECT artifacts.artifacts")
	s.request(spans, folders, "POST /mcp", "tools/call list_folders > SELECT artifacts.folders")
}

func traceRESTAction(t *testing.T) {
	s := startTraced(t)
	admin, _ := s.adminOf("alice")
	up := newMCPFake(t, "echo")
	created, _ := s.expect(201, "POST", "/api/servers", admin.cookie, serverBody("files", up.url(), noAuth))
	read, _ := s.expect(200, "GET", "/api/servers/files", admin.cookie, nil)
	missing, _ := s.expect(404, "GET", "/api/servers/unknown", admin.cookie, nil)
	spans := s.finish()

	s.request(spans, created, "POST /api/servers",
		"SELECT identity.sessions", "INSERT catalog.servers", "INSERT platform.outbox", "catalog.sync > tools/list > upstream.request [tools/list]")
	s.request(spans, read, "GET /api/servers/{slug}", "SELECT catalog.servers")
	if root := s.request(spans, missing, "GET /api/servers/{slug}", "SELECT catalog.servers"); root.Attrs["http.response.status_code"] != int64(404) {
		t.Errorf("root %+v", root)
	}
}

func traceOIDCSignIn(t *testing.T) {
	idp := oidctest.Start(t)
	idp.SetClaims(oidctest.Claims{Sub: "nina", Name: "Nina", Email: "nina@example.test", Groups: []string{"mcp-users"}, Where: oidctest.InUserInfo})
	s := startTraced(t, func(c *config.Config) {
		c.OIDC = &config.OIDCClient{Issuer: idp.Issuer, ClientID: idp.ClientID, ClientSecret: config.NewSecret(idp.ClientSecret)}
		c.OIDCScopes = "openid profile email groups"
	})
	login, callback, _ := s.oidcSignIn()
	spans := s.finish()

	s.request(spans, login, "GET /api/auth/login", "HTTP GET [oidc]", "INSERT identity.oidc_pending") // the discovery
	s.request(spans, callback, "GET /api/auth/callback",
		"HTTP POST [oidc]", "HTTP GET [oidc]", "INSERT identity.users", "INSERT identity.sessions") // the code, then userinfo
}

// oidcSignIn plays the browser of a sign-in: the request ids of both steps, and what passed through
// the browser and is a secret.
func (s *tracedServer) oidcSignIn() (login, callback string, secrets []string) {
	s.t.Helper()
	login, to, binding := s.browse("/api/auth/login")
	res, err := noRedirects.Get(to.String())
	if err != nil {
		s.t.Fatal(err)
	}
	_ = res.Body.Close()
	back, err := res.Location()
	if err != nil {
		s.t.Fatal(err)
	}
	callback, home, session := s.browse(back.RequestURI(), binding...)
	if home.RawQuery != "" {
		s.t.Fatalf("the sign-in ended at %s", home)
	}
	secrets = []string{back.Query().Get("code"), back.Query().Get("state")}
	for _, c := range session {
		if c.Value != "" {
			secrets = append(secrets, c.Value)
		}
	}
	return login, callback, secrets
}

func traceMCPOAuth(t *testing.T) {
	s := startTraced(t, func(c *config.Config) {
		oauthOn(publicOrigin)(c)
		c.MCPOAuthCIMD = "on"
	})
	admin, _ := s.adminOf("alice")
	steps, _ := s.mcpOAuth(admin.cookie)
	// The gateway never fetches a client's document from a private address: a span that failed.
	document, _, _ := s.browse("/oauth/authorize?" + authorization("https://127.0.0.1:1/client.json").Encode())
	spans := s.finish()

	for route, inside := range map[string]string{
		"POST /oauth/register": "INSERT identity.oauth_clients", "GET /oauth/authorize": "WITH identity.oauth_requests",
		"POST /api/oauth/authorization": "SELECT identity.oauth_requests", "POST /api/oauth/authorization/decision": "INSERT identity.oauth_codes",
		"POST /oauth/token": "INSERT identity.oauth_tokens",
	} {
		s.request(spans, steps[route], route, inside)
	}
	s.request(spans, steps["refresh"], "POST /oauth/token", "UPDATE identity.oauth_tokens", "INSERT identity.oauth_tokens")
	s.request(spans, steps["use"], "POST /mcp", "SELECT identity.oauth_tokens", "tools/call list_servers")
	const fetch = "HTTP GET [client_metadata]"
	root := s.request(spans, document, "GET /oauth/authorize", fetch)
	if found := spans.At(root, fetch); len(found) == 1 && !found[0].Failed {
		t.Errorf("the refused fetch: %+v", found[0])
	}
}

const (
	oauthRedirectURI = "http://127.0.0.1/cb"
	pkceVerifier     = "verifier-verifier-verifier-verifier-verifier"
)

func authorization(client string) url.Values {
	sum := sha256.Sum256([]byte(pkceVerifier))
	return url.Values{
		"response_type": {"code"}, "client_id": {client}, "redirect_uri": {oauthRedirectURI}, "scope": {"mcp"}, "state": {"st"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
	}
}

// mcpOAuth plays an MCP client from its registration to a refreshed token: the request id of each
// step by its route, and what the client got to keep secret.
func (s *tracedServer) mcpOAuth(cookie string) (steps map[string]string, secrets []string) {
	s.t.Helper()
	steps = map[string]string{}
	id, raw := s.expect(201, "POST", "/oauth/register", "", map[string]any{"client_name": "c", "redirect_uris": []string{oauthRedirectURI}})
	steps["POST /oauth/register"] = id
	var client struct {
		ID string `json:"client_id"`
	}
	s.decode(raw, &client)
	id, to, _ := s.browse("/oauth/authorize?" + authorization(client.ID).Encode())
	steps["GET /oauth/authorize"] = id
	request := to.Query().Get("request")
	steps["POST /api/oauth/authorization"], _ = s.expect(200, "POST", "/api/oauth/authorization", cookie, map[string]any{"request": request})
	id, raw = s.expect(200, "POST", "/api/oauth/authorization/decision", cookie, map[string]any{"request": request, "allow": true})
	steps["POST /api/oauth/authorization/decision"] = id
	var decision struct {
		RedirectTo string `json:"redirectTo"`
	}
	s.decode(raw, &decision)
	back, err := url.Parse(decision.RedirectTo)
	if err != nil {
		s.t.Fatal(err)
	}
	code := back.Query().Get("code")
	var pair struct {
		Access  string `json:"access_token"`  //nolint:gosec // G117: what the test client receives
		Refresh string `json:"refresh_token"` //nolint:gosec // G117: what the test client receives
	}
	form := []string{"Content-Type", "application/x-www-form-urlencoded"}
	exchange := url.Values{"grant_type": {"authorization_code"}, "client_id": {client.ID}, "code": {code}, "redirect_uri": {oauthRedirectURI}, "code_verifier": {pkceVerifier}}
	id, raw = s.expect(200, "POST", "/oauth/token", "", exchange.Encode(), form...)
	steps["POST /oauth/token"] = id
	s.decode(raw, &pair)
	secrets = append(secrets, request, code, pair.Access, pair.Refresh)
	steps["use"] = s.mcp(pair.Access, "list_servers", `{}`)
	steps["refresh"], raw = s.expect(200, "POST", "/oauth/token", "", url.Values{"grant_type": {"refresh_token"}, "client_id": {client.ID}, "refresh_token": {pair.Refresh}}.Encode(), form...)
	s.decode(raw, &pair)
	return steps, append(secrets, pair.Access, pair.Refresh)
}

func (s *tracedServer) decode(raw string, v any) {
	s.t.Helper()
	if err := json.Unmarshal([]byte(raw), v); err != nil {
		s.t.Fatal("the answer is not the JSON expected")
	}
}

func traceConnection(t *testing.T) {
	s := startTraced(t)
	admin, tok := s.adminOf("alice")
	prov, up := s.provider("prov"), newMCPFake(t, "echo")
	serve(up, "done")
	s.oauthServer(admin, "tracker", prov, up)
	prov.set(func(p *oauthProvider) { p.expiresIn = 30 }) // within the margin: due at once
	started, raw := s.expect(200, "POST", "/api/connections/tracker/start", admin.cookie, nil)
	var at struct {
		URL string `json:"url"`
	}
	s.decode(raw, &at)
	code, state := prov.authorize(t, at.URL)
	connected, _, _ := s.browse(callbackPath(code, state), &http.Cookie{Name: sessionCookie, Value: admin.cookie}) //nolint:gosec // G124: a request cookie of a test client
	if status, raw := s.sync(admin, "tracker"); status != 200 {
		t.Fatalf("sync: %d %s", status, raw)
	}
	renewed := s.mcp(tok, "call_tool", `{"tool":"tracker.echo"}`)
	shared := s.callsSharingARenewal(tok, prov)
	disconnected, _ := s.expect(204, "DELETE", "/api/connections/tracker", admin.cookie, nil)
	spans := s.finish()

	s.request(spans, started, "POST /api/connections/{server}/start", "INSERT connections.pending")
	s.request(spans, connected, "GET /api/connections/callback", "HTTP POST [oauth]", "INSERT connections.connections")
	s.request(spans, disconnected, "DELETE /api/connections/{server}", "HTTP POST [oauth]")
	const renewal = "tools/call call_tool > call_tool > call_tool.credentials > credentials.renewal"
	root := s.request(spans, renewed, "POST /mcp", renewal+" > oauth.refresh > HTTP POST [oauth]", renewal+" > INSERT connections.connections")
	if got := spans.At(root, renewal)[0].Attrs["mcp_registry.shared"]; got != false {
		t.Errorf("shared %v of a call that renewed alone", got)
	}
	// Every caller sees the wait in its own trace; the request to the provider is in one of them.
	refreshes := 0
	for _, id := range shared {
		root := s.request(spans, id, "POST /mcp", renewal)
		own := len(spans.At(root, renewal+" > oauth.refresh"))
		refreshes += own
		for _, r := range spans.At(root, renewal) {
			if r.Attrs["mcp_registry.shared"] != (own == 0) {
				t.Errorf("shared %v with %d requests to the provider", r.Attrs["mcp_registry.shared"], own)
			}
		}
	}
	if refreshes != 1 {
		t.Errorf("%d requests to the provider, want 1", refreshes)
	}
}

// callsSharingARenewal makes calls that overlap while the provider holds the one renewal of their
// token, until every one of them waits for it; it returns their request ids.
func (s *tracedServer) callsSharingARenewal(tok string, prov *oauthProvider) []string {
	s.t.Helper()
	const callers = 5
	release := make(chan struct{})
	prov.set(func(p *oauthProvider) { p.expiresIn, p.hold = 3600, release })
	ids := make([]string, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() { ids[i] = mcpCallTool(s.t, s.rs.base, tok, "tracker.echo", `{}`).RequestID })
	}
	eventually(s.t, waitLimit, "the callers", func() bool { return waitingForRenewal(s.t) == callers })
	close(release)
	wg.Wait()
	return ids
}

// flightWaiter is a goroutine blocked in SingleFlight.Do: it has joined the renewal and waits for its result.
var flightWaiter = regexp.MustCompile(`(?m)^goroutine \d+ [^\n]*\[select[^\n]*\n\S+/connections/app\.\(\*SingleFlight\[\.\.\.\]\)\.Do\(`)

// waitingForRenewal counts the callers that wait for a renewal now. The server runs in this process,
// so its goroutines tell; a span would not: that of the wait is exported only once it is over.
func waitingForRenewal(t *testing.T) int {
	t.Helper()
	var stacks bytes.Buffer
	if err := pprof.Lookup("goroutine").WriteTo(&stacks, 2); err != nil {
		t.Fatal(err)
	}
	return len(flightWaiter.FindAll(stacks.Bytes(), -1))
}

func traceOutboxEvent(t *testing.T) {
	embedder := newFakeEmbeddingServer(t)
	embedder.setDown(true)
	s := startTraced(t, remoteEmbedder(embedder))
	admin, _ := s.adminOf("alice")
	created, _ := s.expect(201, "POST", "/api/servers", admin.cookie, serverBody("files", newMCPFake(t, "echo").url(), noAuth))
	s.rs.waitFor("outbox: handler failed, will retry")
	embedder.setDown(false)
	waitCount(t, s.url, 0, unprocessed)
	spans := s.finish()

	// The delivery and its repeats hang under the change that caused them.
	const deliver = "outbox.deliver catalog.server_changed"
	root := s.request(spans, created, "POST /api/servers", deliver+" > HTTP POST [embedder]", deliver+" > INSERT search.documents", deliver+" > UPDATE platform.outbox")
	attempts := spans.At(root, deliver)
	for i, a := range attempts {
		last := i == len(attempts)-1
		if a.Kind != "SPAN_KIND_CONSUMER" || a.Attrs["mcp_registry.attempt"] != int64(i+1) || a.Failed == last {
			t.Errorf("attempt %d of %d: %+v", i+1, len(attempts), a)
		}
	}
	if len(attempts) < 2 {
		t.Errorf("%d attempts, want the failed one and its repeat", len(attempts))
	}
}

func traceJobs(t *testing.T) {
	db, key := pgtest.StartURL(t), newKey(t)
	first := startTracedOn(t, db, key, remoteEmbedder(newFakeEmbeddingServer(t)))
	admin, _ := first.adminOf("alice")
	first.register(admin, "files", newMCPFake(t, "echo"), noAuth, "", 0)
	waitCount(t, db, 0, unprocessed) // the second server is to deliver nothing of the first
	first.finish()
	s := startTracedOn(t, db, key, remoteEmbedder(newFakeEmbeddingServer(t)))
	s.rs.waitFor("catalog sync: done")
	jobs := []string{"catalog-sync", "gateway-retention", "outbox-retention", "rate-limit-retention", "session-retention"}
	s.awaitSpans(append([]string{"outbox.sweep"}, prefixed("job ", jobs)...)...)
	spans := s.finish()

	for name, inside := range map[string]string{
		"job catalog-sync": "catalog.sync > tools/list > upstream.request [tools/list]", "job gateway-retention": "DELETE gateway.calls",
		"job outbox-retention": "DELETE platform.outbox", "job rate-limit-retention": "DELETE identity.rate_limits",
		"job session-retention": "DELETE identity.sessions", "outbox.sweep": "SELECT search.documents",
	} {
		s.root(spans, name, inside)
	}
	if sync := spans.At(s.root(spans, "job catalog-sync"), "catalog.sync"); len(sync) != 1 || sync[0].Attrs["mcp_registry.server"] != "files" {
		t.Errorf("synchronisations of the job: %+v", sync)
	}
}

func prefixed(prefix string, names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = prefix + n
	}
	return out
}

func traceManualSync(t *testing.T) {
	s := startTraced(t)
	admin, _ := s.adminOf("alice")
	up := newMCPFake(t, "echo")
	s.register(admin, "files", up, noAuth, "", 0)
	up.setTools("echo", "more")
	synced, _ := s.expect(200, "POST", "/api/servers/files/sync", admin.cookie, nil)
	up.setDown(true)
	failed, _ := s.expect(502, "POST", "/api/servers/files/sync", admin.cookie, nil)
	spans := s.finish()

	const route = "POST /api/servers/{slug}/sync"
	root := s.request(spans, synced, route, "catalog.sync > tools/list > upstream.request [tools/list]", "catalog.sync > INSERT catalog.tools")
	if sync := spans.At(root, "catalog.sync")[0]; sync.Failed || sync.Attrs["mcp_registry.sync.added"] != int64(1) {
		t.Errorf("the synchronisation: %+v", sync)
	}
	root = s.request(spans, failed, route, "catalog.sync > tools/list")
	for _, x := range append(spans.At(root, "catalog.sync"), spans.At(root, "catalog.sync > tools/list")...) {
		if !x.Failed || x.Attrs["error.type"] != "transport" {
			t.Errorf("the failed synchronisation: %+v", x)
		}
	}
}

func traceWatcher(t *testing.T) {
	s := startTraced(t, watchConfig)
	admin, _ := s.adminOf("alice")
	up := newMCPFake(t, "echo")
	up.setListChanged(true)
	s.register(admin, "files", up, noAuth, "", 0)
	eventually(t, watchLimit, "the stream", func() bool { return up.openStreams() == 1 })
	up.setTools("echo", "more")
	up.notify()
	s.rs.waitFor("catalog sync")
	spans := s.finish()

	s.root(spans, "watch.connect", "upstream.request [initialize]")
	root := s.root(spans, "watch.sync", "catalog.sync > tools/list > upstream.request [tools/list]", "catalog.sync > INSERT catalog.tools")
	if root.Attrs["mcp_registry.server"] != "files" {
		t.Errorf("root %+v", root)
	}
}
