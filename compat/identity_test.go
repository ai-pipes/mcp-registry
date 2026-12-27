//go:build compat

package compat_test

// Identity scenarios: OIDC sign-in, one-time sign-in links, sessions, API tokens and people.
// Everything goes through HTTP, the CLI, MCP, SQL and the app's log; the OIDC provider is a fake in
// the test process.
//
// Source cases that are not ported (they need the app's internals, not its outside):
//   - v1.0.1:apps/server/test/identity/oidc.int.test.ts "PgSessionRepository.deleteDead removes idle and expired sessions only":
//     calls the repository with chosen cutoffs. The same housekeeping is ported through the
//     scheduler's run at start (TestIdentityNoOIDC, "a restart prunes ...").
//   - v1.0.1:apps/server/test/identity/login-link.int.test.ts "consume returns the record once" and "deleteExpired removes only
//     links at or past expires_at": repository calls; once-only is ported through the HTTP flow
//     ("a used link"), and pruning through the restart case. The exact "at expires_at" boundary
//     cannot be hit from outside (the clock is the database's now()).
//   - v1.0.1:apps/server/test/identity/oidc.int.test.ts "an sk_ token works on /mcp but never on /api/**": the refusal on /api/**
//     for six endpoints is TestPlatformBearerNeverOpensTheWebAPI; here the token works on /mcp
//     (MCP client), and is refused after revocation and after its owner is disabled.
//   - v1.0.1:apps/server/test/identity/oidc.int.test.ts "an identity provider that is down at startup ... the server works": ported
//     on a stack whose provider is down from the start (TestIdentityOIDCProviderDownAtStart).
//   - v1.0.1:apps/server/test/http/auth-link.test.ts "answers 429 with Retry-After when the limiter refuses" injects a limiter;
//     it is ported end to end by really exhausting the limit (11 failures, TestIdentityNoOIDC).
//   - v1.0.1:apps/server/test/http/auth-link.test.ts: the `Secure` flag of the session cookie is checked on the stack with
//     COOKIE_SECURE=true (TestIdentityOIDCProviderDownAtStart), not on the link flow itself.
//
// The brief and the shared context name the stored token table "api_tokens"; the image's table is
// identity.tokens (hash char(64)), which is what the scenarios query.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

var (
	identitySessionCookieValue = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	identityLinkCodePattern    = regexp.MustCompile(`^ll_[A-Za-z0-9_-]{43}$`)
	identityTokenPattern       = regexp.MustCompile(`^sk_[A-Za-z0-9_-]{43}$`)
)

// identityAssertSessionCookie checks the flags of the session cookie a sign-in sets, and that the value is
// not the code that was spent (when given). secure is the stack's COOKIE_SECURE, which also decides
// the cookie's name (sessionCookieName).
func identityAssertSessionCookie(t *testing.T, r harness.Response, secure bool, spent string) *http.Cookie {
	t.Helper()
	name := sessionCookieName(secure)
	c := cookieNamed(r, name)
	if c == nil {
		t.Fatalf("no %s cookie (%d Set-Cookie headers)", name, len(r.Header.Values("Set-Cookie")))
	}
	if !identitySessionCookieValue.MatchString(c.Value) || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode ||
		c.Path != "/" || c.Secure != secure || c.MaxAge != 0 || !c.Expires.IsZero() {
		t.Errorf("session cookie %q: value shape %v httpOnly %v sameSite %v path %q secure %v (want %v) maxAge %d expires %v",
			c.Name, identitySessionCookieValue.MatchString(c.Value), c.HttpOnly, c.SameSite, c.Path, c.Secure, secure, c.MaxAge, c.Expires)
	}
	if spent != "" && strings.Contains(strings.Join(r.Header.Values("Set-Cookie"), "\n"), spent) {
		t.Error("the Set-Cookie header carries the sign-in code")
	}
	return c
}

// identityLoginPerson describes one signed-in person of the OIDC scenarios.
func identityLoginPerson(sub, name string, groups ...string) fakes.Claims {
	return fakes.Claims{Sub: sub, Name: name, Email: strings.ToLower(name) + "@example.test", Groups: groups}
}

func TestIdentityOIDC(t *testing.T) {
	idp := fakes.StartIdP(t)
	s := harness.Start(t, harness.Options{OIDC: idp})
	admin := s.Admin(t)
	anon := s.Anonymous()
	var leaked []string // codes and session ids: none may reach the audit log

	userRow := func(t *testing.T, sub string) (groups []string, role string, n int) {
		t.Helper()
		n = countSQL(t, s, `select count(*) from identity.users where oidc_sub = $1`, sub)
		if n == 1 {
			if err := s.DB.QueryRow(t.Context(), `select groups, role from identity.users where oidc_sub = $1`, sub).Scan(&groups, &role); err != nil {
				t.Fatal(err)
			}
		}
		return groups, role, n
	}
	loginErr := func(t *testing.T, cb harness.Response, want string) {
		t.Helper()
		if cb.Status != 302 || cb.Header.Get("Location") != want || cookieNamed(cb, "mcp_session") != nil {
			t.Fatalf("callback: %d Location %q session cookie %v, want 302 %q without a session (body %.200q)",
				cb.Status, cb.Header.Get("Location"), cookieNamed(cb, "mcp_session") != nil, want, cb.Body)
		}
	}

	t.Run("methods say oidc is on", func(t *testing.T) {
		r := anon.Do(t, "GET", "/api/auth/methods", nil)
		var m struct {
			OIDC bool `json:"oidc"`
		}
		r.JSON(t, "AuthMethods", &m)
		if r.Status != 200 || !m.OIDC || string(r.Body) != authMethodsBody(true) {
			t.Fatalf("methods: %d %s", r.Status, r.Body)
		}
	})

	t.Run("a member signs in, lands on returnTo and /me shows the claims", func(t *testing.T) {
		sub := harness.Unique("member")
		a := beginIDPLogin(t, s, idp, identityLoginPerson(sub, "Anna", "mcp-users"), "/servers")
		// The binding cookie of the attempt: Lax, HttpOnly, scoped to /api/auth, ten minutes.
		b := cookieNamed(a.Start, "mcp_login")
		if b == nil || !b.HttpOnly || b.SameSite != http.SameSiteLaxMode || b.Path != "/api/auth" || b.MaxAge != 600 || b.Secure {
			t.Fatalf("binding cookie: %s", cookieDesc(b))
		}
		cb := a.callback(t)
		if cb.Status != 302 || cb.Header.Get("Location") != "/servers" {
			t.Fatalf("callback: %d Location %q", cb.Status, cb.Header.Get("Location"))
		}
		leaked = append(leaked, a.Code, cookieNamed(cb, "mcp_session").Value)
		identityAssertSessionCookie(t, cb, false, a.Code)
		// The binding is spent whatever the outcome: cleared with Max-Age=0 on the same path.
		if cl := cookieNamed(cb, "mcp_login"); cl == nil || cl.Value != "" || cl.MaxAge >= 0 || cl.Path != "/api/auth" {
			t.Fatalf("binding cookie after the callback: %s", cookieDesc(cl))
		}
		me := whoami(t, a.Client)
		if me.Name != "Anna" || me.Role != "member" || !slices.Equal(me.Groups, []string{"mcp-users"}) {
			t.Fatalf("me: %+v", me)
		}
		// The e-mail claim is stored (not exposed by /me).
		var users []struct {
			ID, Name string
			Email    *string
			Role     string
		}
		admin.Do(t, "GET", "/api/users", nil).JSON(t, "UserSummary[]", &users)
		found := false
		for _, u := range users {
			if u.ID == me.UserID {
				found = true
				if u.Email == nil || *u.Email != "anna@example.test" || u.Role != "member" {
					t.Fatalf("user row: %+v", u)
				}
			}
		}
		if !found {
			t.Fatalf("the signed-in person is not in /api/users: %+v", users)
		}
	})

	t.Run("the authorize request carries PKCE, state, nonce, scopes and the registered redirect_uri", func(t *testing.T) {
		before := len(idp.AuthorizeRequests())
		beginIDPLogin(t, s, idp, identityLoginPerson(harness.Unique("p"), "Pat", "mcp-users"), "")
		reqs := idp.AuthorizeRequests()
		if len(reqs) != before+1 {
			t.Fatalf("authorize requests: %d, want %d", len(reqs), before+1)
		}
		q := reqs[len(reqs)-1]
		if q.Get("client_id") != idp.ClientID || q.Get("response_type") != "code" ||
			q.Get("scope") != "openid profile email groups" || q.Get("code_challenge_method") != "S256" ||
			q.Get("redirect_uri") != s.BaseURL+"/api/auth/callback" {
			t.Errorf("authorize query: %v", q)
		}
		for _, k := range []string{"state", "nonce", "code_challenge"} {
			if len(q.Get(k)) < 40 {
				t.Errorf("authorize %s = %q, want a long random value", k, q.Get(k))
			}
		}
	})

	t.Run("members of the admin group are admins; groups and role refresh on the next login", func(t *testing.T) {
		sub := harness.Unique("promoted")
		first := loginViaIDP(t, s, idp, identityLoginPerson(sub, "Boris", "mcp-users"))
		firstMe := whoami(t, first)
		if firstMe.Role != "member" || !slices.Equal(firstMe.Groups, []string{"mcp-users"}) {
			t.Fatalf("first login: %+v", firstMe)
		}
		id := firstMe.UserID
		// changes are the records of what this person's sign-ins changed, oldest first.
		changes := func(t *testing.T) []auditEntry {
			t.Helper()
			return auditRows(t, s, "where target = $1 and action in ('user.create', 'user.role_changed', 'user.groups_changed') order by id", id)
		}
		// expectChanges judges the records written since the earlier ones: each by the person about
		// themselves, with the given action and meta (audit-login-changes).
		seen := 0
		expectChanges := func(t *testing.T, step string, want ...auditEntry) {
			t.Helper()
			got := changes(t)
			if len(got) != seen+len(want) {
				t.Fatalf("%s: %d new change records %+v, want %d", step, len(got)-seen, got[seen:], len(want))
			}
			for i, w := range want {
				g := got[seen+i]
				if g.Action != w.Action || !ptrIs(g.ActorID, id) || !ptrIs(g.Target, id) || !reflect.DeepEqual(g.Meta, w.Meta) {
					t.Errorf("%s: record %+v, want %s by and about the person with meta %v", step, g, w.Action, w.Meta)
				}
			}
			seen = len(got)
		}
		expectChanges(t, "first sign-in", auditEntry{Action: "user.create", Meta: map[string]any{"sub": sub, "via": "oidc"}})
		second := loginViaIDP(t, s, idp, identityLoginPerson(sub, "Boris", "mcp-users", "mcp-admins"))
		me := whoami(t, second)
		if me.Role != "admin" || !slices.Equal(me.Groups, []string{"mcp-users", "mcp-admins"}) {
			t.Fatalf("second login: %+v", me)
		}
		if _, _, n := userRow(t, sub); n != 1 {
			t.Fatalf("%d people for one sub", n)
		}
		expectChanges(t, "promotion",
			auditEntry{Action: "user.role_changed", Meta: map[string]any{"from": "member", "to": "admin"}},
			auditEntry{Action: "user.groups_changed", Meta: map[string]any{"added": []any{"mcp-admins"}, "removed": []any{}}})
		// The same sign-in again changes nothing and records nothing.
		loginViaIDP(t, s, idp, identityLoginPerson(sub, "Boris", "mcp-admins", "mcp-users"))
		expectChanges(t, "the same groups in another order")
		// The admin group alone is enough (no login group needed); the admin reaches admin routes.
		only := loginViaIDP(t, s, idp, identityLoginPerson(harness.Unique("ops"), "Olga", "mcp-admins"))
		if me := whoami(t, only); me.Role != "admin" {
			t.Fatalf("admin group only: %+v", me)
		}
		if r := only.Do(t, "GET", "/api/users", nil); r.Status != 200 {
			t.Fatalf("admin GET /api/users: %d", r.Status)
		}
		// Demotion: the next login without the admin group is a member again.
		third := loginViaIDP(t, s, idp, identityLoginPerson(sub, "Boris", "mcp-users", "devs"))
		if me := whoami(t, third); me.Role != "member" {
			t.Fatalf("after losing the admin group: %+v", me)
		}
		expectChanges(t, "demotion",
			auditEntry{Action: "user.role_changed", Meta: map[string]any{"from": "admin", "to": "member"}},
			auditEntry{Action: "user.groups_changed", Meta: map[string]any{"added": []any{"devs"}, "removed": []any{"mcp-admins"}}})
		if r := third.Do(t, "GET", "/api/users", nil); r.Status != 403 {
			t.Fatalf("a member GET /api/users: %d", r.Status)
		}
	})

	t.Run("groups as a list or as an object, in the ID token or only at UserInfo", func(t *testing.T) {
		for _, c := range []struct {
			name   string
			claims fakes.Claims
			role   string
			groups []string
		}{
			{"list in the ID token", fakes.Claims{Groups: []string{"mcp-users", "devs"}}, "member", []string{"mcp-users", "devs"}},
			// A JSON object is written with sorted keys, so its group order is alphabetical.
			{"object in the ID token (roles as keys)", fakes.Claims{Groups: []string{"mcp-users", "devs"}, GroupsShape: fakes.GroupsObject}, "member", []string{"devs", "mcp-users"}},
			{"list only at UserInfo", fakes.Claims{Groups: []string{"mcp-users", "mcp-admins"}, Where: fakes.InUserInfo}, "admin", []string{"mcp-users", "mcp-admins"}},
			{"object only at UserInfo", fakes.Claims{Groups: []string{"mcp-users", "devs"}, GroupsShape: fakes.GroupsObject, Where: fakes.InUserInfo}, "member", []string{"devs", "mcp-users"}},
		} {
			c.claims.Sub, c.claims.Name = harness.Unique("shape"), "Shape"
			me := whoami(t, loginViaIDP(t, s, idp, c.claims))
			if me.Role != c.role || !slices.Equal(me.Groups, c.groups) {
				t.Errorf("%s: me %+v, want role %s groups %v", c.name, me, c.role, c.groups)
			}
		}
	})

	t.Run("people outside the allowed groups are refused and nobody is created", func(t *testing.T) {
		for _, c := range []struct {
			name   string
			claims fakes.Claims
		}{
			{"another group", fakes.Claims{Groups: []string{"family"}}},
			{"no groups claim at all (also at UserInfo)", fakes.Claims{}},
			{"an empty list", fakes.Claims{Groups: []string{}}},
			{"the groups only at UserInfo, in a foreign group", fakes.Claims{Groups: []string{"family"}, Where: fakes.InUserInfo}},
		} {
			c.claims.Sub, c.claims.Name = harness.Unique("outsider"), "Outsider"
			a := beginIDPLogin(t, s, idp, c.claims, "/servers")
			loginErr(t, a.callback(t), "/?loginError=not_allowed")
			if _, _, n := userRow(t, c.claims.Sub); n != 0 {
				t.Errorf("%s: the refused person was created", c.name)
			}
		}
		// Control: the same flow with an allowed group signs in.
		loginViaIDP(t, s, idp, identityLoginPerson(harness.Unique("insider"), "Insider", "mcp-users"))
	})

	// A refused sign-in of a known person suspends their tokens and sessions; the next successful
	// sign-in lifts it and the same token works again (it is never revoked).
	t.Run("a refused sign-in of a known person suspends their access until the next sign-in", func(t *testing.T) {
		sub := harness.Unique("suspended")
		member := loginViaIDP(t, s, idp, identityLoginPerson(sub, "Sven", "mcp-users"))
		me := whoami(t, member)
		token := member.Token(t, harness.Unique("tok"))
		if r := identityMCPInitialize(t, s.Anonymous(), token); r.Status != 200 {
			t.Fatalf("the new token: %d", r.Status)
		}
		accessSuspendedAt := func(t *testing.T) (*string, bool) {
			t.Helper()
			var users []map[string]any
			admin.Do(t, "GET", "/api/users", nil).JSON(t, "UserSummary[]", &users)
			for _, u := range users {
				if u["id"] == me.UserID {
					v, present := u["accessSuspendedAt"]
					if v == nil {
						return nil, present
					}
					str := mustString(v)
					return &str, present
				}
			}
			t.Fatalf("%s is not in /api/users", me.UserID)
			return nil, false
		}
		suspendedRecords := func(t *testing.T) int {
			t.Helper()
			return countSQL(t, s, `select count(*) from platform.audit_log where action = 'auth.access_suspended' and target = $1`, me.UserID)
		}

		refuse := func(t *testing.T) {
			t.Helper()
			a := beginIDPLogin(t, s, idp, fakes.Claims{Sub: sub, Name: "Sven"}, "")
			loginErr(t, a.callback(t), "/?loginError=not_allowed")
		}
		refuse(t)
		r := identityMCPInitialize(t, s.Anonymous(), token)
		const text = "access suspended: sign in to the web UI to restore it"
		if got := r.Header.Get("WWW-Authenticate"); r.Status != 401 || got != mcpChallenge(s, "invalid_token", text) {
			t.Fatalf("the token of a suspended person: %d %q", r.Status, got)
		}
		var body struct {
			Error struct{ Code, Message string }
		}
		r.JSON(t, "ErrorBody", &body)
		if body.Error.Code != "invalid_token" || body.Error.Message != text {
			t.Fatalf("the token of a suspended person: %+v", body)
		}
		if got := member.Do(t, "GET", "/api/auth/me", nil); got.Status != 401 {
			t.Fatalf("the session of a suspended person: %d", got.Status)
		}
		if at, _ := accessSuspendedAt(t); at == nil || *at == "" {
			t.Fatal("GET /api/users shows no accessSuspendedAt for the suspended person")
		}
		if n := suspendedRecords(t); n != 1 {
			t.Fatalf("auth.access_suspended records: %d", n)
		}
		// A second refusal keeps the first suspension and writes no second record.
		first, _ := accessSuspendedAt(t)
		refuse(t)
		if again, _ := accessSuspendedAt(t); again == nil || *again != *first {
			t.Fatalf("accessSuspendedAt moved: %v -> %v", *first, again)
		}
		if n := suspendedRecords(t); n != 1 {
			t.Fatalf("auth.access_suspended records after a second refusal: %d", n)
		}

		// The next successful sign-in: the same token works again.
		loginViaIDP(t, s, idp, identityLoginPerson(sub, "Sven", "mcp-users"))
		if r := identityMCPInitialize(t, s.Anonymous(), token); r.Status != 200 {
			t.Fatalf("the token after a successful sign-in: %d", r.Status)
		}
		if n := countSQL(t, s, `select count(*) from identity.tokens where user_id = $1 and revoked_at is not null`, me.UserID); n != 0 {
			t.Fatalf("%d tokens were revoked", n)
		}
		restored := countSQL(t, s, `select count(*) from platform.audit_log where action = 'auth.access_restored' and actor_id = $1 and meta->>'via' = 'oidc'`, me.UserID)
		if at, present := accessSuspendedAt(t); at != nil || !present {
			t.Fatalf("accessSuspendedAt after a sign-in: %v (present %v)", at, present)
		}
		if restored != 1 {
			t.Fatalf("auth.access_restored records: %d", restored)
		}
	})

	t.Run("UserInfo failing denies the login and logs a warning without tokens or claims", func(t *testing.T) {
		sub := harness.Unique("noinfo")
		claims := identityLoginPerson(sub, "Nina", "mcp-users")
		claims.Where = fakes.InUserInfo
		idp.UserInfoDown(true)
		a := beginIDPLogin(t, s, idp, claims, "")
		cb := a.callback(t)
		idp.UserInfoDown(false)
		loginErr(t, cb, "/?loginError=not_allowed")
		if _, _, n := userRow(t, sub); n != 0 {
			t.Fatal("the person was created")
		}
		// Identified by severity and context (the record names this sub), not by its message.
		recs, _ := logRecords(t, s.Logs(t))
		var warns []map[string]any
		for _, r := range recordsAt(recs, "warn") {
			if strings.Contains(mustJSON(t, r), sub) {
				warns = append(warns, r)
			}
		}
		if len(warns) != 1 {
			t.Fatalf("%d warn-level records about this person's UserInfo failure, want 1", len(warns))
		}
		line := mustJSON(t, warns[0])
		if !strings.Contains(line, sub) || strings.Contains(line, "access-") || strings.Contains(line, "nina@example.test") {
			t.Fatalf("the warning must name the sub but not the token or the e-mail: %s", line)
		}
		// Control: the same person signs in once UserInfo is back.
		if me := whoami(t, loginViaIDP(t, s, idp, claims)); me.Role != "member" {
			t.Fatalf("after UserInfo recovered: %+v", me)
		}
	})

	t.Run("returnTo is a relative path of this site only", func(t *testing.T) {
		for _, c := range []struct{ returnTo, want string }{
			{"/servers", "/servers"},
			{"/admin/servers/new?x=1#y", "/admin/servers/new?x=1#y"}, // the fragment is part of the encoded returnTo value
			{"https://evil.example/", "/"},
			{"//evil.example/x", "/"},
			{"/\\evil.example", "/"},
			{"servers", "/"},
			{"/ok\r\nSet-Cookie: x=1", "/"},
			{"/tab\there", "/"},
			{"", "/"},
		} {
			sub := harness.Unique("rt")
			a := beginIDPLogin(t, s, idp, identityLoginPerson(sub, "Ray", "mcp-users"), c.returnTo)
			cb := a.callback(t)
			if cb.Status != 302 || cb.Header.Get("Location") != c.want {
				t.Errorf("returnTo %q: %d Location %q, want %q", c.returnTo, cb.Status, cb.Header.Get("Location"), c.want)
			}
		}
	})

	t.Run("a state is accepted once and only in the browser that started it", func(t *testing.T) {
		a := beginIDPLogin(t, s, idp, identityLoginPerson(harness.Unique("once"), "Ola", "mcp-users"), "/servers")
		first := a.callback(t)
		if first.Status != 302 || first.Header.Get("Location") != "/servers" {
			t.Fatalf("first callback: %d %q", first.Status, first.Header.Get("Location"))
		}
		// Replay with the very same binding cookie in a new browser: the state is spent.
		replay := s.Anonymous().Do(t, "GET", a.Back, nil, "Cookie: "+a.Binding)
		loginErr(t, replay, "/?loginError=invalid_state")

		// Login CSRF: a callback that did not start in this browser has no binding cookie.
		b := beginIDPLogin(t, s, idp, identityLoginPerson(harness.Unique("csrf"), "Cal", "mcp-users"), "")
		loginErr(t, s.Anonymous().Do(t, "GET", b.Back, nil), "/?loginError=invalid_state")
		// The binding cookie of another attempt does not match this state either.
		other := beginIDPLogin(t, s, idp, identityLoginPerson(harness.Unique("csrf"), "Cal", "mcp-users"), "")
		loginErr(t, s.Anonymous().Do(t, "GET", b.Back, nil, "Cookie: "+other.Binding), "/?loginError=invalid_state")
		// None of it spent the attempt or created anybody: the right browser still gets in.
		if cb := b.callback(t); cb.Status != 302 || cb.Header.Get("Location") != "/" || cookieNamed(cb, "mcp_session") == nil {
			t.Fatalf("the genuine callback after the refused ones: %d %q", cb.Status, cb.Header.Get("Location"))
		}
	})

	t.Run("a wrong or missing iss is refused", func(t *testing.T) {
		for _, c := range []struct {
			name   string
			mutate func(url.Values)
		}{
			{"foreign iss", func(q url.Values) { q.Set("iss", "https://evil.example") }},
			{"no iss", func(q url.Values) { q.Del("iss") }},
		} {
			sub := harness.Unique("iss")
			a := beginIDPLogin(t, s, idp, identityLoginPerson(sub, "Ivo", "mcp-users"), "")
			u, err := url.Parse(a.Back)
			if err != nil {
				t.Fatal(err)
			}
			q := u.Query()
			c.mutate(q)
			u.RawQuery = q.Encode()
			cb := a.Client.Do(t, "GET", u.String(), nil)
			if cb.Status != 302 || cb.Header.Get("Location") != "/?loginError=invalid_state" || cookieNamed(cb, "mcp_session") != nil {
				t.Errorf("%s: %d %q", c.name, cb.Status, cb.Header.Get("Location"))
			}
			if _, _, n := userRow(t, sub); n != 0 {
				t.Errorf("%s: the person was created", c.name)
			}
		}
	})

	t.Run("an unknown state, a bare callback and a provider error are invalid_state", func(t *testing.T) {
		for _, path := range []string{
			"/api/auth/callback?code=c&state=nope",
			"/api/auth/callback",
			"/api/auth/callback?error=access_denied&state=nope",
		} {
			loginErr(t, anon.Do(t, "GET", path, nil), "/?loginError=invalid_state")
		}
	})

	t.Run("a rejected code is invalid_state and audited; a provider outage is idp_unavailable and is not", func(t *testing.T) {
		countFailed := func() int { return len(auditWhere(auditAll(t, s), "auth.login_failed", nil)) }
		before := countFailed()

		// The provider answers the code exchange with an OAuth error (a code it never issued).
		a := beginIDPLogin(t, s, idp, identityLoginPerson(harness.Unique("badcode"), "Bea", "mcp-users"), "")
		u, _ := url.Parse(a.Back)
		q := u.Query()
		q.Set("code", "forged-code")
		u.RawQuery = q.Encode()
		loginErr(t, a.Client.Do(t, "GET", u.String(), nil), "/?loginError=invalid_state")
		failed := auditWhere(auditAll(t, s), "auth.login_failed", func(e auditEntry) bool { return e.Meta["reason"] == "exchange_failed" })
		if len(failed) == 0 || failed[0].ActorID != nil || failed[0].Target != nil || len(failed[0].Meta) != 1 {
			t.Fatalf("exchange_failed audit: %+v", failed)
		}
		if countFailed() != before+1 {
			t.Fatalf("auth.login_failed records: %d, want %d", countFailed(), before+1)
		}

		// The provider's token endpoint is down (a 5xx): not the person's fault, not audited.
		b := beginIDPLogin(t, s, idp, identityLoginPerson(harness.Unique("outage"), "Ben", "mcp-users"), "")
		idp.Down(true)
		cb := b.callback(t)
		idp.Down(false)
		loginErr(t, cb, "/?loginError=idp_unavailable")
		if countFailed() != before+1 {
			t.Fatalf("an outage was audited as a failed login (%d records)", countFailed())
		}
		// The server itself is fine, and sign-in works again.
		s.Answers(t)
		loginViaIDP(t, s, idp, identityLoginPerson(harness.Unique("back"), "Ann", "mcp-users"))
	})

	t.Run("an unexpected failure redirects with loginError=internal, not a JSON 500", func(t *testing.T) {
		execSQL(t, s, `create function public.compat_block() returns trigger language plpgsql as
			$$ begin raise exception 'blocked by the compat suite'; end $$`)
		execSQL(t, s, `create trigger compat_block before insert or update on identity.users
			for each row execute function public.compat_block()`)
		restored := false
		restore := func() {
			if !restored {
				restored = true
				execSQL(t, s, `drop trigger compat_block on identity.users`)
				execSQL(t, s, `drop function public.compat_block()`)
			}
		}
		defer restore()
		sub := harness.Unique("db")
		errorsBefore := logCountFrom(t, s, "error")
		a := beginIDPLogin(t, s, idp, identityLoginPerson(sub, "Dan", "mcp-users"), "")
		loginErr(t, a.callback(t), "/?loginError=internal")
		restore()
		if _, _, n := userRow(t, sub); n != 0 {
			t.Fatal("a person was created although the write failed")
		}
		// The failure is logged at error level or above, without the failure's own message. The
		// record is told apart by being new since before the request, not by its message text.
		recs, _ := logRecords(t, s.Logs(t))
		errs := recordsFrom(recs, "error")
		if len(errs) <= errorsBefore {
			t.Fatalf("no error-level record for the failed callback (%d before, %d now)", errorsBefore, len(errs))
		}
		for _, r := range errs[errorsBefore:] {
			if strings.Contains(mustJSON(t, r), "blocked by the compat suite") {
				t.Fatalf("the error record quotes the failure message: %v", r)
			}
		}
		// Control: once the database accepts writes the same person signs in.
		loginViaIDP(t, s, idp, identityLoginPerson(sub, "Dan", "mcp-users"))
	})

	t.Run("a disabled person is refused with loginError=disabled and the refusal is audited", func(t *testing.T) {
		sub := harness.Unique("off")
		claims := identityLoginPerson(sub, "Olaf", "mcp-users")
		victim := loginViaIDP(t, s, idp, claims)
		id := whoami(t, victim).UserID
		if r := admin.Do(t, "POST", "/api/users/"+id+"/disabled", map[string]bool{"disabled": true}); r.Status != 204 {
			t.Fatalf("disable: %d %s", r.Status, r.Body)
		}
		if r := victim.Do(t, "GET", "/api/auth/me", nil); r.Status != 401 {
			t.Fatalf("the disabled person's session still works: %d", r.Status)
		}
		a := beginIDPLogin(t, s, idp, claims, "")
		loginErr(t, a.callback(t), "/?loginError=disabled")
		got := auditWhere(auditAll(t, s), "auth.login_failed", func(e auditEntry) bool { return ptrIs(e.ActorID, id) })
		if len(got) != 1 || got[0].Meta["reason"] != "disabled" || len(got[0].Meta) != 1 {
			t.Fatalf("audit of the refused login: %+v", got)
		}
		// Control: enabling the person lets them in again; the old session stays dead.
		if r := admin.Do(t, "POST", "/api/users/"+id+"/disabled", map[string]bool{"disabled": false}); r.Status != 204 {
			t.Fatalf("enable: %d", r.Status)
		}
		if r := victim.Do(t, "GET", "/api/auth/me", nil); r.Status != 401 {
			t.Fatalf("the old session came back: %d", r.Status)
		}
		loginViaIDP(t, s, idp, claims)
	})

	t.Run("logout ends the session and is audited; without a session it is still 204", func(t *testing.T) {
		c := loginViaIDP(t, s, idp, identityLoginPerson(harness.Unique("bye"), "Bye", "mcp-users"))
		id := whoami(t, c).UserID
		out := c.Do(t, "POST", "/api/auth/logout", nil)
		if out.Status != 204 || len(out.Body) != 0 {
			t.Fatalf("logout: %d %q", out.Status, out.Body)
		}
		if cl := cookieNamed(out, "mcp_session"); cl == nil || cl.Value != "" || cl.MaxAge >= 0 || cl.Path != "/" {
			t.Fatalf("logout does not clear the cookie: %s", cookieDesc(cl))
		}
		if r := c.Do(t, "GET", "/api/auth/me", nil); r.Status != 401 {
			t.Fatalf("me after logout: %d", r.Status)
		}
		if got := auditWhere(auditAll(t, s), "auth.logout", func(e auditEntry) bool { return ptrIs(e.ActorID, id) }); len(got) != 1 || got[0].Target != nil {
			t.Fatalf("logout audit: %+v", got)
		}
		if r := anon.Do(t, "POST", "/api/auth/logout", nil); r.Status != 204 {
			t.Fatalf("logout without a session: %d", r.Status)
		}
	})

	t.Run("logout-all ends every session of the person (logout-all)", func(t *testing.T) {
		claims := identityLoginPerson(harness.Unique("everywhere"), "Everywhere", "mcp-users")
		first := loginViaIDP(t, s, idp, claims)
		second := loginViaIDP(t, s, idp, claims)
		id := whoami(t, first).UserID
		other := loginViaIDP(t, s, idp, identityLoginPerson(harness.Unique("bystander"), "By", "mcp-users"))
		out := first.Do(t, "POST", "/api/auth/logout-all", nil)
		if out.Status != 204 || len(out.Body) != 0 {
			t.Fatalf("logout-all: %d %q", out.Status, out.Body)
		}
		if cl := cookieNamed(out, "mcp_session"); cl == nil || cl.Value != "" || cl.MaxAge >= 0 {
			t.Fatalf("logout-all does not clear the cookie: %s", cookieDesc(cl))
		}
		for name, c := range map[string]*harness.Client{"first": first, "second": second} {
			if r := c.Do(t, "GET", "/api/auth/me", nil); r.Status != 401 {
				t.Fatalf("%s session after logout-all: %d", name, r.Status)
			}
		}
		if got := whoami(t, other); got.Name != "By" {
			t.Fatalf("another person was signed out: %+v", got)
		}
		if r := anon.Do(t, "POST", "/api/auth/logout-all", nil); r.Status != 401 {
			t.Fatalf("logout-all without a session: %d", r.Status)
		}
		if got := auditWhere(auditAll(t, s), "auth.logout_all", func(e auditEntry) bool { return ptrIs(e.ActorID, id) }); len(got) != 1 {
			t.Fatalf("logout-all audit: %+v", got)
		}
	})

	t.Run("logout-all without the right Origin is refused with csrf and keeps the session", func(t *testing.T) {
		c := loginViaIDP(t, s, idp, identityLoginPerson(harness.Unique("csrfall"), "Ca", "mcp-users"))
		for _, h := range []string{"Origin:", "Origin: https://evil.example"} {
			r := c.Do(t, "POST", "/api/auth/logout-all", nil, h)
			if r.Status != 403 || string(r.Body) != `{"error":{"code":"csrf","message":"cross-origin request rejected"}}` || cookieNamed(r, "mcp_session") != nil {
				t.Fatalf("logout-all with %q: %d %s", h, r.Status, r.Body)
			}
			if got := whoami(t, c); got.Name != "Ca" {
				t.Fatalf("the session changed after the refused logout-all: %+v", got)
			}
		}
	})

	t.Run("logout without the right Origin is refused with csrf and keeps the session", func(t *testing.T) {
		c := loginViaIDP(t, s, idp, identityLoginPerson(harness.Unique("csrflo"), "Cs", "mcp-users"))
		for _, h := range []string{"Origin:", "Origin: https://evil.example"} {
			r := c.Do(t, "POST", "/api/auth/logout", nil, h)
			if r.Status != 403 || string(r.Body) != `{"error":{"code":"csrf","message":"cross-origin request rejected"}}` || cookieNamed(r, "mcp_session") != nil {
				t.Fatalf("logout with %q: %d %s", h, r.Status, r.Body)
			}
			if got := whoami(t, c); got.Name != "Cs" {
				t.Fatalf("the session changed after the refused logout: %+v", got)
			}
		}
		if r := c.Do(t, "POST", "/api/auth/logout", nil); r.Status != 204 {
			t.Fatalf("the genuine logout: %d", r.Status)
		}
		if r := c.Do(t, "GET", "/api/auth/me", nil); r.Status != 401 {
			t.Fatalf("me after the genuine logout: %d", r.Status)
		}
	})

	// Reads data produced by the earlier subtests: it must run as part of this parent test.
	t.Run("the audit log has the documented login records and no secret", func(t *testing.T) {
		entries := auditAll(t, s)
		// The admin of this test signed in with a link. An OIDC login carries the actor and meta.via
		// "oidc" (audit-login-via; 1.x wrote empty meta); other keys are not judged.
		const wantVia = "oidc"
		oidcLogins := auditWhere(entries, "auth.login", func(e auditEntry) bool { return e.Meta["via"] == wantVia })
		if len(oidcLogins) == 0 {
			t.Fatal("no auth.login record of an OIDC login")
		}
		for _, e := range oidcLogins {
			if e.ActorID == nil || e.Target != nil || e.Meta["via"] != wantVia {
				t.Errorf("an OIDC login is recorded with the actor and meta.via=%v: %+v", wantVia, e)
			}
		}
		if links := auditWhere(entries, "auth.login", func(e auditEntry) bool { return e.Meta["via"] == "link" }); len(links) != 1 {
			t.Errorf("link logins: %+v", links)
		}
		notAllowed := auditWhere(entries, "auth.login_failed", func(e auditEntry) bool {
			return e.Meta["reason"] == "not_allowed" && strings.HasPrefix(mustString(e.Meta["sub"]), "outsider")
		})
		if len(notAllowed) != 4 {
			t.Fatalf("not_allowed audit of the outsiders: %+v", notAllowed)
		}
		for _, e := range notAllowed {
			if e.ActorID != nil || e.Target != nil || len(e.Meta) != 2 {
				t.Errorf("not_allowed record: %+v", e)
			}
		}
		all := mustJSON(t, entries)
		for _, secret := range leaked {
			if secret == "" || strings.Contains(all, secret) {
				t.Errorf("the audit log contains a code or a session id (%d chars)", len(secret))
			}
		}
	})
}

// identityCLIToken creates a person (if needed) and an API token for them through the CLI.
func identityCLIToken(t *testing.T, s *harness.Stack, sub string) string {
	t.Helper()
	if r := s.CLI(t, "", "create-user", "--sub", sub, "--name", "Cli "+sub); r.Code != 0 {
		t.Fatalf("create-user: %d %s", r.Code, r.Stderr)
	}
	r := s.CLI(t, "", "create-token", sub, "--name", "cli")
	token := firstLine(r.Stdout)
	if r.Code != 0 || !identityTokenPattern.MatchString(token) {
		t.Fatalf("create-token: %d stdout %q stderr %q", r.Code, harness.Redact(r.Stdout), r.Stderr)
	}
	return token
}

// TestIdentityOIDCFailedCallbackAudit (reference 1.0.1): failed code exchanges at the callback are
// audited (auth.login_failed, reason exchange_failed) at most 20 times per minute per client
// address; past that the callback is still refused with invalid_state, just not recorded, and a
// valid sign-in from the same address still succeeds. Its own stack, which trusts X-Forwarded-For,
// so the address of every scenario here is its own and nothing else shares the counter.
func TestIdentityOIDCFailedCallbackAudit(t *testing.T) {
	idp := fakes.StartIdP(t)
	s := harness.Start(t, harness.Options{OIDC: idp, Env: map[string]string{"TRUST_PROXY": "true"}})
	count := func(action string, keep func(auditEntry) bool) int {
		return len(auditWhere(auditAll(t, s), action, keep))
	}
	exchangeFailed := func() int {
		return count("auth.login_failed", func(e auditEntry) bool { return e.Meta["reason"] == "exchange_failed" })
	}
	// fail sends a callback whose code the provider rejects, from the given client address.
	fail := func(t *testing.T, ip string) {
		t.Helper()
		a := beginIDPLogin(t, s, idp, identityLoginPerson(harness.Unique("badcode"), "Bea", "mcp-users"), "")
		u, err := url.Parse(a.Back)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		q.Set("code", "forged-code")
		u.RawQuery = q.Encode()
		cb := a.Client.Do(t, "GET", u.String(), nil, identityForwarded(ip))
		if cb.Status != 302 || cb.Header.Get("Location") != "/?loginError=invalid_state" || cookieNamed(cb, "mcp_session") != nil {
			t.Fatalf("a rejected code from %s: %d Location %q session cookie %v", ip, cb.Status, cb.Header.Get("Location"), cookieNamed(cb, "mcp_session") != nil)
		}
	}

	ip, other := identityNextIP(), identityNextIP()
	if n := exchangeFailed(); n != 0 {
		t.Fatalf("%d exchange_failed records on a fresh stack", n)
	}
	for i := 1; i <= 20; i++ {
		fail(t, ip)
	}
	if n := exchangeFailed(); n != 20 {
		t.Fatalf("exchange_failed records after 20 failures from one address: %d, want 20", n)
	}

	t.Run("the 21st and later failures from the address are refused but not audited", func(t *testing.T) {
		fail(t, ip)
		fail(t, ip)
		if n := exchangeFailed(); n != 20 {
			t.Errorf("exchange_failed records after 22 failures from one address: %d, want 20", n)
		}
	})

	t.Run("a valid sign-in from that address still succeeds and is audited", func(t *testing.T) {
		sub := harness.Unique("valid")
		loginsBefore := count("auth.login", nil)
		a := beginIDPLogin(t, s, idp, identityLoginPerson(sub, "Val", "mcp-users"), "")
		cb := a.Client.Do(t, "GET", a.Back, nil, identityForwarded(ip))
		if cb.Status != 302 || cb.Header.Get("Location") != "/" || cookieNamed(cb, "mcp_session") == nil {
			t.Fatalf("a valid callback from the address past the limit: %d Location %q session cookie %v", cb.Status, cb.Header.Get("Location"), cookieNamed(cb, "mcp_session") != nil)
		}
		if n := count("auth.login", nil); n != loginsBefore+1 {
			t.Errorf("auth.login records: %d, want %d", n, loginsBefore+1)
		}
		if n := exchangeFailed(); n != 20 {
			t.Errorf("a valid sign-in changed the failure count to %d", n)
		}
	})

	t.Run("the limit is per address: another address is audited", func(t *testing.T) {
		fail(t, other)
		if n := exchangeFailed(); n != 21 {
			t.Errorf("exchange_failed records after a failure from another address: %d, want 21", n)
		}
	})
}

// TestIdentityOIDCProviderDownAtStart runs a stack whose provider is down from the start, with the
// provider-specific settings (group names, scopes, groups claim) and COOKIE_SECURE=true.
func TestIdentityOIDCProviderDownAtStart(t *testing.T) {
	const claim = "https://example.com/groups"
	idp := fakes.StartIdP(t)
	idp.Down(true)
	s := harness.Start(t, harness.Options{OIDC: idp, Env: map[string]string{
		"COOKIE_SECURE":     "true",
		"OIDC_LOGIN_GROUP":  "staff",
		"OIDC_ADMIN_GROUP":  "ops",
		"OIDC_SCOPES":       "openid profile email",
		"OIDC_GROUPS_CLAIM": claim,
	}})
	anon := s.Anonymous()

	t.Run("the server works without the provider: health, MCP with a token", func(t *testing.T) {
		s.Answers(t)
		token := identityCLIToken(t, s, harness.Unique("ops"))
		tools, err := s.MCP(t, token).ListTools(t.Context(), nil)
		if err != nil || len(tools.Tools) != len(mcpExpectedTools(s)) {
			t.Fatalf("tools/list: %v %v", tools, err)
		}
		var m struct {
			OIDC bool `json:"oidc"`
		}
		anon.Do(t, "GET", "/api/auth/methods", nil).JSON(t, "AuthMethods", &m)
		if !m.OIDC {
			t.Fatal("methods.oidc is false although OIDC is configured")
		}
	})

	t.Run("login while the provider is down is idp_unavailable and sets no binding cookie", func(t *testing.T) {
		r := anon.Do(t, "GET", "/api/auth/login?returnTo=/", nil)
		if r.Status != 302 || r.Header.Get("Location") != "/?loginError=idp_unavailable" || len(r.Header.Values("Set-Cookie")) != 0 {
			t.Fatalf("login: %d Location %q, %d Set-Cookie headers", r.Status, r.Header.Get("Location"), len(r.Header.Values("Set-Cookie")))
		}
	})

	idp.Down(false)

	t.Run("once the provider is back, login works: binding cookie is Secure, scopes and claim are configured", func(t *testing.T) {
		a := beginIDPLogin(t, s, idp, fakes.Claims{Sub: harness.Unique("staff"), Name: "Sam", Groups: []string{"staff"}, GroupsClaim: claim}, "/servers")
		b := cookieNamed(a.Start, loginCookieName(true))
		if b == nil || !b.Secure || !b.HttpOnly || b.SameSite != http.SameSiteLaxMode || b.Path != "/api/auth" || b.MaxAge != 600 {
			t.Fatalf("binding cookie: %s", cookieDesc(b))
		}
		reqs := idp.AuthorizeRequests()
		if got := reqs[len(reqs)-1].Get("scope"); got != "openid profile email" {
			t.Fatalf("scope %q, want the configured OIDC_SCOPES", got)
		}
		// A Secure cookie is not sent back over http by the harness's jar: pass it by hand.
		cb := a.Client.Do(t, "GET", a.Back, nil, "Cookie: "+a.Binding)
		if cb.Status != 302 || cb.Header.Get("Location") != "/servers" {
			t.Fatalf("callback: %d %q", cb.Status, cb.Header.Get("Location"))
		}
		sess := identityAssertSessionCookie(t, cb, true, a.Code)
		var me meBody
		a.Client.Do(t, "GET", "/api/auth/me", nil, "Cookie: "+sess.Name+"="+sess.Value).JSON(t, "MeResponse", &me)
		if me.Role != "member" || !slices.Equal(me.Groups, []string{"staff"}) {
			t.Fatalf("me: %+v", me)
		}
	})

	t.Run("OIDC_LOGIN_GROUP, OIDC_ADMIN_GROUP and OIDC_GROUPS_CLAIM decide who gets in", func(t *testing.T) {
		type result struct{ location, role string }
		run := func(c fakes.Claims) result {
			c.Sub, c.Name = harness.Unique("g"), "G"
			a := beginIDPLogin(t, s, idp, c, "")
			cb := a.Client.Do(t, "GET", a.Back, nil, "Cookie: "+a.Binding)
			res := result{location: cb.Header.Get("Location")}
			if sess := cookieNamed(cb, sessionCookieName(true)); sess != nil {
				var me meBody
				a.Client.Do(t, "GET", "/api/auth/me", nil, "Cookie: "+sess.Name+"="+sess.Value).JSON(t, "MeResponse", &me)
				res.role = me.Role
			}
			return res
		}
		for _, c := range []struct {
			name   string
			claims fakes.Claims
			want   result
		}{
			{"the configured admin group", fakes.Claims{Groups: []string{"ops"}, GroupsClaim: claim}, result{"/", "admin"}},
			{"the configured claim only at UserInfo", fakes.Claims{Groups: []string{"staff"}, GroupsClaim: claim, Where: fakes.InUserInfo}, result{"/", "member"}},
			{"the default group name is no longer enough", fakes.Claims{Groups: []string{"mcp-users"}, GroupsClaim: claim}, result{"/?loginError=not_allowed", ""}},
			{"the default admin group name is no longer enough", fakes.Claims{Groups: []string{"mcp-admins"}, GroupsClaim: claim}, result{"/?loginError=not_allowed", ""}},
			{"the right group under the default claim name is ignored", fakes.Claims{Groups: []string{"staff"}}, result{"/?loginError=not_allowed", ""}},
		} {
			if got := run(c.claims); got != c.want {
				t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
			}
		}
	})

	t.Run("a link sign-in sets a Secure session cookie", func(t *testing.T) {
		sub := identityPerson(t, s, "link")
		code := identityLinkFor(t, s, sub)
		resp := anon.Do(t, "POST", "/api/auth/link", map[string]string{"code": code})
		if resp.Status != 204 {
			t.Fatalf("link: %d %s", resp.Status, resp.Body)
		}
		sess := identityAssertSessionCookie(t, resp, true, code)
		// Only the name of the stack's setting opens the session (the Go client does not send a
		// Secure cookie over http, so the Cookie header is written by hand).
		me := func(name string) int {
			return s.Anonymous().Do(t, "GET", "/api/auth/me", nil, "Cookie: "+name+"="+sess.Value).Status
		}
		// __Host-mcp_session, which a browser accepts only with Secure, Path=/ and no Domain; the raw
		// header is checked, since a browser drops a prefixed cookie that breaks the rule. The old
		// name is not read with COOKIE_SECURE on.
		var raw string
		for _, line := range resp.Header.Values("Set-Cookie") {
			if strings.HasPrefix(line, "__Host-mcp_session=") {
				raw = line
			}
		}
		if !strings.Contains(raw, "; Secure") || !strings.Contains(raw, "; Path=/;") || strings.Contains(strings.ToLower(raw), "domain=") {
			t.Errorf("session Set-Cookie without Secure, Path=/ or with Domain: %d chars, flags %q", len(raw), cookieDesc(sess))
		}
		if got := me("__Host-mcp_session"); got != 200 {
			t.Errorf("/me with __Host-mcp_session: %d, want 200", got)
		}
		if got := me("mcp_session"); got != 401 {
			t.Errorf("/me with the old name mcp_session: %d, want 401", got)
		}
		out := s.Anonymous().Do(t, "POST", "/api/auth/logout", nil, "Cookie: __Host-mcp_session="+sess.Value)
		if cl := cookieNamed(out, "__Host-mcp_session"); out.Status != 204 || cl == nil || cl.MaxAge >= 0 || !cl.Secure || cl.Path != "/" {
			t.Errorf("logout: %d, clearing cookie %s", out.Status, cookieDesc(cl))
		}
	})
}

var identityIPSeq atomic.Int32

// identityMaxIPs is how many distinct addresses identityNextIP can produce: the benchmarking block
// 198.18.0.0/15 (RFC 2544), 2^17 addresses, which no real client uses.
const identityMaxIPs = 1 << 17

// identityNextIP is a client address no other scenario uses; the stack trusts X-Forwarded-For, so each
// scenario gets its own failure budget. It panics before it would produce an invalid or repeated
// address (the test binary asks for tens of them, nowhere near the limit).
func identityNextIP() string {
	n := int(identityIPSeq.Add(1))
	if n >= identityMaxIPs {
		panic(fmt.Sprintf("identityNextIP: %d addresses handed out, the range 198.18.0.0/15 is used up", n))
	}
	return fmt.Sprintf("198.%d.%d.%d", 18+n>>16, n>>8&255, n&255)
}

func identityForwarded(ip string) string { return "X-Forwarded-For: " + ip }

// identityLinkFor issues a sign-in link for an existing person through the CLI and returns the code. The
// link's exact form is asserted in its own scenario.
func identityLinkFor(t *testing.T, s *harness.Stack, sub string) string {
	t.Helper()
	r := s.CLI(t, "", "login-link", sub)
	if r.Code != 0 {
		t.Fatalf("login-link %s: %d %s", sub, r.Code, r.Stderr)
	}
	_, code, ok := strings.Cut(strings.TrimSpace(r.Stdout), "#link=")
	if !ok {
		t.Fatalf("login-link %s: no code in %q", sub, harness.Redact(r.Stdout))
	}
	return code
}

// identityPerson creates a member and returns the sub.
func identityPerson(t *testing.T, s *harness.Stack, prefix string) string {
	t.Helper()
	sub := harness.Unique(prefix)
	if r := s.CLI(t, "", "create-user", "--sub", sub, "--name", "P "+sub); r.Code != 0 {
		t.Fatalf("create-user: %d %s", r.Code, r.Stderr)
	}
	return sub
}

func identityUserID(t *testing.T, s *harness.Stack, sub string) string {
	t.Helper()
	var id string
	if err := s.DB.QueryRow(t.Context(), `select id::text from identity.users where oidc_sub = $1`, sub).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func identityPostLink(t *testing.T, c *harness.Client, code string, hdr ...string) harness.Response {
	t.Helper()
	return c.Do(t, "POST", "/api/auth/link", map[string]string{"code": code}, hdr...)
}

// identityMCPInitialize sends a raw initialize request with a Bearer token.
func identityMCPInitialize(t *testing.T, c *harness.Client, token string, hdr ...string) harness.Response {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"compat","version":"1"}}}`
	hdr = append([]string{"Authorization: Bearer " + token, "Content-Type: application/json", "Accept: application/json, text/event-stream"}, hdr...)
	return c.Do(t, "POST", "/mcp", body, hdr...)
}

func identityRandomLinkCode() string { return "ll_" + strings.Repeat("A", 11) + harness.Unique("")[1:] }

const (
	identityUnauthenticated = "unauthenticated|sign in required"
	identityInvalidLink     = "invalid_link|the link is invalid or has expired"
)

// TestIdentityNoOIDC runs the scenarios of a server without OIDC on one stack that trusts
// X-Forwarded-For (so every scenario has its own client address and failure budget): links,
// sessions, tokens, people, the rate limits and the housekeeping at start. The rate-limit and
// restart scenarios come last.
func TestIdentityNoOIDC(t *testing.T) {
	s := harness.Start(t, harness.Options{Env: map[string]string{"TRUST_PROXY": "true"}})
	anon := s.Anonymous()
	admin := s.Admin(t)
	var leaked []string // link codes, tokens and session ids: none may reach the audit log or the app log

	t.Run("methods say oidc is off and login points back to the UI", func(t *testing.T) {
		r := anon.Do(t, "GET", "/api/auth/methods", nil)
		var m struct {
			OIDC bool `json:"oidc"`
		}
		r.JSON(t, "AuthMethods", &m)
		if r.Status != 200 || m.OIDC || string(r.Body) != authMethodsBody(false) {
			t.Fatalf("methods: %d %s", r.Status, r.Body)
		}
		l := anon.Do(t, "GET", "/api/auth/login?returnTo=/servers", nil)
		if l.Status != 302 || l.Header.Get("Location") != "/?loginError=oidc_not_configured" || len(l.Header.Values("Set-Cookie")) != 0 {
			t.Fatalf("login: %d Location %q, %d Set-Cookie headers", l.Status, l.Header.Get("Location"), len(l.Header.Values("Set-Cookie")))
		}
	})

	t.Run("the CLI link has the documented form, is stored only as its SHA-256 and lives 15 minutes", func(t *testing.T) {
		sub := identityPerson(t, s, "form")
		r := s.CLI(t, "", "login-link", sub)
		line := strings.TrimSuffix(r.Stdout, "\n")
		code, ok := strings.CutPrefix(line, s.BaseURL+"/login#link=")
		if r.Code != 0 || !ok || !identityLinkCodePattern.MatchString(code) || r.Stderr != "" || strings.Count(r.Stdout, "\n") != 1 {
			t.Fatalf("login-link: code %d stdout %q stderr %q", r.Code, harness.Redact(r.Stdout), r.Stderr)
		}
		leaked = append(leaked, code)
		id := identityUserID(t, s, sub)
		var hash string
		var ttl bool
		if err := s.DB.QueryRow(t.Context(), `select code_hash, expires_at - created_at = interval '15 minutes'
			from identity.login_links where user_id = $1::uuid`, id).Scan(&hash, &ttl); err != nil {
			t.Fatal(err)
		}
		if hash != sha256hex(code) || !ttl {
			t.Fatalf("stored hash matches sha256(code) %v, lifetime is 15 minutes %v", hash == sha256hex(code), ttl)
		}
		if n := countSQL(t, s, `select count(*) from identity.login_links l where position($1 in l::text) > 0`, code); n != 0 {
			t.Fatal("the raw code is stored")
		}
		// Control: a person that does not exist, a disabled one, and a missing argument.
		if r := s.CLI(t, "", "login-link", harness.Unique("nobody")); r.Code != 1 || !strings.HasPrefix(r.Stderr, "error:") {
			t.Errorf("unknown person: %d %q", r.Code, r.Stderr)
		}
		if r := s.CLI(t, "", "login-link"); r.Code != 2 {
			t.Errorf("no sub: %d %q", r.Code, r.Stderr)
		}
	})

	t.Run("a valid code signs in: 204, cookie flags, /me; last_login_at moves, role and groups stay", func(t *testing.T) {
		sub := identityPerson(t, s, "valid")
		id := identityUserID(t, s, sub)
		var groupsBefore []string
		var roleBefore, nameBefore string
		var emailBefore *string
		var loginBefore time.Time
		q := `select groups, role, last_login_at, name, email from identity.users where id = $1::uuid`
		if err := s.DB.QueryRow(t.Context(), q, id).Scan(&groupsBefore, &roleBefore, &loginBefore, &nameBefore, &emailBefore); err != nil {
			t.Fatal(err)
		}
		code := identityLinkFor(t, s, sub)
		c := s.Anonymous()
		r := identityPostLink(t, c, code, identityForwarded(identityNextIP()))
		if r.Status != 204 || len(r.Body) != 0 {
			t.Fatalf("link: %d %q", r.Status, r.Body)
		}
		leaked = append(leaked, code, identityAssertSessionCookie(t, r, false, code).Value)
		me := whoami(t, c)
		if me.UserID != id || me.Role != "member" || !slices.Equal(me.Groups, []string{"mcp-users"}) {
			t.Fatalf("me: %+v", me)
		}
		var groupsAfter []string
		var roleAfter, nameAfter string
		var emailAfter *string
		var loginAfter time.Time
		if err := s.DB.QueryRow(t.Context(), q, id).Scan(&groupsAfter, &roleAfter, &loginAfter, &nameAfter, &emailAfter); err != nil {
			t.Fatal(err)
		}
		if nameAfter != nameBefore || (emailAfter == nil) != (emailBefore == nil) || (emailAfter != nil && *emailAfter != *emailBefore) {
			t.Fatalf("name or e-mail changed: %q/%v -> %q/%v", nameBefore, emailBefore, nameAfter, emailAfter)
		}
		if !loginAfter.After(loginBefore) || !slices.Equal(groupsAfter, groupsBefore) || roleAfter != roleBefore {
			t.Fatalf("last_login_at %v -> %v, groups %v -> %v, role %q -> %q", loginBefore, loginAfter, groupsBefore, groupsAfter, roleBefore, roleAfter)
		}
		if n := countSQL(t, s, `select count(*) from identity.login_links where user_id = $1::uuid`, id); n != 0 {
			t.Fatalf("the used link is still stored (%d rows)", n)
		}
		// A person made by the CLI with --admin is an admin and sees admin routes.
		if r := admin.Do(t, "GET", "/api/users", nil); r.Status != 200 {
			t.Fatalf("admin: %d", r.Status)
		}
	})

	t.Run("a used, an expired, an unknown and a malformed code are indistinguishable", func(t *testing.T) {
		sub := identityPerson(t, s, "indist")
		id := identityUserID(t, s, sub)
		failedBefore := len(auditWhere(auditAll(t, s), "auth.login_failed", nil))

		used := identityLinkFor(t, s, sub)
		if r := identityPostLink(t, s.Anonymous(), used, identityForwarded(identityNextIP())); r.Status != 204 {
			t.Fatalf("first use: %d", r.Status)
		}
		expired := identityLinkFor(t, s, sub)
		execSQL(t, s, `update identity.login_links set expires_at = now() - interval '1 second' where user_id = $1::uuid`, id)
		leaked = append(leaked, used, expired)

		type probe struct {
			name, code string
		}
		probes := []probe{
			{"used", used},
			{"expired", expired},
			{"unknown", "ll_" + strings.Repeat("Z", 43)},
			{"no ll_ mark", strings.Repeat("a", 46)},
			{"100 characters, not a code", "ll_" + strings.Repeat("a", 97)},
		}
		var ref harness.Response
		for i, p := range probes {
			r := identityPostLink(t, s.Anonymous(), p.code, identityForwarded(identityNextIP()))
			if r.Status != 401 || errorCode(t, r) != identityInvalidLink || len(r.Header.Values("Set-Cookie")) != 0 {
				t.Errorf("%s: %d %s, %d Set-Cookie headers", p.name, r.Status, r.Body, len(r.Header.Values("Set-Cookie")))
			}
			if i == 0 {
				ref = r
			} else if string(r.Body) != string(ref.Body) || r.Status != ref.Status {
				t.Errorf("%s answers differently from the used code: %d %s vs %d %s", p.name, r.Status, r.Body, ref.Status, ref.Body)
			}
		}
		// Only a link that was consumed and then refused (the expired one) is audited, with the person.
		got := auditWhere(auditAll(t, s), "auth.login_failed", nil)
		if len(got) != failedBefore+1 || len(got) == 0 || got[0].Meta["reason"] != "invalid_link" || !ptrIs(got[0].ActorID, id) || got[0].Target != nil || len(got[0].Meta) != 1 {
			t.Fatalf("audit of the refused links: %d records (before %d): %+v", len(got), failedBefore, got)
		}
		if n := countSQL(t, s, `select count(*) from identity.login_links where user_id = $1::uuid`, id); n != 0 {
			t.Fatal("the expired link was not consumed")
		}
	})

	t.Run("expiry is the stored expires_at: just inside works, just past does not", func(t *testing.T) {
		sub := identityPerson(t, s, "expiry")
		id := identityUserID(t, s, sub)
		inside := identityLinkFor(t, s, sub)
		execSQL(t, s, `update identity.login_links set expires_at = now() + interval '1 minute' where user_id = $1::uuid`, id)
		if r := identityPostLink(t, s.Anonymous(), inside, identityForwarded(identityNextIP())); r.Status != 204 {
			t.Fatalf("a link with a minute left: %d %s", r.Status, r.Body)
		}
		past := identityLinkFor(t, s, sub)
		execSQL(t, s, `update identity.login_links set expires_at = now() - interval '1 second' where user_id = $1::uuid`, id)
		if r := identityPostLink(t, s.Anonymous(), past, identityForwarded(identityNextIP())); r.Status != 401 || errorCode(t, r) != identityInvalidLink {
			t.Fatalf("an expired link: %d %s", r.Status, r.Body)
		}
		leaked = append(leaked, inside, past)
	})

	t.Run("a person has one live link: a new one replaces the earlier one", func(t *testing.T) {
		sub := identityPerson(t, s, "one")
		id := identityUserID(t, s, sub)
		first, second := identityLinkFor(t, s, sub), identityLinkFor(t, s, sub)
		leaked = append(leaked, first, second)
		if n := countSQL(t, s, `select count(*) from identity.login_links where user_id = $1::uuid`, id); n != 1 {
			t.Fatalf("%d links stored for one person", n)
		}
		if r := identityPostLink(t, s.Anonymous(), first, identityForwarded(identityNextIP())); r.Status != 401 || errorCode(t, r) != identityInvalidLink {
			t.Fatalf("the replaced link: %d %s", r.Status, r.Body)
		}
		if r := identityPostLink(t, s.Anonymous(), second, identityForwarded(identityNextIP())); r.Status != 204 {
			t.Fatalf("the new link: %d %s", r.Status, r.Body)
		}
		// Another person's link is untouched by it.
		other := identityPerson(t, s, "other")
		otherCode := identityLinkFor(t, s, other)
		identityLinkFor(t, s, sub)
		if r := identityPostLink(t, s.Anonymous(), otherCode, identityForwarded(identityNextIP())); r.Status != 204 {
			t.Fatalf("another person's link: %d", r.Status)
		}
		leaked = append(leaked, otherCode)
		if got := auditWhere(auditAll(t, s), "auth.link_issued", func(e auditEntry) bool { return ptrIs(e.Target, id) }); len(got) != 3 || got[0].ActorID != nil || len(got[0].Meta) != 0 {
			t.Fatalf("auth.link_issued records for the person: %+v", got)
		}
	})

	t.Run("a disabled person's link is refused with 403 disabled and audited", func(t *testing.T) {
		sub := identityPerson(t, s, "dis")
		id := identityUserID(t, s, sub)
		code := identityLinkFor(t, s, sub)
		leaked = append(leaked, code)
		execSQL(t, s, `update identity.users set disabled = true where id = $1::uuid`, id)
		r := identityPostLink(t, s.Anonymous(), code, identityForwarded(identityNextIP()))
		if r.Status != 403 || errorCode(t, r) != "disabled|account is disabled" || len(r.Header.Values("Set-Cookie")) != 0 {
			t.Fatalf("disabled: %d %s", r.Status, r.Body)
		}
		got := auditWhere(auditAll(t, s), "auth.login_failed", func(e auditEntry) bool { return ptrIs(e.ActorID, id) })
		if len(got) != 1 || got[0].Meta["reason"] != "disabled" || len(got[0].Meta) != 1 {
			t.Fatalf("audit: %+v", got)
		}
		// The CLI issues no link for them either (exit 1), nor re-provisions them.
		if r := s.CLI(t, "", "login-link", sub); r.Code != 1 || !strings.HasPrefix(r.Stderr, "error:") {
			t.Errorf("login-link for a disabled person: %d %q", r.Code, r.Stderr)
		}
		if r := s.CLI(t, "", "create-user", "--sub", sub, "--name", "x"); r.Code != 1 {
			t.Errorf("create-user for a disabled person: %d %q", r.Code, r.Stderr)
		}
		// Control: enabled again, a new link works.
		execSQL(t, s, `update identity.users set disabled = false where id = $1::uuid`, id)
		if r := identityPostLink(t, s.Anonymous(), identityLinkFor(t, s, sub), identityForwarded(identityNextIP())); r.Status != 204 {
			t.Fatalf("after enabling: %d", r.Status)
		}
	})

	t.Run("a malformed body is 422 and does not spend the code", func(t *testing.T) {
		sub := identityPerson(t, s, "body")
		code := identityLinkFor(t, s, sub)
		leaked = append(leaked, code)
		for name, body := range map[string]any{
			"no code":           map[string]string{},
			"empty code":        map[string]string{"code": ""},
			"101 characters":    map[string]string{"code": "ll_" + strings.Repeat("a", 98)},
			"a number":          map[string]int{"code": 5},
			"not an object":     []string{code},
			"null":              nil,
			"a string for json": "nope",
		} {
			r := s.Anonymous().Do(t, "POST", "/api/auth/link", body, identityForwarded(identityNextIP()))
			if r.Status != 422 {
				t.Errorf("%s: %d %s", name, r.Status, r.Body)
			}
		}
		// Unknown fields are ignored: a decided rule (the request bodies are a whitelist of fields,
		// extra ones are stripped, not refused), so this still signs in. Only this endpoint is pinned.
		r := s.Anonymous().Do(t, "POST", "/api/auth/link", map[string]string{"code": code, "extra": "x"}, identityForwarded(identityNextIP()))
		if r.Status != 204 {
			t.Fatalf("the code was spent by refused bodies (or extra fields are refused): %d %s", r.Status, r.Body)
		}
	})

	t.Run("a cross-origin or originless link request is refused and does not spend the code", func(t *testing.T) {
		sub := identityPerson(t, s, "csrf")
		code := identityLinkFor(t, s, sub)
		leaked = append(leaked, code)
		for _, h := range []string{"Origin:", "Origin: https://evil.example"} {
			r := identityPostLink(t, s.Anonymous(), code, h)
			if r.Status != 403 || errorCode(t, r) != "csrf|cross-origin request rejected" {
				t.Errorf("%q: %d %s", h, r.Status, r.Body)
			}
		}
		if r := identityPostLink(t, s.Anonymous(), code, identityForwarded(identityNextIP())); r.Status != 204 {
			t.Fatalf("the code was spent: %d", r.Status)
		}
	})

	t.Run("a successful link sign-in ends the session it replaces; a rejected link leaves it alone", func(t *testing.T) {
		ann, bob := identityPerson(t, s, "ann"), identityPerson(t, s, "bob")
		annClient := s.Anonymous()
		annCode := identityLinkFor(t, s, ann)
		old := identityPostLink(t, annClient, annCode, identityForwarded(identityNextIP()))
		oldCookie := identityAssertSessionCookie(t, old, false, annCode)
		leaked = append(leaked, annCode, oldCookie.Value)

		rejected := identityPostLink(t, annClient, identityRandomLinkCode(), identityForwarded(identityNextIP()))
		if rejected.Status != 401 || len(rejected.Header.Values("Set-Cookie")) != 0 {
			t.Fatalf("rejected link: %d, %d Set-Cookie headers", rejected.Status, len(rejected.Header.Values("Set-Cookie")))
		}
		if me := whoami(t, annClient); me.UserID != identityUserID(t, s, ann) {
			t.Fatalf("a rejected link changed the session: %+v", me)
		}

		bobCode := identityLinkFor(t, s, bob)
		replaced := identityPostLink(t, annClient, bobCode, identityForwarded(identityNextIP()))
		newCookie := identityAssertSessionCookie(t, replaced, false, bobCode)
		leaked = append(leaked, bobCode, newCookie.Value)
		if oldCookie.Value == newCookie.Value {
			t.Fatal("the session id did not change")
		}
		// The jar now holds bob's cookie; the old one is dead when sent by hand.
		if r := s.Anonymous().Do(t, "GET", "/api/auth/me", nil, "Cookie: mcp_session="+oldCookie.Value); r.Status != 401 {
			t.Fatalf("the replaced session still works: %d", r.Status)
		}
		if me := whoami(t, annClient); me.UserID != identityUserID(t, s, bob) {
			t.Fatalf("the new session is not bob's: %+v", me)
		}
		// The replaced session's end is a logout in the audit log.
		if got := auditWhere(auditAll(t, s), "auth.logout", func(e auditEntry) bool { return ptrIs(e.ActorID, identityUserID(t, s, ann)) }); len(got) != 1 {
			t.Fatalf("auth.logout records of the replaced session: %+v", got)
		}
	})

	t.Run("two concurrent redemptions of one code create exactly one session", func(t *testing.T) {
		sub := identityPerson(t, s, "race")
		id := identityUserID(t, s, sub)
		code := identityLinkFor(t, s, sub)
		leaked = append(leaked, code)
		statuses := make([]int, 2)
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i := range statuses {
			wg.Add(1)
			go func() { // plain net/http: Client.Do may call t.Fatalf, which must not run off the test goroutine
				defer wg.Done()
				statuses[i], errs[i] = rawPostLink(s.BaseURL, code, identityNextIP())
			}()
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatalf("concurrent redemption: %v", err)
			}
		}
		slices.Sort(statuses)
		if statuses[0] != 204 || statuses[1] != 401 {
			t.Fatalf("statuses %v, want one 204 and one 401", statuses)
		}
		if n := countSQL(t, s, `select count(*) from identity.sessions where user_id = $1::uuid`, id); n != 1 {
			t.Fatalf("%d sessions", n)
		}
	})

	t.Run("a session ends after 12 hours idle and at its absolute 30 days", func(t *testing.T) {
		newSession := func() (*harness.Client, string) {
			sub := identityPerson(t, s, "sess")
			code := identityLinkFor(t, s, sub)
			c := s.Anonymous()
			leaked = append(leaked, identityAssertSessionCookie(t, identityPostLink(t, c, code, identityForwarded(identityNextIP())), false, code).Value, code)
			return c, identityUserID(t, s, sub)
		}
		status := func(c *harness.Client) int { return c.Do(t, "GET", "/api/auth/me", nil).Status }

		// The stored lifetime: 30 days from creation, last seen at creation.
		c, id := newSession()
		var lifetime, seen bool
		if err := s.DB.QueryRow(t.Context(), `select expires_at - created_at = interval '30 days', last_seen_at = created_at
			from identity.sessions where user_id = $1::uuid`, id).Scan(&lifetime, &seen); err != nil || !lifetime || !seen {
			t.Fatalf("session row: lifetime 30 days %v, last seen at creation %v (%v)", lifetime, seen, err)
		}

		// Idle: 11 h 59 min is alive (and the use moves last_seen_at to now), 12 h 1 min is dead.
		execSQL(t, s, `update identity.sessions set last_seen_at = now() - interval '11 hours 59 minutes' where user_id = $1::uuid`, id)
		if got := status(c); got != 200 {
			t.Fatalf("idle 11h59m: %d", got)
		}
		var fresh bool
		if err := s.DB.QueryRow(t.Context(), `select last_seen_at > now() - interval '1 minute' from identity.sessions where user_id = $1::uuid`, id).Scan(&fresh); err != nil || !fresh {
			t.Fatalf("the use did not move last_seen_at to now (%v)", err)
		}
		execSQL(t, s, `update identity.sessions set last_seen_at = now() - interval '12 hours 1 minute' where user_id = $1::uuid`, id)
		if got := status(c); got != 401 {
			t.Fatalf("idle 12h01m: %d", got)
		}
		if got := status(c); got != 401 {
			t.Fatalf("a dead session came back: %d", got)
		}

		// Absolute: created 29 d 23 h 59 min ago is alive even though it was used a minute ago,
		// created 30 d 1 min ago is dead although it was just used.
		c, id = newSession()
		execSQL(t, s, `update identity.sessions set created_at = now() - interval '29 days 23 hours 59 minutes',
			expires_at = now() - interval '29 days 23 hours 59 minutes' + interval '30 days' where user_id = $1::uuid`, id)
		if got := status(c); got != 200 {
			t.Fatalf("age 29d23h59m: %d", got)
		}
		execSQL(t, s, `update identity.sessions set created_at = now() - interval '30 days 1 minute',
			expires_at = now() - interval '30 days 1 minute' + interval '30 days' where user_id = $1::uuid`, id)
		if got := status(c); got != 401 {
			t.Fatalf("age 30d01m: %d", got)
		}
	})

	// --- API tokens ---

	// A token works on /mcp only; the refusal of a token on /api/** (six endpoints, also next to a
	// valid cookie) is TestPlatformBearerNeverOpensTheWebAPI.
	t.Run("an sk_ token: shape, stored only as SHA-256, listed without its value, works on /mcp", func(t *testing.T) {
		owner := s.Member(t, identityPerson(t, s, "tok"))
		made := owner.Do(t, "POST", "/api/tokens", map[string]string{"name": "laptop"})
		var created struct{ ID, Prefix, Token string }
		made.JSON(t, "CreateTokenResponse", &created)
		if made.Status != 201 || !identityTokenPattern.MatchString(created.Token) || created.Prefix != created.Token[:10] {
			t.Fatalf("create: %d id %q prefix %q token %q", made.Status, created.ID, created.Prefix, harness.Redact(created.Token))
		}
		leaked = append(leaked, created.Token)

		var hash string
		var name, prefix string
		if err := s.DB.QueryRow(t.Context(), `select hash, name, prefix from identity.tokens where id = $1::uuid`, created.ID).Scan(&hash, &name, &prefix); err != nil {
			t.Fatal(err)
		}
		if hash != sha256hex(created.Token) || name != "laptop" || prefix != created.Prefix {
			t.Fatalf("stored: hash is sha256 hex of the token %v, name %q, prefix %q", hash == sha256hex(created.Token), name, prefix)
		}
		if n := countSQL(t, s, `select count(*) from identity.tokens t where position($1 in t::text) > 0`, created.Token); n != 0 {
			t.Fatal("the raw token is stored")
		}

		list := func() []struct {
			ID, Name, Prefix string
			LastUsedAt       *string
			RevokedAt        *string
		} {
			r := owner.Do(t, "GET", "/api/tokens", nil)
			var out []struct {
				ID, Name, Prefix string
				LastUsedAt       *string
				RevokedAt        *string
			}
			r.JSON(t, "TokenSummary[]", &out)
			if strings.Contains(string(r.Body), created.Token) {
				t.Fatal("the list carries the token value")
			}
			return out
		}
		before := list()
		if len(before) != 1 || before[0].ID != created.ID || before[0].Name != "laptop" || before[0].Prefix != created.Prefix || before[0].LastUsedAt != nil || before[0].RevokedAt != nil {
			t.Fatalf("list before use: %+v", before)
		}
		tools, err := s.MCP(t, created.Token).ListTools(t.Context(), nil)
		if err != nil || len(tools.Tools) != len(mcpExpectedTools(s)) {
			t.Fatalf("tools/list with the token: %v %v", tools, err)
		}
		if after := list(); len(after) != 1 || after[0].LastUsedAt == nil {
			t.Fatalf("lastUsedAt stays null after use: %+v", after)
		}
		if r := identityMCPInitialize(t, anon, created.Token, identityForwarded(identityNextIP())); r.Status != 200 || !strings.Contains(string(r.Body), `"serverInfo"`) {
			t.Fatalf("raw initialize: %d %.200s", r.Status, r.Body)
		}
		// Names: 1..100 characters.
		for name, body := range map[string]any{"missing": map[string]string{}, "empty": map[string]string{"name": ""}, "101 characters": map[string]string{"name": strings.Repeat("n", 101)}} {
			if r := owner.Do(t, "POST", "/api/tokens", body); r.Status != 422 {
				t.Errorf("name %s: %d %s", name, r.Status, r.Body)
			}
		}
		if r := owner.Do(t, "POST", "/api/tokens", map[string]string{"name": strings.Repeat("n", 100)}); r.Status != 201 {
			t.Errorf("name of 100 characters: %d", r.Status)
		}
		// Without a session there is no list and no creation.
		if r := anon.Do(t, "GET", "/api/tokens", nil); r.Status != 401 || errorCode(t, r) != identityUnauthenticated {
			t.Errorf("anonymous list: %d %s", r.Status, r.Body)
		}
	})

	t.Run("a revoked token is refused; revoking is idempotent, audited once, and limited to the owner (or an admin)", func(t *testing.T) {
		ownerSub := identityPerson(t, s, "rev")
		otherSub := identityPerson(t, s, "rev2")
		owner, other := s.Member(t, ownerSub), s.Member(t, otherSub)
		token := owner.Token(t, "laptop")
		leaked = append(leaked, token)
		var list []struct{ ID string }
		owner.Do(t, "GET", "/api/tokens", nil).JSON(t, "TokenSummary[]", &list)
		if len(list) != 1 {
			t.Fatalf("token list: %+v", list)
		}
		id := list[0].ID
		if _, err := s.MCP(t, token).ListTools(t.Context(), nil); err != nil {
			t.Fatalf("the token before revoking: %v", err)
		}

		// Someone else's token: 404, as an unknown one; unknown (404), not a uuid (404).
		if r := other.Do(t, "DELETE", "/api/tokens/"+id, nil); r.Status != 404 || errorCode(t, r) != "not_found|token not found" {
			t.Errorf("another member revokes: %d %s", r.Status, r.Body)
		}
		for _, path := range []string{"/api/tokens/5b4d9c0e-0000-4000-8000-000000000000", "/api/tokens/not-a-uuid"} {
			if r := owner.Do(t, "DELETE", path, nil); r.Status != 404 || errorCode(t, r) != "not_found|token not found" {
				t.Errorf("DELETE %s: %d %s", path, r.Status, r.Body)
			}
		}
		if r := identityMCPInitialize(t, anon, token, identityForwarded(identityNextIP())); r.Status != 200 {
			t.Fatalf("the token after the refused revocations: %d", r.Status)
		}

		if r := owner.Do(t, "DELETE", "/api/tokens/"+id, nil); r.Status != 204 || len(r.Body) != 0 {
			t.Fatalf("revoke: %d %q", r.Status, r.Body)
		}
		ip := identityNextIP()
		bad := identityMCPInitialize(t, anon, token, identityForwarded(ip))
		if bad.Status != 401 || errorCode(t, bad) != "invalid_token|invalid token" || bad.Header.Get("Www-Authenticate") != mcpChallenge(s, "invalid_token", "") {
			t.Fatalf("revoked token: %d %v %s", bad.Status, bad.Header, bad.Body)
		}
		var after []struct {
			ID        string
			RevokedAt *string
		}
		owner.Do(t, "GET", "/api/tokens", nil).JSON(t, "TokenSummary[]", &after)
		if len(after) != 1 || after[0].RevokedAt == nil {
			t.Fatalf("the revoked token is not listed as revoked: %+v", after)
		}
		if r := owner.Do(t, "DELETE", "/api/tokens/"+id, nil); r.Status != 204 {
			t.Fatalf("revoking twice: %d", r.Status)
		}
		ownerID := identityUserID(t, s, ownerSub)
		got := auditWhere(auditAll(t, s), "token.revoke", func(e auditEntry) bool { return ptrIs(e.Target, id) })
		if len(got) != 1 || !ptrIs(got[0].ActorID, ownerID) || len(got[0].Meta) != 0 {
			t.Fatalf("token.revoke audit: %+v", got)
		}
		created := auditWhere(auditAll(t, s), "token.create", func(e auditEntry) bool { return ptrIs(e.Target, id) })
		if len(created) != 1 || !ptrIs(created[0].ActorID, ownerID) || len(created[0].Meta) != 3 || created[0].Meta["name"] != "laptop" || created[0].Meta["prefix"] != token[:10] {
			t.Fatalf("token.create audit: %+v", created)
		}

		// An admin may revoke anyone's token.
		second := other.Token(t, "phone")
		leaked = append(leaked, second)
		var otherList []struct{ ID string }
		other.Do(t, "GET", "/api/tokens", nil).JSON(t, "TokenSummary[]", &otherList)
		if len(otherList) != 1 {
			t.Fatalf("the other member's token list: %+v", otherList)
		}
		// An admin lists a member's tokens, without values; a member may not.
		otherID := identityUserID(t, s, otherSub)
		var seen []struct {
			ID   string
			Name string
		}
		r := admin.Do(t, "GET", "/api/users/"+otherID+"/tokens", nil)
		r.JSON(t, "TokenSummary[]", &seen)
		if r.Status != 200 || len(seen) != 1 || seen[0].ID != otherList[0].ID || seen[0].Name != "phone" || strings.Contains(string(r.Body), second) {
			t.Fatalf("admin lists a member's tokens: %d %s", r.Status, r.Body)
		}
		if r := other.Do(t, "GET", "/api/users/"+otherID+"/tokens", nil); r.Status != 403 || errorCode(t, r) != "forbidden|admin only" {
			t.Errorf("a member lists tokens: %d %s", r.Status, r.Body)
		}
		if r := admin.Do(t, "GET", "/api/users/5b4d9c0e-0000-4000-8000-000000000000/tokens", nil); r.Status != 404 || errorCode(t, r) != "not_found|user not found" {
			t.Errorf("admin lists an unknown person's tokens: %d %s", r.Status, r.Body)
		}
		if r := admin.Do(t, "DELETE", "/api/tokens/"+otherList[0].ID, nil); r.Status != 204 {
			t.Fatalf("admin revokes a member's token: %d", r.Status)
		}
		if r := identityMCPInitialize(t, anon, second, identityForwarded(identityNextIP())); r.Status != 401 {
			t.Fatalf("the token an admin revoked: %d", r.Status)
		}
	})

	// --- People ---

	t.Run("disabling a person ends their sessions, tokens and links at once; enabling brings back no token", func(t *testing.T) {
		sub := identityPerson(t, s, "victim")
		victim := s.Member(t, sub)
		id := whoami(t, victim).UserID
		token := victim.Token(t, "laptop")
		pending := identityLinkFor(t, s, sub)
		leaked = append(leaked, token, pending)
		if r := identityMCPInitialize(t, anon, token, identityForwarded(identityNextIP())); r.Status != 200 {
			t.Fatalf("the token before: %d", r.Status)
		}

		off := admin.Do(t, "POST", "/api/users/"+id+"/disabled", map[string]bool{"disabled": true})
		if off.Status != 204 || len(off.Body) != 0 {
			t.Fatalf("disable: %d %q", off.Status, off.Body)
		}
		if r := victim.Do(t, "GET", "/api/auth/me", nil); r.Status != 401 || errorCode(t, r) != identityUnauthenticated {
			t.Fatalf("session after disabling: %d %s", r.Status, r.Body)
		}
		if r := identityMCPInitialize(t, anon, token, identityForwarded(identityNextIP())); r.Status != 401 || errorCode(t, r) != "invalid_token|invalid token" {
			t.Fatalf("token after disabling: %d %s", r.Status, r.Body)
		}
		if n := countSQL(t, s, `select count(*) from identity.sessions where user_id = $1::uuid`, id); n != 0 {
			t.Fatalf("%d sessions remain", n)
		}
		if n := countSQL(t, s, `select count(*) from identity.login_links where user_id = $1::uuid`, id); n != 0 {
			t.Fatalf("%d links remain", n)
		}
		if n := countSQL(t, s, `select count(*) from identity.tokens where user_id = $1::uuid and revoked_at is null`, id); n != 0 {
			t.Fatalf("%d tokens are not revoked", n)
		}
		if r := identityPostLink(t, s.Anonymous(), pending, identityForwarded(identityNextIP())); r.Status != 401 || errorCode(t, r) != identityInvalidLink {
			t.Fatalf("the pending link after disabling: %d %s", r.Status, r.Body)
		}
		var users []struct {
			ID       string
			Disabled bool
		}
		admin.Do(t, "GET", "/api/users", nil).JSON(t, "UserSummary[]", &users)
		listed := false
		for _, u := range users {
			if u.ID == id {
				listed = u.Disabled
			}
		}
		if !listed {
			t.Fatal("the person is not listed as disabled")
		}
		got := auditWhere(auditAll(t, s), "user.disable", func(e auditEntry) bool { return ptrIs(e.Target, id) })
		if len(got) != 1 || got[0].ActorID == nil || got[0].Meta["disabled"] != true || len(got[0].Meta) != 1 {
			t.Fatalf("user.disable audit: %+v", got)
		}

		// Enabling does not bring the revoked token or the ended session back; a new link works.
		if r := admin.Do(t, "POST", "/api/users/"+id+"/disabled", map[string]bool{"disabled": false}); r.Status != 204 {
			t.Fatalf("enable: %d", r.Status)
		}
		if r := identityMCPInitialize(t, anon, token, identityForwarded(identityNextIP())); r.Status != 401 {
			t.Fatalf("the revoked token after enabling: %d", r.Status)
		}
		if r := victim.Do(t, "GET", "/api/auth/me", nil); r.Status != 401 {
			t.Fatalf("the ended session after enabling: %d", r.Status)
		}
		fresh := s.Anonymous()
		if r := identityPostLink(t, fresh, identityLinkFor(t, s, sub), identityForwarded(identityNextIP())); r.Status != 204 {
			t.Fatalf("sign-in after enabling: %d", r.Status)
		}
		if me := whoami(t, fresh); me.UserID != id {
			t.Fatalf("me: %+v", me)
		}
		again := auditWhere(auditAll(t, s), "user.disable", func(e auditEntry) bool { return ptrIs(e.Target, id) && e.Meta["disabled"] == false })
		if len(again) != 1 {
			t.Fatalf("the enabling is not audited: %+v", again)
		}
	})

	t.Run("an admin cannot disable themselves; members cannot administer people", func(t *testing.T) {
		self := admin.Do(t, "GET", "/api/auth/me", nil)
		var me meBody
		self.JSON(t, "MeResponse", &me)
		r := admin.Do(t, "POST", "/api/users/"+me.UserID+"/disabled", map[string]bool{"disabled": true})
		if r.Status != 403 || errorCode(t, r) != "forbidden|cannot disable yourself" {
			t.Fatalf("self-disable: %d %s", r.Status, r.Body)
		}
		if n := countSQL(t, s, `select count(*) from identity.users where id = $1::uuid and not disabled`, me.UserID); n != 1 {
			t.Fatal("the admin was disabled")
		}
		if got := whoami(t, admin); got.UserID != me.UserID {
			t.Fatalf("the admin lost the session: %+v", got)
		}
		// Control: another admin can be disabled by this one.
		otherSub := harness.Unique("admin2")
		if r := s.CLI(t, "", "create-user", "--sub", otherSub, "--name", "Second", "--admin"); r.Code != 0 {
			t.Fatalf("create-user: %d", r.Code)
		}
		if r := admin.Do(t, "POST", "/api/users/"+identityUserID(t, s, otherSub)+"/disabled", map[string]bool{"disabled": true}); r.Status != 204 {
			t.Fatalf("disabling another admin: %d %s", r.Status, r.Body)
		}

		member := s.Member(t, identityPerson(t, s, "plain"))
		for _, c := range []struct {
			method, path string
			body         any
		}{
			{"GET", "/api/users", nil},
			{"POST", "/api/users/" + me.UserID + "/disabled", map[string]bool{"disabled": true}},
			{"POST", "/api/users/not-a-uuid/disabled", "this is not json"}, // refused before the id and the body are read
		} {
			if r := member.Do(t, c.method, c.path, c.body); r.Status != 403 || errorCode(t, r) != "forbidden|admin only" {
				t.Errorf("member %s %s: %d %s", c.method, c.path, r.Status, r.Body)
			}
		}
		if r := anon.Do(t, "GET", "/api/users", nil); r.Status != 401 || errorCode(t, r) != identityUnauthenticated {
			t.Errorf("anonymous GET /api/users: %d %s", r.Status, r.Body)
		}
		if r := anon.Do(t, "POST", "/api/users/"+me.UserID+"/disabled", map[string]bool{"disabled": true}); r.Status != 401 {
			t.Errorf("anonymous disable: %d", r.Status)
		}
		// Admin input errors: an id that is not a uuid or unknown is 404, a bad body is 422.
		for _, path := range []string{"/api/users/not-a-uuid/disabled", "/api/users/5b4d9c0e-0000-4000-8000-000000000000/disabled"} {
			if r := admin.Do(t, "POST", path, map[string]bool{"disabled": true}); r.Status != 404 || errorCode(t, r) != "not_found|user not found" {
				t.Errorf("POST %s: %d %s", path, r.Status, r.Body)
			}
		}
		for name, body := range map[string]any{"empty": map[string]string{}, "a string": map[string]string{"disabled": "yes"}} {
			if r := admin.Do(t, "POST", "/api/users/"+me.UserID+"/disabled", body); r.Status != 422 {
				t.Errorf("body %s: %d %s", name, r.Status, r.Body)
			}
		}
	})

	t.Run("the people list shows roles, groups and sign-ins", func(t *testing.T) {
		adminSub := harness.Unique("lister")
		if r := s.CLI(t, "", "create-user", "--sub", adminSub, "--name", "Lister", "--admin"); r.Code != 0 {
			t.Fatalf("create-user: %d %s", r.Code, r.Stderr)
		}
		memberSub := identityPerson(t, s, "listed")
		var users []struct {
			ID, Name   string
			Email      *string
			Role       string
			Groups     []string
			Disabled   bool
			LastLoginA *string `json:"lastLoginAt"`
		}
		admin.Do(t, "GET", "/api/users", nil).JSON(t, "UserSummary[]", &users)
		seen := map[string]bool{}
		for _, u := range users {
			switch u.ID {
			case identityUserID(t, s, adminSub):
				seen["admin"] = true
				if u.Role != "admin" || !slices.Equal(u.Groups, []string{"mcp-admins"}) || u.Name != "Lister" || u.Email != nil || u.Disabled || u.LastLoginA == nil {
					t.Errorf("admin row: %+v", u)
				}
			case identityUserID(t, s, memberSub):
				seen["member"] = true
				if u.Role != "member" || !slices.Equal(u.Groups, []string{"mcp-users"}) || u.Disabled {
					t.Errorf("member row: %+v", u)
				}
			}
		}
		if len(seen) != 2 {
			t.Fatalf("rows missing: %v", seen)
		}
		// The CLI is idempotent by sub: a second create-user updates, keeps the id.
		if r := s.CLI(t, "", "create-user", "--sub", memberSub, "--name", "Renamed"); r.Code != 0 || !strings.HasPrefix(r.Stdout, `updated member "Renamed" (sub `+memberSub+", id "+identityUserID(t, s, memberSub)+")") {
			t.Errorf("second create-user: %d %q", r.Code, r.Stdout)
		}
	})

	// --- Rate limits: the last scenarios, each with its own client addresses ---

	// Control for TestIdentityDefaultRateLimits: here the proxy header is trusted, so a changing
	// address is a different client each time and nothing locks. The same sequence on the default
	// stack (no TRUST_PROXY) must lock, which is what makes that test meaningful.
	t.Run("control: with a trusted proxy a changing X-Forwarded-For is a new client each time", func(t *testing.T) {
		for i := 0; i < 12; i++ {
			if r := identityPostLink(t, s.Anonymous(), identityRandomLinkCode(), identityForwarded(identityNextIP())); r.Status != 401 {
				t.Fatalf("link failure %d with its own address: %d %s", i+1, r.Status, r.Body)
			}
		}
		for i := 0; i < 32; i++ {
			if r := identityMCPInitialize(t, anon, fmt.Sprintf("sk_%043d", i), identityForwarded(identityNextIP())); r.Status != 401 {
				t.Fatalf("token failure %d with its own address: %d %s", i+1, r.Status, r.Body)
			}
		}
	})

	t.Run("the 11th failed link attempt within a minute from one address is 429 with Retry-After", func(t *testing.T) {
		ip := identityNextIP()
		for i := 1; i <= 10; i++ {
			r := identityPostLink(t, s.Anonymous(), identityRandomLinkCode(), identityForwarded(ip))
			if r.Status != 401 || errorCode(t, r) != identityInvalidLink {
				t.Fatalf("failure %d: %d %s", i, r.Status, r.Body)
			}
		}
		r := identityPostLink(t, s.Anonymous(), identityRandomLinkCode(), identityForwarded(ip))
		if r.Status != 429 || errorCode(t, r) != "rate_limited|too many failed attempts" || r.Header.Get("Retry-After") != "60" {
			t.Fatalf("11th failure: %d Retry-After %q %s", r.Status, r.Header.Get("Retry-After"), r.Body)
		}
		// Still locked: another failure is 429 with the remaining time (an integer within the lock).
		again := identityPostLink(t, s.Anonymous(), identityRandomLinkCode(), identityForwarded(ip))
		if secs, err := strconv.Atoi(again.Header.Get("Retry-After")); again.Status != 429 || err != nil || secs < 1 || secs > 60 {
			t.Fatalf("12th failure: %d Retry-After %q", again.Status, again.Header.Get("Retry-After"))
		}
		// A valid code is still accepted from the locked-out address.
		sub := identityPerson(t, s, "locked")
		code := identityLinkFor(t, s, sub)
		leaked = append(leaked, code)
		if r := identityPostLink(t, s.Anonymous(), code, identityForwarded(ip)); r.Status != 204 {
			t.Fatalf("a valid code from a locked-out address: %d %s", r.Status, r.Body)
		}
		// The lock is per address: another one is not affected (control) ...
		if r := identityPostLink(t, s.Anonymous(), identityRandomLinkCode(), identityForwarded(identityNextIP())); r.Status != 401 {
			t.Fatalf("another address: %d", r.Status)
		}
		// ... and only the address the proxy added counts: a forged leftmost entry does not dodge the lock.
		if r := identityPostLink(t, s.Anonymous(), identityRandomLinkCode(), identityForwarded(identityNextIP()+", "+ip)); r.Status != 429 {
			t.Fatalf("forged X-Forwarded-For: %d", r.Status)
		}
		// The token limiter is separate: this address may still check tokens.
		if r := identityMCPInitialize(t, anon, "sk_"+strings.Repeat("x", 43), identityForwarded(ip)); r.Status != 401 || errorCode(t, r) != "invalid_token|invalid token" {
			t.Fatalf("a bad token from the link-locked address: %d %s", r.Status, r.Body)
		}
	})

	t.Run("the 31st failed token check within a minute from one address is 429; a valid token still works", func(t *testing.T) {
		ip := identityNextIP()
		// Requests without a token are not failed checks: they never count.
		for i := 0; i < 40; i++ {
			r := anon.Do(t, "GET", "/mcp", nil, identityForwarded(ip))
			if r.Status != 401 || errorCode(t, r) != "unauthenticated|bearer token required" || r.Header.Get("Www-Authenticate") != mcpChallenge(s, "", "") {
				t.Fatalf("no token %d: %d %s", i, r.Status, r.Body)
			}
		}
		owner := s.Member(t, identityPerson(t, s, "limited"))
		good := owner.Token(t, "laptop")
		leaked = append(leaked, good)
		for i := 1; i <= 30; i++ {
			// A wrong sk_ token and a value without the sk_ mark both count.
			bad := fmt.Sprintf("sk_%043d", i)
			if i%2 == 0 {
				bad = fmt.Sprintf("nope-%d", i)
			}
			r := anon.Do(t, "GET", "/mcp", nil, identityForwarded(ip), "Authorization: Bearer "+bad)
			if r.Status != 401 || errorCode(t, r) != "invalid_token|invalid token" || r.Header.Get("Www-Authenticate") != mcpChallenge(s, "invalid_token", "") {
				t.Fatalf("failure %d: %d %v %s", i, r.Status, r.Header, r.Body)
			}
		}
		locksBefore := len(auditRows(t, s, "where action = 'auth.token_ip_locked'"))
		r := anon.Do(t, "GET", "/mcp", nil, identityForwarded(ip), "Authorization: Bearer sk_"+strings.Repeat("y", 43))
		if r.Status != 429 || errorCode(t, r) != "rate_limited|too many failed attempts" {
			t.Fatalf("31st failure: %d %s", r.Status, r.Body)
		}
		identityExpectTokenRetryAfter(t, r)
		// Still locked: a 32nd failure is refused too, and records nothing more.
		if r := anon.Do(t, "GET", "/mcp", nil, identityForwarded(ip), "Authorization: Bearer sk_"+strings.Repeat("w", 43)); r.Status != 429 {
			t.Fatalf("32nd failure: %d %s", r.Status, r.Body)
		}
		locks := auditRows(t, s, "where action = 'auth.token_ip_locked' order by id")[locksBefore:]
		// The failure that locked the address is recorded once: nobody as actor or target, the
		// lock in the meta, the address (the one the trusted proxy added) as the record's ip.
		if len(locks) != 1 || locks[0].ActorID != nil || locks[0].Target != nil ||
			!reflect.DeepEqual(locks[0].Meta, map[string]any{"retryAfterSec": float64(60)}) {
			t.Fatalf("auth.token_ip_locked records of the lock: %+v, want one {retryAfterSec: 60} without actor or target", locks)
		}
		var lockedIP *string
		if err := s.DB.QueryRow(t.Context(), `select host(ip) from platform.audit_log where id = $1::bigint`, locks[0].ID).Scan(&lockedIP); err != nil {
			t.Fatal(err)
		}
		if lockedIP == nil || *lockedIP != ip {
			t.Fatalf("auth.token_ip_locked ip = %v, want %s", lockedIP, ip)
		}
		if r := identityMCPInitialize(t, anon, good, identityForwarded(ip)); r.Status != 200 {
			t.Fatalf("a valid token from the locked-out address: %d %s", r.Status, r.Body)
		}
		// Another address is not locked (control), and the link limiter is separate.
		if r := anon.Do(t, "GET", "/mcp", nil, identityForwarded(identityNextIP()), "Authorization: Bearer sk_"+strings.Repeat("z", 43)); r.Status != 401 {
			t.Fatalf("another address: %d", r.Status)
		}
		if r := identityPostLink(t, s.Anonymous(), identityRandomLinkCode(), identityForwarded(ip)); r.Status != 401 || errorCode(t, r) != identityInvalidLink {
			t.Fatalf("a bad link from the token-locked address: %d %s", r.Status, r.Body)
		}
	})

	// Reads data produced by the earlier subtests: it must run as part of this parent test.
	t.Run("the audit log and the app log hold no link code, token or session id", func(t *testing.T) {
		entries := auditAll(t, s)
		all := mustJSON(t, entries)
		logs := s.Logs(t)
		for _, secret := range leaked {
			if secret == "" {
				t.Fatal("an empty secret was recorded")
			}
			if strings.Contains(all, secret) {
				t.Errorf("the audit log contains %s", harness.Redact(secret))
			}
			if strings.Contains(logs, secret) {
				t.Errorf("the app log contains %s", harness.Redact(secret))
			}
		}
		if len(leaked) < 20 {
			t.Fatalf("only %d secrets were checked", len(leaked))
		}
		// A link sign-in is recorded with the person and via=link, nothing else.
		links := auditWhere(entries, "auth.login", nil)
		if len(links) < 10 {
			t.Fatalf("only %d auth.login records", len(links))
		}
		for _, e := range links {
			if e.ActorID == nil || e.Target != nil || len(e.Meta) != 1 || e.Meta["via"] != "link" {
				t.Errorf("auth.login record: %+v", e)
			}
		}
		// The provisioning by the CLI is audited with no actor.
		prov := auditWhere(entries, "user.provision", nil)
		if len(prov) == 0 || prov[0].ActorID != nil || prov[0].Meta["via"] != "cli" || prov[0].Target == nil {
			t.Fatalf("user.provision audit: %+v", prov)
		}
	})

	t.Run("a restart prunes expired links and dead sessions and keeps live ones", func(t *testing.T) {
		sub := identityPerson(t, s, "prune")
		id := identityUserID(t, s, sub)
		// Rows of one person: a live and an expired link; a live, an idle and an expired session.
		for name, hours := range map[string]string{"live-link": "+15 minutes", "dead-link": "-1 minute"} {
			execSQL(t, s, `insert into identity.login_links (code_hash, user_id, created_at, expires_at)
				values ($1, $2::uuid, now(), now() + $3::interval)`, sha256hex(name), id, hours)
		}
		// created_at agrees with expires_at (30 days) and last_seen_at never precedes created_at, so a
		// server that judges age by either column prunes exactly the dead rows.
		for name, c := range map[string][3]string{ // created, last seen, expires: offsets from now()
			"live-session": {"-1 hour", "-1 minute", "+29 days 23 hours"},
			"idle-session": {"-14 hours", "-13 hours", "+29 days 10 hours"},
			"aged-session": {"-30 days 1 minute", "-1 minute", "-1 minute"},
		} {
			execSQL(t, s, `insert into identity.sessions (id_hash, user_id, created_at, last_seen_at, expires_at)
				values ($1, $2::uuid, now() + $3::interval, now() + $4::interval, now() + $5::interval)`, sha256hex(name), id, c[0], c[1], c[2])
		}
		s.SwapImage(t, platformImage(), "")
		harness.EventuallyWithin(t, "expired links and dead sessions are removed at start", afterRestartLimit, func() bool {
			return countSQL(t, s, `select count(*) from identity.login_links where user_id = $1::uuid and code_hash = $2`, id, sha256hex("dead-link")) == 0 &&
				countSQL(t, s, `select count(*) from identity.sessions where id_hash in ($1, $2)`, sha256hex("idle-session"), sha256hex("aged-session")) == 0
		})
		if n := countSQL(t, s, `select count(*) from identity.login_links where user_id = $1::uuid and code_hash = $2`, id, sha256hex("live-link")); n != 1 {
			t.Errorf("the live link was pruned")
		}
		if n := countSQL(t, s, `select count(*) from identity.sessions where id_hash = $1`, sha256hex("live-session")); n != 1 {
			t.Errorf("the live session was pruned")
		}
		// The admin's session of this test survived the restart (sessions live in the database).
		if me := whoami(t, admin); me.Role != "admin" {
			t.Errorf("the session after the restart: %+v", me)
		}
	})
}

// identityExpectTokenRetryAfter judges the Retry-After of the 429 for failed token checks on /mcp.
// It carries Retry-After with a positive integer (token-429-retry-after; 1.x sent none).
func identityExpectTokenRetryAfter(t *testing.T, r harness.Response) {
	t.Helper()
	if problem := retryAfterProblem(r.Header.Values("Retry-After")); problem != "" {
		t.Errorf("the 429 for failed token checks: %s", problem)
	}
}

// retryAfterProblem is "" when values is exactly one Retry-After value that is a positive integer
// (delta-seconds), else what is wrong.
func retryAfterProblem(values []string) string {
	if len(values) != 1 {
		return fmt.Sprintf("%d Retry-After headers, want 1", len(values))
	}
	if secs, err := strconv.Atoi(values[0]); err != nil || secs < 1 || strconv.Itoa(secs) != values[0] {
		return fmt.Sprintf("Retry-After %q is not a positive integer", values[0])
	}
	return ""
}

// rawLinkClient is the client of rawPostLink. Its idle connections are dropped after a second, as
// those of the harness's clients are (a server closes an idle keep-alive connection by itself, and
// a POST that goes out on a connection being closed is never retried by net/http).
var rawLinkClient = &http.Client{Transport: &http.Transport{IdleConnTimeout: time.Second}}

// rawPostLink posts a link code with plain net/http, safe to call from goroutines (it never calls
// t.Fatalf). It returns the status.
func rawPostLink(base, code, ip string) (int, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, base+"/api/auth/link", strings.NewReader(`{"code":"`+code+`"}`))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Origin", base)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", ip)
	resp, err := rawLinkClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, nil
}

// TestIdentityDefaultRateLimits runs a stack in its default configuration (no TRUST_PROXY): the
// per-address limits count the socket peer and ignore X-Forwarded-For, so a client cannot dodge
// them by changing the header. Both limiters are on this stack (they are independent). The
// proxy-trusting counterpart (the same sequence does NOT lock there) is the "control" subtest of
// TestIdentityNoOIDC.
func TestIdentityDefaultRateLimits(t *testing.T) {
	s := harness.Start(t, harness.Options{})
	anon := s.Anonymous()
	owner := s.Member(t, identityPerson(t, s, "dflt"))
	good := owner.Token(t, "laptop")
	validLink := identityLinkFor(t, s, identityPerson(t, s, "dfltlink"))

	t.Run("the 11th failed link attempt is 429 whatever X-Forwarded-For says", func(t *testing.T) {
		for i := 1; i <= 10; i++ {
			r := identityPostLink(t, s.Anonymous(), identityRandomLinkCode(), identityForwarded(identityNextIP()))
			if r.Status != 401 || errorCode(t, r) != identityInvalidLink {
				t.Fatalf("failure %d: %d %s", i, r.Status, r.Body)
			}
		}
		r := identityPostLink(t, s.Anonymous(), identityRandomLinkCode(), identityForwarded(identityNextIP()))
		if r.Status != 429 || errorCode(t, r) != "rate_limited|too many failed attempts" || r.Header.Get("Retry-After") != "60" {
			t.Fatalf("11th failure: %d Retry-After %q %s", r.Status, r.Header.Get("Retry-After"), r.Body)
		}
		// A valid code is still accepted from the locked-out peer.
		if r := identityPostLink(t, s.Anonymous(), validLink, identityForwarded(identityNextIP())); r.Status != 204 {
			t.Fatalf("a valid code from the locked-out peer: %d %s", r.Status, r.Body)
		}
	})

	t.Run("the 31st failed token check is 429 whatever X-Forwarded-For says; a valid token still works", func(t *testing.T) {
		for i := 1; i <= 30; i++ {
			r := anon.Do(t, "GET", "/mcp", nil, identityForwarded(identityNextIP()), fmt.Sprintf("Authorization: Bearer sk_%043d", i))
			if r.Status != 401 || errorCode(t, r) != "invalid_token|invalid token" {
				t.Fatalf("failure %d: %d %s", i, r.Status, r.Body)
			}
		}
		r := anon.Do(t, "GET", "/mcp", nil, identityForwarded(identityNextIP()), "Authorization: Bearer sk_"+strings.Repeat("y", 43))
		if r.Status != 429 || errorCode(t, r) != "rate_limited|too many failed attempts" {
			t.Fatalf("31st failure: %d %s", r.Status, r.Body)
		}
		identityExpectTokenRetryAfter(t, r)
		// The code only counts failed checks: a genuine token still opens /mcp from the locked-out peer.
		if r := identityMCPInitialize(t, anon, good, identityForwarded(identityNextIP())); r.Status != 200 {
			t.Fatalf("a valid token from the locked-out peer: %d %s", r.Status, r.Body)
		}
	})
}

// With OIDC, OIDC_MAX_LOGIN_AGE_DAYS refuses the tokens of a person who has not signed in that long;
// the next sign-in brings them back. Without OIDC the setting is ignored (one warn record) and the
// server starts.
func TestIdentityMaxLoginAge(t *testing.T) {
	const text = "sign in to the web UI to keep your tokens working"
	t.Run("with OIDC a token of a person who has not signed in for too long is refused", func(t *testing.T) {
		idp := fakes.StartIdP(t)
		s := harness.Start(t, harness.Options{OIDC: idp, Env: map[string]string{"OIDC_MAX_LOGIN_AGE_DAYS": "1"}})
		sub := harness.Unique("stale")
		member := loginViaIDP(t, s, idp, identityLoginPerson(sub, "Stan", "mcp-users"))
		me := whoami(t, member)
		token := member.Token(t, harness.Unique("tok"))
		if r := identityMCPInitialize(t, s.Anonymous(), token); r.Status != 200 {
			t.Fatalf("the new token: %d", r.Status)
		}
		execSQL(t, s, `update identity.users set last_login_at = now() - interval '2 days' where id = $1::uuid`, me.UserID)
		r := identityMCPInitialize(t, s.Anonymous(), token)
		if got := r.Header.Get("WWW-Authenticate"); r.Status != 401 || got != mcpChallenge(s, "invalid_token", text) {
			t.Fatalf("the token of a person with an old sign-in: %d %q", r.Status, got)
		}
		var body struct {
			Error struct{ Code, Message string }
		}
		r.JSON(t, "ErrorBody", &body)
		if body.Error.Code != "invalid_token" || body.Error.Message != text {
			t.Fatalf("the token of a person with an old sign-in: %+v", body)
		}
		if n := countSQL(t, s, `select count(*) from identity.tokens where user_id = $1::uuid and revoked_at is not null`, me.UserID); n != 0 {
			t.Fatalf("%d tokens were revoked", n)
		}
		// A sign-in brings the same token back.
		loginViaIDP(t, s, idp, identityLoginPerson(sub, "Stan", "mcp-users"))
		if r := identityMCPInitialize(t, s.Anonymous(), token); r.Status != 200 {
			t.Fatalf("the token after a sign-in: %d", r.Status)
		}
	})

	t.Run("without OIDC the setting is ignored and the server starts", func(t *testing.T) {
		s := harness.Start(t, harness.Options{Env: map[string]string{"OIDC_MAX_LOGIN_AGE_DAYS": "1"}})
		token := identityCLIToken(t, s, harness.Unique("nooidc"))
		if r := identityMCPInitialize(t, s.Anonymous(), token); r.Status != 200 {
			t.Fatalf("the token without OIDC: %d", r.Status)
		}
		logs := s.Logs(t)
		warned := strings.Contains(logs, "OIDC_MAX_LOGIN_AGE_DAYS is ignored: OIDC is not configured")
		if !warned {
			t.Fatal("no warn record that OIDC_MAX_LOGIN_AGE_DAYS is ignored without OIDC")
		}
	})
}

// Where agents connect. Decided (both branches asserted): gateway-address; the reference does not say it.
func TestIdentityGatewayAddress(t *testing.T) {
	s := harness.Shared(t)
	var me struct {
		MCPURL *string `json:"mcpUrl"`
	}
	s.Admin(t).Do(t, "GET", "/api/auth/me", nil).JSON(t, "MeResponse", &me)
	if !s.Fixed(harness.DevGatewayAddress) {
		if me.MCPURL != nil {
			t.Fatalf("reference: mcpUrl %q", *me.MCPURL)
		}
		return
	}
	var metadata struct{ Resource string }
	s.Anonymous().Do(t, "GET", "/.well-known/oauth-protected-resource/mcp", nil).Decode(t, &metadata)
	if me.MCPURL == nil {
		t.Fatal("no mcpUrl")
	}
	if *me.MCPURL != s.BaseURL+"/mcp" || *me.MCPURL != metadata.Resource {
		t.Fatalf("mcpUrl %q, the metadata say %q, want %q", *me.MCPURL, metadata.Resource, s.BaseURL+"/mcp")
	}
}
