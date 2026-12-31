//go:build integration

package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/infra/oidctest"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

const (
	brBridgeID = "1d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f02"
	brAgent    = "2d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f03"
	brDelegID  = "3d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f04"
	brUnlisted = "4d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f05" // an http agent nobody allowed
	brSub      = "alice"
)

// bridgeRegistry is an agents registry as far as linking and the bridge reach it. It approves the
// bridge from its second registration on.
type bridgeRegistry struct {
	*stubRegistry

	mu            sync.Mutex
	agentURL      string
	unlistedURL   string
	registrations int
	exchanges     []url.Values
	issued        []string // the access tokens of the exchanges that succeeded
}

func newBridgeRegistry(t *testing.T, agentURL string) *bridgeRegistry {
	t.Helper()
	r := &bridgeRegistry{stubRegistry: &stubRegistry{}, agentURL: agentURL}
	r.Server = httptest.NewServer(http.HandlerFunc(r.serveBridge))
	t.Cleanup(r.Close)
	return r
}

func (r *bridgeRegistry) serveBridge(w http.ResponseWriter, req *http.Request) {
	answer := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	switch req.URL.Path {
	case "/api/v1/register":
		r.mu.Lock()
		r.registrations++
		n := r.registrations
		r.mu.Unlock()
		if n == 1 {
			answer(200, map[string]any{"lifecycle": "pending_review", "card_status": "pending"})
			return
		}
		answer(200, map[string]any{"lifecycle": "active", "card_status": "published"})
	case "/oauth/token":
		_ = req.ParseForm()
		r.token(req.PostForm, answer)
	case "/api/v1/agents/" + brAgent:
		r.agent(brAgent, r.at(&r.agentURL), answer)
	case "/api/v1/agents/" + brAgent + "/card":
		r.card(r.at(&r.agentURL), answer)
	case "/api/v1/agents/" + brUnlisted:
		r.agent(brUnlisted, r.at(&r.unlistedURL), answer)
	case "/api/v1/agents/" + brUnlisted + "/card":
		r.card(r.at(&r.unlistedURL), answer)
	default:
		r.serve(w, req)
	}
}

func (r *bridgeRegistry) at(address *string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return *address
}

// move makes the agent's card name another address.
func (r *bridgeRegistry) move(address string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.agentURL = address
}

func (r *bridgeRegistry) agent(id, address string, answer func(int, any)) {
	answer(200, map[string]any{
		"id": id, "label": "Extractor", "lifecycle": "active",
		"agent_card_url": address + "/.well-known/agent-card.json",
		"card":           map[string]any{"protocol": "1.0", "accepts_delegated": true},
	})
}

func (r *bridgeRegistry) card(address string, answer func(int, any)) {
	answer(200, map[string]any{
		"name": "Extractor",
		"supportedInterfaces": []any{map[string]any{
			"url": address + "/a2a", "protocolBinding": "JSONRPC", "protocolVersion": "1.0",
		}},
		"skills": []any{map[string]any{"id": "extract-content", "name": "Extract", "description": "Extracts."}},
	})
}

// untouched is a server that counts the connections made to it.
func untouched(t *testing.T, tls bool) (string, *atomic.Int32) {
	t.Helper()
	n := &atomic.Int32{}
	s := httptest.NewUnstartedServer(http.NotFoundHandler())
	s.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			n.Add(1)
		}
	}
	if tls {
		s.StartTLS()
	} else {
		s.Start()
	}
	t.Cleanup(s.Close)
	return s.URL, n
}

// token is the token service: the ID token opens a consent, which the first poll finds given.
func (r *bridgeRegistry) token(form url.Values, answer func(int, any)) {
	if form.Get("grant_type") == "client_credentials" {
		answer(200, map[string]any{"access_token": "read-token", "token_type": "Bearer", "expires_in": 60})
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.exchanges = append(r.exchanges, form)
	if strings.HasSuffix(form.Get("subject_token_type"), ":id_token") {
		answer(400, map[string]any{
			"error": "consent_required", "reason": "consent_pending", "consent_request_id": "cr-1",
			"consent_uri": r.URL + "/consent/cr-1", "interval": 5, "expires_in": 600,
		})
		return
	}
	claims, _ := json.Marshal(map[string]any{"jti": fmt.Sprintf("jti-%d", len(r.issued)), "exp": time.Now().Add(time.Minute).Unix()})
	token := "h." + base64.RawURLEncoding.EncodeToString(claims) + ".s"
	r.issued = append(r.issued, token)
	answer(200, map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": 60, "delegation_id": brDelegID})
}

// a2aFake is an agent that answers every message with a completed task.
type a2aFake struct {
	*httptest.Server
	mu    sync.Mutex
	calls []http.Header
}

func newA2AFake(t *testing.T) *a2aFake {
	t.Helper()
	f := &a2aFake{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		raw, _ := io.ReadAll(r.Body)
		if json.Unmarshal(raw, &in) != nil || r.URL.Path != "/a2a" || in.Method != "SendMessage" {
			w.WriteHeader(404)
			return
		}
		f.mu.Lock()
		f.calls = append(f.calls, r.Header.Clone())
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": in.ID, "result": map[string]any{"task": map[string]any{
			"id": "t1", "status": map[string]any{"state": "TASK_STATE_COMPLETED"},
			"artifacts": []any{map[string]any{"parts": []any{map[string]any{"text": "AGENT-ANSWER"}}}},
		}}})
	}))
	t.Cleanup(f.Close)
	return f
}

// noRedirect returns every redirect to the test, which plays the browser.
var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func browse(t *testing.T, address string, cookies []*http.Cookie) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	res, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

// throughIDP follows the redirect of res to the identity provider and returns the gateway's answer
// to the callback (PUBLIC_URL is not where the test's server listens).
func throughIDP(t *testing.T, base string, res *http.Response) *http.Response {
	t.Helper()
	if res.StatusCode != http.StatusFound {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("no redirect to the provider: %d %s", res.StatusCode, body)
	}
	bound := res.Cookies()
	back := browse(t, res.Header.Get("Location"), nil)
	to, err := url.Parse(back.Header.Get("Location"))
	if err != nil || to.Path != "/api/auth/callback" {
		t.Fatalf("provider answered %d %q", back.StatusCode, back.Header.Get("Location"))
	}
	return browse(t, base+to.Path+"?"+to.RawQuery, bound)
}

func jobOf(t *testing.T, m Module, name string) func(context.Context) error {
	t.Helper()
	for _, j := range m.Jobs {
		if j.Name == name {
			return j.Run
		}
	}
	t.Fatalf("no job %s", name)
	return nil
}

// cardNeeds is what the public bridge card requires, as agent:skill pairs.
func cardNeeds(t *testing.T, base string) string {
	t.Helper()
	status, body, _ := call(t, "GET", base+"/bridge/agent-card.json", "", nil)
	var card struct {
		Capabilities struct {
			Extensions []struct {
				Params struct {
					Requires []struct {
						Agent  string   `json:"agent"`
						Skills []string `json:"skills"`
					} `json:"requires"`
				} `json:"params"`
			} `json:"extensions"`
		} `json:"capabilities"`
	}
	if status != 200 || json.Unmarshal(body, &card) != nil || len(card.Capabilities.Extensions) != 1 {
		t.Fatalf("card: %d %s", status, body)
	}
	out := []string{}
	for _, r := range card.Capabilities.Extensions[0].Params.Requires {
		out = append(out, r.Agent+":"+strings.Join(r.Skills, ","))
	}
	return strings.Join(out, " ")
}

func withOIDC(p *oidctest.Provider) func(*config.Config) {
	return func(c *config.Config) {
		gatewayConfig(c)
		c.OIDC = &config.OIDCClient{Issuer: p.Issuer, ClientID: p.ClientID, ClientSecret: config.NewSecret(p.ClientSecret)}
		c.OIDCScopes, c.OIDCGroupsClaim, c.OIDCSubjectClaim = "openid profile email groups", "groups", "sub"
	}
}

// signInWithOIDC is the person's sign-in to the gateway; it returns the session cookie.
func signInWithOIDC(t *testing.T, base string) string {
	t.Helper()
	done := throughIDP(t, base, browse(t, base+"/api/auth/login", nil))
	for _, c := range done.Cookies() {
		if c.Name == sessionCookie && c.Value != "" {
			return c.Value
		}
	}
	t.Fatalf("no session: %d %s", done.StatusCode, done.Header.Get("Location"))
	return ""
}

func TestBridgeWiringEndToEnd(t *testing.T) {
	agent := newA2AFake(t)
	reg := newBridgeRegistry(t, agent.URL)
	idp := oidctest.Start(t)
	// No auth_time, as Dex: BRIDGE_PRESENCE_FROM_IAT lets iat stand in.
	idp.SetClaims(oidctest.Claims{Sub: brSub, Name: "Alice", Groups: []string{"mcp-users", "mcp-admins"}})
	hosts, err := kernel.ParseAgentHosts(strings.TrimPrefix(agent.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	g := newGwEnvWith(t, func(c *config.Config) {
		withOIDC(idp)(c)
		c.A2AAllowedHosts, c.BridgePresenceFromIAT = hosts, true
	}, nil)
	base := g.rs.base
	cookie := signInWithOIDC(t, base)
	admin := func(method, path string, body any, want int) string {
		t.Helper()
		status, raw, _ := call(t, method, base+path, cookie, body)
		if status != want {
			t.Fatalf("%s %s: %d %s", method, path, status, raw)
		}
		return string(raw)
	}

	admin("POST", "/api/ecosystem/link", map[string]any{"link": reg.link()}, 200)
	registered := admin("POST", "/api/ecosystem/bridge", map[string]any{"agentId": brBridgeID}, 201)
	if !strings.Contains(registered, `"state":"pending"`) {
		t.Fatalf("registered: %s", registered)
	}
	jobs := newWirings(g.rs.rt)
	if err := jobOf(t, jobs.id.module(), "bridge-card")(context.Background()); err != nil {
		t.Fatal(err)
	}
	if status := admin("GET", "/api/ecosystem/bridge", nil, 200); !strings.Contains(status, `"usable":true`) {
		t.Fatalf("after the bridge-card job: %s", status)
	}

	created := admin("POST", "/api/servers", map[string]any{
		"slug": "extractor", "name": "Extractor", "description": "d", "kind": "a2a", "agentId": brAgent,
		"access": map[string]any{"kind": "groups", "groups": []string{"mcp-users"}},
	}, 201)
	if !strings.Contains(created, `"lastSyncError":null`) || !strings.Contains(created, agent.URL+"/a2a") {
		t.Fatalf("created: %s", created)
	}
	// The outbox handler of bridge_needs_changed publishes what the card requires.
	eventually(t, waitLimit, "the needs on the card", func() bool { return cardNeeds(t, base) == brAgent+":extract-content" })

	tok := g.token(brSub, "admin")
	args := `{"text":"read this"}`
	first := g.callTool(tok, "extractor.extract-content", args)
	if !first.IsError || !strings.Contains(first.Text, "needs_delegation") || !strings.Contains(first.Text, "/delegate/extractor") {
		t.Fatalf("before the delegation: %+v", first)
	}

	session := &http.Cookie{Name: sessionCookie, Value: cookie} //nolint:gosec // G124: a request cookie
	consent := throughIDP(t, base, browse(t, base+"/delegate/extractor", []*http.Cookie{session}))
	if consent.StatusCode != http.StatusFound || consent.Header.Get("Location") != reg.URL+"/consent/cr-1" {
		body, _ := io.ReadAll(consent.Body)
		t.Fatalf("delegation callback: %d %q %s", consent.StatusCode, consent.Header.Get("Location"), body)
	}
	poll := jobOf(t, jobs.id.module(), "bridge-consents")
	eventually(t, waitLimit, "the delegation", func() bool {
		if err := poll(context.Background()); err != nil {
			t.Fatal(err)
		}
		return queryInt(t, g.url, `select count(*) from identity.bridge_delegations where delegation_id = $1`, brDelegID) == 1
	})

	reply := g.callTool(tok, "extractor.extract-content", args)
	if reply.IsError || !strings.Contains(reply.Text, "AGENT-ANSWER") {
		t.Fatalf("the call: %+v", reply)
	}
	reg.mu.Lock()
	bearer, last := "Bearer "+reg.issued[len(reg.issued)-1], reg.exchanges[len(reg.exchanges)-1]
	reg.mu.Unlock()
	agent.mu.Lock()
	if len(agent.calls) != 1 || agent.calls[0].Get("Authorization") != bearer || last.Get("scope") != "extract-content" ||
		!strings.Contains(agent.calls[0].Get("Traceparent"), last.Get("txn")) || last.Get("txn") == "" {
		t.Fatalf("agent saw %v", agent.calls)
	}
	if n := queryInt(t, g.url, `select count(*) from gateway.calls where server = 'extractor' and outcome = 'ok'
	    and txn = $1 and jti is not null and delegation_id = $2`, last.Get("txn"), brDelegID); n != 1 {
		t.Fatalf("call log rows: %d", n)
	}
	sent := len(agent.calls)
	agent.mu.Unlock()

	// A card that moves to another host waits for review: nothing is called, there or here.
	sync := jobOf(t, jobs.cat.module(), "catalog-sync")
	moved, movedConns := untouched(t, true)
	reg.move(moved)
	if err := sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if held := admin("GET", "/api/servers/extractor", nil, 200); !strings.Contains(held, `"reviewUrl":"`+moved+`/a2a"`) {
		t.Fatalf("after the card moved: %s", held)
	}
	if got := g.callTool(tok, "extractor.extract-content", args); !got.IsError || !strings.Contains(got.Text, "is not available") {
		t.Fatalf("call of a held agent: %+v", got)
	}
	reg.move(agent.URL)
	if err := sync(context.Background()); err != nil {
		t.Fatal(err)
	}

	// An http agent that is not allowed gets no address, so nothing is sent to it.
	unlisted, unlistedConns := untouched(t, false)
	reg.mu.Lock()
	reg.unlistedURL = unlisted
	reg.mu.Unlock()
	plain := admin("POST", "/api/servers", map[string]any{
		"slug": "plain", "name": "Plain", "description": "d", "kind": "a2a", "agentId": brUnlisted,
		"access": map[string]any{"kind": "groups", "groups": []string{"mcp-users"}},
	}, 201)
	if !strings.Contains(plain, "must use https") || strings.Contains(plain, unlisted) {
		t.Fatalf("unlisted http agent: %s", plain)
	}
	if got := g.callTool(tok, "plain.extract-content", args); !got.IsError {
		t.Fatalf("call of an unlisted http agent: %+v", got)
	}
	agent.mu.Lock()
	if len(agent.calls) != sent || movedConns.Load() != 0 || unlistedConns.Load() != 0 {
		t.Fatalf("sent: agent %d of %d, moved %d, unlisted %d", len(agent.calls), sent, movedConns.Load(), unlistedConns.Load())
	}

	agent.mu.Unlock()

	// A bridge made anew asks for the needs, so its first card carries them.
	admin("DELETE", "/api/ecosystem/bridge", nil, 204)
	admin("POST", "/api/ecosystem/bridge", map[string]any{"agentId": brBridgeID}, 201)
	if got := cardNeeds(t, base); got != brAgent+":extract-content" {
		t.Fatalf("card of the new bridge: %q", got)
	}
}

// Without a bridge every route of it answers, none with a failure of the server.
func TestBridgeRoutesWithoutBridge(t *testing.T) {
	idp := oidctest.Start(t)
	idp.SetClaims(oidctest.Claims{Sub: brSub, Name: "Alice", Groups: []string{"mcp-users", "mcp-admins"}})
	for name, edit := range map[string]func(*config.Config){"without OIDC": gatewayConfig, "with OIDC": withOIDC(idp)} {
		t.Run(name, func(t *testing.T) {
			s := startReal(t, pgtest.StartURL(t), newKey(t), edit)
			var cookie string
			if name == "with OIDC" {
				cookie = signInWithOIDC(t, s.base)
			} else {
				cookie = s.signIn(s.firstLinkCode())
			}
			for _, c := range []struct {
				method, path string
				cookie       string
				body         any
				want         int
			}{
				{"GET", "/bridge/agent-card.json", "", nil, 404},
				{"POST", "/bridge/a2a", "", `{"jsonrpc":"2.0","id":1,"method":"SendMessage"}`, 200},
				{"GET", "/delegate/x", cookie, nil, map[string]int{"without OIDC": 400, "with OIDC": 404}[name]},
				{"GET", "/api/ecosystem/bridge", cookie, nil, 200},
				{"POST", "/api/ecosystem/bridge", cookie, map[string]any{"agentId": brBridgeID}, 422},
				{"DELETE", "/api/ecosystem/bridge", cookie, nil, 204},
				{"GET", "/api/ecosystem/agents", cookie, nil, 409},
			} {
				status, body, _ := call(t, c.method, s.base+c.path, c.cookie, c.body)
				if status != c.want {
					t.Errorf("%s %s: %d %s, want %d", c.method, c.path, status, body, c.want)
				}
			}
			jobs := newWirings(s.rt)
			for _, j := range []string{"bridge-card", "bridge-consents"} {
				if err := jobOf(t, jobs.id.module(), j)(context.Background()); err != nil {
					t.Errorf("%s: %v", j, err)
				}
			}
			if err := jobOf(t, jobs.cat.module(), "bridge-needs")(context.Background()); err != nil {
				t.Errorf("bridge-needs: %v", err)
			}
		})
	}
}
