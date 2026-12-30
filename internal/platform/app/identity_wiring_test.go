package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	artinfra "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/infra"
	catinfra "github.com/ai-pipes/mcp-registry/internal/modules/catalog/infra"
	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	idinfra "github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

// The composed identity wiring over in-memory adapters, run through the real composed handler.
// The limiters are the real ones of idinfra.NewPg (their numbers are pinned in that package); this
// file pins which limiter serves which use case and that the guards sit on the platform's routes.

type memUsers struct {
	idapp.UserRepository
	byID map[string]*domain.User
}

func (u *memUsers) FindByID(_ context.Context, id string) (*domain.User, error) {
	return u.byID[id], nil
}

type memSessions struct {
	idapp.SessionRepository
	byHash map[string]*idapp.SessionRecord
}

func (s *memSessions) FindByHash(_ context.Context, h string) (*idapp.SessionRecord, error) {
	return s.byHash[h], nil
}
func (s *memSessions) Touch(context.Context, string, time.Time) error { return nil }

type memTokens struct{ idapp.TokenRepository }

func (memTokens) FindByHash(context.Context, string) (*idapp.TokenRecord, error) { return nil, nil }

// memPending hands out a pending login for any state, so a callback reaches the code exchange.
type memPending struct{ idapp.PendingLoginRepository }

func (memPending) Consume(_ context.Context, state string) (*idapp.PendingLogin, error) {
	return &idapp.PendingLogin{State: kernel.NewSecret(state), ReturnTo: "/", ExpiresAt: time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)}, nil
}

// memEcosystemLinks holds no link; SyncEnv remembers what it was given and answers conflict and err.
type memEcosystemLinks struct {
	idapp.EcosystemLinkRepository
	row      *idapp.EcosystemLink
	synced   []idapp.EcosystemLink
	conflict bool
	err      error
}

func (l *memEcosystemLinks) Get(context.Context) (*idapp.EcosystemLink, error) { return l.row, nil }

func (l *memEcosystemLinks) SyncEnv(_ context.Context, link idapp.EcosystemLink, _ bool) (bool, error) {
	l.synced = append(l.synced, link)
	return l.conflict, l.err
}

// memOAuth registers every client under one id; the other methods are not reached.
type memOAuth struct{ idapp.OAuthStore }

func (memOAuth) RegisterClient(context.Context, domain.ClientRegistration) (string, error) {
	return "00000000-0000-4000-8000-000000000001", nil
}

type memLinks struct{ idapp.LoginLinkRepository }

func (memLinks) Consume(context.Context, string) (*idapp.LoginLinkRecord, error) { return nil, nil }

// rejectingOIDC refuses every code, as a provider does for a bad one.
type rejectingOIDC struct{ idapp.OIDCProvider }

func (rejectingOIDC) Exchange(context.Context, idapp.OIDCExchangeInput) (domain.OIDCClaims, error) {
	return domain.OIDCClaims{}, context.DeadlineExceeded
}

type countingAudit struct{ actions []string }

func (a *countingAudit) Record(_ context.Context, e kernel.AuditEntry) error {
	a.actions = append(a.actions, e.Action)
	return nil
}

func (a *countingAudit) count(action string) int {
	n := 0
	for _, x := range a.actions {
		if x == action {
			n++
		}
	}
	return n
}

const (
	wiringOrigin = "https://gateway.example"
	adminCookie  = "admin-session"
	memberCookie = "member-session"
)

type wiringEnv struct {
	w     identityWiring
	c     catalogWiring
	con   connectionsWiring
	h     http.Handler
	audit *countingAudit
	logs  *logBuf
}

func newWiringEnv(t *testing.T) *wiringEnv {
	t.Helper()
	return newWiringEnvWith(t, nil, t.TempDir())
}

// newWiringEnvWith is newWiringEnv with the configuration changed by edit and the UI in webRoot.
func newWiringEnvWith(t *testing.T, edit func(*config.Config), webRoot string) *wiringEnv {
	t.Helper()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	au := &countingAudit{}
	logs := &logBuf{}
	cfg := config.Config{PublicURL: wiringOrigin, SyncIntervalHours: 6, UpstreamMaxResponseBytes: 12345, SyncMaxTools: 777}
	if edit != nil {
		edit(&cfg)
	}
	rt := Runtime{
		Config: cfg,
		Logger: logging.New("info", logs),
		Clock:  kernel.FixedClock{T: now}, Audit: au, Version: "9.9.9", Box: testBox(t),
	}
	pg := idinfra.NewPg(nil, rt.Clock) // no pool: the repositories are replaced
	// The limiters that count in Postgres in production are the in-memory ones here, with the same numbers.
	pg.TokenLimiter = idinfra.NewLimiter(30, 60, 60, rt.Clock)
	pg.LinkLimiter = idinfra.NewLimiter(10, 60, 60, rt.Clock)
	pg.OAuthTokenLimiter = idinfra.NewLimiter(30, 60, 60, rt.Clock)
	hasher := pg.Hasher
	sessions := &memSessions{byHash: map[string]*idapp.SessionRecord{}}
	for cookie, uid := range map[string]string{adminCookie: "admin-1", memberCookie: "member-1"} {
		sessions.byHash[hasher.Hex(cookie)] = &idapp.SessionRecord{
			IDHash: hasher.Hex(cookie), UserID: uid, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour),
		}
	}
	pg.Users = &memUsers{byID: map[string]*domain.User{
		"admin-1":  {ID: "admin-1", Name: "Ann", Role: domain.RoleAdmin, Groups: []string{}},
		"member-1": {ID: "member-1", Name: "Bob", Role: domain.RoleMember, Groups: []string{}},
	}}
	pg.Sessions, pg.Tokens, pg.PendingLogins, pg.LoginLinks = sessions, memTokens{}, memPending{}, memLinks{}
	pg.OAuth = memOAuth{}
	pg.EcosystemLinks = &memEcosystemLinks{}

	w := identityWiringOver(rt, pg, rejectingOIDC{})
	cw := catalogWiringOver(rt, w, catinfra.Repos{Servers: memServers{}, Tools: memTools{}}, noUpstream{})
	cn := connectionsWiringOver(rt, w, cw, &memConnections{}, &memPendingConnects{})
	// No artifacts repository: the requests of these tests are answered before the use cases.
	art := artifactsWiringOver(rt, w, artinfra.Repos{})
	asm, err := assemble([]Module{
		w.module(), platformModule(rt, w), cw.module(), cn.module(), art.module(),
		catalogEventsDiscarded(), eventsDiscarded(artifacts.EventTypes()),
	})
	if err != nil {
		t.Fatal(err)
	}
	h := handler(rt.Config, rt.Logger, nil, webRoot, asm.routes, asm.prefixes, nil, asm.paths())
	return &wiringEnv{w: w, c: cw, con: cn, h: h, audit: au, logs: logs}
}

func (e *wiringEnv) do(method, target, body, ip string, mod func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.RemoteAddr = ip + ":40000"
	r.Header.Set("Origin", wiringOrigin)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if mod != nil {
		mod(r)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func cookie(name, value string) func(*http.Request) {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: name, Value: value}) } //nolint:gosec // G124: a request cookie
}

func TestComposedPlatformRoutesAreGuarded(t *testing.T) {
	e := newWiringEnv(t)
	cases := []struct {
		name, method, path string
		mod                func(*http.Request)
		want               int
	}{
		{"audit without a session", "GET", "/api/audit", nil, http.StatusUnauthorized},
		{"audit as a member", "GET", "/api/audit", cookie(sessionCookie, memberCookie), http.StatusForbidden},
		{"audit with a token instead of a session", "GET", "/api/audit", func(r *http.Request) { r.Header.Set("Authorization", "Bearer sk_x") }, http.StatusUnauthorized},
		{"audit, any method, without a session", "DELETE", "/api/audit", nil, http.StatusUnauthorized},
		{"version without a session", "GET", "/api/version", nil, http.StatusUnauthorized},
		{"version as a member", "GET", "/api/version", cookie(sessionCookie, memberCookie), http.StatusOK},
		{"version as an admin", "GET", "/api/version", cookie(sessionCookie, adminCookie), http.StatusOK},
	}
	for _, c := range cases {
		if got := e.do(c.method, c.path, "", "198.51.100.1", c.mod).Code; got != c.want {
			t.Errorf("%s: status %d, want %d", c.name, got, c.want)
		}
	}
	if body := e.do("GET", "/api/version", "", "198.51.100.1", cookie(sessionCookie, adminCookie)).Body.String(); body != `{"version":"9.9.9"}` {
		t.Errorf("version body %q", body)
	}
}

// One service is built for the module, and identity's own routes and the platform's routes use
// guards that agree on who is signed in.
func TestOneServiceServesBothModules(t *testing.T) {
	e := newWiringEnv(t)
	if e.w.service == nil {
		t.Fatal("no service")
	}
	r := e.do("GET", "/api/auth/me", "", "198.51.100.1", cookie(sessionCookie, adminCookie))
	if r.Code != http.StatusOK {
		t.Fatalf("/api/auth/me: %d", r.Code)
	}
	ok, err := e.w.service.IsUserActiveAdmin(context.Background(), "admin-1")
	if err != nil || !ok {
		t.Fatalf("IsUserActiveAdmin: %v %v", ok, err)
	}
}

func TestTheLimitersAreDistinctInstances(t *testing.T) {
	d := newWiringEnv(t).w.deps
	all := []idapp.RateLimiter{d.TokenLimiter, d.LinkLimiter, d.CallbackLimiter, d.TokenLockAuditLimiter}
	for i := range all {
		if all[i] == nil {
			t.Fatalf("limiter %d is not wired", i)
		}
		for j := i + 1; j < len(all); j++ {
			if all[i] == all[j] {
				t.Fatal("two of the limiters handed to the use cases are one instance")
			}
		}
	}
}

// The real limiters: the 31st failed token check of an address locks it and is recorded once,
// with the address; over all addresses at most 60 locks per minute are recorded, and the locks past
// that still refuse.
func TestTokenLockoutsAreRecordedOnceEachAndCapped(t *testing.T) {
	e := newWiringEnv(t)
	fail := func(ip string) error {
		_, err := idapp.AuthenticateToken(context.Background(), e.w.deps, "sk_bogus", ip)
		return err
	}
	for i := 0; i < 40; i++ {
		_ = fail("203.0.113.40")
	}
	if n := e.audit.count("auth.token_ip_locked"); n != 1 {
		t.Fatalf("%d auth.token_ip_locked records after 40 failures from one address, want 1", n)
	}
	for a := 0; a < 99; a++ {
		for i := 0; i < 31; i++ {
			_ = fail(fmt.Sprintf("198.51.100.%d", a))
		}
	}
	if n := e.audit.count("auth.token_ip_locked"); n != domain.TokenLockAuditLimit {
		t.Fatalf("%d records for 100 locked addresses, want %d", n, domain.TokenLockAuditLimit)
	}
	if de, ok := domain.AsError(fail("198.51.100.98")); !ok || de.Code != domain.CodeRateLimited {
		t.Fatal("an address locked past the cap is not refused")
	}
}

// Each limiter is spent only by its own failures: 10 link attempts, 30 token checks and 20 failed
// callbacks per address, each from an address of its own so one budget cannot hide another.
func TestEachFailureSpendsItsOwnLimiter(t *testing.T) {
	linkAttempt := func(e *wiringEnv, ip string) int {
		return e.do("POST", "/api/auth/link", `{"code":"ll_bogus"}`, ip, nil).Code
	}
	tokenCheck := func(e *wiringEnv, ip string) error {
		_, err := idapp.AuthenticateToken(context.Background(), e.w.deps, "sk_bogus", ip)
		return err
	}
	rateLimited := func(err error) bool {
		de, ok := domain.AsError(err)
		return ok && de.Code == domain.CodeRateLimited
	}
	callback := func(e *wiringEnv, ip, state string) int {
		return e.do("GET", "/api/auth/callback?code=bad&state="+url.QueryEscape(state), "", ip, cookie(loginCookie, state)).Code
	}

	t.Run("link attempts: 10 per address, and they do not spend token checks", func(t *testing.T) {
		e := newWiringEnv(t)
		for i := 1; i <= 10; i++ {
			if got := linkAttempt(e, "203.0.113.10"); got != http.StatusUnauthorized {
				t.Fatalf("attempt %d: %d", i, got)
			}
		}
		if got := linkAttempt(e, "203.0.113.10"); got != http.StatusTooManyRequests {
			t.Fatalf("attempt 11: %d, want 429", got)
		}
		for i := 1; i <= 30; i++ {
			if err := tokenCheck(e, "203.0.113.10"); rateLimited(err) {
				t.Fatalf("token check %d was limited after link attempts", i)
			}
		}
		if err := tokenCheck(e, "203.0.113.10"); !rateLimited(err) {
			t.Fatalf("token check 31: %v, want rate_limited", err)
		}
	})
	t.Run("token checks: 30 per address, and they do not spend link attempts", func(t *testing.T) {
		e := newWiringEnv(t)
		for i := 1; i <= 30; i++ {
			if err := tokenCheck(e, "203.0.113.20"); rateLimited(err) {
				t.Fatalf("token check %d limited", i)
			}
		}
		if err := tokenCheck(e, "203.0.113.20"); !rateLimited(err) {
			t.Fatalf("token check 31: %v", err)
		}
		for i := 1; i <= 10; i++ {
			if got := linkAttempt(e, "203.0.113.20"); got != http.StatusUnauthorized {
				t.Fatalf("link attempt %d after token failures: %d", i, got)
			}
		}
	})
	t.Run("failed callbacks: 20 audited per address, apart from the other two", func(t *testing.T) {
		e := newWiringEnv(t)
		for i := 1; i <= 25; i++ {
			if got := callback(e, "203.0.113.30", "state"); got != http.StatusFound {
				t.Fatalf("callback %d: %d", i, got)
			}
		}
		if n := e.audit.count("auth.login_failed"); n != 20 {
			t.Fatalf("%d failed callbacks audited out of 25, want 20", n)
		}
		if got := linkAttempt(e, "203.0.113.30"); got != http.StatusUnauthorized {
			t.Fatalf("link attempt after callbacks: %d", got)
		}
		if err := tokenCheck(e, "203.0.113.30"); rateLimited(err) {
			t.Fatal("token check limited after callbacks")
		}
	})
}

// Finished rate-limit rows are pruned every minute by a job of their own, so the table stays
// bounded between the daily session prunes.
func TestRateLimitRetentionJobRunsEveryMinute(t *testing.T) {
	for _, j := range newWiringEnv(t).w.module().Jobs {
		if j.Name == "rate-limit-retention" {
			if j.Every != time.Minute {
				t.Errorf("Every = %v, want 1m", j.Every)
			}
			return
		}
	}
	t.Fatal("no rate-limit-retention job")
}

// Off, call tokens leave no trace, the start log included; on, one record names what is trusted.
func TestCallTokensWiredOnlyWhenConfigured(t *testing.T) {
	const said = "call tokens: accepting tokens of"
	snapshot := func(e *wiringEnv) idapp.EcosystemSnapshot {
		s, err := e.w.deps.Trust.Current(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	off := newWiringEnv(t)
	if s := snapshot(off); s.Configured || strings.Contains(off.logs.String(), said) {
		t.Fatalf("without configuration: %+v, log %q", s, off.logs.String())
	}
	on := newWiringEnvWith(t, func(c *config.Config) {
		c.CallTokens = &config.CallTokenTrust{Issuer: "https://reg.example", Audience: "urn:uuid:gw", JWKSURL: "https://reg.example/.well-known/jwks.json", ResourceName: "gw-name"}
	}, t.TempDir())
	if s := snapshot(on); !s.Configured || s.Verifier == nil || s.ResourceName != "gw-name" || s.Resource != nil {
		t.Fatalf("snapshot = %+v", s)
	}
	if on.w.deps.EcosystemAgents == nil || on.w.deps.Sections == nil {
		t.Fatal("EcosystemAgents or Sections is not wired")
	}
	var found []map[string]any
	for _, r := range on.logs.records(t) {
		if msg, _ := r["msg"].(string); strings.Contains(msg, said) {
			found = append(found, r)
		}
	}
	const want = "call tokens: accepting tokens of https://reg.example for audience urn:uuid:gw"
	if len(found) != 1 || found[0]["msg"] != want || found[0]["level"] != float64(30) {
		t.Fatalf("records = %v, want one info %q", found, want)
	}
}

func TestCallTokenOnBehalfWiring(t *testing.T) {
	const warning = "call tokens: on behalf of a person needs OIDC; such tokens are refused and contract 2 is not declared"
	for _, tc := range []struct {
		name           string
		onBehalf, oidc bool
		issuer         string
		warned         bool
		declared       bool // contract 2 goes with the published sections
	}{
		{name: "off by default"},
		{name: "off with OIDC", oidc: true, issuer: "https://id.example.com"},
		{name: "on with OIDC", onBehalf: true, oidc: true, issuer: "https://id.example.com", declared: true},
		{name: "on without OIDC", onBehalf: true, warned: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newWiringEnvWith(t, func(c *config.Config) {
				c.CallTokenOnBehalf = tc.onBehalf
				if tc.oidc {
					c.OIDC = &config.OIDCClient{Issuer: tc.issuer, ClientID: "gateway"}
				}
			}, t.TempDir())
			if e.w.deps.OnBehalf != tc.onBehalf || e.w.deps.PersonIssuer != tc.issuer {
				t.Fatalf("OnBehalf = %v, PersonIssuer = %q", e.w.deps.OnBehalf, e.w.deps.PersonIssuer)
			}
			if got := strings.Contains(e.logs.String(), warning); got != tc.warned {
				t.Fatalf("warned = %v, log %q", got, e.logs.String())
			}
			doc := publishedSections(t, e.w.deps.Sections)
			if got := strings.Contains(doc, `"contract":2`); got != tc.declared {
				t.Fatalf("declared = %v, published %s", got, doc)
			}
		})
	}
}

// publishedSections publishes through p to a fake agents registry and returns the document it got.
func publishedSections(t *testing.T, p idapp.SectionPublisher) string {
	t.Helper()
	var doc []byte
	reg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/token" {
			_, _ = io.WriteString(w, `{"access_token":"t","token_type":"Bearer","expires_in":60}`)
			return
		}
		doc, _ = io.ReadAll(r.Body)
		_, _ = io.WriteString(w, `{"id":"x","name":"gw"}`)
	}))
	defer reg.Close()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	err = p.PublishSections(context.Background(), idapp.ResourceCredentials{
		ID: "0d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f01", Name: "gw", Issuer: "https://reg.example", Key: idinfra.NewResourceKey(key),
		Endpoints: domain.RegistryEndpoints{Issuer: "https://reg.example", Token: reg.URL + "/oauth/token", Sections: reg.URL + "/api/v1/resource/sections"},
	}, []idapp.Section{{Name: "git", Title: "Git"}})
	if err != nil {
		t.Fatal(err)
	}
	return string(doc)
}
