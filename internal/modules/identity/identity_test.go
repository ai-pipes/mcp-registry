package identity_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// quiet is the logger of the request chain: the tests read responses, not logs.
var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

var (
	now     = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	upgrade = "upgrade"
)

type users map[string]*domain.User

func (u users) FindByID(_ context.Context, id string) (*domain.User, error) {
	if x := u[id]; x != nil {
		c := *x
		return &c, nil
	}
	return nil, nil
}

func (u users) FindByIDs(_ context.Context, ids []string) ([]domain.User, error) {
	out := []domain.User{}
	for _, id := range ids {
		if x := u[id]; x != nil {
			out = append(out, *x)
		}
	}
	return out, nil
}

func (u users) FindBySub(_ context.Context, sub string) (*domain.User, error) {
	for _, x := range u {
		if x.OIDCSub == sub {
			c := *x
			return &c, nil
		}
	}
	return nil, nil
}

func (u users) UpsertFromLogin(context.Context, app.UpsertLogin, app.AuditFor[app.UpsertedUser]) (app.UpsertedUser, error) {
	return app.UpsertedUser{}, nil
}
func (u users) List(context.Context) ([]domain.User, error) { return nil, nil }
func (u users) CountEnabledPeople(context.Context) (int, error) {
	n := 0
	for _, x := range u {
		if domain.TakesASeat(*x) {
			n++
		}
	}
	return n, nil
}

func (u users) SetDisabled(context.Context, string, bool, bool, []kernel.AuditEntry) (bool, error) {
	return false, nil
}

func (u users) SetGroups(context.Context, string, []string, []kernel.AuditEntry) (bool, error) {
	return false, nil
}

func (u users) Rekey(context.Context, string, string, []kernel.AuditEntry) (bool, error) {
	return false, nil
}

func (u users) TouchLastLogin(context.Context, string, time.Time, bool, []kernel.AuditEntry) error {
	return nil
}

func (u users) DisableTx(context.Context, string, string, time.Time, []kernel.AuditEntry) (bool, error) {
	return false, nil
}

func (u users) SuspendAccess(context.Context, string, time.Time, []kernel.AuditEntry) (bool, error) {
	return false, nil
}

func (u users) CreateServiceAccount(context.Context, app.NewServiceAccount, app.AuditFor[domain.User]) (domain.User, bool, error) {
	return domain.User{}, false, nil
}

func (u users) CreateManagedAgent(context.Context, app.NewManagedAgent, app.AuditFor[domain.User]) (domain.User, bool, error) {
	return domain.User{}, false, nil
}

func (u users) SetEcosystemGroups(context.Context, string, []string, []kernel.AuditEntry) (*domain.User, error) {
	return nil, nil
}

type sessions map[string]*app.SessionRecord

func (s sessions) Insert(context.Context, app.SessionRecord, []kernel.AuditEntry) error { return nil }

func (s sessions) FindByHash(_ context.Context, h string) (*app.SessionRecord, error) {
	if x := s[h]; x != nil {
		c := *x
		return &c, nil
	}
	return nil, nil
}
func (s sessions) Touch(context.Context, string, time.Time) error               { return nil }
func (s sessions) Delete(context.Context, string, []kernel.AuditEntry) error    { return nil }
func (s sessions) LogoutAll(context.Context, string, []kernel.AuditEntry) error { return nil }
func (s sessions) DeleteDead(context.Context, domain.SessionCutoffs) (int, error) {
	return 0, nil
}

type tokens []*app.TokenRecord

func (t tokens) Insert(context.Context, app.NewToken, app.AuditFor[app.TokenRecord]) (*app.TokenRecord, error) {
	return &app.TokenRecord{}, nil
}

func (t tokens) FindByHash(_ context.Context, h string) (*app.TokenRecord, error) {
	for _, r := range t {
		if r.Hash == h {
			return r, nil
		}
	}
	return nil, nil
}

func (t tokens) Rotate(context.Context, app.RotateTokens, app.AuditFor[app.RotatedTokens]) (app.RotatedTokens, error) {
	return app.RotatedTokens{}, nil
}

func (t tokens) FindByID(context.Context, string) (*app.TokenRecord, error) { return nil, nil }

func (t tokens) ListByUser(context.Context, string) ([]app.TokenRecord, error)        { return nil, nil }
func (t tokens) Revoke(context.Context, string, time.Time, []kernel.AuditEntry) error { return nil }
func (t tokens) RevokeAllByUser(context.Context, string, time.Time) error             { return nil }
func (t tokens) Touch(context.Context, string, time.Time) error                       { return nil }

type hasher struct{}

func (hasher) Hex(s string) string       { return "h:" + s }
func (hasher) Base64URL(s string) string { return s }
func (hasher) Equal(a, b string) bool    { return a == b }

type limiter struct {
	hits  []string
	allow bool
	after int
}

func (l *limiter) Hit(_ context.Context, k string) (bool, int, bool, error) {
	l.hits = append(l.hits, k)
	return l.allow, l.after, false, nil
}

type clock struct{}

func (clock) Now() time.Time { return now }

type setup struct {
	deps    app.Deps
	limiter *limiter
}

func newSetup() *setup {
	lim := &limiter{allow: true}
	u := users{"u1": {ID: "u1", Name: "Ann", Role: domain.RoleAdmin, Groups: []string{"g"}}, "u2": {ID: "u2", Name: "Bob", Role: domain.RoleMember, Disabled: false}}
	return &setup{limiter: lim, deps: app.Deps{ //nolint:gosec // G101: TokensURL is a page address of a fake, not a credential
		Users: u,
		Sessions: sessions{
			"h:sess1": {IDHash: "h:sess1", UserID: "u1", CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)},
			"h:sess2": {IDHash: "h:sess2", UserID: "u2", CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)},
		},
		Tokens: tokens{
			{ID: "t1", UserID: "u1", Hash: "h:sk_good", CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
			{ID: "t2", UserID: "u1", Hash: "h:sk_expired", CreatedAt: now, ExpiresAt: now},
			{ID: "t3", UserID: "u1", Hash: "h:sk_upgraded", CreatedAt: now, ExpiresAt: now, RevokedAt: &now, RevokedReason: &upgrade},
			{ID: "t4", UserID: "u1", Hash: "h:sk_revoked", CreatedAt: now, ExpiresAt: now.Add(time.Hour), RevokedAt: &now},
		},
		TokensURL:    `https://mcp.example/"tokens\`,
		Hasher:       hasher{},
		TokenLimiter: lim,
		Clock:        clock{},
	}}
}

func serve(h http.Handler, r *http.Request) *http.Response {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Result()
}

func request(opts ...func(*http.Request)) *http.Request {
	r := httptest.NewRequest("GET", "/x", nil)
	for _, o := range opts {
		o(r)
	}
	return r
}

func auth(v string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("Authorization", v) }
}

func sess(v string) func(*http.Request) {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: identity.SessionCookieName(false), Value: v}) } //nolint:gosec // G124: a request cookie, the attributes are the browser's
}

func echo(w http.ResponseWriter, r *http.Request) {
	p, ok := identity.PrincipalOf(r)
	if !ok {
		http.Error(w, "no principal", 500)
		return
	}
	_, _ = w.Write([]byte(p.UserID + "/" + string(p.Via) + "/" + p.TokenID))
}

func body(r *http.Response) string {
	var sb strings.Builder
	buf := make([]byte, 512)
	for {
		n, err := r.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			return sb.String()
		}
	}
}

func TestSessionPrincipal(t *testing.T) {
	s := newSetup()
	cases := []struct {
		name string
		req  *http.Request
		want string
	}{
		{"valid cookie", request(sess("sess1")), "u1"},
		{"no cookie", request(), ""},
		{"unknown session", request(sess("nope")), ""},
		{"overlong cookie", request(sess(strings.Repeat("a", 65))), ""},
		{"Authorization present even with a valid cookie", request(sess("sess1"), auth("Bearer sk_good")), ""},
	}
	for _, c := range cases {
		p, ok, err := identity.New(s.deps, identity.Options{}).SessionPrincipal(c.req)
		if err != nil || ok != (c.want != "") || p.UserID != c.want {
			t.Errorf("%s: %+v %v %v", c.name, p, ok, err)
		}
	}
	if p, _, _ := identity.New(s.deps, identity.Options{}).SessionPrincipal(request(sess("sess1"))); p.Via != domain.ViaSession {
		t.Errorf("via = %q", p.Via)
	}
}

func TestRequireSessionAndAdmin(t *testing.T) {
	s := newSetup()
	h := httpx.Chain(http.HandlerFunc(echo), identity.New(s.deps, identity.Options{}).RequireSession(), identity.RequireAdmin())
	if r := serve(h, request(sess("sess1"))); r.StatusCode != 200 || body(r) != "u1/session/" {
		t.Errorf("admin: %d", r.StatusCode)
	}
	if r := serve(h, request(sess("sess2"))); r.StatusCode != 403 || body(r) != `{"error":{"code":"forbidden","message":"admin only"}}` {
		t.Errorf("member: %d", r.StatusCode)
	}
	if r := serve(h, request()); r.StatusCode != 401 || body(r) != `{"error":{"code":"unauthenticated","message":"sign in required"}}` {
		t.Errorf("anonymous: %d", r.StatusCode)
	}
	if r := serve(h, request(sess("sess1"), auth("Bearer sk_good"))); r.StatusCode != 401 || body(r) != `{"error":{"code":"unauthenticated","message":"tokens do not work on the web API"}}` {
		t.Errorf("Authorization: %d", r.StatusCode)
	}
	if r := serve(h, request(sess("sess1"), auth(""))); r.StatusCode != 401 {
		t.Errorf("empty Authorization: %d", r.StatusCode)
	}
	if _, ok := identity.PrincipalOf(request()); ok {
		t.Error("principal on a bare request")
	}
}

// The guards set the audit context's Via by the way the request authenticated, keeping the address
// and the request id ClientIP put there.
func TestGuardsSetTheAuditVia(t *testing.T) {
	s := newSetup()
	svc := identity.New(s.deps, identity.Options{})
	var got kernel.AuditContext
	seen := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = kernel.AuditContextOf(r.Context()) })
	for _, c := range []struct {
		name  string
		guard httpx.Middleware
		req   *http.Request
		want  string
	}{
		{"session", svc.RequireSession(), request(sess("sess1")), kernel.AuditViaSession},
		{"token", svc.RequireBearerToken(), request(auth("Bearer sk_good")), kernel.AuditViaToken},
		{"session-or-token, session", svc.RequireSessionOrToken(), request(sess("sess1")), kernel.AuditViaSession},
		{"session-or-token, token", svc.RequireSessionOrToken(), request(auth("Bearer sk_good")), kernel.AuditViaToken},
		{"call token", callTokenService().RequireBearerToken(), request(auth("Bearer " + jwtBearer)), kernel.AuditViaToken},
	} {
		got = kernel.AuditContext{}
		h := httpx.Chain(seen, httpx.RequestID(quiet), httpx.ClientIP(false, 1), c.guard)
		c.req.RemoteAddr = "192.0.2.9:1"
		if r := serve(h, c.req); r.StatusCode != 200 {
			t.Fatalf("%s: %d", c.name, r.StatusCode)
		}
		if got.Via != c.want || got.IP != "192.0.2.9" || got.RequestID == "" {
			t.Errorf("%s: %+v, want via %q with the address and the request id", c.name, got, c.want)
		}
	}
}

// The access record of a request a guard let through names the person and the token (none for a
// session), never the credential; a refused request names nobody.
func TestAccessLogNamesThePersonAndToken(t *testing.T) {
	s := newSetup()
	svc := identity.New(s.deps, identity.Options{})
	ok := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	for _, c := range []struct {
		name          string
		guard         httpx.Middleware
		req           *http.Request
		user, token   string
		forbiddenText string
	}{
		{"token", svc.RequireBearerToken(), request(auth("Bearer sk_good")), "u1", "t1", "sk_good"},
		{"session", svc.RequireSession(), request(sess("sess1")), "u1", "", "sess1"},
		{"refused token", svc.RequireBearerToken(), request(auth("Bearer nope")), "", "", "nope"},
		{"session-or-token, token", svc.RequireSessionOrToken(), request(auth("Bearer sk_good")), "u1", "t1", "sk_good"},
		{"session-or-token, refused", svc.RequireSessionOrToken(), request(auth("Bearer sk_nope")), "", "", "sk_nope"},
		{"call token", callTokenService().RequireBearerToken(), request(auth("Bearer " + jwtBearer)), agentUserID, agentJKT, jwtBearer},
	} {
		var buf strings.Builder
		h := httpx.Chain(ok, httpx.RequestID(slog.New(slog.NewJSONHandler(&buf, nil))), httpx.ClientIP(false, 1), c.guard)
		serve(h, c.req)
		line := buf.String()
		if !strings.Contains(line, `"userId":"`+c.user+`"`) || !strings.Contains(line, `"tokenId":"`+c.token+`"`) {
			t.Errorf("%s: record %s", c.name, line)
		}
		if strings.Contains(line, c.forbiddenText) {
			t.Errorf("%s: the record holds the credential: %s", c.name, line)
		}
	}
}

func TestRequireBearerToken(t *testing.T) {
	s := newSetup()
	h := httpx.Chain(http.HandlerFunc(echo), httpx.RequestID(quiet), httpx.ClientIP(false, 1), identity.New(s.deps, identity.Options{}).RequireBearerToken())
	ok := func(v string) {
		t.Helper()
		if r := serve(h, request(auth(v))); r.StatusCode != 200 || body(r) != "u1/token/t1" {
			t.Errorf("%q: %d", v, r.StatusCode)
		}
	}
	ok("Bearer sk_good")
	ok("bearer sk_good")
	ok("BEARER \t sk_good")

	missingHeaderBody := `{"error":{"code":"unauthenticated","message":"bearer token required"}}`
	for _, v := range []string{"", "Basic abc", "Bearer", "Bearer ", "Bearer sk_good extra", "Token sk_good", "Bearersk_good"} {
		var opts []func(*http.Request)
		if v != "" {
			opts = append(opts, auth(v))
		}
		r := serve(h, request(opts...))
		if r.StatusCode != 401 || body(r) != missingHeaderBody || r.Header.Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("%q: %d %s", v, r.StatusCode, r.Header.Get("WWW-Authenticate"))
		}
	}
	if len(s.limiter.hits) != 0 {
		t.Errorf("requests without a token were counted: %v", s.limiter.hits)
	}
	// The cookie is ignored.
	if r := serve(h, request(sess("sess1"))); r.StatusCode != 401 {
		t.Errorf("cookie accepted: %d", r.StatusCode)
	}

	// An invalid token: 401 invalid_token with the header, counted for the client address.
	r := serve(h, request(auth("Bearer nope")))
	if r.StatusCode != 401 || body(r) != `{"error":{"code":"invalid_token","message":"invalid token"}}` || r.Header.Get("WWW-Authenticate") != "Bearer" {
		t.Errorf("invalid: %d", r.StatusCode)
	}
	if len(s.limiter.hits) != 1 || s.limiter.hits[0] != "192.0.2.1" {
		t.Errorf("limiter keys = %v", s.limiter.hits)
	}

	// A refused address: 429, no WWW-Authenticate, one positive-integer Retry-After.
	s.limiter.allow, s.limiter.after = false, 37
	r = serve(h, request(auth("Bearer sk_unknown")))
	ra := r.Header.Values("Retry-After")
	if n, err := strconv.Atoi(strings.Join(ra, ",")); r.StatusCode != 429 || len(ra) != 1 || err != nil || n != 37 ||
		r.Header.Get("WWW-Authenticate") != "" || body(r) != `{"error":{"code":"rate_limited","message":"too many failed attempts"}}` {
		t.Errorf("limited: %d %v", r.StatusCode, ra)
	}
	// A valid token still passes while locked out.
	ok("Bearer sk_good")
}

// A SCIM token (the enterprise edition's scim_ bearer for /scim/v2) never opens /mcp or /api: the
// bearer guard refuses it and counts it like any unknown token, and the session guard ignores a
// bearer altogether.
func TestASCIMTokenOpensNeitherMCPNorTheAPI(t *testing.T) {
	s := newSetup()
	svc := identity.New(s.deps, identity.Options{})
	reached := false
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })
	scim := auth("Bearer scim_" + strings.Repeat("a", 43))

	r := serve(httpx.Chain(next, httpx.RequestID(quiet), httpx.ClientIP(false, 1), svc.RequireBearerToken()), request(scim))
	if r.StatusCode != 401 || body(r) != `{"error":{"code":"invalid_token","message":"invalid token"}}` || reached {
		t.Errorf("/mcp: %d, reached %v", r.StatusCode, reached)
	}
	if len(s.limiter.hits) != 1 {
		t.Errorf("token_auth hits = %v, want the one refusal", s.limiter.hits)
	}
	r = serve(httpx.Chain(next, httpx.RequestID(quiet), httpx.ClientIP(false, 1), svc.RequireSession()), request(scim))
	if r.StatusCode != 401 || reached {
		t.Errorf("/api: %d, reached %v", r.StatusCode, reached)
	}
}

func TestBearerGuardDescribesTheRefusal(t *testing.T) {
	s := newSetup()
	h := httpx.Chain(http.HandlerFunc(echo), httpx.RequestID(quiet), httpx.ClientIP(false, 1), identity.New(s.deps, identity.Options{}).RequireBearerToken())

	r := serve(h, request(auth("Bearer sk_expired")))
	if r.StatusCode != 401 || body(r) != `{"error":{"code":"invalid_token","message":"token expired"}}` ||
		r.Header.Get("WWW-Authenticate") != `Bearer error="invalid_token", error_description="token expired"` {
		t.Errorf("expired: %d %q", r.StatusCode, r.Header.Get("WWW-Authenticate"))
	}
	// The description is a quoted-string: a quote and a backslash are escaped with a backslash.
	r = serve(h, request(auth("Bearer sk_upgraded")))
	const text = `token revoked by the upgrade to 2.2: create a new one at https://mcp.example/"tokens\`
	if got := r.Header.Get("WWW-Authenticate"); r.StatusCode != 401 ||
		got != `Bearer error="invalid_token", error_description="token revoked by the upgrade to 2.2: create a new one at https://mcp.example/\"tokens\\"` {
		t.Errorf("upgraded: %d %q", r.StatusCode, got)
	}
	if !strings.Contains(body(r), `"message":"token revoked by the upgrade to 2.2: create a new one at https://mcp.example/\"tokens\\"`) {
		t.Errorf("upgraded body does not carry %q", text)
	}
	// An unknown token keeps the plain challenge.
	r = serve(h, request(auth("Bearer sk_unknown")))
	if r.StatusCode != 401 || r.Header.Get("WWW-Authenticate") != "Bearer" ||
		body(r) != `{"error":{"code":"invalid_token","message":"invalid token"}}` {
		t.Errorf("unknown: %d %q", r.StatusCode, r.Header.Get("WWW-Authenticate"))
	}
}

// RequireSessionOrToken guards the artifact API: an Authorization header is authenticated as by
// RequireBearerToken (sk_ only; the cookie is then ignored), without one the session cookie is.
func TestRequireSessionOrToken(t *testing.T) {
	s := newSetup()
	h := httpx.Chain(http.HandlerFunc(echo), httpx.RequestID(quiet), httpx.ClientIP(false, 1), identity.New(s.deps, identity.Options{}).RequireSessionOrToken())
	check := func(name string, r *http.Response, code int, wantBody, wantChallenge string) {
		t.Helper()
		if got := body(r); r.StatusCode != code || got != wantBody || r.Header.Get("WWW-Authenticate") != wantChallenge {
			t.Errorf("%s: %d %s %q", name, r.StatusCode, got, r.Header.Get("WWW-Authenticate"))
		}
	}
	check("valid sk_", serve(h, request(auth("Bearer sk_good"))), 200, "u1/token/t1", "")
	check("lower-case scheme", serve(h, request(auth("bearer sk_good"))), 200, "u1/token/t1", "")
	check("cookie of another person next to a token: the token wins", serve(h, request(sess("sess2"), auth("Bearer sk_good"))), 200, "u1/token/t1", "")
	check("valid cookie, no header", serve(h, request(sess("sess2"))), 200, "u2/session/", "")
	if len(s.limiter.hits) != 0 {
		t.Errorf("accepted requests were counted: %v", s.limiter.hits)
	}

	const invalid = `{"error":{"code":"invalid_token","message":"invalid token"}}`
	check("unknown sk_", serve(h, request(auth("Bearer sk_nope"))), 401, invalid, "Bearer")
	check("revoked sk_", serve(h, request(auth("Bearer sk_revoked"))), 401, invalid, "Bearer")
	check("expired sk_", serve(h, request(auth("Bearer sk_expired"))), 401,
		`{"error":{"code":"invalid_token","message":"token expired"}}`, `Bearer error="invalid_token", error_description="token expired"`)
	check("bad token next to a valid cookie: no fallback to the session", serve(h, request(sess("sess1"), auth("Bearer sk_nope"))), 401, invalid, "Bearer")
	if len(s.limiter.hits) != 4 {
		t.Errorf("limiter hits = %v, want the four refusals", s.limiter.hits)
	}

	const oat = "OAuth access tokens work only at /mcp"
	check("oat_", serve(h, request(auth("Bearer oat_x"))), 401,
		`{"error":{"code":"invalid_token","message":"`+oat+`"}}`, `Bearer error="invalid_token", error_description="`+oat+`"`)
	check("oat_ next to a valid cookie", serve(h, request(sess("sess1"), auth("Bearer oat_x"))), 401,
		`{"error":{"code":"invalid_token","message":"`+oat+`"}}`, `Bearer error="invalid_token", error_description="`+oat+`"`)
	for _, v := range []string{"Basic abc", "Bearer", "Bearer sk_good extra"} {
		check(v, serve(h, request(sess("sess1"), auth(v))), 401, `{"error":{"code":"unauthenticated","message":"bearer token required"}}`, "Bearer")
	}
	if len(s.limiter.hits) != 4 {
		t.Errorf("oat_ or malformed headers were counted: %v", s.limiter.hits)
	}
	check("neither", serve(h, request()), 401, `{"error":{"code":"unauthenticated","message":"sign in required"}}`, "")
	check("unknown session", serve(h, request(sess("nope"))), 401, `{"error":{"code":"unauthenticated","message":"sign in required"}}`, "")

	// The same limiter as /mcp: a refused address is 429 with Retry-After, a valid token still passes.
	s.limiter.allow, s.limiter.after = false, 5
	r := serve(h, request(auth("Bearer sk_unknown")))
	if r.StatusCode != 429 || r.Header.Get("Retry-After") != "5" || r.Header.Get("WWW-Authenticate") != "" {
		t.Errorf("limited: %d %v", r.StatusCode, r.Header)
	}
	check("valid sk_ while locked out", serve(h, request(auth("Bearer sk_good"))), 200, "u1/token/t1", "")
}

func TestIsUserEnabled(t *testing.T) {
	s := newSetup()
	s.deps.Users.(users)["u3"] = &domain.User{ID: "u3", Name: "Cy", Role: domain.RoleMember, Disabled: true}
	for id, want := range map[string]bool{"u1": true, "u2": true, "u3": false, "gone": false} {
		if got, err := identity.New(s.deps, identity.Options{}).IsUserEnabled(context.Background(), id); err != nil || got != want {
			t.Errorf("%s: %v %v", id, got, err)
		}
	}
}

func TestCountEnabledPeople(t *testing.T) {
	s := newSetup()
	signedIn := time.Unix(100, 0)
	for _, id := range []string{"u1", "u2"} {
		s.deps.Users.(users)[id].LastLoginAt = &signedIn
	}
	s.deps.Users.(users)["u5"] = &domain.User{ID: "u5", Name: "Di", Role: domain.RoleMember} // never signed in
	s.deps.Users.(users)["u3"] = &domain.User{ID: "u3", Name: "Cy", Role: domain.RoleMember, Disabled: true}
	s.deps.Users.(users)["u4"] = &domain.User{ID: "u4", Name: "Bot", Role: domain.RoleMember, Kind: domain.KindService}
	if n, err := identity.New(s.deps, identity.Options{}).CountEnabledPeople(context.Background()); err != nil || n != 2 {
		t.Fatalf("%d %v, want 2", n, err)
	}
}

func TestIsUserActiveAdmin(t *testing.T) {
	s := newSetup()
	for id, want := range map[string]bool{"u1": true, "u2": false, "gone": false} {
		if got, err := identity.New(s.deps, identity.Options{}).IsUserActiveAdmin(context.Background(), id); err != nil || got != want {
			t.Errorf("%s: %v %v", id, got, err)
		}
	}
}

// knownGroups is the part of app.GroupRepository KnownGroups reads.
type knownGroups struct{ app.GroupRepository }

func (knownGroups) KnownGroups(_ context.Context, limit int) ([]string, error) {
	return []string{"eng", "local:ops"}[:min(limit, 2)], nil
}

func TestKnownGroups(t *testing.T) {
	s := newSetup()
	s.deps.Groups = knownGroups{}
	svc := identity.New(s.deps, identity.Options{})
	got, err := svc.KnownGroups(context.Background(), identity.Principal{UserID: "u1", Role: identity.RoleAdmin})
	if err != nil || len(got) != 2 || got[1] != "local:ops" {
		t.Fatalf("known = %v, %v", got, err)
	}
	if _, err := svc.KnownGroups(context.Background(), identity.Principal{UserID: "u2", Role: identity.RoleMember}); err == nil {
		t.Fatal("a member read the known groups")
	}
}

func TestServiceAccountPrincipal(t *testing.T) {
	s := newSetup()
	s.deps.Users = users{
		"svc": {ID: "svc", Name: "CI", Role: domain.RoleMember, Kind: domain.KindService, Groups: []string{"ops"}},
		"off": {ID: "off", Name: "Off", Role: domain.RoleMember, Kind: domain.KindService, Disabled: true},
		"u1":  {ID: "u1", Name: "Ann", Role: domain.RoleAdmin, Groups: []string{"g"}},
	}
	p, err := identity.New(s.deps, identity.Options{}).ServiceAccountPrincipal(context.Background(), "svc")
	if err != nil || p.UserID != "svc" || len(p.Groups) != 1 || p.Groups[0] != "ops" {
		t.Fatalf("%+v %v", p, err)
	}
	for _, id := range []string{"off", "u1", "gone"} {
		_, err := identity.New(s.deps, identity.Options{}).ServiceAccountPrincipal(context.Background(), id)
		if de, ok := kernel.AsDomainError(err); !ok || de.Code != "not_found" || err.Error() != "service account not found" {
			t.Errorf("%s: %v", id, err)
		}
	}
}

func TestDirectoryPeopleOf(t *testing.T) {
	s := newSetup()
	s.deps.Users = users{
		"svc": {ID: "svc", Name: "CI", Kind: domain.KindService},
		"u1":  {ID: "u1", OIDCSub: "oid-1", Name: "Ann", DirectoryManaged: true},
	}
	got, err := identity.New(s.deps, identity.Options{}).DirectoryPeopleOf(context.Background(), []string{"u1", "svc", "gone"})
	if err != nil || len(got) != 1 || got["u1"].Sub != "oid-1" || !got["u1"].DirectoryManaged {
		t.Fatalf("%+v %v", got, err)
	}
}

var _ kernel.Clock = clock{}

type failingSessions struct {
	sessions
	finds int
}

func (f *failingSessions) FindByHash(context.Context, string) (*app.SessionRecord, error) {
	f.finds++
	return nil, errors.New("store down")
}

type failingTokens struct{ tokens }

func (failingTokens) FindByHash(context.Context, string) (*app.TokenRecord, error) {
	return nil, errors.New("store down")
}

const internalBody = `{"error":{"code":"internal","message":"Internal error"}}`

func TestStoreFailuresAreNotAuthenticationFailures(t *testing.T) {
	s := newSetup()
	s.deps.Sessions = &failingSessions{}
	h := httpx.Chain(http.HandlerFunc(echo), httpx.RequestID(quiet), identity.New(s.deps, identity.Options{}).RequireSession())
	r := serve(h, request(sess("sess1")))
	if r.StatusCode != 500 || body(r) != internalBody || r.Header.Get("WWW-Authenticate") != "" {
		t.Errorf("RequireSession: %d", r.StatusCode)
	}
	if _, ok, err := identity.New(s.deps, identity.Options{}).SessionPrincipal(request(sess("sess1"))); ok || err == nil {
		t.Errorf("SessionPrincipal: ok=%v err=%v", ok, err)
	}

	s = newSetup()
	s.deps.Tokens = failingTokens{}
	h = httpx.Chain(http.HandlerFunc(echo), httpx.RequestID(quiet), httpx.ClientIP(false, 1), identity.New(s.deps, identity.Options{}).RequireBearerToken())
	r = serve(h, request(auth("Bearer sk_good")))
	if r.StatusCode != 500 || body(r) != internalBody || r.Header.Get("WWW-Authenticate") != "" {
		t.Errorf("RequireBearerToken: %d %q", r.StatusCode, r.Header.Get("WWW-Authenticate"))
	}
	if len(s.limiter.hits) != 0 {
		t.Error("a store failure was counted against the client")
	}
}

func TestSessionIDLengthLimit(t *testing.T) {
	s := newSetup()
	fs := &failingSessions{sessions: s.deps.Sessions.(sessions)}
	s.deps.Sessions = countingStore{s.deps.Sessions, &fs.finds}
	long, ok64 := strings.Repeat("a", 65), strings.Repeat("b", 64)
	for _, id := range []string{long, ok64} {
		s.deps.Sessions.(countingStore).SessionRepository.(sessions)["h:"+id] = &app.SessionRecord{
			IDHash: "h:" + id, UserID: "u1", CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour),
		}
	}
	if _, ok, _ := identity.New(s.deps, identity.Options{}).SessionPrincipal(request(sess(long))); ok || fs.finds != 0 {
		t.Errorf("65 characters: ok=%v, store asked %d times", ok, fs.finds)
	}
	if _, ok := identity.New(s.deps, identity.Options{}).SessionIDOf(request(sess(long))); ok {
		t.Error("SessionIDOf accepted 65 characters")
	}
	if p, ok, _ := identity.New(s.deps, identity.Options{}).SessionPrincipal(request(sess(ok64))); !ok || p.UserID != "u1" {
		t.Error("64 characters refused")
	}
}

// With COOKIE_SECURE on the session is read only from __Host-mcp_session: the old name is not
// accepted, so a cookie set by a sibling host or over plain http cannot stand in for it.
func TestSessionIDOfReadsOnlyTheConfiguredName(t *testing.T) {
	s := newSetup()
	hostSess := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: identity.SessionCookieName(true), Value: v}) } //nolint:gosec // G124: a request cookie, the attributes are the browser's
	}
	secure := identity.New(s.deps, identity.Options{CookieSecure: true})
	plain := identity.New(s.deps, identity.Options{})
	for _, c := range []struct {
		name string
		svc  *identity.Service
		req  *http.Request
		want bool
	}{
		{"secure, prefixed", secure, request(hostSess("sess1")), true},
		{"secure, old name", secure, request(sess("sess1")), false},
		{"plain, old name", plain, request(sess("sess1")), true},
		{"plain, prefixed", plain, request(hostSess("sess1")), false},
	} {
		if id, ok := c.svc.SessionIDOf(c.req); ok != c.want || (ok && id != "sess1") {
			t.Errorf("%s: %q %v", c.name, id, ok)
		}
		if _, ok, err := c.svc.SessionPrincipal(c.req); err != nil || ok != c.want {
			t.Errorf("%s: principal %v %v", c.name, ok, err)
		}
	}
	if !secure.CookieSecure() || plain.CookieSecure() {
		t.Error("CookieSecure does not report the option")
	}
}

// countingStore counts FindByHash calls of the wrapped store.
type countingStore struct {
	app.SessionRepository
	finds *int
}

func (c countingStore) FindByHash(ctx context.Context, h string) (*app.SessionRecord, error) {
	*c.finds++
	return c.SessionRepository.FindByHash(ctx, h)
}

// The root's role and via constants are the domain's values, under the same types.
var (
	_ domain.Role = identity.RoleAdmin
	_ domain.Via  = identity.ViaToken
)

func TestRootConstantsEqualTheDomainValues(t *testing.T) {
	if identity.RoleAdmin != domain.RoleAdmin || identity.RoleMember != domain.RoleMember ||
		identity.ViaSession != domain.ViaSession || identity.ViaToken != domain.ViaToken {
		t.Fatal("a root constant differs from the domain's")
	}
	var p identity.Principal
	p.Role, p.Via = identity.RoleMember, identity.ViaSession
	var r, v any = p.Role, p.Via
	if _, ok := r.(identity.Role); !ok || r != identity.RoleMember || v != identity.ViaSession {
		t.Fatalf("%v %v", r, v)
	}
}

// --- agents registry call tokens on /mcp ---

const (
	jwtBearer   = "eyJhbGci.eyJzdWIi.c2lnbmF0" //nolint:gosec // G101: a made-up value in the shape of a JWT, read by a fake verifier
	agentID     = "0b0f6c1e-9a4d-4c55-8f0e-1d2c3b4a5e6f"
	agentUserID = "u-agent"
	agentJKT    = "jkt-of-the-agent-key-0123456789abcdefghijkl"
)

// callVerifier answers every token with err, or with the agent's claims, and remembers what it saw.
type callVerifier struct {
	err  error
	seen []string
}

func (v *callVerifier) Verify(_ context.Context, raw string) (domain.CallTokenClaims, error) {
	v.seen = append(v.seen, raw)
	if v.err != nil {
		return domain.CallTokenClaims{}, v.err
	}
	return domain.CallTokenClaims{
		Subject: agentID, ClientID: agentID, JTI: "j1", KeyThumbprint: agentJKT,
		IssuedAt: now, ExpiresAt: now.Add(time.Minute),
	}, nil
}

// linkTrust answers every read with snap and err.
type linkTrust struct {
	snap app.EcosystemSnapshot
	err  error
}

func (l *linkTrust) Current(context.Context) (app.EcosystemSnapshot, error) { return l.snap, l.err }

func (*linkTrust) Invalidate() {}

func (*linkTrust) CredentialsOf(app.EcosystemLink) (app.ResourceCredentials, bool) {
	return app.ResourceCredentials{}, false
}

// noAgents: the feed has said nothing.
type noAgents struct{ app.EcosystemAgents }

func (noAgents) Get(context.Context, string) (*domain.EcosystemAgent, error) { return nil, nil }

// withCallTokens turns call tokens on with v and stores the agent's service account.
func withCallTokens(s *setup, v *callVerifier) {
	s.deps.Trust = &linkTrust{snap: app.EcosystemSnapshot{
		Configured: true, Verifier: v, Link: domain.LinkView{State: domain.LinkLinked},
	}}
	s.deps.EcosystemAgents = noAgents{}
	s.deps.Users.(users)[agentUserID] = &domain.User{
		ID: agentUserID, OIDCSub: domain.CallTokenSubPrefix + agentID, Name: "agent", Role: domain.RoleMember, Kind: domain.KindService,
		EcosystemManaged: true,
	}
}

func callTokenService() *identity.Service {
	s := newSetup()
	withCallTokens(s, &callVerifier{})
	return identity.New(s.deps, identity.Options{})
}

func TestRequireBearerTokenAcceptsACallToken(t *testing.T) {
	s := newSetup()
	v := &callVerifier{}
	withCallTokens(s, v)
	var principal identity.Principal
	seen := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { principal, _ = identity.PrincipalOf(r) })
	h := httpx.Chain(seen, httpx.RequestID(quiet), httpx.ClientIP(false, 1), identity.New(s.deps, identity.Options{}).RequireBearerToken())
	if r := serve(h, request(auth("Bearer "+jwtBearer))); r.StatusCode != 200 {
		t.Fatalf("status %d %s", r.StatusCode, body(r))
	}
	if principal.UserID != agentUserID || principal.Via != identity.ViaCallToken || principal.TokenID != agentJKT {
		t.Errorf("principal = %+v", principal)
	}
	if len(v.seen) != 1 || v.seen[0] != jwtBearer {
		t.Errorf("verifier saw %d values", len(v.seen))
	}
	// Other credentials never reach the verifier: a prefixed value with two dots is not a JWT.
	for _, x := range []string{"sk_good", "sk_a.b.c", "oat_a.b.c", "a.b", "a.b.c.d", "opaque"} {
		serve(h, request(auth("Bearer "+x)))
	}
	if len(v.seen) != 1 {
		t.Errorf("verifier called for other values: %d times", len(v.seen))
	}
}

func TestCallTokenOffKeepsTodaysAnswer(t *testing.T) {
	for _, oauth := range []bool{false, true} {
		s := newSetup()
		if oauth {
			withOAuth(s, "https://mcp.example.com")
		}
		for name, guard := range map[string]func(*identity.Service) httpx.Middleware{
			"bearer":           (*identity.Service).RequireBearerToken,
			"session-or-token": (*identity.Service).RequireSessionOrToken,
		} {
			h := httpx.Chain(http.HandlerFunc(echo), httpx.RequestID(quiet), httpx.ClientIP(false, 1), guard(identity.New(s.deps, identity.Options{})))
			got, want := serve(h, request(auth("Bearer "+jwtBearer))), serve(h, request(auth("Bearer not-a-token")))
			g, w := body(got), body(want)
			if got.StatusCode != want.StatusCode || g != w ||
				strings.Join(got.Header.Values("WWW-Authenticate"), "\n") != strings.Join(want.Header.Values("WWW-Authenticate"), "\n") {
				t.Errorf("%s oauth=%v: %d %s %q, want %d %s %q", name, oauth, got.StatusCode, g, got.Header.Get("WWW-Authenticate"),
					want.StatusCode, w, want.Header.Get("WWW-Authenticate"))
			}
		}
	}
}

func TestRequireSessionOrTokenRefusesCallTokens(t *testing.T) {
	s := newSetup()
	v := &callVerifier{}
	withCallTokens(s, v)
	h := httpx.Chain(http.HandlerFunc(echo), httpx.RequestID(quiet), httpx.ClientIP(false, 1), identity.New(s.deps, identity.Options{}).RequireSessionOrToken())
	const text = "call tokens work only at /mcp"
	for name, r := range map[string]*http.Request{
		"token":                    request(auth("Bearer " + jwtBearer)),
		"token and a valid cookie": request(sess("sess1"), auth("Bearer "+jwtBearer)),
	} {
		res := serve(h, r)
		if got := body(res); res.StatusCode != 401 || got != `{"error":{"code":"invalid_token","message":"`+text+`"}}` ||
			res.Header.Get("WWW-Authenticate") != `Bearer error="invalid_token", error_description="`+text+`"` {
			t.Errorf("%s: %d %s %q", name, res.StatusCode, got, res.Header.Get("WWW-Authenticate"))
		}
	}
	if len(v.seen) != 0 || len(s.limiter.hits) != 0 {
		t.Errorf("verifier called %d times, limiter hits %v", len(v.seen), s.limiter.hits)
	}
}

func TestCallTokenIssuerOutageIs503AndNotCounted(t *testing.T) {
	s := newSetup()
	withCallTokens(s, &callVerifier{err: app.ErrCallTokenUnavailable})
	h := bearerHandler(s)
	r := serve(h, request(auth("Bearer "+jwtBearer)))
	if got := body(r); r.StatusCode != 503 ||
		got != `{"error":{"code":"call_token_issuer_unavailable","message":"the agents registry cannot be reached"}}` ||
		len(r.Header.Values("WWW-Authenticate")) != 0 {
		t.Errorf("outage: %d %s %q", r.StatusCode, got, r.Header.Values("WWW-Authenticate"))
	}
	if len(s.limiter.hits) != 0 {
		t.Errorf("an outage was counted: %v", s.limiter.hits)
	}
	if r := serve(h, request(auth("Bearer sk_good"))); r.StatusCode != 200 {
		t.Errorf("sk_ during the outage: %d", r.StatusCode)
	}
}

// A trust that was never configured answers as a gateway without call tokens, also while it cannot
// be read; a configured one that cannot be read answers 503 to a JWT-shaped value and leaves the
// others alone.
func TestCallTokenTrustStates(t *testing.T) {
	s := newSetup()
	withCallTokens(s, &callVerifier{})
	trust := s.deps.Trust.(*linkTrust) //nolint:forcetypeassert // set by withCallTokens
	plain := serve(bearerHandler(newSetup()), request(auth("Bearer "+jwtBearer)))
	trust.snap = app.EcosystemSnapshot{}
	off := serve(bearerHandler(s), request(auth("Bearer "+jwtBearer)))
	if a, b := body(off), body(plain); off.StatusCode != plain.StatusCode || a != b {
		t.Errorf("never configured: %d %s, want %d %s", off.StatusCode, a, plain.StatusCode, b)
	}
	trust.err = errors.New("database down")
	out := serve(bearerHandler(s), request(auth("Bearer "+jwtBearer)))
	if a, b := body(out), `{"error":{"code":"invalid_token","message":"invalid token"}}`; out.StatusCode != 401 ||
		strings.Contains(a, "call_token_issuer_unavailable") {
		t.Errorf("never configured and unreadable: %d %s, want as off (%s)", out.StatusCode, a, b)
	}
	trust.snap = app.EcosystemSnapshot{Configured: true}
	r := serve(bearerHandler(s), request(auth("Bearer "+jwtBearer)))
	if got := body(r); r.StatusCode != 503 || !strings.Contains(got, "call_token_issuer_unavailable") {
		t.Errorf("unreadable: %d %s", r.StatusCode, got)
	}
	if r := serve(bearerHandler(s), request(auth("Bearer sk_good"))); r.StatusCode != 200 {
		t.Errorf("sk_: %d", r.StatusCode)
	}
}

// budget allows its first n hits.
type budget struct{ n, hits int }

func (b *budget) Hit(context.Context, string) (bool, int, bool, error) {
	b.hits++
	return b.hits <= b.n, 60, false, nil
}

func TestCallTokenUnknownKidIsCountedAndLimited(t *testing.T) {
	s := newSetup()
	v := &callVerifier{err: app.ErrCallTokenInvalid}
	withCallTokens(s, v)
	lim := &budget{n: 3}
	s.deps.TokenLimiter = lim
	h := bearerHandler(s)
	for i := 1; i <= 3; i++ {
		r := serve(h, request(auth("Bearer "+jwtBearer)))
		if got := body(r); r.StatusCode != 401 || got != `{"error":{"code":"invalid_token","message":"invalid token"}}` {
			t.Errorf("request %d: %d %s", i, r.StatusCode, got)
		}
	}
	r := serve(h, request(auth("Bearer "+jwtBearer)))
	if got := body(r); r.StatusCode != 429 || r.Header.Get("Retry-After") != "60" || len(r.Header.Values("WWW-Authenticate")) != 0 ||
		got != `{"error":{"code":"rate_limited","message":"too many failed attempts"}}` {
		t.Errorf("fourth: %d %s %v", r.StatusCode, got, r.Header)
	}
	if lim.hits != 4 || len(v.seen) != 4 {
		t.Errorf("hits %d, verifier calls %d", lim.hits, len(v.seen))
	}
}

// --- OAuth access tokens on /mcp ---

// oauthStore answers FindAccess from a map of hashes; the other methods are never reached here.
type oauthStore struct {
	app.OAuthStore
	rows map[string]*app.AccessRow
}

func (o oauthStore) FindAccess(_ context.Context, h string) (*app.AccessRow, error) {
	return o.rows[h], nil
}

const prmRoot = "https://mcp.example.com/.well-known/oauth-protected-resource/mcp"

// withOAuth turns OAuth on for the setup's deps at issuer (PUBLIC_URL without trailing slashes).
func withOAuth(s *setup, issuer string) {
	s.deps.OAuthEnabled = true
	s.deps.OAuthIssuer = issuer
	s.deps.OAuthResource = issuer + "/mcp"
	s.deps.OAuth = oauthStore{rows: map[string]*app.AccessRow{
		"h:oat_good":    {GrantID: "g1", UserID: "u1", Resource: issuer + "/mcp", ExpiresAt: now.Add(time.Hour)},
		"h:oat_other":   {GrantID: "g2", UserID: "u1", Resource: "https://elsewhere.example/mcp", ExpiresAt: now.Add(time.Hour)},
		"h:oat_expired": {GrantID: "g3", UserID: "u1", Resource: issuer + "/mcp", ExpiresAt: now},
	}}
}

func bearerHandler(s *setup) http.Handler {
	return httpx.Chain(http.HandlerFunc(echo), httpx.RequestID(quiet), httpx.ClientIP(false, 1), identity.New(s.deps, identity.Options{}).RequireBearerToken())
}

func TestBearerAcceptsAnOAuthAccessToken(t *testing.T) {
	s := newSetup()
	withOAuth(s, "https://mcp.example.com")
	svc := identity.New(s.deps, identity.Options{})
	var got kernel.AuditContext
	var principal identity.Principal
	seen := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = kernel.AuditContextOf(r.Context())
		principal, _ = identity.PrincipalOf(r)
	})
	var buf strings.Builder
	h := httpx.Chain(seen, httpx.RequestID(slog.New(slog.NewJSONHandler(&buf, nil))), httpx.ClientIP(false, 1), svc.RequireBearerToken())
	req := request(auth("Bearer oat_good"))
	req.RemoteAddr = "192.0.2.9:1"
	if r := serve(h, req); r.StatusCode != 200 {
		t.Fatalf("status %d", r.StatusCode)
	}
	if principal.UserID != "u1" || principal.Via != identity.ViaOAuth || principal.TokenID != "g1" {
		t.Errorf("principal = %+v", principal)
	}
	if got.Via != kernel.AuditViaOAuth {
		t.Errorf("audit via = %q, want %q", got.Via, kernel.AuditViaOAuth)
	}
	line := buf.String()
	if !strings.Contains(line, `"userId":"u1"`) || !strings.Contains(line, `"tokenId":"g1"`) || strings.Contains(line, "oat_good") {
		t.Errorf("access record %s", line)
	}
	// sk_ tokens keep working beside it.
	if r := serve(bearerHandler(s), request(auth("Bearer sk_good"))); r.StatusCode != 200 || body(r) != "u1/token/t1" {
		t.Errorf("sk_ with OAuth on: %d", r.StatusCode)
	}
}

func TestBearerRefusesATokenForAnotherResource(t *testing.T) {
	s := newSetup()
	withOAuth(s, "https://mcp.example.com")
	r := serve(bearerHandler(s), request(auth("Bearer oat_other")))
	if r.StatusCode != 401 || body(r) != `{"error":{"code":"invalid_token","message":"invalid token"}}` ||
		r.Header.Get("WWW-Authenticate") != `Bearer resource_metadata="`+prmRoot+`", scope="mcp", error="invalid_token"` {
		t.Errorf("another resource: %d %q", r.StatusCode, r.Header.Get("WWW-Authenticate"))
	}
	if len(s.limiter.hits) != 1 {
		t.Errorf("refusal not counted: %v", s.limiter.hits)
	}
	// The same token with OAuth off is an unknown token: the 2.3.0 challenge.
	s.deps.OAuthEnabled = false
	r = serve(bearerHandler(s), request(auth("Bearer oat_good")))
	if r.StatusCode != 401 || r.Header.Get("WWW-Authenticate") != "Bearer" {
		t.Errorf("OAuth off: %d %q", r.StatusCode, r.Header.Get("WWW-Authenticate"))
	}
}

func TestMissingTokenPointsAtTheMetadata(t *testing.T) {
	for _, c := range []struct{ issuer, prm string }{
		{"https://mcp.example.com", prmRoot},
		{"https://mcp.example.com:8443/gw/x", "https://mcp.example.com:8443/.well-known/oauth-protected-resource/gw/x/mcp"},
		{"https://mcp.example.com/g%20w", "https://mcp.example.com/.well-known/oauth-protected-resource/g%20w/mcp"},
	} {
		s := newSetup()
		withOAuth(s, c.issuer)
		for _, v := range []string{"", "Basic abc", "Bearer"} {
			var opts []func(*http.Request)
			if v != "" {
				opts = append(opts, auth(v))
			}
			r := serve(bearerHandler(s), request(opts...))
			if want := `Bearer resource_metadata="` + c.prm + `", scope="mcp"`; r.StatusCode != 401 || r.Header.Get("WWW-Authenticate") != want ||
				body(r) != `{"error":{"code":"unauthenticated","message":"bearer token required"}}` {
				t.Errorf("%s %q: %d %q, want %q", c.issuer, v, r.StatusCode, r.Header.Get("WWW-Authenticate"), want)
			}
		}
		if len(s.limiter.hits) != 0 {
			t.Errorf("requests without a token were counted: %v", s.limiter.hits)
		}
	}
}

func TestRefusedTokenKeepsErrorAndAddsMetadata(t *testing.T) {
	s := newSetup()
	withOAuth(s, "https://mcp.example.com")
	prefix := `Bearer resource_metadata="` + prmRoot + `", scope="mcp", `
	for _, c := range []struct{ token, want string }{
		{"sk_unknown", prefix + `error="invalid_token"`},
		{"oat_unknown", prefix + `error="invalid_token"`},
		{"sk_expired", prefix + `error="invalid_token", error_description="token expired"`},
		{"oat_expired", prefix + `error="invalid_token", error_description="token expired"`},
		{"sk_upgraded", prefix + `error="invalid_token", error_description="token revoked by the upgrade to 2.2: create a new one at https://mcp.example/\"tokens\\"`},
	} {
		r := serve(bearerHandler(s), request(auth("Bearer "+c.token)))
		if r.StatusCode != 401 || r.Header.Get("WWW-Authenticate") != c.want {
			t.Errorf("%s: %d %q, want %q", c.token, r.StatusCode, r.Header.Get("WWW-Authenticate"), c.want)
		}
	}
	// 429 keeps no WWW-Authenticate.
	s.limiter.allow, s.limiter.after = false, 5
	r := serve(bearerHandler(s), request(auth("Bearer oat_unknown")))
	if r.StatusCode != 429 || len(r.Header.Values("WWW-Authenticate")) != 0 || r.Header.Get("Retry-After") != "5" {
		t.Errorf("limited: %d %v", r.StatusCode, r.Header)
	}
}

func TestChallengeUnchangedWhenOAuthOff(t *testing.T) {
	s := newSetup()
	withOAuth(s, "https://mcp.example.com")
	s.deps.OAuthEnabled = false
	for _, c := range []struct{ header, want string }{
		{"", "Bearer"},
		{"Bearer sk_unknown", "Bearer"},
		{"Bearer oat_good", "Bearer"},
		{"Bearer sk_expired", `Bearer error="invalid_token", error_description="token expired"`},
	} {
		var opts []func(*http.Request)
		if c.header != "" {
			opts = append(opts, auth(c.header))
		}
		r := serve(bearerHandler(s), request(opts...))
		if r.StatusCode != 401 || r.Header.Values("WWW-Authenticate")[0] != c.want || len(r.Header.Values("WWW-Authenticate")) != 1 {
			t.Errorf("%q: %d %v", c.header, r.StatusCode, r.Header.Values("WWW-Authenticate"))
		}
	}
}

// The directory mode is off until the composition switches it on, and the switch reaches every
// copy of the dependencies that shares the mode (the routes are built from the same Deps).
func TestEnableDirectoryMode(t *testing.T) {
	if s := identity.New(app.Deps{}, identity.Options{}); s.DirectoryModeOn() {
		t.Fatal("on without a mode")
	}
	d := app.Deps{DirectoryMode: &app.DirectoryMode{}}
	routes := d
	s := identity.New(d, identity.Options{})
	if s.DirectoryModeOn() || routes.DirectoryMode.On() {
		t.Fatal("on by default")
	}
	s.EnableDirectoryMode()
	if !s.DirectoryModeOn() || !routes.DirectoryMode.On() {
		t.Fatal("the switch did not reach the shared mode")
	}
}
