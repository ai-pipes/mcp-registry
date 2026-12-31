//go:build compat

package compat_test

// The gateway as the bridge agent of an agents registry: a person calls an A2A agent as an MCP
// tool, after allowing the gateway to act for them (deviation a2a-bridge). The reference has no
// bridge.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// bridgeState is GET /api/ecosystem/bridge; null is "" here.
type bridgeState struct {
	Configured bool   `json:"configured"`
	Usable     bool   `json:"usable"`
	AgentID    string `json:"agentId"`
	State      string `json:"state"`
	CardStatus string `json:"cardStatus"`
}

// bridgeCall is a row of GET /api/calls with what a call to an agent adds.
type bridgeCall struct {
	UserID        string  `json:"userId"`
	Outcome       string  `json:"outcome"`
	ActorID       *string `json:"actorId"`
	DelegationID  *string `json:"delegationId"`
	Txn           *string `json:"txn"`
	ParentTraceID string  `json:"parentTraceId"`
	JTI           string  `json:"jti"`
	MCPClientID   string  `json:"mcpClientId"`
	MCPClientName string  `json:"mcpClientName"`
}

// registryBrowser opens pages of the agents registry, over https with the registry's authority.
func registryBrowser(t *testing.T, ca []byte) *http.Client {
	t.Helper()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		t.Fatal("no certificate of the registry")
	}
	c := browser()
	transport, ok := c.Transport.(*http.Transport)
	if !ok {
		t.Fatal("unexpected transport")
	}
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, port, err := net.SplitHostPort(addr); err == nil && host == "host.docker.internal" {
			addr = net.JoinHostPort("127.0.0.1", port)
		}
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, addr)
	}
	return c
}

// TestBridgeA2A: the subtests are steps of one scenario; run the test as a whole.
func TestBridgeA2A(t *testing.T) {
	const (
		resourceID = "6f1b8c24-7a39-4d05-9e62-b3c4a1d0f857"
		bridgeID   = "c4e29a7d-1f58-4b63-8d0a-52e7f9b3c146"
		agentID    = "a9d3f015-6c82-4e47-b1a9-8f5d2c70e3b4"
		skill      = "extract-content"
		parent     = "0af7651916cd43dd8448eb211c80319c"
		caFile     = "/tmp/compat-agents-registry-ca.pem"
	)
	iss := fakes.StartCallTokenIssuer(t, resourceID)
	idp := fakes.StartIdP(t)
	agent := fakes.StartA2AAgent(t)
	s := harness.Start(t, harness.Options{
		OIDC:  idp,
		Env:   map[string]string{"SSL_CERT_FILE": caFile, "A2A_ALLOWED_HOSTS": agent.Host()},
		Files: map[string][]byte{caFile: iss.CAPEM()},
	})
	admin := s.Admin(t)
	slug := harness.Unique("ag")
	ref := slug + "." + skill

	if !s.Fixed(harness.DevA2ABridge) {
		for _, r := range []harness.Response{
			admin.Do(t, "GET", "/api/ecosystem/bridge", nil),
			admin.Do(t, "POST", "/api/ecosystem/bridge", map[string]any{"agentId": bridgeID}),
			admin.Do(t, "GET", "/api/ecosystem/agents", nil),
		} {
			if r.Status != 404 {
				t.Fatalf("reference: the bridge: %d %.300s, want 404", r.Status, r.Body)
			}
		}
		created := admin.Do(t, "POST", "/api/servers", map[string]any{
			"slug": slug, "name": "Extractor", "description": "d", "kind": "a2a", "agentId": agentID,
			"access": map[string]any{"kind": "groups", "groups": []string{"eng"}},
		})
		if created.Status != 422 || errorCode(t, created) != "invalid_request|url: is required" {
			t.Fatalf("reference: a server of kind a2a: %d %.300s, want 422", created.Status, created.Body)
		}
		return
	}

	iss.CreateBridge(bridgeID)
	iss.TrustIdentity(idp.Issuer, idp.ClientID)
	iss.AddAgent(fakes.RegistryAgent{ID: agentID, Label: "Extractor", URL: agent.URL(), Skills: []string{skill}})
	browse := registryBrowser(t, iss.CAPEM())

	sub := harness.Unique("bridge-person")
	claims := identityLoginPerson(sub, "Bella", "mcp-users", "eng")
	person := loginViaIDP(t, s, idp, claims)
	personID := whoami(t, person).UserID
	// The person's MCP client, with its own OAuth token.
	clientID := oauthRegister(t, s, "Compat Agent Client")
	code := oauthConsent(t, s, person, clientID, "st-bridge")
	token := oauthPair(t, oauthToken(t, s, url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "client_id": {clientID},
		"redirect_uri": {oauthRedirectPort}, "code_verifier": {oauthVerifier}, "resource": {s.BaseURL + "/mcp"},
	})).Access

	bridgeStatus := func(t *testing.T) bridgeState {
		t.Helper()
		r := admin.Do(t, "GET", "/api/ecosystem/bridge", nil)
		var b bridgeState
		if r.Status != 200 {
			t.Fatalf("GET /api/ecosystem/bridge: %d %.300s", r.Status, r.Body)
		}
		r.Decode(t, &b)
		return b
	}
	callTool := func(t *testing.T, bearer string) *mcp.CallToolResult {
		t.Helper()
		res, err := s.MCP(t, bearer).CallTool(t.Context(), &mcp.CallToolParams{
			Name:      "call_tool",
			Meta:      mcp.Meta{"traceparent": "00-" + parent + "-b7ad6b7169203331-01"},
			Arguments: map[string]any{"tool": ref, "arguments": map[string]any{"text": "read this"}},
		})
		if err != nil {
			t.Fatalf("call_tool: protocol error %v", err)
		}
		return res
	}
	needsDelegation := func(t *testing.T, what string) {
		t.Helper()
		res := callTool(t, token)
		text := catalogText(res)
		if !res.IsError || !strings.HasPrefix(text, "needs_delegation") || !strings.Contains(text, s.BaseURL+"/delegate/"+slug) {
			t.Fatalf("%s: error %v, %s", what, res.IsError, text)
		}
	}

	registered := t.Run("the gateway registers as the bridge and is approved", func(t *testing.T) {
		link := admin.Do(t, "POST", "/api/ecosystem/link", map[string]string{"link": iss.LinkString()})
		if got := elStatusOf(t, link); got.State != "linked" {
			t.Fatalf("link: %+v", got)
		}
		r := admin.Do(t, "POST", "/api/ecosystem/bridge", map[string]any{"agentId": bridgeID})
		var b bridgeState
		r.Decode(t, &b)
		if r.Status != 201 || b.AgentID != bridgeID || b.State != "pending" || b.Usable {
			t.Fatalf("register: %d %s", r.Status, r.Body)
		}
		if iss.Registrations() != 1 {
			t.Fatalf("registrations: %d, problems %v", iss.Registrations(), iss.Problems())
		}
		iss.ApproveBridge()
		// The gateway learns of the approval by registering again, once a minute.
		harness.EventuallyWithin(t, "the bridge is usable", 2*time.Minute, func() bool { return bridgeStatus(t).Usable })
	})
	if !registered {
		t.FailNow()
	}

	added := t.Run("an a2a server puts its skills on the bridge card", func(t *testing.T) {
		r := admin.Do(t, "POST", "/api/servers", map[string]any{
			"slug": slug, "name": "Extractor", "description": "An agent.", "kind": "a2a", "agentId": agentID,
			"access": map[string]any{"kind": "groups", "groups": []string{"eng"}},
		})
		if r.Status != 201 || !strings.Contains(string(r.Body), `"lastSyncError":null`) {
			t.Fatalf("create: %d %.600s", r.Status, r.Body)
		}
		catalogWaitDocs(t, s, slug, 1)
		harness.EventuallyWithin(t, "the need on the card", time.Minute, func() bool {
			return slices.Equal(iss.BridgeNeeds(), []string{agentID + ":" + skill})
		})
		iss.ApproveBridge()
	})
	if !added {
		t.FailNow()
	}

	delegated := t.Run("a person is sent to /delegate and allows the gateway", func(t *testing.T) {
		needsDelegation(t, "before the delegation")
		if len(iss.Issued()) != 0 || len(agent.Calls()) != 0 {
			t.Fatalf("before the delegation: %d tokens, %d agent calls", len(iss.Issued()), len(agent.Calls()))
		}

		// The link in the tool's answer is opened from another site: no session cookie yet.
		page := s.Anonymous().Do(t, "GET", "/delegate/"+slug, nil)
		if page.Status != 200 || !strings.Contains(string(page.Body), "url=/delegate/"+slug+"?resumed=1") {
			t.Fatalf("/delegate without a session: %d %.400s", page.Status, page.Body)
		}
		idp.NextLogin(claims)
		start := person.Do(t, "GET", "/delegate/"+slug+"?resumed=1", nil)
		to, err := url.Parse(start.Header.Get("Location"))
		if err != nil || start.Status != 302 || !strings.HasPrefix(to.String(), idp.Issuer+"/authorize?") {
			t.Fatalf("/delegate: %d %q %.300s", start.Status, start.Header.Get("Location"), start.Body)
		}
		if q := to.Query(); q.Get("max_age") != "0" || q.Get("prompt") != "login" || !strings.HasPrefix(q.Get("state"), "dlg.") ||
			q.Get("redirect_uri") != s.BaseURL+"/api/auth/callback" {
			t.Fatalf("the fresh sign-in: max_age %q prompt %q redirect %q", q.Get("max_age"), q.Get("prompt"), q.Get("redirect_uri"))
		}
		bound := cookieNamed(start, loginCookieName(false))
		if bound == nil {
			t.Fatal("no binding cookie")
		}
		back, ok := strings.CutPrefix(locationAt(t, to.String()), s.BaseURL)
		if !ok {
			t.Fatalf("the provider did not redirect back to %s", s.BaseURL)
		}
		// The way back from the provider carries the binding cookie and no session.
		done := s.Anonymous().Do(t, "GET", back, nil, "Cookie: "+bound.Name+"="+bound.Value)
		consent := done.Header.Get("Location")
		if done.Status != 302 || !strings.HasPrefix(consent, iss.URL()+"/consent/") {
			t.Fatalf("the callback: %d %q %.400s", done.Status, consent, done.Body)
		}
		if cookieNamed(done, sessionCookieName(false)) != nil {
			t.Fatal("the delegation sign-in made a session")
		}

		for _, step := range []struct{ method, want string }{{"GET", "Allow"}, {"POST", "Allowed."}} {
			req, err := http.NewRequestWithContext(t.Context(), step.method, consent, nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := browse.Do(req)
			if err != nil {
				t.Fatalf("%s %s: %v", step.method, consent, err)
			}
			body := make([]byte, 512)
			n, _ := res.Body.Read(body)
			_ = res.Body.Close()
			if res.StatusCode != 200 || !strings.Contains(string(body[:n]), step.want) {
				t.Fatalf("%s %s: %d %s", step.method, consent, res.StatusCode, body[:n])
			}
		}
		harness.EventuallyWithin(t, "the poller stores the delegation", time.Minute, func() bool {
			return countSQL(t, s, `select count(*) from identity.bridge_delegations where user_id = $1`, personID) == 1
		})
	})
	if !delegated {
		t.FailNow()
	}

	var delegationID string
	called := t.Run("the call reaches the agent with the person's token and the call's trace", func(t *testing.T) {
		res := callTool(t, token)
		if res.IsError || !strings.Contains(catalogText(res), "AGENT-ECHO: read this") {
			t.Fatalf("call_tool: error %v, %s, problems %v", res.IsError, catalogText(res), iss.Problems())
		}
		issued := iss.Issued()
		last := issued[len(issued)-1]
		delegationID = last.Delegation
		if last.Scope != skill || last.Agent != agentID || last.Person != sub || last.Txn == "" || last.Txn == parent {
			t.Fatalf("the token of the call: scope %q agent %q person %q txn %q", last.Scope, last.Agent, last.Person, last.Txn)
		}
		calls := agent.Calls()
		if len(calls) != 1 {
			t.Fatalf("agent calls: %d", len(calls))
		}
		got := calls[0]
		if got.Method != "SendMessage" || got.Version != "1.0" || got.Authorization != "Bearer "+last.Token ||
			!strings.HasPrefix(got.Traceparent, "00-"+last.Txn+"-") || got.Text != "read this" {
			t.Fatalf("the agent saw %s version %q text %q traceparent %q, bearer is the issued token: %v",
				got.Method, got.Version, got.Text, got.Traceparent, got.Authorization == "Bearer "+last.Token)
		}

		var rows []bridgeCall
		harness.EventuallyWithin(t, "the call log", time.Minute, func() bool {
			r := admin.Do(t, "GET", "/api/calls?server="+slug, nil)
			if r.Status != 200 {
				t.Fatalf("GET /api/calls: %d %.300s", r.Status, r.Body)
			}
			rows = nil
			r.JSON(t, "CallList", &rows)
			return slices.ContainsFunc(rows, func(c bridgeCall) bool { return c.Outcome == "ok" })
		})
		row := rows[slices.IndexFunc(rows, func(c bridgeCall) bool { return c.Outcome == "ok" })]
		if row.UserID != personID || row.ActorID != nil || row.Txn == nil || *row.Txn != last.Txn || row.JTI != last.JTI ||
			row.DelegationID == nil || *row.DelegationID != last.Delegation || row.ParentTraceID != parent ||
			row.MCPClientID != clientID || row.MCPClientName != "Compat Agent Client" {
			t.Fatalf("the call log: %+v", row)
		}
		if !slices.ContainsFunc(rows, func(c bridgeCall) bool { return c.Outcome == "denied:needs_delegation" }) {
			t.Fatalf("no record of the refused call: %+v", rows)
		}
		logs := s.Logs(t)
		for _, tok := range iss.Issued() {
			if strings.Contains(logs, tok.Token) {
				t.Fatal("the log holds a token of the registry")
			}
		}
	})
	if !called {
		t.FailNow()
	}

	t.Run("an admin outside the server's groups does not find the tool", func(t *testing.T) {
		res := callTool(t, admin.Token(t, "bridge-admin"))
		if !res.IsError || catalogText(res) != catalogNotAvailable(ref) {
			t.Fatalf("call_tool as the admin: error %v, %s", res.IsError, catalogText(res))
		}
		if len(agent.Calls()) != 1 {
			t.Fatalf("agent calls: %d", len(agent.Calls()))
		}
	})

	t.Run("a delegation revoked in the registry asks for a new one", func(t *testing.T) {
		iss.RevokeDelegations()
		needsDelegation(t, "after the revocation")
		if n := countSQL(t, s, `select count(*) from identity.bridge_delegations where delegation_id = $1`, delegationID); n != 0 {
			t.Fatalf("the revoked delegation is still kept: %d", n)
		}
		if len(agent.Calls()) != 1 {
			t.Fatalf("agent calls: %d", len(agent.Calls()))
		}
		if p := iss.Problems(); len(p) != 0 {
			t.Fatalf("the registry refused requests as malformed: %v", p)
		}
	})
}
