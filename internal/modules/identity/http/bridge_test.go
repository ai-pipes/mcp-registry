package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const (
	brAgent  = "1d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f02"
	brTarget = "2d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f03"
	brRegIss = "https://reg.example"
)

type httpBridgeRepo struct {
	app.BridgeRepository
	row *app.Bridge
}

func (r *httpBridgeRepo) Get(context.Context) (*app.Bridge, error) {
	if r.row == nil {
		return nil, nil
	}
	b := *r.row
	return &b, nil
}

func (r *httpBridgeRepo) Create(_ context.Context, b app.Bridge, _ []kernel.AuditEntry) (bool, error) {
	r.row = &b
	return true, nil
}

func (r *httpBridgeRepo) RecordRegistration(context.Context, string, int64, domain.CardStatus, bool) error {
	return nil
}

func (r *httpBridgeRepo) Delete(context.Context, string, []kernel.AuditEntry) error {
	r.row = nil
	return nil
}

type httpBridgeRegistry struct {
	app.BridgeRegistry
	answer    app.ExchangeAnswer
	exchanges int
}

func (r *httpBridgeRegistry) Register(context.Context, app.BridgeCredentials, bool, string) (app.Registration, error) {
	return app.Registration{CardStatus: domain.CardPending}, nil
}

func (r *httpBridgeRegistry) ListAgents(context.Context, app.BridgeCredentials) ([]app.AgentRead, error) {
	return []app.AgentRead{{
		ID: brTarget, Label: "Extractor", Protocol: "1.0", AcceptsDelegated: true,
		Skills: []app.AgentSkillRead{{ID: "extract", Name: "Extract"}},
	}}, nil
}

func (r *httpBridgeRegistry) ExchangeIDToken(context.Context, app.BridgeCredentials, kernel.Secret, string, []string) (app.ExchangeAnswer, error) {
	r.exchanges++
	return r.answer, nil
}

type httpBridgeLogins struct{ byState map[string]app.BridgeLogin }

func (l httpBridgeLogins) Insert(_ context.Context, b app.BridgeLogin) error {
	l.byState[b.State.Reveal()] = b
	return nil
}

func (l httpBridgeLogins) Consume(_ context.Context, state string) (*app.BridgeLogin, error) {
	b, ok := l.byState[state]
	if !ok {
		return nil, nil
	}
	delete(l.byState, state)
	return &b, nil
}

type httpBridgeDelegations struct{ app.BridgeDelegations }

func (httpBridgeDelegations) Put(context.Context, string, string, []kernel.AuditEntry) error {
	return nil
}

type httpBridgeConsents struct{ app.BridgeConsents }

func (httpBridgeConsents) Put(context.Context, app.BridgeConsent) error { return nil }

type httpTargets struct{ name string }

func (t *httpTargets) TargetFor(_ context.Context, _ domain.Principal, server string) (app.DelegationTarget, bool, error) {
	if server != "ext" {
		return app.DelegationTarget{}, false, nil
	}
	return app.DelegationTarget{Server: "ext", ServerName: t.name, AgentID: brTarget, Skills: []string{"extract"}}, true, nil
}

type httpKey struct{}

func (httpKey) IsResourceKey() {}

func (httpKey) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, kernel.SecretRedacted) }

type bridgeHTTP struct {
	*env
	repo    *httpBridgeRepo
	reg     *httpBridgeRegistry
	links   *httpEcoLinks
	logins  httpBridgeLogins
	targets *httpTargets
}

// bridgeEnv is a linked gateway with OIDC and an approved bridge.
func bridgeHTTPEnv(t *testing.T) *bridgeHTTP {
	t.Helper()
	e := &bridgeHTTP{
		env: newEnv(t, true, true), reg: &httpBridgeRegistry{},
		logins:  httpBridgeLogins{map[string]app.BridgeLogin{}},
		targets: &httpTargets{name: "Extractor"},
		links: &httpEcoLinks{row: &app.EcosystemLink{
			Source: app.EcosystemSourceLink, State: domain.LinkLinked, Issuer: brRegIss, RegistryURL: brRegIss, Generation: 1,
		}},
		repo: &httpBridgeRepo{row: &app.Bridge{
			AgentID: brAgent, Thumbprint: "tp", State: domain.BridgeActive, LinkGeneration: 1,
			CardStatus: domain.CardPublished, Needs: []domain.BridgeNeed{},
		}},
	}
	d := &e.f.Deps
	d.Links, d.Bridge, d.BridgeRegistry, d.BridgeLogins = e.links, e.repo, e.reg, e.logins
	d.BridgeDelegations, d.BridgeConsents, d.BridgeTargets = httpBridgeDelegations{}, httpBridgeConsents{}, e.targets
	d.PersonIssuer, d.PublicURL, d.Box = "https://id.example", "https://mcp.example", httpEcoBox{}
	d.OpenKey = func(kernel.SecretBytes) (app.ResourceKey, error) { return httpKey{}, nil }
	d.NewResourceKey = func() (app.NewResourceKey, error) { return app.NewResourceKey{PEM: []byte("k"), Thumbprint: "tp"}, nil }
	e.rebuild(true, true)
	return e
}

func status(t *testing.T, r *http.Response, want int) string {
	t.Helper()
	body := bodyOf(t, r)
	if r.StatusCode != want {
		t.Fatalf("status %d, want %d: %s", r.StatusCode, want, body)
	}
	return body
}

func TestBridgeStatusRouteNeedsAdmin(t *testing.T) {
	e := bridgeHTTPEnv(t)
	admin, _ := e.signIn("root", true)
	member, _ := e.signIn("mia", false)
	wantError(t, e.do("GET", "/api/ecosystem/bridge", ""), 401, "unauthenticated", "sign in required")
	wantError(t, e.do("GET", "/api/ecosystem/bridge", "", withCookie(member)), 403, "forbidden", "admin only")
	wantError(t, e.do("GET", "/api/ecosystem/agents", "", withCookie(member)), 403, "forbidden", "admin only")
	e.repo.row.Needs = []domain.BridgeNeed{{Server: "ext", AgentID: brTarget, Skills: []string{"extract"}}}
	got := status(t, e.do("GET", "/api/ecosystem/bridge", "", withCookie(admin)), 200)
	want := `{"configured":true,"usable":true,"agentId":"` + brAgent + `","thumbprint":"tp","state":"active",` +
		`"cardStatus":"published","problem":null,"needs":[{"server":"ext","agentId":"` + brTarget + `","skills":["extract"],"approved":false}]}`
	if got != want {
		t.Fatalf("%s, want %s", got, want)
	}
	e.repo.row = nil
	got = status(t, e.do("GET", "/api/ecosystem/bridge", "", withCookie(admin)), 200)
	if want := `{"configured":false,"usable":false,"agentId":null,"thumbprint":null,"state":null,"cardStatus":null,"problem":null,"needs":[]}`; got != want {
		t.Fatalf("%s, want %s", got, want)
	}
}

func TestRegisterBridgeRouteIsSessionOnly(t *testing.T) {
	e := bridgeHTTPEnv(t)
	e.repo.row = nil
	admin, _ := e.signIn("root", true)
	body := `{"agentId":"` + brAgent + `"}`
	for _, method := range []string{"POST", "DELETE"} {
		wantError(t, e.do(method, "/api/ecosystem/bridge", body, withCookie(admin), withHeader("Authorization", "Bearer sk_x")),
			401, "unauthenticated", "tokens do not work on the web API")
	}
	wantError(t, e.do("POST", "/api/ecosystem/bridge", `{}`, withCookie(admin)), 422, "invalid_request", "agentId: is required")
	got := status(t, e.do("POST", "/api/ecosystem/bridge", body, withCookie(admin)), 201)
	if !strings.Contains(got, `"configured":true`) || e.repo.row == nil {
		t.Fatal(got)
	}
	status(t, e.do("DELETE", "/api/ecosystem/bridge", "", withCookie(admin)), 204)
	if e.repo.row != nil {
		t.Fatal("kept")
	}
}

func TestAgentsRoute(t *testing.T) {
	e := bridgeHTTPEnv(t)
	admin, _ := e.signIn("root", true)
	got := status(t, e.do("GET", "/api/ecosystem/agents", "", withCookie(admin)), 200)
	want := `{"agents":[{"id":"` + brTarget + `","label":"Extractor","protocol":"1.0","acceptsDelegated":true,` +
		`"skills":[{"id":"extract","name":"Extract"}]}]}`
	if got != want {
		t.Fatalf("%s, want %s", got, want)
	}
}

func TestAgentsRouteBridgeNotReady(t *testing.T) {
	e := bridgeHTTPEnv(t)
	e.repo.row.State = domain.BridgePending
	admin, _ := e.signIn("root", true)
	wantError(t, e.do("GET", "/api/ecosystem/agents", "", withCookie(admin)), 409, "bridge_not_ready",
		"the bridge is not registered and approved in the agents registry")
}

type bridgeCard struct {
	Name                string `json:"name"`
	Description         string `json:"description"`
	Version             string `json:"version"`
	SupportedInterfaces []struct {
		URL             string `json:"url"`
		ProtocolBinding string `json:"protocolBinding"`
		ProtocolVersion string `json:"protocolVersion"`
	} `json:"supportedInterfaces"`
	Capabilities struct {
		Extensions []struct {
			URI    string          `json:"uri"`
			Params json.RawMessage `json:"params"`
		} `json:"extensions"`
	} `json:"capabilities"`
	DefaultInputModes  []string `json:"defaultInputModes"`
	DefaultOutputModes []string `json:"defaultOutputModes"`
	Skills             []struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Tags        []string `json:"tags"`
	} `json:"skills"`
}

func (e *bridgeHTTP) card(t *testing.T) (bridgeCard, *http.Response) {
	t.Helper()
	r := e.do("GET", "/bridge/agent-card.json", "")
	var c bridgeCard
	if err := json.Unmarshal([]byte(status(t, r, 200)), &c); err != nil {
		t.Fatal(err)
	}
	return c, r
}

func TestBridgeCardServesNeeds(t *testing.T) {
	e := bridgeHTTPEnv(t)
	c, r := e.card(t)
	if r.Header.Get("Cache-Control") != "no-store" {
		t.Error("the card may be cached")
	}
	if c.Name != "mcp-registry bridge" || c.Version != "dev" || c.Description == "" ||
		len(c.SupportedInterfaces) != 1 || c.SupportedInterfaces[0].URL != "https://mcp.example/bridge/a2a" ||
		c.SupportedInterfaces[0].ProtocolBinding != "JSONRPC" || c.SupportedInterfaces[0].ProtocolVersion != "1.0" ||
		len(c.DefaultInputModes) != 1 || len(c.DefaultOutputModes) != 1 {
		t.Fatalf("card %+v", c)
	}
	if len(c.Skills) != 1 || c.Skills[0].ID != "bridge" || c.Skills[0].Name != "mcp-registry bridge" ||
		c.Skills[0].Description != "Takes no calls. mcp-registry uses this agent only to call other agents on behalf of its people." {
		t.Fatalf("skills %+v", c.Skills)
	}
	ext := c.Capabilities.Extensions
	if len(ext) != 1 || ext[0].URI != "https://tech-pioneer.info/a2a/ext/agents-registry/requires/v1" ||
		string(ext[0].Params) != `{"requires":[]}` {
		t.Fatalf("manifest without needs %+v %s", ext, ext[0].Params)
	}
	e.repo.row.Needs = []domain.BridgeNeed{{Server: "ext", ServerName: "Extractor", AgentID: brTarget, Skills: []string{"a", "b"}}}
	c, _ = e.card(t)
	want := `{"requires":[{"agent":"` + brTarget + `","skills":["a","b"],"modes":["on_behalf"],"reason":"on behalf of people of mcp-registry"}]}`
	if got := string(c.Capabilities.Extensions[0].Params); got != want {
		t.Fatalf("%s, want %s", got, want)
	}
}

func TestBridgeCardAbsentWithoutBridge(t *testing.T) {
	e := bridgeHTTPEnv(t)
	e.repo.row = nil
	status(t, e.do("GET", "/bridge/agent-card.json", ""), 404)
}

func TestBridgeA2ARefusesEveryCall(t *testing.T) {
	e := bridgeHTTPEnv(t)
	for body, id := range map[string]string{
		`{"jsonrpc":"2.0","id":7,"method":"SendMessage"}`: `7`,
		`{"jsonrpc":"2.0","id":"x","method":"GetTask"}`:   `"x"`,
		`{"id":{"a":1}}`: `null`,
		`not json`:       `null`,
		``:               `null`,
	} {
		got := status(t, e.do("POST", "/bridge/a2a", body), 200)
		want := `{"jsonrpc":"2.0","id":` + id + `,"error":{"code":-32601,"message":"The bridge takes no calls."}}`
		if got != want {
			t.Errorf("%q: %s", body, got)
		}
	}
	status(t, e.do("POST", "/bridge/a2a", strings.Repeat("a", 64<<10+1)), 413)
}

func TestDelegateWithoutSessionResumesThenGoesToLogin(t *testing.T) {
	e := bridgeHTTPEnv(t)
	// The session cookie is SameSite=Strict: a browser that came from another site sends it only on
	// a navigation the gateway's own page starts.
	page := status(t, e.do("GET", "/delegate/ext", ""), 200)
	if !strings.Contains(page, `url=/delegate/ext?resumed=1`) {
		t.Fatal(page)
	}
	r := e.do("GET", "/delegate/ext?resumed=1", "")
	status(t, r, 302)
	if got := r.Header.Get("Location"); got != "/api/auth/login?returnTo="+url.QueryEscape("/delegate/ext") {
		t.Fatal(got)
	}
	if len(e.logins.byState) != 0 {
		t.Fatal("something was started")
	}
}

func (e *bridgeHTTP) start(t *testing.T) (string, *http.Cookie) {
	t.Helper()
	admin, _ := e.signIn("alice", false)
	r := e.do("GET", "/delegate/ext", "", withCookie(admin))
	status(t, r, 302)
	loc, err := url.Parse(r.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	c := cookieNamed(r, loginName)
	if c == nil {
		t.Fatal("no binding cookie")
	}
	return loc.Query().Get("state"), reqCookie(c.Name, c.Value)
}

func TestDelegateSetsBindingCookieAndRedirects(t *testing.T) {
	e := bridgeHTTPEnv(t)
	state, cookie := e.start(t)
	if !domain.IsDelegationState(state) || cookie.Value != state {
		t.Fatalf("state %q cookie %q", state, cookie.Value)
	}
}

func TestDelegateRefusalIsAPlainPage(t *testing.T) {
	e := bridgeHTTPEnv(t)
	admin, _ := e.signIn("alice", false)
	r := e.do("GET", "/delegate/other", "", withCookie(admin))
	if page := status(t, r, 404); !strings.Contains(page, "server not found") || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
		t.Fatal(page)
	}
}

func (e *bridgeHTTP) callback(state string, opts ...reqOpt) *http.Response {
	return e.do("GET", "/api/auth/callback?code=abc&state="+url.QueryEscape(state), "", opts...)
}

func noSession(t *testing.T, r *http.Response) {
	t.Helper()
	for _, c := range r.Cookies() {
		if strings.Contains(c.Name, "mcp_session") {
			t.Fatalf("the session cookie was set or cleared: %v", c)
		}
	}
}

func TestCallbackDelegationStateNeedsNoSession(t *testing.T) {
	e := bridgeHTTPEnv(t)
	state, cookie := e.start(t)
	e.f.OIDC.Next = &domain.OIDCClaims{Sub: "alice", Groups: []string{"mcp-users"}}
	e.reg.answer = app.ExchangeAnswer{Token: kernel.NewSecret("t"), DelegationID: "d1", ExpiresAt: time.Unix(1, 0)}
	sessions := len(e.f.Store.sessions)
	r := e.callback(state, withCookie(cookie))
	page := status(t, r, 200)
	if !strings.Contains(page, "Done. The gateway may now call Extractor on your behalf. Go back to your client and call the tool again.") {
		t.Fatal(page)
	}
	noSession(t, r)
	if e.reg.exchanges != 1 || len(e.f.Store.sessions) != sessions {
		t.Fatalf("exchanges %d", e.reg.exchanges)
	}
	if c := cookieNamed(r, loginName); c == nil || c.MaxAge >= 0 {
		t.Fatalf("binding cookie %v", c)
	}
}

func TestCallbackDelegationRedirectsToConsent(t *testing.T) {
	e := bridgeHTTPEnv(t)
	state, cookie := e.start(t)
	e.f.OIDC.Next = &domain.OIDCClaims{Sub: "alice", Groups: []string{"mcp-users"}}
	e.reg.answer = app.ExchangeAnswer{Refusal: &app.STSRefusal{
		Code: "consent_required", Reason: "consent_pending", ConsentRequestID: "c1", ConsentURI: brRegIss + "/consent/c1", ExpiresIn: 600,
	}}
	r := e.callback(state, withCookie(cookie))
	status(t, r, 302)
	if r.Header.Get("Location") != brRegIss+"/consent/c1" {
		t.Fatal(r.Header.Get("Location"))
	}
	noSession(t, r)
}

func TestCallbackDelegationStateWithoutBindingRefused(t *testing.T) {
	e := bridgeHTTPEnv(t)
	state, _ := e.start(t)
	e.f.OIDC.Next = &domain.OIDCClaims{Sub: "alice", Groups: []string{"mcp-users"}}
	for _, opts := range [][]reqOpt{nil, {withCookie(reqCookie(loginName, "dlg.another"))}} {
		r := e.callback(state, opts...)
		status(t, r, 400)
		noSession(t, r)
		if cookieNamed(r, loginName) != nil {
			t.Fatal("another attempt's cookie was touched")
		}
	}
	if e.reg.exchanges != 0 || len(e.logins.byState) != 1 {
		t.Fatal("the attempt was spent")
	}
}

func TestDelegatePagesHaveNoInlineScriptOrStyle(t *testing.T) {
	e := bridgeHTTPEnv(t)
	e.targets.name = `<script>alert(1)</script>`
	state, cookie := e.start(t)
	e.f.OIDC.Next = &domain.OIDCClaims{Sub: "alice", Groups: []string{"mcp-users"}}
	e.reg.answer = app.ExchangeAnswer{DelegationID: "d1"}
	for _, page := range []string{
		status(t, e.callback(state, withCookie(cookie)), 200),
		status(t, e.do("GET", "/delegate/ext", ""), 200),
	} {
		if strings.Contains(page, "<script") || strings.Contains(page, "<style") || strings.Contains(page, "style=") {
			t.Fatal(page)
		}
	}
}

// The card is public: it names agents by id and no server of the gateway.
func TestBridgeCardNamesNoServer(t *testing.T) {
	e := bridgeHTTPEnv(t)
	e.repo.row.Needs = []domain.BridgeNeed{{Server: "secret-slug", ServerName: "Secret Project", AgentID: brTarget, Skills: []string{"a"}}}
	body := status(t, e.do("GET", "/bridge/agent-card.json", ""), 200)
	for _, name := range []string{"secret-slug", "Secret Project"} {
		if strings.Contains(body, name) {
			t.Errorf("the card names %q: %s", name, body)
		}
	}
}
