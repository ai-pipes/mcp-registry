//go:build integration

package app

import (
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/infra/oidctest"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/tracing/tracingtest"
)

// The trace context of an agent that traces itself.
const (
	agentTrace  = "0af7651916cd43dd8448eb211c80319c"
	agentSpan   = "b7ad6b7169203331"
	agentParent = "00-" + agentTrace + "-" + agentSpan + "-01"
)

// requestRecord is the access record of a request.
func (s *tracedServer) requestRecord(id string) map[string]any {
	s.t.Helper()
	var found []map[string]any
	for _, r := range s.rs.logs.find(s.t, "request") {
		if r["reqId"] == id {
			found = append(found, r)
		}
	}
	if len(found) != 1 {
		s.t.Fatalf("%d access records of the request, want one", len(found))
	}
	return found[0]
}

// A call with everything it can need (a personal token that is due, a daily limit, an upstream that
// changed its protocol since the sync, so that the version is negotiated anew) is one tree, in the
// trace of the agent that made it, and the upstream continues that trace from the span of the request
// it got.
func TestACallIsOneTrace(t *testing.T) {
	s := startTraced(t)
	admin, tok := s.adminOf("alice")
	prov, up := s.provider("prov"), newMCPFake(t, "create_issue")
	serve(up, "done")
	prov.set(func(p *oauthProvider) { p.expiresIn = 30 }) // within the margin: due at once
	s.oauthReady(admin, "gitea", prov, up, 5)
	up.setModern(true)
	id := s.mcp(tok, "call_tool", `{"tool":"gitea.create_issue","arguments":{}}`, "traceparent", agentParent)
	spans := s.finish(agentSpan)

	root := spans.Request(t, id)
	if root.Name != "POST /mcp" || root.TraceID != agentTrace || root.ParentID != agentSpan || root.Kind != "SPAN_KIND_SERVER" {
		t.Fatalf("root %+v", root)
	}
	const call = "tools/call call_tool > call_tool"
	spans.Expect(t, root,
		"SELECT identity.tokens",
		call+" > SELECT catalog.tools",
		call+" > call_tool.validate",
		call+" > call_tool.credentials > credentials.renewal > oauth.refresh > HTTP POST [oauth]",
		call+" > call_tool.quota > INSERT gateway.quota",
		call+" > tools/call create_issue > upstream.request [initialize]",
		call+" > tools/call create_issue > upstream.request [server/discover]",
		call+" > tools/call create_issue > upstream.request [tools/call]",
		call+" > INSERT gateway.calls",
	)
	kinds := map[string]string{
		"tools/call call_tool": "SPAN_KIND_SERVER", call: "SPAN_KIND_INTERNAL", call + " > tools/call create_issue": "SPAN_KIND_CLIENT",
		call + " > call_tool.credentials > credentials.renewal > oauth.refresh": "SPAN_KIND_CLIENT", "SELECT identity.tokens": "SPAN_KIND_CLIENT",
	}
	for path, kind := range kinds {
		for _, x := range spans.At(root, path) {
			if x.Kind != kind {
				t.Errorf("%s is %s, want %s", path, x.Kind, kind)
			}
		}
	}
	var under int
	var count func(tracingtest.Span)
	count = func(x tracingtest.Span) {
		under++
		for _, c := range spans.Children(x) {
			count(c)
		}
	}
	count(root)
	if all := len(spans.Trace(agentTrace)); all != under {
		t.Errorf("%d spans in the trace, %d of them under the request", all, under)
	}
	if r := s.requestRecord(id); r["traceId"] != agentTrace || r["spanId"] != root.SpanID {
		t.Errorf("the access record names trace %v and span %v", r["traceId"], r["spanId"])
	}
	seen, sent := up.seenCalls(), spans.At(root, call+" > tools/call create_issue")
	if len(seen) != 1 || len(sent) != 1 {
		t.Fatalf("the upstream saw %d calls, %d spans of them, want one of each", len(seen), len(sent))
	}
	if want := "00-" + agentTrace + "-" + sent[0].SpanID + "-01"; seen[0].Traceparent != want {
		t.Errorf("the upstream saw traceparent %q, want %q", seen[0].Traceparent, want)
	}
}

// From the id an agent or a person can quote to the trace, the call log and the log, and from the
// trace back to the id.
func TestIdsLeadBothWays(t *testing.T) {
	s := startTraced(t)
	admin, tok := s.adminOf("alice")
	up := newMCPFake(t, "echo")
	serve(up, "done")
	s.register(admin, "files", up, noAuth, "", 0)
	id := s.callTool(tok, "files.echo", `{}`).RequestID
	other := s.callTool(tok, "files.echo", `{}`).RequestID
	if n := queryInt(t, s.url, `select count(*)::int from gateway.calls where request_id = $1`, id); n != 1 {
		t.Errorf("%d rows of the request in the call log, want 1", n)
	}
	spans := s.finish()

	root, record := spans.Request(t, id), s.requestRecord(id)
	if record["traceId"] != root.TraceID || record["spanId"] != root.SpanID {
		t.Errorf("the access record names trace %v and span %v, the span is %+v", record["traceId"], record["spanId"], root)
	}
	if root.TraceID == spans.Request(t, other).TraceID {
		t.Error("two requests of an agent without a trace share one")
	}
}

func TestAChangeAndItsReindexingShareATrace(t *testing.T) {
	s := startTraced(t, remoteEmbedder(newFakeEmbeddingServer(t)))
	admin, _ := s.adminOf("alice")
	s.register(admin, "files", newMCPFake(t, "echo", "more"), noAuth, "", 0)
	waitCount(t, s.url, 2, `select count(embedding)::int from search.documents`)
	waitCount(t, s.url, 0, unprocessed)
	id, _ := s.expect(204, "PUT", "/api/servers/files/tools/echo/hidden", admin.cookie, map[string]any{"hidden": true})
	waitCount(t, s.url, 1, `select count(*)::int from search.documents`)
	waitCount(t, s.url, 0, unprocessed)
	spans := s.finish()

	const deliver = "outbox.deliver catalog.tools_changed"
	root := s.request(spans, id, "PUT /api/servers/{slug}/tools/{name}/hidden", "INSERT platform.outbox", deliver+" > DELETE search.documents", deliver+" > UPDATE platform.outbox")
	if d := spans.At(root, deliver); len(d) != 1 || d[0].Attrs["mcp_registry.attempt"] != int64(1) {
		t.Errorf("deliveries %+v", d)
	}
}

// Everything the gateway does, with a marker in every value that must stay out of an export.
func TestNothingPrivateIsExported(t *testing.T) {
	const person, email = "PERSON-MARKER", "email-marker@example.test"
	idp := oidctest.Start(t)
	idp.SetClaims(oidctest.Claims{Sub: person, Name: "NAME-MARKER", Email: email, Groups: []string{"mcp-users"}, Where: oidctest.InUserInfo})
	s := startTraced(t, remoteEmbedder(newFakeEmbeddingServer(t)), watchOn, oauthOn(publicOrigin), func(c *config.Config) {
		c.OIDC = &config.OIDCClient{Issuer: idp.Issuer, ClientID: idp.ClientID, ClientSecret: config.NewSecret(idp.ClientSecret)}
		c.OIDCScopes, c.MCPOAuthCIMD = "openid profile email groups", "on"
	})
	markers := map[string]string{
		"person": person, "display name": "NAME-MARKER", "email": email, "OIDC client secret": idp.ClientSecret, "PKCE verifier": pkceVerifier,
		"argument": "ARG-MARKER", "result": "RESULT-MARKER", "error text": "ERROR-MARKER", "search query": "QUERY-MARKER", "skill": "SKILL-MARKER",
		"server secret": "SECRET-MARKER", "personal token": "PAT-MARKER", "upstream URL": "url-marker", "description": "DESC-MARKER",
		"unknown name": "unknown-marker", "client's document": "document-marker", "header": "HEADER-MARKER",
	}
	add := func(kind string, values ...string) {
		for i, v := range values {
			if v == "" {
				t.Fatalf("no %s to look for", kind)
			}
			markers[fmt.Sprintf("%s %d", kind, i)] = v
		}
	}

	// Sign-in, the OAuth of MCP clients and a client's metadata document.
	_, _, secrets := s.oidcSignIn()
	add("sign-in secret", secrets...)
	admin, tok := s.adminOf("alice")
	add("session", admin.cookie)
	add("sk_ token", tok)
	_, secrets = s.mcpOAuth(admin.cookie)
	add("OAuth secret", secrets...)
	s.browse("/oauth/authorize?" + authorization("https://127.0.0.1:1/document-marker.json").Encode())

	// Servers of every kind of authorization, a connection and its renewal, syncs and a watched change.
	up := newMCPFake(t, "echo")
	up.setListChanged(true)
	up.setCall(func(c upstreamCall) callAnswer {
		if strings.Contains(c.Args, "fail") {
			return callAnswer{RPCError: `{"code":-32000,"message":"ERROR-MARKER"}`}
		}
		return okAnswer("RESULT-MARKER")
	})
	prov := s.provider("prov")
	prov.set(func(p *oauthProvider) { p.expiresIn = 30 })
	server := func(slug string, auth map[string]any, secret string) {
		body := serverBody(slug, up.srv.URL+"/url-marker/mcp", auth)
		body["description"] = "DESC-MARKER"
		if secret != "" {
			body["secret"] = secret
		}
		s.expect(201, "POST", "/api/servers", admin.cookie, body)
	}
	server("shared", map[string]any{"kind": "shared_secret", "header": "Authorization", "template": "Bearer {secret}"}, "SECRET-MARKER")
	server("personal", map[string]any{"kind": "pat_user", "header": "Authorization", "template": "Token {secret}"}, "")
	s.expect(204, "PUT", "/api/connections/personal/pat", admin.cookie, map[string]any{"token": "PAT-MARKER"})
	server("tracker", oauthAuth(prov), prov.clientSecret)
	code, state := s.start(admin, "tracker", prov)
	s.browse(callbackPath(code, state), &http.Cookie{Name: sessionCookie, Value: admin.cookie}) //nolint:gosec // G124: a request cookie of a test client
	for _, slug := range []string{"personal", "tracker"} {
		s.expect(200, "POST", "/api/servers/"+slug+"/sync", admin.cookie, nil)
	}
	eventually(t, watchLimit, "the streams", func() bool { return up.openStreams() == 3 })
	up.setTools("echo", "more")
	up.notify()

	// Calls that work, fail and name what does not exist; searches; a skill.
	private := []string{"baggage", "k=HEADER-MARKER", "User-Agent", "HEADER-MARKER"}
	for _, slug := range []string{"shared", "personal", "tracker"} {
		s.mcp(tok, "call_tool", `{"tool":"`+slug+`.echo","arguments":{"q":"ARG-MARKER"}}`, private...)
		if r := s.callTool(tok, slug+".echo", `{"q":"ARG-MARKER fail"}`); !r.IsError {
			t.Fatalf("a refused call: %+v", r)
		}
	}
	s.callTool(tok, "shared.unknown-marker", `{}`)
	s.callTool(tok, "unknown-marker.echo", `{}`)
	mcpPost(t, s.rs.base, tok, `{"jsonrpc":"2.0","id":1,"method":"unknown-marker/x"}`)
	mcpPost(t, s.rs.base, tok, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"unknown-marker"}}`)
	body, form := skillUpload(t, "deploy", "SKILL-MARKER containers", "SKILL-MARKER")
	s.expect(201, "POST", "/api/artifacts/skill", admin.cookie, body, "Content-Type", form)
	waitCount(t, s.url, 1, artifactVectorsOf, "skill")
	s.mcp(tok, "search_tools", `{"query":"echo QUERY-MARKER"}`)
	s.mcp(tok, "search_skills", `{"query":"containers QUERY-MARKER"}`)
	s.mcp(tok, "get_skill", `{"slug":"deploy"}`)

	// REST with a query, an unknown name and an unknown path.
	s.expect(200, "GET", "/api/calls?server=unknown-marker", admin.cookie, nil)
	s.expect(404, "GET", "/api/servers/unknown-marker", admin.cookie, nil)
	s.expect(404, "GET", "/api/tokens/unknown-marker/x", admin.cookie, nil)
	s.expect(401, "POST", "/mcp?q=QUERY-MARKER", "", `{}`, "Authorization", "Bearer sk_unknown-marker")
	s.expect(204, "DELETE", "/api/connections/tracker", admin.cookie, nil)
	eventually(t, watchLimit, "the watched sync", func() bool { return len(s.rs.logs.find(t, "catalog sync")) > 0 })
	waitCount(t, s.url, 0, unprocessed)

	add("provider secret", append(prov.secrets(), code, state, prov.clientSecret)...)
	for _, column := range []string{"identity.users", "identity.tokens", "identity.oauth_grants"} {
		add("id of "+column, strings.Split(queryText(t, s.url, `select string_agg(id::text, ',') from `+column), ",")...)
	}
	spans := s.finish()

	// The cases did run and were exported.
	for _, name := range []string{
		"GET /api/auth/callback", "POST /oauth/token", "GET /oauth/authorize", "catalog.sync", "oauth.refresh", "watch.connect", "watch.sync",
		"call_tool", "tools/call echo", "search.fts", "search.embed", "search.vector", "outbox.deliver artifacts.version_published", "outbox.sweep", "job catalog-sync",
	} {
		if len(spans.Named(name)) == 0 {
			t.Errorf("no span %q", name)
		}
	}
	if leaks := tracingtest.Leaks(s.collector.Raw(), markers); len(leaks) != 0 {
		t.Errorf("the export carries: %s", strings.Join(leaks, ", "))
	}
}

func watchOn(c *config.Config) { c.UpstreamWatch = true }

// A collector that takes the connection and never answers costs the callers nothing and the
// shutdown no more than its bound.
func TestADeadCollectorChangesNothing(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var taken atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer func() { _ = c.Close() }() // held open until the listener closes
			taken.Add(1)
		}
	}()
	g := newGwEnvWith(t, func(c *config.Config) {
		gatewayConfig(c)
		traceTo("http://" + ln.Addr().String() + "/v1/traces")(c)
	}, nil)
	admin, tok := g.admin("alice"), g.token("alice", "admin")
	up := newMCPFake(t, "echo")
	serve(up, "done")
	g.register(admin, "files", up, noAuth, "", 0)
	eventually(t, waitLimit, "the export that hangs", func() bool { return taken.Load() > 0 })
	// Half of what one hung export takes to give up: far above a call on a loaded machine, and a call
	// that waited for the collector would miss it.
	const limit = 5 * time.Second
	for i := range 20 {
		began := time.Now()
		r := g.callTool(tok, "files.echo", `{}`)
		if took := time.Since(began); r.Status != 200 || r.IsError || took > limit {
			t.Errorf("call %d: %d, error %v, after %v", i, r.Status, r.IsError, took)
		}
	}
	began := time.Now()
	if code := g.rs.stop("SIGTERM"); code != 0 {
		t.Errorf("exit %d", code)
	}
	// The drain, the grace of the calls and the last flush are bounded by less than this.
	if took := time.Since(began); took > 15*time.Second {
		t.Errorf("the stop took %v", took)
	}
	if lost := g.rs.logs.find(t, "tracing: spans not exported"); len(lost) != 1 || lost[0]["code"] != "timeout" {
		t.Errorf("records of the lost spans: %v", lost)
	}
}

// Once the jobs of the start are done, a gateway nobody uses exports nothing, however often its
// probes are asked; the lease and the outbox poll on.
func TestIdlePollingExportsNothing(t *testing.T) {
	s := startTraced(t)
	s.awaitSpans("outbox.sweep", "job catalog-sync", "job gateway-retention", "job outbox-retention", "job rate-limit-retention", "job session-retention")
	idle := time.Now()
	for time.Since(idle) < 5*time.Second {
		for _, path := range []string{"/healthz", "/readyz", "/livez"} {
			if status, _, _ := get(t, s.rs.base+path); status != 200 {
				t.Fatalf("%s: %d", path, status)
			}
		}
		time.Sleep(100 * time.Millisecond) //nolint:forbidigo // the test is about time passing
	}
	stopped := time.Now()
	spans := s.finish()
	for _, x := range spans {
		if x.Start.After(idle) && x.Start.Before(stopped) {
			t.Errorf("a span of an idle gateway: %s %v", x.Name, x.Attrs)
		}
	}
}

// Without an endpoint the log is as it was, also for an agent that sends a trace of its own: its
// trace id is in the access record, as before, and no record names a span.
func TestTracingOffLogsNoSpanId(t *testing.T) {
	g := newGwEnvWith(t, gatewayConfig, nil)
	admin, tok := g.admin("alice"), g.token("alice", "admin")
	up := newMCPFake(t, "echo")
	serve(up, "done")
	g.register(admin, "files", up, noAuth, "", 0)
	status, _, h := mcpPost(t, g.rs.base, tok, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"call_tool","arguments":{"tool":"files.echo"}}}`, "traceparent", agentParent)
	if status != 200 {
		t.Fatalf("call: %d", status)
	}
	if n := queryInt(t, g.url, `select count(*)::int from platform.outbox where payload ? '_trace'`); n != 0 {
		t.Errorf("%d events carry a trace", n)
	}
	if code := g.rs.stop("SIGTERM"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if seen := up.seenCalls(); len(seen) != 1 {
		t.Errorf("the upstream saw %d calls, want one", len(seen))
	} else if seen[0].Traceparent != agentParent {
		t.Errorf("the upstream saw traceparent %q, want the agent's own", seen[0].Traceparent)
	}
	for _, r := range g.rs.logs.records(t) {
		_, spanned := r["spanId"]
		trace, traced := r["traceId"]
		mine := r["reqId"] == h.Get("X-Request-Id")
		if spanned || traced && (!mine || trace != agentTrace) || r["msg"] == "tracing enabled" {
			t.Errorf("record %q: spanId %v, traceId %v", r["msg"], r["spanId"], trace)
		}
	}
	if !slices.ContainsFunc(g.rs.logs.find(t, "request"), func(r map[string]any) bool { return r["traceId"] == agentTrace }) {
		t.Error("no access record names the agent's trace")
	}
}
