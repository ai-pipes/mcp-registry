package app_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const (
	testIssuer   = "https://gw.example"
	testResource = "https://gw.example/mcp"
	testRedirect = "http://127.0.0.1/cb"
	testVerifier = "verifier-verifier-verifier-verifier-verifier-0001"
)

// oauthFixture is the identity fixture with the OAuth store and its settings wired.
type oauthFixture struct {
	*fixture
	OAuth    *fakeOAuth
	Register *fakeLimiter
	TokenEP  *fakeLimiter
}

func newOAuthFixture() *oauthFixture {
	f := newFixture()
	o := &oauthFixture{fixture: f, OAuth: newFakeOAuth(f.Store, f.Clock), Register: &fakeLimiter{}, TokenEP: &fakeLimiter{}}
	f.Deps.OAuth = o.OAuth
	f.Deps.OAuthEnabled = true
	f.Deps.OAuthResource = testResource
	f.Deps.OAuthIssuer = testIssuer
	f.Deps.OAuthMaxSession = 30 * 24 * time.Hour
	f.Deps.RegisterLimiter = o.Register
	f.Deps.TokenEndpointLimiter = o.TokenEP
	f.Deps.Hasher = s256Hasher{}
	return o
}

func challengeOf(verifier string) string { return s256Hasher{}.Base64URL(verifier) }

func (o *oauthFixture) register(t *testing.T, redirects ...string) app.RegisteredClient {
	t.Helper()
	if len(redirects) == 0 {
		redirects = []string{testRedirect}
	}
	c, err := app.RegisterClient(ctx, o.Deps, "198.51.100.1", app.RegisterClientInput{Name: "Test client", RedirectURIs: redirects})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (o *oauthFixture) authorizeInput(clientID string) app.AuthorizeInput {
	return app.AuthorizeInput{
		ClientID: clientID, RedirectURI: testRedirect, ResponseType: "code", State: kernel.NewSecret("st-1"),
		CodeChallenge: challengeOf(testVerifier), CodeChallengeMethod: "S256",
	}
}

func (o *oauthFixture) start(t *testing.T, in app.AuthorizeInput) kernel.Secret {
	t.Helper()
	id, err := app.StartAuthorization(ctx, o.Deps, in)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// consent registers a client, starts an authorization and has a signed-in person allow it; it
// returns the client, the person and the code.
func (o *oauthFixture) consent(t *testing.T) (app.RegisteredClient, domain.Principal, string) {
	t.Helper()
	c := o.register(t)
	p, _ := signIn(t, o.fixture, "alice", []string{"mcp-users"})
	id := o.start(t, o.authorizeInput(c.ClientID))
	to, err := app.DecideAuthorization(ctx, o.Deps, p, id, true)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(to)
	if err != nil {
		t.Fatal(err)
	}
	return c, p, u.Query().Get("code")
}

func (o *oauthFixture) exchange(clientID, code string) (app.TokenResponse, error) {
	return app.ExchangeCode(ctx, o.Deps, "198.51.100.2", app.CodeExchangeInput{
		ClientID: clientID, Code: kernel.NewSecret(code), RedirectURI: testRedirect, CodeVerifier: kernel.NewSecret(testVerifier),
	})
}

// tokens runs the whole flow and returns the client, the person and the first token pair.
func (o *oauthFixture) tokens(t *testing.T) (app.RegisteredClient, domain.Principal, app.TokenResponse) {
	t.Helper()
	c, p, code := o.consent(t)
	tr, err := o.exchange(c.ClientID, code)
	if err != nil {
		t.Fatal(err)
	}
	return c, p, tr
}

func (o *oauthFixture) refresh(clientID string, token kernel.Secret) (app.TokenResponse, error) {
	return app.RefreshTokens(ctx, o.Deps, "198.51.100.3", app.RefreshInput{ClientID: clientID, RefreshToken: token})
}

func (o *oauthFixture) person(id string) *domain.User { return o.Store.userByID(id) }

// --- registration ---

func TestRegisterClient(t *testing.T) {
	o := newOAuthFixture()
	c, err := app.RegisterClient(ctx, o.Deps, "198.51.100.1", app.RegisterClientInput{
		Name: " Inspector ", RedirectURIs: []string{"http://localhost:6274/cb"}, ClientURI: "https://inspector.example",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.ClientID == "" || c.Name != "Inspector" || c.ApplicationType != "native" || c.TokenEndpointAuthMethod != "none" ||
		!c.IssuedAt.Equal(o.Clock.Now()) || c.ClientURI != "https://inspector.example" {
		t.Fatalf("registered %+v", c)
	}
	if strings.Join(c.GrantTypes, ",") != "authorization_code,refresh_token" || strings.Join(c.ResponseTypes, ",") != "code" ||
		strings.Join(c.RedirectURIs, ",") != "http://localhost:6274/cb" {
		t.Fatalf("defaults %+v", c)
	}
	if len(o.Audit.Entries) != 0 {
		t.Fatalf("an anonymous registration is not audited: %+v", o.Audit.Entries)
	}
	c, err = app.RegisterClient(ctx, o.Deps, "198.51.100.1", app.RegisterClientInput{
		RedirectURIs: []string{testRedirect}, GrantTypes: []string{"authorization_code"}, ResponseTypes: []string{"code"},
		TokenEndpointAuthMethod: "none", ApplicationType: "web",
	})
	if err != nil || strings.Join(c.GrantTypes, ",") != "authorization_code" || c.ApplicationType != "web" || c.Name != "MCP client" {
		t.Fatalf("explicit metadata: %+v %v", c, err)
	}
}

func TestRegisterClientRefusesBadMetadata(t *testing.T) {
	o := newOAuthFixture()
	for name, c := range map[string]struct {
		in   app.RegisterClientInput
		code string
	}{
		"custom scheme":  {app.RegisterClientInput{RedirectURIs: []string{"cursor://cb"}}, domain.CodeInvalidRedirectURI},
		"no redirect":    {app.RegisterClientInput{}, domain.CodeInvalidRedirectURI},
		"implicit grant": {app.RegisterClientInput{RedirectURIs: []string{testRedirect}, GrantTypes: []string{"implicit"}}, domain.CodeInvalidClientMetadata},
		"secret auth":    {app.RegisterClientInput{RedirectURIs: []string{testRedirect}, TokenEndpointAuthMethod: "client_secret_basic"}, domain.CodeInvalidClientMetadata},
		"token response": {app.RegisterClientInput{RedirectURIs: []string{testRedirect}, ResponseTypes: []string{"token"}}, domain.CodeInvalidClientMetadata},
	} {
		_, err := app.RegisterClient(ctx, o.Deps, "198.51.100.1", c.in)
		if e, ok := domain.AsError(err); !ok || e.Code != c.code {
			t.Errorf("%s: %v, want %s", name, err, c.code)
		}
	}
	if len(o.OAuth.clients) != 0 {
		t.Fatal("a refused registration stored a client")
	}
}

// Every registration counts against the address; past the budget it is rate_limited with a delay,
// counted as oauth_register, and nothing is stored.
func TestRegisterIsLimitedPerIP(t *testing.T) {
	o := newOAuthFixture()
	m := withLimiterMetrics(o.fixture)
	o.register(t)
	if strings.Join(o.Register.Hits, ",") != "198.51.100.1" {
		t.Fatalf("hits %v", o.Register.Hits)
	}
	wantHits(t, m)
	o.Register.Deny, o.Register.RetryAfter = true, 42
	_, err := app.RegisterClient(ctx, o.Deps, "198.51.100.1", app.RegisterClientInput{RedirectURIs: []string{testRedirect}})
	if e := wantCode(t, err, domain.CodeRateLimited); e.RetryAfterSec != 42 {
		t.Fatalf("retry after %d", e.RetryAfterSec)
	}
	wantHits(t, m, kernel.LimiterOAuthRegister)
	if len(o.OAuth.clients) != 1 {
		t.Fatal("a limited registration stored a client")
	}
}

// --- authorization ---

func TestStartAuthorizationStoresTheRequest(t *testing.T) {
	o := newOAuthFixture()
	c := o.register(t)
	in := o.authorizeInput(c.ClientID)
	in.Scope, in.Resource = "mcp", testResource+"/"
	id := o.start(t, in)
	if !strings.HasPrefix(id.Reveal(), "r") || id.Reveal() == "" {
		t.Fatalf("request id %q", id.Reveal())
	}
	r, ok := o.OAuth.requests[o.Deps.Hasher.Hex(id.Reveal())]
	if !ok {
		t.Fatal("request not stored under the hash of its id")
	}
	if r.ClientID != c.ClientID || r.RedirectURI != testRedirect || r.State.Reveal() != "st-1" || r.Scope != "mcp" ||
		r.Resource != testResource || r.CodeChallenge != challengeOf(testVerifier) || !r.ExpiresAt.Equal(o.Clock.Now().Add(domain.AuthRequestTTL)) {
		t.Fatalf("stored %+v", r)
	}
}

// A loopback redirect may use another port; one registered address may be omitted.
func TestStartAuthorizationRedirectChoice(t *testing.T) {
	o := newOAuthFixture()
	c := o.register(t)
	in := o.authorizeInput(c.ClientID)
	in.RedirectURI = "http://127.0.0.1:49152/cb"
	id := o.start(t, in)
	if got := o.OAuth.requests[o.Deps.Hasher.Hex(id.Reveal())].RedirectURI; got != in.RedirectURI {
		t.Fatalf("redirect %q", got)
	}
	in.RedirectURI = ""
	id = o.start(t, in)
	if got := o.OAuth.requests[o.Deps.Hasher.Hex(id.Reveal())].RedirectURI; got != testRedirect {
		t.Fatalf("omitted redirect stored as %q", got)
	}
}

// Before the client and its redirect URI are known nothing redirects: the error is shown.
func TestUnsafeAuthorizeErrorsNeverRedirect(t *testing.T) {
	o := newOAuthFixture()
	c := o.register(t, testRedirect, "https://app.example/cb")
	for name, mod := range map[string]func(*app.AuthorizeInput){
		"unknown client":     func(in *app.AuthorizeInput) { in.ClientID = "client-404" },
		"no client":          func(in *app.AuthorizeInput) { in.ClientID = "" },
		"foreign redirect":   func(in *app.AuthorizeInput) { in.RedirectURI = "https://evil.example/cb" },
		"lookalike redirect": func(in *app.AuthorizeInput) { in.RedirectURI = "http://127.0.0.1.evil.com/cb" },
		"omitted of two":     func(in *app.AuthorizeInput) { in.RedirectURI = "" },
		"bad response too":   func(in *app.AuthorizeInput) { in.RedirectURI = "https://evil.example/cb"; in.ResponseType = "token" },
	} {
		in := o.authorizeInput(c.ClientID)
		mod(&in)
		_, err := app.StartAuthorization(ctx, o.Deps, in)
		var ae *app.AuthorizeError
		if !errors.As(err, &ae) || ae.RedirectSafe || ae.RedirectTo != "" || ae.Code == "" || ae.Description == "" || ae.Error() == "" {
			t.Errorf("%s: %#v", name, err)
		}
	}
	if len(o.OAuth.requests) != 0 {
		t.Fatal("a refused authorization stored a request")
	}
}

// After the redirect URI is known an error goes back to it with the state and the issuer.
func TestSafeAuthorizeErrorsRedirectWithStateAndIssuer(t *testing.T) {
	o := newOAuthFixture()
	c := o.register(t)
	for name, tc := range map[string]struct {
		mod  func(*app.AuthorizeInput)
		code string
	}{
		"response type": {func(in *app.AuthorizeInput) { in.ResponseType = "token" }, domain.CodeUnsupportedResponseType},
		"plain pkce":    {func(in *app.AuthorizeInput) { in.CodeChallengeMethod = "plain" }, domain.CodeInvalidRequest},
		"no pkce":       {func(in *app.AuthorizeInput) { in.CodeChallenge = "" }, domain.CodeInvalidRequest},
		"scope":         {func(in *app.AuthorizeInput) { in.Scope = "admin" }, domain.CodeInvalidScope},
		"resource":      {func(in *app.AuthorizeInput) { in.Resource = "https://other.example/mcp" }, domain.CodeInvalidTarget},
	} {
		in := o.authorizeInput(c.ClientID)
		tc.mod(&in)
		_, err := app.StartAuthorization(ctx, o.Deps, in)
		var ae *app.AuthorizeError
		if !errors.As(err, &ae) || !ae.RedirectSafe || ae.Code != tc.code {
			t.Errorf("%s: %#v", name, err)
			continue
		}
		u, perr := url.Parse(ae.RedirectTo)
		if perr != nil || !strings.HasPrefix(ae.RedirectTo, testRedirect+"?") {
			t.Errorf("%s: redirect %q", name, ae.RedirectTo)
			continue
		}
		q := u.Query()
		if q.Get("error") != tc.code || q.Get("state") != "st-1" || q.Get("iss") != testIssuer || q.Get("error_description") == "" {
			t.Errorf("%s: query %v", name, q)
		}
	}
	// Anyone may register a client: an error never redirects to another site by itself.
	site, err := app.RegisterClient(ctx, o.Deps, "198.51.100.1", app.RegisterClientInput{RedirectURIs: []string{"https://client.example/cb"}})
	if err != nil {
		t.Fatal(err)
	}
	bad := o.authorizeInput(site.ClientID)
	bad.RedirectURI, bad.ResponseType = "https://client.example/cb", "token"
	var shown *app.AuthorizeError
	if _, err := app.StartAuthorization(ctx, o.Deps, bad); !errors.As(err, &shown) || shown.RedirectSafe || shown.RedirectTo != "" ||
		shown.Code != domain.CodeUnsupportedResponseType {
		t.Fatalf("another site: %#v", err)
	}
	// Without a state none is sent back.
	in := o.authorizeInput(c.ClientID)
	in.State, in.ResponseType = kernel.Secret{}, "token"
	_, err = app.StartAuthorization(ctx, o.Deps, in)
	var ae *app.AuthorizeError
	if !errors.As(err, &ae) || strings.Contains(ae.RedirectTo, "state=") {
		t.Fatalf("no state: %#v", err)
	}
	if len(o.OAuth.requests) != 0 {
		t.Fatal("a refused authorization stored a request")
	}
}

func TestReadAuthorization(t *testing.T) {
	o := newOAuthFixture()
	c, err := app.RegisterClient(ctx, o.Deps, "198.51.100.1", app.RegisterClientInput{
		Name: "Inspector", RedirectURIs: []string{"http://localhost:6274/cb"}, ClientURI: "https://inspector.example",
	})
	if err != nil {
		t.Fatal(err)
	}
	p, _ := signIn(t, o.fixture, "alice", []string{"mcp-users"})
	in := o.authorizeInput(c.ClientID)
	in.RedirectURI = "http://localhost:6274/cb"
	id := o.start(t, in)
	v, err := app.ReadAuthorization(ctx, o.Deps, p, id)
	if err != nil {
		t.Fatal(err)
	}
	if v != (app.AuthorizationView{ClientName: "Inspector", ClientURI: "https://inspector.example", RedirectHost: "localhost:6274", Scope: "mcp"}) {
		t.Fatalf("view %+v", v)
	}
	_, err = app.ReadAuthorization(ctx, o.Deps, p, kernel.NewSecret("unknown"))
	_ = wantCode(t, err, domain.CodeNotFound)
	_, err = app.ReadAuthorization(ctx, o.Deps, p, kernel.Secret{})
	_ = wantCode(t, err, domain.CodeNotFound)
	o.Clock.Advance(domain.AuthRequestTTL)
	_, err = app.ReadAuthorization(ctx, o.Deps, p, id)
	_ = wantCode(t, err, domain.CodeNotFound)
}

// The client may have been pruned while the request waited.
func TestReadAuthorizationOfAGoneClient(t *testing.T) {
	o := newOAuthFixture()
	c := o.register(t)
	p, _ := signIn(t, o.fixture, "alice", []string{"mcp-users"})
	id := o.start(t, o.authorizeInput(c.ClientID))
	delete(o.OAuth.clients, c.ClientID)
	_, err := app.ReadAuthorization(ctx, o.Deps, p, id)
	_ = wantCode(t, err, domain.CodeNotFound)
	_, err = app.DecideAuthorization(ctx, o.Deps, p, id, true)
	_ = wantCode(t, err, domain.CodeNotFound)
}

func TestAllowIssuesACodeAndAuditsTheGrant(t *testing.T) {
	o := newOAuthFixture()
	c := o.register(t)
	p, _ := signIn(t, o.fixture, "alice", []string{"mcp-users"})
	id := o.start(t, o.authorizeInput(c.ClientID))
	to, err := app.DecideAuthorization(ctx, o.Deps, p, id, true)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(to)
	q := u.Query()
	if !strings.HasPrefix(to, testRedirect+"?") || !strings.HasPrefix(q.Get("code"), domain.AuthCodePrefix) || q.Get("state") != "st-1" || q.Get("iss") != testIssuer {
		t.Fatalf("redirect %q", to)
	}
	code, ok := o.OAuth.codes[o.Deps.Hasher.Hex(q.Get("code"))]
	if !ok || code.UserID != p.UserID || code.ClientID != c.ClientID || code.Scope != "mcp" || code.Resource != testResource ||
		code.RedirectURI != testRedirect || !code.ExpiresAt.Equal(o.Clock.Now().Add(domain.AuthCodeTTL)) {
		t.Fatalf("code %+v", code)
	}
	w := o.lastWrite(t)
	if w.Op != "oauth.decide" || len(w.Audit) != 1 {
		t.Fatalf("write %+v", w)
	}
	e := w.Audit[0]
	if e.Action != "oauth.grant" || *e.ActorID != p.UserID || *e.Target != c.ClientID ||
		fmt.Sprint(e.Meta) != fmt.Sprint(map[string]any{"clientId": c.ClientID, "clientName": "Test client"}) {
		t.Fatalf("audit %+v", e)
	}
	_, err = app.DecideAuthorization(ctx, o.Deps, p, id, true)
	_ = wantCode(t, err, domain.CodeNotFound)
}

func TestDenyRedirectsAccessDenied(t *testing.T) {
	o := newOAuthFixture()
	c := o.register(t)
	p, _ := signIn(t, o.fixture, "alice", []string{"mcp-users"})
	id := o.start(t, o.authorizeInput(c.ClientID))
	to, err := app.DecideAuthorization(ctx, o.Deps, p, id, false)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(to)
	q := u.Query()
	if q.Get("error") != "access_denied" || q.Get("state") != "st-1" || q.Get("iss") != testIssuer || q.Get("code") != "" {
		t.Fatalf("redirect %q", to)
	}
	if len(o.OAuth.codes) != 0 || len(o.OAuth.requests) != 0 {
		t.Fatal("a denial left a code or the request")
	}
	if a := o.Audit.Actions("oauth.deny"); len(a) != 1 || *a[0].ActorID != p.UserID || a[0].Meta["clientId"] != c.ClientID {
		t.Fatalf("audit %+v", a)
	}
}

// A request decided meanwhile (the store finds none) is not_found.
func TestDecisionOfAVanishedRequest(t *testing.T) {
	o := newOAuthFixture()
	c := o.register(t)
	p, _ := signIn(t, o.fixture, "alice", []string{"mcp-users"})
	id := o.start(t, o.authorizeInput(c.ClientID))
	o.Clock.Advance(domain.AuthRequestTTL)
	_, err := app.DecideAuthorization(ctx, o.Deps, p, id, true)
	_ = wantCode(t, err, domain.CodeNotFound)
	o.Clock.Advance(-domain.AuthRequestTTL)
	o.Deps.OAuth = vanishingDecide{o.OAuth}
	_, err = app.DecideAuthorization(ctx, o.Deps, p, id, true)
	_ = wantCode(t, err, domain.CodeNotFound)
}

type vanishingDecide struct{ *fakeOAuth }

func (vanishingDecide) Decide(context.Context, string, time.Time, bool, *app.OAuthCode, []kernel.AuditEntry) (bool, error) {
	return false, nil
}

func TestDecisionNeedsASession(t *testing.T) {
	o := newOAuthFixture()
	c := o.register(t)
	p, _ := signIn(t, o.fixture, "alice", []string{"mcp-users"})
	id := o.start(t, o.authorizeInput(c.ClientID))
	for _, via := range []domain.Via{domain.ViaToken, domain.ViaOAuth} {
		q := p
		q.Via = via
		_, err := app.DecideAuthorization(ctx, o.Deps, q, id, true)
		_ = wantCode(t, err, domain.CodeForbidden)
		_, err = app.ReadAuthorization(ctx, o.Deps, q, id)
		_ = wantCode(t, err, domain.CodeForbidden)
	}
	if len(o.OAuth.requests) != 1 {
		t.Fatal("a refused decision consumed the request")
	}
}

func TestServiceAccountCannotConsent(t *testing.T) {
	o := newOAuthFixture()
	c := o.register(t)
	bot, err := app.CreateServiceAccount(ctx, o.Deps, app.CreateServiceAccountInput{Name: "ci bot"})
	if err != nil {
		t.Fatal(err)
	}
	id := o.start(t, o.authorizeInput(c.ClientID))
	p := domain.PrincipalOf(bot, domain.ViaSession, "")
	_, err = app.DecideAuthorization(ctx, o.Deps, p, id, true)
	_ = wantCode(t, err, domain.CodeForbidden)
	if len(o.OAuth.codes) != 0 {
		t.Fatal("a service account got a code")
	}
}

func TestSuspendedOrDisabledPersonCannotConsent(t *testing.T) {
	for name, mod := range map[string]func(*domain.User, time.Time){
		"suspended": func(u *domain.User, now time.Time) { u.AccessSuspendedAt = &now },
		"disabled":  func(u *domain.User, _ time.Time) { u.Disabled = true },
	} {
		o := newOAuthFixture()
		c := o.register(t)
		p, _ := signIn(t, o.fixture, "alice", []string{"mcp-users"})
		id := o.start(t, o.authorizeInput(c.ClientID))
		mod(o.person(p.UserID), o.Clock.Now())
		_, err := app.DecideAuthorization(ctx, o.Deps, p, id, true)
		if e, ok := domain.AsError(err); !ok || e.Code != domain.CodeForbidden {
			t.Errorf("%s: %v", name, err)
		}
	}
	o := newOAuthFixture()
	c := o.register(t)
	id := o.start(t, o.authorizeInput(c.ClientID))
	_, err := app.DecideAuthorization(ctx, o.Deps, member("user-404"), id, true)
	_ = wantCode(t, err, domain.CodeForbidden)
}

// --- token endpoint: code ---

func TestExchangeCode(t *testing.T) {
	o := newOAuthFixture()
	c, _, code := o.consent(t)
	tr, err := app.ExchangeCode(ctx, o.Deps, "198.51.100.2", app.CodeExchangeInput{
		ClientID: c.ClientID, Code: kernel.NewSecret(code), RedirectURI: testRedirect,
		CodeVerifier: kernel.NewSecret(testVerifier), Resource: testResource,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tr.Access.Reveal(), domain.AccessTokenPrefix) || !strings.HasPrefix(tr.Refresh.Reveal(), domain.RefreshTokenPrefix) ||
		tr.ExpiresIn != 3600 || tr.Scope != "mcp" {
		t.Fatalf("response %+v / %s %s", tr, tr.Access.Reveal(), tr.Refresh.Reveal())
	}
	at := o.OAuth.tokens[o.Deps.Hasher.Hex(tr.Access.Reveal())]
	if at == nil || !at.access || !at.expiresAt.Equal(o.Clock.Now().Add(domain.AccessTokenTTL)) {
		t.Fatalf("stored access %+v", at)
	}
	if len(o.TokenEP.Hits) != 0 {
		t.Fatalf("a success counted as a failure: %v", o.TokenEP.Hits)
	}
	// A code is one-time.
	_, err = o.exchange(c.ClientID, code)
	_ = wantCode(t, err, domain.CodeInvalidGrant)
}

// The redirect URI may be left out of the token request (OAuth 2.1: PKCE binds the code).
func TestExchangeCodeWithoutTheRedirect(t *testing.T) {
	o := newOAuthFixture()
	c, _, code := o.consent(t)
	if _, err := app.ExchangeCode(ctx, o.Deps, "198.51.100.2", app.CodeExchangeInput{
		ClientID: c.ClientID, Code: kernel.NewSecret(code), CodeVerifier: kernel.NewSecret(testVerifier),
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCodeOfAnotherClientIsInvalidGrant(t *testing.T) {
	o := newOAuthFixture()
	_, _, code := o.consent(t)
	other := o.register(t)
	_, err := o.exchange(other.ClientID, code)
	_ = wantCode(t, err, domain.CodeInvalidGrant)
	if len(o.OAuth.codes) != 0 || o.OAuth.liveGrants() != 0 {
		t.Fatal("the code survived another client's attempt, or a chain was started")
	}
	if strings.Join(o.TokenEP.Hits, ",") != "198.51.100.2" {
		t.Fatalf("hits %v", o.TokenEP.Hits)
	}
}

func TestCodeRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		mod  func(o *oauthFixture, in *app.CodeExchangeInput)
		code string
	}{
		"other redirect": {func(_ *oauthFixture, in *app.CodeExchangeInput) { in.RedirectURI = "http://127.0.0.1:9/cb" }, domain.CodeInvalidGrant},
		"wrong verifier": {func(_ *oauthFixture, in *app.CodeExchangeInput) {
			in.CodeVerifier = kernel.NewSecret(strings.Repeat("v", 43))
		}, domain.CodeInvalidGrant},
		"expired":        {func(o *oauthFixture, _ *app.CodeExchangeInput) { o.Clock.Advance(domain.AuthCodeTTL) }, domain.CodeInvalidGrant},
		"unknown code":   {func(_ *oauthFixture, in *app.CodeExchangeInput) { in.Code = kernel.NewSecret("oac_unknown") }, domain.CodeInvalidGrant},
		"not a code":     {func(_ *oauthFixture, in *app.CodeExchangeInput) { in.Code = kernel.NewSecret("ort_x") }, domain.CodeInvalidGrant},
		"other resource": {func(_ *oauthFixture, in *app.CodeExchangeInput) { in.Resource = "https://x.example/mcp" }, domain.CodeInvalidTarget},
		"unknown client": {func(_ *oauthFixture, in *app.CodeExchangeInput) { in.ClientID = "client-404" }, domain.CodeInvalidClient},
		"no client":      {func(_ *oauthFixture, in *app.CodeExchangeInput) { in.ClientID = "" }, domain.CodeInvalidRequest},
		"no code":        {func(_ *oauthFixture, in *app.CodeExchangeInput) { in.Code = kernel.Secret{} }, domain.CodeInvalidRequest},
		"no verifier":    {func(_ *oauthFixture, in *app.CodeExchangeInput) { in.CodeVerifier = kernel.NewSecret("") }, domain.CodeInvalidRequest},
		"disabled person": {func(o *oauthFixture, _ *app.CodeExchangeInput) {
			for _, u := range o.Store.users {
				u.Disabled = true
			}
		}, domain.CodeInvalidGrant},
	} {
		o := newOAuthFixture()
		c, _, code := o.consent(t)
		in := app.CodeExchangeInput{ClientID: c.ClientID, Code: kernel.NewSecret(code), RedirectURI: testRedirect, CodeVerifier: kernel.NewSecret(testVerifier)}
		tc.mod(o, &in)
		_, err := app.ExchangeCode(ctx, o.Deps, "198.51.100.2", in)
		if e, ok := domain.AsError(err); !ok || e.Code != tc.code {
			t.Errorf("%s: %v, want %s", name, err, tc.code)
		}
		if o.OAuth.liveGrants() != 0 {
			t.Errorf("%s: a chain was started", name)
		}
		if len(o.TokenEP.Hits) != 1 {
			t.Errorf("%s: hits %v", name, o.TokenEP.Hits)
		}
	}
}

// Past the budget a failure is rate_limited with its delay and counted as oauth_token.
func TestTokenEndpointFailuresAreLimited(t *testing.T) {
	o := newOAuthFixture()
	m := withLimiterMetrics(o.fixture)
	o.TokenEP.Deny, o.TokenEP.RetryAfter = true, 30
	_, err := o.exchange("client-404", "oac_x")
	if e := wantCode(t, err, domain.CodeRateLimited); e.RetryAfterSec != 30 {
		t.Fatalf("retry after %d", e.RetryAfterSec)
	}
	_, err = o.refresh("client-404", kernel.NewSecret("ort_x"))
	_ = wantCode(t, err, domain.CodeRateLimited)
	wantHits(t, m, kernel.LimiterOAuthToken, kernel.LimiterOAuthToken)
	// A valid code is still accepted from a locked address.
	c, _, code := o.consent(t)
	if _, err := o.exchange(c.ClientID, code); err != nil {
		t.Fatal(err)
	}
}

// --- token endpoint: refresh ---

func TestRefreshRotates(t *testing.T) {
	o := newOAuthFixture()
	c, _, first := o.tokens(t)
	o.Clock.Advance(2 * time.Hour)
	next, err := app.RefreshTokens(ctx, o.Deps, "198.51.100.3", app.RefreshInput{ClientID: c.ClientID, RefreshToken: first.Refresh, Scope: "mcp", Resource: testResource})
	if err != nil {
		t.Fatal(err)
	}
	if next.Access.Reveal() == first.Access.Reveal() || next.Refresh.Reveal() == first.Refresh.Reveal() || next.ExpiresIn != 3600 || next.Scope != "mcp" {
		t.Fatalf("not rotated: %+v", next)
	}
	p, err := app.AuthenticateOAuthAccess(ctx, o.Deps, next.Access.Reveal(), "198.51.100.4")
	if err != nil || p.Via != domain.ViaOAuth {
		t.Fatalf("new access token: %+v %v", p, err)
	}
	for _, e := range o.Audit.Entries {
		if strings.HasPrefix(e.Action, "oauth.") && e.Action != "oauth.grant" {
			t.Fatalf("a routine refresh is audited: %+v", e)
		}
	}
}

// A replay of a used refresh token revokes the chain: its live access token stops working too.
func TestRefreshReuseRevokesTheChain(t *testing.T) {
	o := newOAuthFixture()
	c, p, first := o.tokens(t)
	next, err := o.refresh(c.ClientID, first.Refresh)
	if err != nil {
		t.Fatal(err)
	}
	_, err = o.refresh(c.ClientID, first.Refresh)
	_ = wantCode(t, err, domain.CodeInvalidGrant)
	if o.OAuth.liveGrants() != 0 {
		t.Fatal("the chain is live after a replay")
	}
	_, err = app.AuthenticateOAuthAccess(ctx, o.Deps, next.Access.Reveal(), "198.51.100.4")
	_ = wantCode(t, err, domain.CodeInvalidToken)
	a := o.Audit.Actions("oauth.refresh_reuse")
	if len(a) != 1 || a[0].ActorID != nil || a[0].Meta["clientId"] != c.ClientID || a[0].Meta["userId"] != p.UserID || *a[0].Target == "" {
		t.Fatalf("audit %+v", a)
	}
	// The newest refresh token of the revoked chain is refused, without another record.
	_, err = o.refresh(c.ClientID, next.Refresh)
	_ = wantCode(t, err, domain.CodeInvalidGrant)
	if len(o.Audit.Actions("oauth.refresh_reuse")) != 1 {
		t.Fatal("a refused refresh of a revoked chain was audited")
	}
}

func TestRefreshByAnotherClientIsInvalidGrant(t *testing.T) {
	o := newOAuthFixture()
	_, _, first := o.tokens(t)
	other := o.register(t)
	_, err := o.refresh(other.ClientID, first.Refresh)
	_ = wantCode(t, err, domain.CodeInvalidGrant)
	if o.OAuth.liveGrants() != 1 {
		t.Fatal("another client's attempt revoked the chain")
	}
	for _, tk := range o.OAuth.tokens {
		if tk.usedAt != nil {
			t.Fatal("another client's attempt used the token")
		}
	}
}

// The person is judged on every refresh: suspended, disabled, gone or signed in too long ago is
// invalid_grant, and the chain is revoked with oauth.revoke.
func TestRefreshOfASuspendedPersonIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		mod    func(o *oauthFixture, u *domain.User)
		reason string
	}{
		"suspended": {func(o *oauthFixture, u *domain.User) { now := o.Clock.Now(); u.AccessSuspendedAt = &now }, domain.HolderSuspended},
		"disabled":  {func(_ *oauthFixture, u *domain.User) { u.Disabled = true }, domain.HolderDisabled},
		"login too old": {func(o *oauthFixture, _ *domain.User) {
			o.Deps.MaxLoginAge = time.Hour
			o.Clock.Advance(2 * time.Hour)
		}, domain.HolderLoginTooOld},
		"gone": {func(_ *oauthFixture, u *domain.User) { u.ID = "user-gone" }, domain.HolderGone},
	} {
		o := newOAuthFixture()
		c, p, first := o.tokens(t)
		tc.mod(o, o.person(p.UserID))
		_, err := o.refresh(c.ClientID, first.Refresh)
		if e, ok := domain.AsError(err); !ok || e.Code != domain.CodeInvalidGrant {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if o.OAuth.liveGrants() != 0 {
			t.Errorf("%s: chain still live", name)
		}
		a := o.Audit.Actions("oauth.revoke")
		if len(a) != 1 || a[0].ActorID != nil || a[0].Meta["reason"] != tc.reason || a[0].Meta["clientId"] != c.ClientID {
			t.Errorf("%s: audit %+v", name, a)
		}
	}
}

func TestRefreshAfterTheMaxSessionRevokesTheChain(t *testing.T) {
	o := newOAuthFixture()
	c, _, first := o.tokens(t)
	o.Clock.Advance(o.Deps.OAuthMaxSession)
	// keep the person's sign-in fresh enough: the login age rule is off in this fixture
	_, err := o.refresh(c.ClientID, first.Refresh)
	_ = wantCode(t, err, domain.CodeInvalidGrant)
	if o.OAuth.liveGrants() != 0 {
		t.Fatal("chain still live")
	}
	if a := o.Audit.Actions("oauth.revoke"); len(a) != 1 || a[0].Meta["reason"] != "max_session" {
		t.Fatalf("audit %+v", a)
	}
}

func TestRefreshWithoutAMaxSessionKeepsGoing(t *testing.T) {
	o := newOAuthFixture()
	o.Deps.OAuthMaxSession = 0
	c, _, first := o.tokens(t)
	o.Clock.Advance(400 * 24 * time.Hour)
	if _, err := o.refresh(c.ClientID, first.Refresh); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		mod  func(in *app.RefreshInput)
		code string
	}{
		"unknown token":  {func(in *app.RefreshInput) { in.RefreshToken = kernel.NewSecret("ort_unknown") }, domain.CodeInvalidGrant},
		"access token":   {func(in *app.RefreshInput) { in.RefreshToken = kernel.NewSecret("oat_x") }, domain.CodeInvalidGrant},
		"no token":       {func(in *app.RefreshInput) { in.RefreshToken = kernel.Secret{} }, domain.CodeInvalidRequest},
		"no client":      {func(in *app.RefreshInput) { in.ClientID = "" }, domain.CodeInvalidRequest},
		"unknown client": {func(in *app.RefreshInput) { in.ClientID = "client-404" }, domain.CodeInvalidClient},
		"wider scope":    {func(in *app.RefreshInput) { in.Scope = "mcp admin" }, domain.CodeInvalidScope},
		"other resource": {func(in *app.RefreshInput) { in.Resource = "https://x.example/mcp" }, domain.CodeInvalidTarget},
	} {
		o := newOAuthFixture()
		c, _, first := o.tokens(t)
		in := app.RefreshInput{ClientID: c.ClientID, RefreshToken: first.Refresh}
		tc.mod(&in)
		_, err := app.RefreshTokens(ctx, o.Deps, "198.51.100.3", in)
		if e, ok := domain.AsError(err); !ok || e.Code != tc.code {
			t.Errorf("%s: %v, want %s", name, err, tc.code)
		}
		if o.OAuth.liveGrants() != 1 {
			t.Errorf("%s: the chain was revoked", name)
		}
	}
}

// A chain whose resource is not the gateway's any more (PUBLIC_URL changed) is not refreshed.
func TestRefreshOfAChainForAnotherResource(t *testing.T) {
	o := newOAuthFixture()
	c, _, first := o.tokens(t)
	o.Deps.OAuthResource = "https://new.example/mcp"
	_, err := o.refresh(c.ClientID, first.Refresh)
	_ = wantCode(t, err, domain.CodeInvalidGrant)
}

// --- /mcp access ---

func TestAuthenticateOAuthAccess(t *testing.T) {
	o := newOAuthFixture()
	_, p, tr := o.tokens(t)
	got, err := app.AuthenticateOAuthAccess(ctx, o.Deps, tr.Access.Reveal(), "198.51.100.4")
	if err != nil {
		t.Fatal(err)
	}
	grantID := o.OAuth.grants[0].ID
	if got.UserID != p.UserID || got.Via != domain.ViaOAuth || got.TokenID != grantID || got.Groups == nil {
		t.Fatalf("principal %+v", got)
	}
	if len(o.TokenLimiter.Hits) != 0 {
		t.Fatalf("hits %v", o.TokenLimiter.Hits)
	}
}

func TestOAuthPrincipalCarriesClient(t *testing.T) {
	o := newOAuthFixture()
	c, signedIn, tr := o.tokens(t)
	if signedIn.Client != nil {
		t.Fatalf("a session principal has a client: %+v", signedIn.Client)
	}
	got, err := app.AuthenticateOAuthAccess(ctx, o.Deps, tr.Access.Reveal(), "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Client == nil || *got.Client != (domain.MCPClient{ID: c.ClientID, Name: "Test client"}) {
		t.Fatalf("client %+v", got.Client)
	}
}

func TestAccessTokenOfADisabledPersonIsRefused(t *testing.T) {
	o := newOAuthFixture()
	_, p, tr := o.tokens(t)
	o.person(p.UserID).Disabled = true
	_, err := app.AuthenticateOAuthAccess(ctx, o.Deps, tr.Access.Reveal(), "198.51.100.4")
	if e := wantCode(t, err, domain.CodeInvalidToken); e.Challenge != "" {
		t.Fatalf("a disabled person's refusal names a reason: %q", e.Challenge)
	}
	if strings.Join(o.TokenLimiter.Hits, ",") != "198.51.100.4" {
		t.Fatalf("hits %v", o.TokenLimiter.Hits)
	}
}

func TestAccessTokenRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		mod       func(o *oauthFixture, p domain.Principal, token *string)
		challenge string
	}{
		"expired":        {func(o *oauthFixture, _ domain.Principal, _ *string) { o.Clock.Advance(domain.AccessTokenTTL) }, "token expired"},
		"other resource": {func(o *oauthFixture, _ domain.Principal, _ *string) { o.Deps.OAuthResource = "https://new.example/mcp" }, ""},
		"unknown":        {func(_ *oauthFixture, _ domain.Principal, tk *string) { *tk = "oat_unknown" }, ""},
		"not oat":        {func(_ *oauthFixture, _ domain.Principal, tk *string) { *tk = "sk_x" }, ""},
		"too long":       {func(_ *oauthFixture, _ domain.Principal, tk *string) { *tk = "oat_" + strings.Repeat("a", 200) }, ""},
		"oauth off":      {func(o *oauthFixture, _ domain.Principal, _ *string) { o.Deps.OAuthEnabled = false }, ""},
		"revoked chain": {func(o *oauthFixture, p domain.Principal, _ *string) {
			if err := app.RevokeOAuthGrant(ctx, o.Deps, p, o.OAuth.grants[0].ID); err != nil {
				panic(err)
			}
		}, ""},
		"suspended": {func(o *oauthFixture, p domain.Principal, _ *string) {
			now := o.Clock.Now()
			o.person(p.UserID).AccessSuspendedAt = &now
		}, domain.RejectText(domain.RejectSuspended, "")},
		"login too old": {func(o *oauthFixture, _ domain.Principal, _ *string) {
			o.Deps.MaxLoginAge = time.Minute
			o.Clock.Advance(2 * time.Minute)
		}, domain.RejectText(domain.RejectLoginTooOld, "")},
		"gone": {func(o *oauthFixture, p domain.Principal, _ *string) { o.person(p.UserID).ID = "user-gone" }, ""},
		// The access token still lives (one hour), its chain no longer: refused as an expired one.
		"chain past the maximum session": {func(o *oauthFixture, _ domain.Principal, _ *string) {
			o.Deps.OAuthMaxSession = 10 * time.Minute
			o.Clock.Advance(10 * time.Minute)
		}, "token expired"},
	} {
		o := newOAuthFixture()
		_, p, tr := o.tokens(t)
		token := tr.Access.Reveal()
		tc.mod(o, p, &token)
		_, err := app.AuthenticateOAuthAccess(ctx, o.Deps, token, "198.51.100.4")
		e, ok := domain.AsError(err)
		if !ok || e.Code != domain.CodeInvalidToken || e.Challenge != tc.challenge {
			t.Errorf("%s: %#v", name, err)
		}
		if len(o.TokenLimiter.Hits) != 1 {
			t.Errorf("%s: hits %v", name, o.TokenLimiter.Hits)
		}
	}
}

// Within the maximum session, and with no maximum at all, a live access token of an old chain works.
func TestAccessTokenOfAChainWithinTheMaxSession(t *testing.T) {
	o := newOAuthFixture()
	_, _, tr := o.tokens(t)
	o.Deps.OAuthMaxSession = 10 * time.Minute
	o.Clock.Advance(10*time.Minute - time.Second)
	if _, err := app.AuthenticateOAuthAccess(ctx, o.Deps, tr.Access.Reveal(), "198.51.100.4"); err != nil {
		t.Fatalf("within the maximum session: %v", err)
	}
	o.Clock.Advance(time.Second)
	o.Deps.OAuthMaxSession = 0
	if _, err := app.AuthenticateOAuthAccess(ctx, o.Deps, tr.Access.Reveal(), "198.51.100.4"); err != nil {
		t.Fatalf("without a maximum session: %v", err)
	}
}

// The sk_ limiter applies: a locked address is told to wait, the lock is recorded once.
func TestAccessTokenFailuresUseTheTokenLimiter(t *testing.T) {
	o := newOAuthFixture()
	m := withLimiterMetrics(o.fixture)
	o.TokenLimiter.Deny, o.TokenLimiter.RetryAfter, o.TokenLimiter.LockNow = true, 60, true
	_, err := app.AuthenticateOAuthAccess(ctx, o.Deps, "oat_nope", "198.51.100.4")
	if e := wantCode(t, err, domain.CodeRateLimited); e.RetryAfterSec != 60 {
		t.Fatalf("retry %d", e.RetryAfterSec)
	}
	wantHits(t, m, kernel.LimiterTokenAuth)
	if len(o.Audit.Actions("auth.token_ip_locked")) != 1 {
		t.Fatal("the lock was not recorded")
	}
}

// --- revocation and listing ---

func TestRevokeOAuthToken(t *testing.T) {
	o := newOAuthFixture()
	c, p, tr := o.tokens(t)
	other := o.register(t)
	if err := app.RevokeOAuthToken(ctx, o.Deps, tr.Refresh.Reveal(), other.ClientID); err != nil {
		t.Fatal(err)
	}
	if o.OAuth.liveGrants() != 1 {
		t.Fatal("another client revoked the chain")
	}
	if err := app.RevokeOAuthToken(ctx, o.Deps, "oat_unknown", c.ClientID); err != nil {
		t.Fatalf("unknown token: %v", err)
	}
	if err := app.RevokeOAuthToken(ctx, o.Deps, "garbage", c.ClientID); err != nil {
		t.Fatalf("garbage token: %v", err)
	}
	if err := app.RevokeOAuthToken(ctx, o.Deps, tr.Access.Reveal(), c.ClientID); err != nil {
		t.Fatal(err)
	}
	if o.OAuth.liveGrants() != 0 {
		t.Fatal("the chain is live")
	}
	a := o.Audit.Actions("oauth.revoke")
	if len(a) != 1 || a[0].ActorID != nil || a[0].Meta["reason"] != "client" || a[0].Meta["userId"] != p.UserID || a[0].Meta["clientId"] != c.ClientID {
		t.Fatalf("audit %+v", a)
	}
	err := app.RevokeOAuthToken(ctx, o.Deps, "", c.ClientID)
	_ = wantCode(t, err, domain.CodeInvalidRequest)
	// A public client identifies itself: no client_id is refused, whatever the token.
	for _, token := range []string{"oat_unknown", "garbage"} {
		err = app.RevokeOAuthToken(ctx, o.Deps, token, "")
		if e := wantCode(t, err, domain.CodeInvalidRequest); e.Message != "client_id is required" {
			t.Fatalf("message %q", e.Message)
		}
	}
}

// A chain started a maximum session ago can no longer be refreshed and is not listed.
func TestListOAuthGrantsLeavesOutChainsPastTheMaxSession(t *testing.T) {
	o := newOAuthFixture()
	_, p, _ := o.tokens(t)
	o.Clock.Advance(o.Deps.OAuthMaxSession - time.Second)
	if gs, err := app.ListOAuthGrants(ctx, o.Deps, p); err != nil || len(gs) != 1 {
		t.Fatalf("before the limit %+v %v", gs, err)
	}
	o.Clock.Advance(time.Second)
	if gs, err := app.ListOAuthGrants(ctx, o.Deps, p); err != nil || gs == nil || len(gs) != 0 {
		t.Fatalf("at the limit %#v %v", gs, err)
	}
	o.Deps.OAuthMaxSession = 0
	if gs, err := app.ListOAuthGrants(ctx, o.Deps, p); err != nil || len(gs) != 1 {
		t.Fatalf("without a maximum session %+v %v", gs, err)
	}
}

func TestListAndRevokeOAuthGrants(t *testing.T) {
	o := newOAuthFixture()
	_, p, _ := o.tokens(t)
	gs, err := app.ListOAuthGrants(ctx, o.Deps, p)
	if err != nil || len(gs) != 1 || gs[0].ClientName != "Test client" {
		t.Fatalf("grants %+v %v", gs, err)
	}
	bob, _ := signIn(t, o.fixture, "bob", []string{"mcp-users"})
	empty, err := app.ListOAuthGrants(ctx, o.Deps, bob)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("bob's grants %#v %v", empty, err)
	}
	err = app.RevokeOAuthGrant(ctx, o.Deps, bob, gs[0].ID)
	_ = wantCode(t, err, domain.CodeNotFound)
	if err := app.RevokeOAuthGrant(ctx, o.Deps, p, gs[0].ID); err != nil {
		t.Fatal(err)
	}
	a := o.Audit.Actions("oauth.revoke")
	if len(a) != 1 || *a[0].ActorID != p.UserID || *a[0].Target != gs[0].ID || a[0].Meta["reason"] != "user" {
		t.Fatalf("audit %+v", a)
	}
	err = app.RevokeOAuthGrant(ctx, o.Deps, p, gs[0].ID)
	_ = wantCode(t, err, domain.CodeNotFound)
}

// --- cross-cutting ---

// No audit record carries a token, a code or a request id.
func TestTokenValuesNeverReachAudit(t *testing.T) {
	o := newOAuthFixture()
	c := o.register(t)
	p, _ := signIn(t, o.fixture, "alice", []string{"mcp-users"})
	ids := []string{}
	deny := o.start(t, o.authorizeInput(c.ClientID))
	ids = append(ids, deny.Reveal())
	if _, err := app.DecideAuthorization(ctx, o.Deps, p, deny, false); err != nil {
		t.Fatal(err)
	}
	allow := o.start(t, o.authorizeInput(c.ClientID))
	ids = append(ids, allow.Reveal())
	to, err := app.DecideAuthorization(ctx, o.Deps, p, allow, true)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(to)
	tr, err := o.exchange(c.ClientID, u.Query().Get("code"))
	if err != nil {
		t.Fatal(err)
	}
	next, err := o.refresh(c.ClientID, tr.Refresh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.refresh(c.ClientID, tr.Refresh); err == nil { // reuse
		t.Fatal("reuse accepted")
	}
	_, _, tr2 := o.tokens(t)
	if err := app.RevokeOAuthToken(ctx, o.Deps, tr2.Access.Reveal(), o.OAuth.grants[1].ClientID); err != nil {
		t.Fatal(err)
	}
	if len(o.Audit.Entries) < 4 {
		t.Fatalf("too few records to judge: %+v", o.Audit.Entries)
	}
	values := append(ids, u.Query().Get("code"), tr.Access.Reveal(), tr.Refresh.Reveal(), next.Access.Reveal(), next.Refresh.Reveal())
	for _, e := range o.Audit.Entries {
		s := fmt.Sprintf("%v %v %v", e.Action, e.Meta, e.Target)
		for _, marker := range []string{domain.AccessTokenPrefix, domain.RefreshTokenPrefix, domain.AuthCodePrefix} {
			if strings.Contains(s, marker) {
				t.Errorf("record %s carries %s", e.Action, marker)
			}
		}
		for _, v := range values {
			if strings.Contains(s, v) {
				t.Errorf("record %s carries a value", e.Action)
			}
		}
	}
}

// With OAuth off (or not wired) every use case refuses and touches nothing.
func TestOAuthOffRefusesEverything(t *testing.T) {
	o := newOAuthFixture()
	p, _ := signIn(t, o.fixture, "alice", []string{"mcp-users"})
	o.Deps.OAuthEnabled = false
	_, err := app.RegisterClient(ctx, o.Deps, "198.51.100.1", app.RegisterClientInput{RedirectURIs: []string{testRedirect}})
	_ = wantCode(t, err, domain.CodeNotFound)
	_, err = app.StartAuthorization(ctx, o.Deps, o.authorizeInput("client-1"))
	var ae *app.AuthorizeError
	if !errors.As(err, &ae) || ae.RedirectSafe {
		t.Fatalf("authorize: %#v", err)
	}
	_, err = app.ReadAuthorization(ctx, o.Deps, p, kernel.NewSecret("x"))
	_ = wantCode(t, err, domain.CodeNotFound)
	_, err = app.DecideAuthorization(ctx, o.Deps, p, kernel.NewSecret("x"), true)
	_ = wantCode(t, err, domain.CodeNotFound)
	_, err = o.exchange("client-1", "oac_x")
	_ = wantCode(t, err, domain.CodeNotFound)
	_, err = o.refresh("client-1", kernel.NewSecret("ort_x"))
	_ = wantCode(t, err, domain.CodeNotFound)
	err = app.RevokeOAuthToken(ctx, o.Deps, "oat_x", "client-1")
	_ = wantCode(t, err, domain.CodeNotFound)
	_, err = app.ListOAuthGrants(ctx, o.Deps, p)
	_ = wantCode(t, err, domain.CodeNotFound)
	err = app.RevokeOAuthGrant(ctx, o.Deps, p, "grant-1")
	_ = wantCode(t, err, domain.CodeNotFound)
	if len(o.OAuth.calls) != 0 {
		t.Fatalf("the store was called: %v", o.OAuth.calls)
	}
	o.Deps.OAuthEnabled, o.Deps.OAuth = true, nil
	_, err = app.ListOAuthGrants(ctx, o.Deps, p)
	_ = wantCode(t, err, domain.CodeNotFound)
}

// A failing store is the use case's error: never a refusal, never counted by a limiter.
func TestOAuthStoreFailuresPropagate(t *testing.T) {
	o := newOAuthFixture()
	c, p, tr := o.tokens(t)
	id := o.start(t, o.authorizeInput(c.ClientID))
	o.OAuth.fail = errBoom
	checks := map[string]error{}
	_, checks["register"] = app.RegisterClient(ctx, o.Deps, "ip", app.RegisterClientInput{RedirectURIs: []string{testRedirect}})
	_, checks["authorize"] = app.StartAuthorization(ctx, o.Deps, o.authorizeInput(c.ClientID))
	_, checks["read"] = app.ReadAuthorization(ctx, o.Deps, p, id)
	_, checks["decide"] = app.DecideAuthorization(ctx, o.Deps, p, id, true)
	_, checks["exchange"] = o.exchange(c.ClientID, "oac_x")
	_, checks["refresh"] = o.refresh(c.ClientID, tr.Refresh)
	_, checks["access"] = app.AuthenticateOAuthAccess(ctx, o.Deps, tr.Access.Reveal(), "ip")
	checks["revoke token"] = app.RevokeOAuthToken(ctx, o.Deps, tr.Access.Reveal(), c.ClientID)
	_, checks["list"] = app.ListOAuthGrants(ctx, o.Deps, p)
	checks["revoke grant"] = app.RevokeOAuthGrant(ctx, o.Deps, p, "grant-1")
	for name, err := range checks {
		if !errors.Is(err, errBoom) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(o.TokenEP.Hits) != 0 || len(o.TokenLimiter.Hits) != 0 {
		t.Fatalf("a store failure was counted: %v %v", o.TokenEP.Hits, o.TokenLimiter.Hits)
	}
}

// The steps after the store's reads fail on their own: the random source, the person's read, the
// later writes.
func TestOAuthLaterFailuresPropagate(t *testing.T) {
	o := newOAuthFixture()
	c, p, tr := o.tokens(t)
	id := o.start(t, o.authorizeInput(c.ClientID))
	o.Random.Fail = errBoom
	if _, err := app.StartAuthorization(ctx, o.Deps, o.authorizeInput(c.ClientID)); !errors.Is(err, errBoom) {
		t.Errorf("authorize: %v", err)
	}
	if _, err := app.DecideAuthorization(ctx, o.Deps, p, id, true); !errors.Is(err, errBoom) {
		t.Errorf("decide: %v", err)
	}
	if _, err := o.refresh(c.ClientID, tr.Refresh); !errors.Is(err, errBoom) {
		t.Errorf("refresh: %v", err)
	}
	o.Random.Fail = nil
	o.Deps.Users = failingFindByID{fakeUsers{o.Store}, errBoom}
	if _, err := app.DecideAuthorization(ctx, o.Deps, p, id, true); !errors.Is(err, errBoom) {
		t.Errorf("decide, person: %v", err)
	}
	if _, err := o.refresh(c.ClientID, tr.Refresh); !errors.Is(err, errBoom) {
		t.Errorf("refresh, person: %v", err)
	}
	if _, err := app.AuthenticateOAuthAccess(ctx, o.Deps, tr.Access.Reveal(), "ip"); !errors.Is(err, errBoom) {
		t.Errorf("access, person: %v", err)
	}
	// A failed audit insert rolls the decision back: the request stays.
	o.Deps.Users = fakeUsers{o.Store}
	o.Audit.FailAction = "oauth.grant"
	if _, err := app.DecideAuthorization(ctx, o.Deps, p, id, true); !errors.Is(err, errBoom) {
		t.Errorf("decide, audit: %v", err)
	}
	if len(o.OAuth.requests) != 1 || len(o.OAuth.codes) != 0 {
		t.Fatal("a rolled-back decision consumed the request or left a code")
	}
	// A refusal of the person whose revoke fails is that failure.
	o.Audit.FailAction = "oauth.revoke"
	o.person(p.UserID).Disabled = true
	if _, err := o.refresh(c.ClientID, tr.Refresh); !errors.Is(err, errBoom) {
		t.Errorf("refresh, revoke: %v", err)
	}
}
