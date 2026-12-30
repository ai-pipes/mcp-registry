//go:build integration

package infra

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

// oauthFixture is a person and a registered client on a migrated database.
type oauthFixture struct {
	pool   *pgxpool.Pool
	a      Adapters
	u      domain.User
	client string
}

func newOAuthFixture(t *testing.T) oauthFixture {
	t.Helper()
	pool, a := setup(t)
	f := oauthFixture{pool: pool, a: a, u: newUser(t, a, "oauth-user")}
	f.client = f.register(t, "Claude Code")
	return f
}

func (f oauthFixture) register(t *testing.T, name string) string {
	t.Helper()
	reg, err := domain.NewClientRegistration(name, []string{"http://127.0.0.1/callback"}, "https://example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	id, err := f.a.OAuth.RegisterClient(context.Background(), reg)
	if err != nil || !isUUID(id) {
		t.Fatalf("register: %q %v", id, err)
	}
	return id
}

func (f oauthFixture) request(expires time.Time) app.OAuthRequest {
	return app.OAuthRequest{
		ClientID: f.client, RedirectURI: "http://127.0.0.1:5555/callback", State: kernel.NewSecret("st-1"),
		CodeChallenge: "challenge", Scope: domain.OAuthScope, Resource: "https://gw.example/mcp", ExpiresAt: expires,
	}
}

func (f oauthFixture) code(hash string, expires time.Time) *app.OAuthCode {
	return &app.OAuthCode{
		Hash: hash, ClientID: f.client, UserID: f.u.ID, RedirectURI: "http://127.0.0.1:5555/callback",
		CodeChallenge: "challenge", Scope: domain.OAuthScope, Resource: "https://gw.example/mcp", ExpiresAt: expires,
	}
}

// issueCode stores a request and allows it, leaving a code of hash codeHash that expires at expires.
func (f oauthFixture) issueCode(t *testing.T, reqHash, codeHash string, expires time.Time) {
	t.Helper()
	ctx := context.Background()
	if err := f.a.OAuth.SaveRequest(ctx, reqHash, f.request(t0.Add(domain.AuthRequestTTL)), t0); err != nil {
		t.Fatal(err)
	}
	if ok, err := f.a.OAuth.Decide(ctx, reqHash, t0, true, f.code(codeHash, expires), nil); err != nil || !ok {
		t.Fatalf("decide: %v %v", ok, err)
	}
}

func pairOf(name string) app.TokenPair {
	return app.TokenPair{
		Access: kernel.NewSecret("oat_" + name), Refresh: kernel.NewSecret("ort_" + name),
		AccessHash: "access-" + name, RefreshHash: "refresh-" + name, AccessExpiresAt: t0.Add(domain.AccessTokenTTL),
	}
}

func issuing(p app.TokenPair) func(app.OAuthCode) (app.TokenPair, error) {
	return func(app.OAuthCode) (app.TokenPair, error) { return p, nil }
}

// redeemed issues a code and redeems it into a chain whose first pair is pairOf(name).
func (f oauthFixture) redeemed(t *testing.T, name string) app.OAuthGrant {
	t.Helper()
	f.issueCode(t, "req-"+name, "code-"+name, t0.Add(domain.AuthCodeTTL))
	g, err := f.a.OAuth.Redeem(context.Background(), "code-"+name, t0, issuing(pairOf(name)), nil)
	if err != nil || g == nil {
		t.Fatalf("redeem: %v %v", g, err)
	}
	return *g
}

func (f oauthFixture) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func judgeAt(maxSession time.Duration) func(app.RefreshRow) domain.RefreshVerdict {
	return func(r app.RefreshRow) domain.RefreshVerdict {
		return domain.JudgeRefresh(domain.RefreshState{UsedAt: r.UsedAt, RevokedAt: r.RevokedAt, ChainStartedAt: r.StartedAt, MaxSession: maxSession}, t0.Add(time.Minute))
	}
}

func TestOAuthClientsAndRequests(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	c := must(f.a.OAuth.FindClient(ctx, f.client))
	if c == nil || c.ID != f.client || c.Name != "Claude Code" || c.ClientURI != "https://example.com" ||
		!slices.Equal(c.RedirectURIs, []string{"http://127.0.0.1/callback"}) || c.ApplicationType != "native" || c.LastGrantedAt != nil || c.CreatedAt.IsZero() {
		t.Fatalf("client %+v", c)
	}
	reg := must(domain.NewClientRegistration("", []string{"https://app.example/cb"}, "", "web"))
	bare := must(f.a.OAuth.RegisterClient(ctx, reg))
	if c := must(f.a.OAuth.FindClient(ctx, bare)); c == nil || c.Name != "MCP client" || c.ClientURI != "" || c.ApplicationType != "web" {
		t.Fatalf("bare client %+v", c)
	}
	for _, id := range []string{noSuchID, "not-a-uuid", ""} {
		if c := must(f.a.OAuth.FindClient(ctx, id)); c != nil {
			t.Fatalf("client %q found: %+v", id, c)
		}
	}

	if err := f.a.OAuth.SaveRequest(ctx, "req-a", f.request(t0.Add(time.Minute)), t0); err != nil {
		t.Fatal(err)
	}
	noState := f.request(t0.Add(time.Minute))
	noState.State = kernel.Secret{}
	if err := f.a.OAuth.SaveRequest(ctx, "req-b", noState, t0); err != nil {
		t.Fatal(err)
	}
	r := must(f.a.OAuth.FindRequest(ctx, "req-a", t0))
	if r == nil || r.ClientID != f.client || r.RedirectURI != "http://127.0.0.1:5555/callback" || r.State.Reveal() != "st-1" ||
		r.CodeChallenge != "challenge" || r.Scope != "mcp" || r.Resource != "https://gw.example/mcp" || !r.ExpiresAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("request %+v", r)
	}
	if r := must(f.a.OAuth.FindRequest(ctx, "req-b", t0)); r == nil || r.State.IsSet() {
		t.Fatalf("a request without state: %+v", r)
	}
	if r := must(f.a.OAuth.FindRequest(ctx, "req-a", t0.Add(time.Minute))); r != nil {
		t.Fatal("an expired request was found")
	}
	if r := must(f.a.OAuth.FindRequest(ctx, "req-none", t0)); r != nil {
		t.Fatal("an unknown request was found")
	}
}

func TestDecideConsumesTheRequest(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	if err := f.a.OAuth.SaveRequest(ctx, "req-deny", f.request(t0.Add(time.Minute)), t0); err != nil {
		t.Fatal(err)
	}
	deny := records(auditEntry(&f.u.ID, "oauth.deny", f.client))
	if ok := must(f.a.OAuth.Decide(ctx, "req-deny", t0, false, nil, deny)); !ok {
		t.Fatal("deny found no request")
	}
	if ok := must(f.a.OAuth.Decide(ctx, "req-deny", t0, false, nil, deny)); ok {
		t.Fatal("a request was decided twice")
	}
	if c := must(f.a.OAuth.FindClient(ctx, f.client)); c.LastGrantedAt != nil {
		t.Fatal("a denial stamped last_granted_at")
	}
	if n := f.count(t, `select count(*) from identity.oauth_codes`); n != 0 {
		t.Fatalf("a denial stored %d codes", n)
	}

	if err := f.a.OAuth.SaveRequest(ctx, "req-allow", f.request(t0.Add(time.Minute)), t0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.a.OAuth.Decide(ctx, "req-allow", t0, true, nil, nil); err == nil {
		t.Fatal("allow without a code was accepted")
	}
	grant := records(auditEntry(&f.u.ID, "oauth.grant", f.client))
	if ok := must(f.a.OAuth.Decide(ctx, "req-allow", t0, true, f.code("code-1", t0.Add(time.Minute)), grant)); !ok {
		t.Fatal("allow found no request")
	}
	if r := must(f.a.OAuth.FindRequest(ctx, "req-allow", t0)); r != nil {
		t.Fatal("the request survived the decision")
	}
	if c := must(f.a.OAuth.FindClient(ctx, f.client)); c.LastGrantedAt == nil {
		t.Fatal("allow did not stamp last_granted_at")
	}
	if n := f.count(t, `select count(*) from identity.oauth_codes where hash = 'code-1' and user_id = $1`, f.u.ID); n != 1 {
		t.Fatalf("codes %d", n)
	}
	if got := auditActions(t, f.pool); !slices.Equal(got, []string{"oauth.deny", "oauth.grant"}) {
		t.Fatalf("audit %v", got)
	}
}

// SaveRequest deletes the requests expired at its now with the insert (anonymous starts of
// /oauth/authorize stay bounded between prunes), never an unexpired one.
func TestSaveRequestDropsExpiredRequests(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	for name, exp := range map[string]time.Time{"r-gone": t0.Add(-time.Second), "r-edge": t0, "r-stays": t0.Add(time.Second)} {
		if err := f.a.OAuth.SaveRequest(ctx, name, f.request(exp), t0.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if n := f.count(t, `select count(*) from identity.oauth_requests`); n != 3 {
		t.Fatalf("requests before %d", n)
	}
	if err := f.a.OAuth.SaveRequest(ctx, "r-new", f.request(t0.Add(domain.AuthRequestTTL)), t0); err != nil {
		t.Fatal(err)
	}
	var left []string
	rows, err := f.pool.Query(ctx, `select id from identity.oauth_requests order by id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		left = append(left, id)
	}
	if rows.Err() != nil {
		t.Fatal(rows.Err())
	}
	if !slices.Equal(left, []string{"r-new", "r-stays"}) {
		t.Fatalf("requests after %v", left)
	}
}

// A request expired at the decision's now is not decided: no code, no audit, and it is left for
// the cleanup.
func TestDecideRefusesAnExpiredRequest(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	if err := f.a.OAuth.SaveRequest(ctx, "req-old", f.request(t0.Add(time.Minute)), t0); err != nil {
		t.Fatal(err)
	}
	grant := records(auditEntry(&f.u.ID, "oauth.grant", f.client))
	if ok := must(f.a.OAuth.Decide(ctx, "req-old", t0.Add(time.Minute), true, f.code("code-old", t0.Add(2*time.Minute)), grant)); ok {
		t.Fatal("an expired request was decided")
	}
	if n := f.count(t, `select count(*) from identity.oauth_codes`); n != 0 {
		t.Fatalf("codes %d", n)
	}
	if got := auditActions(t, f.pool); len(got) != 0 {
		t.Fatalf("audit %v", got)
	}
	if c := must(f.a.OAuth.FindClient(ctx, f.client)); c.LastGrantedAt != nil {
		t.Fatal("an expired request stamped last_granted_at")
	}
}

// ListGrants leaves out a chain started a maximum session ago or earlier (it can no longer be
// refreshed); without a maximum (0) every live chain is listed.
func TestListGrantsLeavesOutChainsOlderThanTheMaxSession(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	old := f.redeemed(t, "old")
	young := f.redeemed(t, "young")
	maxSession := 30 * 24 * time.Hour
	sqlExec(t, f.pool, `update identity.oauth_grants set started_at = $2 where id = $1`, old.ID, t0.Add(-maxSession))
	ids := func(l []app.GrantSummary) []string {
		out := []string{}
		for _, g := range l {
			out = append(out, g.ID)
		}
		return out
	}
	if got := ids(must(f.a.OAuth.ListGrants(ctx, f.u.ID, t0, maxSession))); !slices.Equal(got, []string{young.ID}) {
		t.Fatalf("with a maximum session %v (old %s)", got, old.ID)
	}
	if got := ids(must(f.a.OAuth.ListGrants(ctx, f.u.ID, t0.Add(-time.Microsecond), maxSession))); !slices.Equal(got, []string{young.ID, old.ID}) {
		t.Fatalf("just before the limit %v", got)
	}
	if got := ids(must(f.a.OAuth.ListGrants(ctx, f.u.ID, t0, 0))); !slices.Equal(got, []string{young.ID, old.ID}) {
		t.Fatalf("without a maximum session %v", got)
	}
}

// FindAccess returns the chain's start with the token, so authentication can refuse a chain past
// the maximum session while its last access token lives.
func TestFindAccessReturnsTheChainStart(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	g := f.redeemed(t, "one")
	started := t0.Add(-29 * 24 * time.Hour).Add(123 * time.Microsecond)
	sqlExec(t, f.pool, `update identity.oauth_grants set started_at = $2 where id = $1`, g.ID, started)
	a := must(f.a.OAuth.FindAccess(ctx, "access-one"))
	if a == nil || a.GrantID != g.ID || a.UserID != f.u.ID || !a.StartedAt.Equal(started) || a.StartedAt.Location() != time.UTC ||
		!a.ExpiresAt.Equal(t0.Add(domain.AccessTokenTTL)) || a.GrantRevoked {
		t.Fatalf("access %+v", a)
	}
}

// An access token names its client: the URL of a metadata document, the id of a registered client.
func TestFindAccessReadsClient(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	f.redeemed(t, "one")
	a := must(f.a.OAuth.FindAccess(ctx, "access-one"))
	if a == nil || a.ClientID != f.client || a.ClientName != "Claude Code" {
		t.Fatalf("registered client: %+v", a)
	}
	const document = "https://client.example/metadata.json"
	reg := must(domain.NewClientRegistration("Desk", []string{"https://client.example/cb"}, "", "web"))
	c := must(f.a.OAuth.UpsertMetadataClient(ctx, document, reg, t0, time.Hour))
	f.client = c.ID
	f.redeemed(t, "two")
	a = must(f.a.OAuth.FindAccess(ctx, "access-two"))
	if a == nil || a.ClientID != document || a.ClientName != "Desk" {
		t.Fatalf("metadata client: %+v", a)
	}
}

func TestRedeemIsOneTime(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	f.issueCode(t, "req-1", "code-1", t0.Add(domain.AuthCodeTTL))
	var seen app.OAuthCode
	audited := 0
	g, err := f.a.OAuth.Redeem(ctx, "code-1", t0, func(c app.OAuthCode) (app.TokenPair, error) {
		seen = c
		return pairOf("one"), nil
	}, func(g app.OAuthGrant) []kernel.AuditEntry {
		audited++
		return records(auditEntry(&g.UserID, "oauth.token", g.ID))
	})
	if err != nil || g == nil {
		t.Fatalf("redeem: %v %v", g, err)
	}
	if seen.ClientID != f.client || seen.UserID != f.u.ID || seen.RedirectURI != "http://127.0.0.1:5555/callback" || seen.CodeChallenge != "challenge" {
		t.Fatalf("issue saw %+v", seen)
	}
	if g.UserID != f.u.ID || g.ClientID != f.client || g.Scope != "mcp" || g.Resource != "https://gw.example/mcp" || !g.StartedAt.Equal(t0) || g.RevokedAt != nil {
		t.Fatalf("grant %+v", g)
	}
	acc := must(f.a.OAuth.FindAccess(ctx, "access-one"))
	if acc == nil || acc.GrantID != g.ID || acc.UserID != f.u.ID || acc.Resource != g.Resource || !acc.ExpiresAt.Equal(t0.Add(domain.AccessTokenTTL)) || acc.GrantRevoked {
		t.Fatalf("access %+v", acc)
	}
	if acc := must(f.a.OAuth.FindAccess(ctx, "refresh-one")); acc != nil {
		t.Fatal("a refresh token was found as an access token")
	}

	called := false
	again, err := f.a.OAuth.Redeem(ctx, "code-1", t0, func(app.OAuthCode) (app.TokenPair, error) {
		called = true
		return pairOf("two"), nil
	}, nil)
	if err != nil || again != nil || called {
		t.Fatalf("second redeem: %v %v issue called %v", again, err, called)
	}
	if n := f.count(t, `select count(*) from identity.oauth_grants`); n != 1 || audited != 1 {
		t.Fatalf("grants %d audited %d", n, audited)
	}
	if n := f.count(t, `select count(*) from identity.oauth_tokens`); n != 2 {
		t.Fatalf("tokens %d", n)
	}
}

func TestRedeemOfAnExpiredCodeCreatesNothing(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	f.issueCode(t, "req-1", "code-1", t0.Add(domain.AuthCodeTTL))
	called := false
	g, err := f.a.OAuth.Redeem(ctx, "code-1", t0.Add(domain.AuthCodeTTL), func(app.OAuthCode) (app.TokenPair, error) {
		called = true
		return pairOf("one"), nil
	}, nil)
	if err != nil || g != nil || called {
		t.Fatalf("redeem of an expired code: %v %v issue called %v", g, err, called)
	}
	if n := f.count(t, `select (select count(*) from identity.oauth_grants) + (select count(*) from identity.oauth_tokens) + (select count(*) from identity.oauth_codes)`); n != 0 {
		t.Fatalf("rows left %d", n)
	}
}

// A code whose person was disabled is consumed and starts no chain.
func TestRedeemRefusesADisabledPerson(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	f.issueCode(t, "req-1", "code-1", t0.Add(domain.AuthCodeTTL))
	sqlExec(t, f.pool, `update identity.users set disabled = true where id = $1`, f.u.ID)
	if g, err := f.a.OAuth.Redeem(ctx, "code-1", t0, issuing(pairOf("one")), nil); err != nil || g != nil {
		t.Fatalf("redeem for a disabled person: %v %v", g, err)
	}
	if n := f.count(t, `select (select count(*) from identity.oauth_grants) + (select count(*) from identity.oauth_codes)`); n != 0 {
		t.Fatalf("rows left %d", n)
	}
}

// A code is strictly one-time: a redemption that issue refuses (another client, another redirect
// URI, a wrong verifier) still consumes it, and the next presentation finds nothing.
func TestRedeemConsumesTheCodeOnAFailedVerifier(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	f.issueCode(t, "req-1", "code-1", t0.Add(domain.AuthCodeTTL))
	boom := errors.New("pkce refused")
	audited := false
	g, err := f.a.OAuth.Redeem(ctx, "code-1", t0, func(app.OAuthCode) (app.TokenPair, error) { return app.TokenPair{}, boom },
		func(app.OAuthGrant) []kernel.AuditEntry { audited = true; return nil })
	if !errors.Is(err, boom) || g != nil || audited {
		t.Fatalf("issue error: %v %v audited %v", g, err, audited)
	}
	if n := f.count(t, `select (select count(*) from identity.oauth_codes) + (select count(*) from identity.oauth_grants) + (select count(*) from identity.oauth_tokens)`); n != 0 {
		t.Fatalf("rows left after a refused redemption %d", n)
	}
	called := false
	if g, err := f.a.OAuth.Redeem(ctx, "code-1", t0, func(app.OAuthCode) (app.TokenPair, error) { called = true; return pairOf("one"), nil }, nil); err != nil || g != nil || called {
		t.Fatalf("the right verifier after a refused one: %v %v issue called %v", g, err, called)
	}
}

// Two concurrent redemptions of one code: exactly one starts a chain, the other gets nil.
func TestRedeemConcurrentlyStartsOneChain(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	f.issueCode(t, "req-1", "code-1", t0.Add(domain.AuthCodeTTL))
	start := make(chan struct{})
	var wg sync.WaitGroup
	got := make([]*app.OAuthGrant, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			got[i], errs[i] = f.a.OAuth.Redeem(ctx, "code-1", t0, func(app.OAuthCode) (app.TokenPair, error) {
				time.Sleep(100 * time.Millisecond)
				return pairOf([]string{"a", "b"}[i]), nil
			}, nil)
		}()
	}
	close(start)
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || (got[0] == nil) == (got[1] == nil) {
		t.Fatalf("redemptions %v %v, errors %v %v", got[0], got[1], errs[0], errs[1])
	}
	if n := f.count(t, `select count(*) from identity.oauth_grants`); n != 1 {
		t.Fatalf("chains %d", n)
	}
}

func TestRefreshRotates(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	g := f.redeemed(t, "one")
	now := t0.Add(time.Minute)
	var row app.RefreshRow
	var audited []app.RefreshOutcome
	out, err := f.a.OAuth.Refresh(ctx, "refresh-one", now, func(r app.RefreshRow) domain.RefreshVerdict {
		row = r
		return judgeAt(24 * time.Hour)(r)
	}, func() (app.TokenPair, error) { return pairOf("two"), nil }, func(o app.RefreshOutcome) []kernel.AuditEntry {
		audited = append(audited, o)
		return nil
	})
	if err != nil || out.Verdict != domain.RefreshRotate || out.Pair == nil || out.Pair.RefreshHash != "refresh-two" || out.Grant.ID != g.ID || out.Grant.UserID != f.u.ID {
		t.Fatalf("refresh %+v %v", out, err)
	}
	if row.GrantID != g.ID || row.UserID != f.u.ID || row.ClientID != f.client || row.UsedAt != nil || row.RevokedAt != nil || !row.StartedAt.Equal(t0) || row.Scope != "mcp" {
		t.Fatalf("row %+v", row)
	}
	if len(audited) != 1 {
		t.Fatalf("audit called %d times", len(audited))
	}
	var used *time.Time
	if err := f.pool.QueryRow(ctx, `select used_at from identity.oauth_tokens where hash = 'refresh-one'`).Scan(&used); err != nil || used == nil || !used.Equal(now) {
		t.Fatalf("used_at %v %v", used, err)
	}
	if acc := must(f.a.OAuth.FindAccess(ctx, "access-two")); acc == nil || acc.GrantID != g.ID {
		t.Fatalf("new access %+v", acc)
	}
	if n := f.count(t, `select count(*) from identity.oauth_tokens where grant_id = $1 and kind = 'refresh' and used_at is null`, g.ID); n != 1 {
		t.Fatalf("unused refresh tokens %d", n)
	}
	// The new refresh token rotates in turn; the old one is now a replay.
	if out := must(f.a.OAuth.Refresh(ctx, "refresh-two", now, judgeAt(24*time.Hour), func() (app.TokenPair, error) { return pairOf("three"), nil }, nil)); out.Verdict != domain.RefreshRotate {
		t.Fatalf("second rotation %+v", out)
	}
	if out := must(f.a.OAuth.Refresh(ctx, "access-three", now, judgeAt(24*time.Hour), nil, nil)); out.Verdict != "" {
		t.Fatalf("an access token refreshed: %+v", out)
	}
	if out := must(f.a.OAuth.Refresh(ctx, "refresh-none", now, judgeAt(24*time.Hour), nil, nil)); out.Verdict != "" {
		t.Fatalf("an unknown token refreshed: %+v", out)
	}
	boom := errors.New("random failed")
	if _, err := f.a.OAuth.Refresh(ctx, "refresh-three", now, judgeAt(24*time.Hour), func() (app.TokenPair, error) { return app.TokenPair{}, boom }, nil); !errors.Is(err, boom) {
		t.Fatalf("issue error %v", err)
	}
	if n := f.count(t, `select count(*) from identity.oauth_tokens where hash = 'refresh-three' and used_at is null`); n != 1 {
		t.Fatal("an issue error left the token used")
	}
}

func TestRefreshTwiceConcurrentlyRevokesTheChain(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	if f.pool.Config().MaxConns < 2 {
		t.Fatalf("pool of %d connections", f.pool.Config().MaxConns)
	}
	g := f.redeemed(t, "one")
	start := make(chan struct{})
	var wg sync.WaitGroup
	outs := make([]app.RefreshOutcome, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			outs[i], errs[i] = f.a.OAuth.Refresh(ctx, "refresh-one", t0.Add(time.Minute), judgeAt(24*time.Hour), func() (app.TokenPair, error) {
				// Hold the locks a while, so the other refresh waits on them.
				time.Sleep(200 * time.Millisecond)
				return pairOf([]string{"a", "b"}[i]), nil
			}, func(o app.RefreshOutcome) []kernel.AuditEntry {
				if o.Verdict == domain.RefreshReused {
					return records(auditEntry(&o.Grant.UserID, "oauth.refresh_reuse", o.Grant.ID))
				}
				return nil
			})
		}()
	}
	close(start)
	wg.Wait()
	verdicts := []domain.RefreshVerdict{}
	for i := range 2 {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		verdicts = append(verdicts, outs[i].Verdict)
	}
	slices.Sort(verdicts)
	if !slices.Equal(verdicts, []domain.RefreshVerdict{domain.RefreshReused, domain.RefreshRotate}) {
		t.Fatalf("verdicts %v", verdicts)
	}
	var revokedAt *time.Time
	if err := f.pool.QueryRow(ctx, `select revoked_at from identity.oauth_grants where id = $1`, g.ID).Scan(&revokedAt); err != nil || revokedAt == nil {
		t.Fatalf("revoked_at %v %v", revokedAt, err)
	}
	for _, h := range []string{"access-one", "access-a", "access-b"} {
		if acc := must(f.a.OAuth.FindAccess(ctx, h)); acc != nil {
			t.Fatalf("%s still found after the reuse: %+v", h, acc)
		}
	}
	if got := auditActions(t, f.pool); !slices.Equal(got, []string{"oauth.refresh_reuse"}) {
		t.Fatalf("audit %v", got)
	}
	// Any further refresh of the chain is refused and writes nothing.
	for _, h := range []string{"refresh-one", "refresh-a", "refresh-b"} {
		out, err := f.a.OAuth.Refresh(ctx, h, t0.Add(time.Minute), judgeAt(24*time.Hour), nil, func(app.RefreshOutcome) []kernel.AuditEntry {
			t.Fatal("audit called for a revoked chain")
			return nil
		})
		if err != nil || (out.Verdict != domain.RefreshRevoked && out.Verdict != "") {
			t.Fatalf("%s after the reuse: %+v %v", h, out, err)
		}
	}
	if slices.Contains(auditActions(t, f.pool)[1:], "oauth.refresh_reuse") {
		t.Fatal("a second reuse record")
	}
}

func TestRefreshOfATooOldChainRevokesIt(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	g := f.redeemed(t, "one")
	out, err := f.a.OAuth.Refresh(ctx, "refresh-one", t0.Add(time.Minute), judgeAt(time.Second), nil, nil)
	if err != nil || out.Verdict != domain.RefreshChainTooOld || out.Pair != nil || out.Grant.RevokedAt == nil {
		t.Fatalf("refresh %+v %v", out, err)
	}
	if acc := must(f.a.OAuth.FindAccess(ctx, "access-one")); acc != nil {
		t.Fatal("the access token of a too old chain is still found")
	}
	if n := f.count(t, `select count(*) from identity.oauth_grants where id = $1 and revoked_at is not null`, g.ID); n != 1 {
		t.Fatal("the chain is not revoked")
	}
}

func TestRevokeByTokenAndRevokeGrant(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	g := f.redeemed(t, "one")
	other := f.register(t, "Other")
	rec := func(gr app.OAuthGrant) []kernel.AuditEntry {
		return records(auditEntry(&gr.UserID, "oauth.revoke", gr.ID))
	}
	for _, c := range []string{other, "not-a-uuid"} {
		if err := f.a.OAuth.RevokeByToken(ctx, "refresh-one", c, rec); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.a.OAuth.RevokeByToken(ctx, "no-such-token", f.client, rec); err != nil {
		t.Fatal(err)
	}
	if acc := must(f.a.OAuth.FindAccess(ctx, "access-one")); acc == nil {
		t.Fatal("another client revoked the chain")
	}
	if err := f.a.OAuth.RevokeByToken(ctx, "access-one", f.client, rec); err != nil {
		t.Fatal(err)
	}
	if acc := must(f.a.OAuth.FindAccess(ctx, "access-one")); acc != nil {
		t.Fatal("the chain survived its revocation")
	}
	if err := f.a.OAuth.RevokeByToken(ctx, "refresh-one", f.client, rec); err != nil {
		t.Fatal(err)
	}
	if got := auditActions(t, f.pool); !slices.Equal(got, []string{"oauth.revoke"}) {
		t.Fatalf("audit %v", got)
	}

	g2 := f.redeemed(t, "two")
	if _, err := f.a.OAuth.Refresh(ctx, "refresh-two", t0.Add(2*time.Minute), judgeAt(24*time.Hour), func() (app.TokenPair, error) { return pairOf("three"), nil }, nil); err != nil {
		t.Fatal(err)
	}
	list := must(f.a.OAuth.ListGrants(ctx, f.u.ID, t0, 0))
	if len(list) != 1 || list[0].ID != g2.ID || list[0].ClientName != "Claude Code" || list[0].ClientURI != "https://example.com" ||
		!list[0].StartedAt.Equal(t0) || !list[0].LastUsedAt.Equal(t0.Add(2*time.Minute)) {
		t.Fatalf("grants %+v (revoked %s)", list, g.ID)
	}
	stranger := newUser(t, f.a, "oauth-stranger")
	if l := must(f.a.OAuth.ListGrants(ctx, stranger.ID, t0, 0)); l == nil || len(l) != 0 {
		t.Fatalf("a stranger's grants %+v", l)
	}
	revoke := records(auditEntry(&f.u.ID, "oauth.revoke", g2.ID))
	for _, c := range []struct{ user, grant string }{{stranger.ID, g2.ID}, {f.u.ID, noSuchID}, {f.u.ID, "bad"}, {"bad", g2.ID}, {f.u.ID, g.ID}} {
		if ok := must(f.a.OAuth.RevokeGrant(ctx, c.user, c.grant, revoke)); ok {
			t.Fatalf("revoked %+v", c)
		}
	}
	if ok := must(f.a.OAuth.RevokeGrant(ctx, f.u.ID, g2.ID, revoke)); !ok {
		t.Fatal("the person could not revoke their chain")
	}
	if ok := must(f.a.OAuth.RevokeGrant(ctx, f.u.ID, g2.ID, revoke)); ok {
		t.Fatal("a chain was revoked twice")
	}
	if l := must(f.a.OAuth.ListGrants(ctx, f.u.ID, t0, 0)); len(l) != 0 {
		t.Fatalf("grants after revocation %+v", l)
	}
	if acc := must(f.a.OAuth.FindAccess(ctx, "access-three")); acc != nil {
		t.Fatal("the revoked chain's access token is still found")
	}
	if got := auditActions(t, f.pool); !slices.Equal(got, []string{"oauth.revoke", "oauth.revoke"}) {
		t.Fatalf("audit %v", got)
	}
}

func TestDisableRevokesOAuthGrants(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	f.redeemed(t, "one")
	f.issueCode(t, "req-pending", "code-pending", t0.Add(domain.AuthCodeTTL))
	other := newUser(t, f.a, "oauth-other")
	f.issueCode(t, "req-o", "code-o", t0.Add(domain.AuthCodeTTL))
	sqlExec(t, f.pool, `update identity.oauth_codes set user_id = $1 where hash = 'code-o'`, other.ID)
	og := must(f.a.OAuth.Redeem(ctx, "code-o", t0, issuing(pairOf("o")), nil))

	found := must(f.a.Users.DisableTx(ctx, f.u.ID, f.u.ID, t0, records(auditEntry(nil, "user.disable", f.u.ID))))
	if !found {
		t.Fatal("not found")
	}
	if n := f.count(t, `select count(*) from identity.oauth_grants where user_id = $1`, f.u.ID); n != 0 {
		t.Fatalf("chains left %d", n)
	}
	if n := f.count(t, `select count(*) from identity.oauth_codes where user_id = $1`, f.u.ID); n != 0 {
		t.Fatalf("codes left %d", n)
	}
	if acc := must(f.a.OAuth.FindAccess(ctx, "access-one")); acc != nil {
		t.Fatal("the disabled person's access token is still found")
	}
	if acc := must(f.a.OAuth.FindAccess(ctx, "access-o")); acc == nil || acc.GrantID != og.ID {
		t.Fatal("another person's chain was removed")
	}
	if got := auditActions(t, f.pool); !slices.Equal(got, []string{"user.disable"}) {
		t.Fatalf("audit %v", got)
	}
}

func TestPruneUnusedClients(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	used := f.client
	f.issueCode(t, "req-1", "code-1", t0.Add(domain.AuthCodeTTL)) // stamps last_granted_at
	stale := f.register(t, "Stale")
	fresh := f.register(t, "Fresh")
	sqlExec(t, f.pool, `update identity.oauth_clients set created_at = now() - interval '25 hours' where id in ($1, $2)`, stale, used)
	if err := f.a.OAuth.Prune(ctx, time.Now(), 0); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{used: true, stale: false, fresh: true} {
		if got := must(f.a.OAuth.FindClient(ctx, id)) != nil; got != want {
			t.Errorf("client %s present %v, want %v", id, got, want)
		}
	}
}

func TestOAuthPruneDeletesWhatIsDeadInBatches(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	live := f.redeemed(t, "live")
	dead := f.redeemed(t, "dead")
	if ok := must(f.a.OAuth.RevokeGrant(ctx, f.u.ID, dead.ID, nil)); !ok {
		t.Fatal("revoke")
	}
	// Five expired access tokens on the live chain, one live; expired requests and codes, live ones.
	sqlExec(t, f.pool, `insert into identity.oauth_tokens (hash, grant_id, kind, expires_at)
		select 'old-' || g, $1::uuid, 'access', $2::timestamptz from generate_series(1, 5) g`, live.ID, t0)
	f.issueCode(t, "req-c1", "c-old", t0)
	f.issueCode(t, "req-c2", "c-live", t0.Add(time.Hour))
	// Saved at a time none of them has expired yet, so SaveRequest's own cleanup leaves them to Prune.
	for i, exp := range []time.Time{t0, t0.Add(-time.Second), t0.Add(time.Hour)} {
		r := f.request(exp)
		if err := f.a.OAuth.SaveRequest(ctx, []string{"r-old-1", "r-old-2", "r-live"}[i], r, t0.Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}
	}

	s := &pgOAuthStore{pool: f.pool, batch: 2}
	if err := s.Prune(ctx, t0, 0); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, `select count(*) from identity.oauth_tokens where hash like 'old-%'`); n != 0 {
		t.Fatalf("expired access tokens left %d", n)
	}
	if acc := must(f.a.OAuth.FindAccess(ctx, "access-live")); acc == nil {
		t.Fatal("a live access token was pruned")
	}
	if n := f.count(t, `select count(*) from identity.oauth_tokens where hash = 'refresh-live'`); n != 1 {
		t.Fatal("a live refresh token was pruned")
	}
	if n := f.count(t, `select count(*) from identity.oauth_grants where id = $1`, dead.ID); n != 0 {
		t.Fatal("a revoked chain was kept")
	}
	if n := f.count(t, `select count(*) from identity.oauth_tokens where grant_id = $1`, dead.ID); n != 0 {
		t.Fatal("a revoked chain's tokens were kept")
	}
	if n := f.count(t, `select count(*) from identity.oauth_requests`); n != 1 {
		t.Fatalf("requests left %d", n)
	}
	if n := f.count(t, `select count(*) from identity.oauth_codes`); n != 1 {
		t.Fatalf("codes left %d", n)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.Prune(cctx, t0.Add(1000*time.Hour), 0); err == nil {
		t.Fatal("a cancelled prune reported success")
	}
}

// The writes of the store write their audit records on their own transaction: on a pool of one
// connection each finishes within the bound, and a failed audit insert rolls the decision back.
func TestOAuthAuditInTheSameTransaction(t *testing.T) {
	pool, setupA := setup(t)
	a := singleConnection(t, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	f := oauthFixture{pool: pool, a: a, u: newUser(t, setupA, "oauth-one-conn")}
	f.client = f.register(t, "One")
	rec := records(auditEntry(nil, "oauth.x", ""))
	if err := a.OAuth.SaveRequest(ctx, "req-1", f.request(t0.Add(time.Minute)), t0); err != nil {
		t.Fatal(err)
	}
	if ok, err := a.OAuth.Decide(ctx, "req-1", t0, true, f.code("code-1", t0.Add(time.Minute)), rec); err != nil || !ok {
		t.Fatalf("decide %v %v", ok, err)
	}
	g, err := a.OAuth.Redeem(ctx, "code-1", t0, issuing(pairOf("one")), func(app.OAuthGrant) []kernel.AuditEntry { return rec })
	if err != nil || g == nil {
		t.Fatalf("redeem %v %v", g, err)
	}
	if _, err := a.OAuth.Refresh(ctx, "refresh-one", t0, judgeAt(time.Hour), func() (app.TokenPair, error) { return pairOf("two"), nil },
		func(app.RefreshOutcome) []kernel.AuditEntry { return rec }); err != nil {
		t.Fatal(err)
	}
	if err := a.OAuth.RevokeByToken(ctx, "access-two", f.client, func(app.OAuthGrant) []kernel.AuditEntry { return rec }); err != nil {
		t.Fatal(err)
	}
	if n := len(auditActions(t, pool)); n != 4 {
		t.Fatalf("records %d", n)
	}

	failAuditInserts(t, pool)
	if err := a.OAuth.SaveRequest(ctx, "req-2", f.request(t0.Add(time.Minute)), t0); err != nil {
		t.Fatal(err)
	}
	if _, err := a.OAuth.Decide(ctx, "req-2", t0, true, f.code("code-2", t0.Add(time.Minute)), rec); err == nil {
		t.Fatal("a failed audit insert did not fail the decision")
	}
	if r := must(a.OAuth.FindRequest(ctx, "req-2", t0)); r == nil {
		t.Fatal("the request was consumed although the decision rolled back")
	}
	if n := f.count(t, `select count(*) from identity.oauth_codes where hash = 'code-2'`); n != 0 {
		t.Fatal("the code was stored although the decision rolled back")
	}

	// A code stored before the failure: a redemption whose audit insert fails rolls back whole. No
	// chain is created and the code stays (it is consumed only by a redemption that commits: a
	// success, an expiry, a refused person or an issue refusal; a failure of the store is none).
	sqlExec(t, pool, `alter table platform.audit_log disable trigger fail_audit`)
	if ok, err := a.OAuth.Decide(ctx, "req-2", t0, true, f.code("code-2", t0.Add(time.Minute)), nil); err != nil || !ok {
		t.Fatalf("decide %v %v", ok, err)
	}
	sqlExec(t, pool, `alter table platform.audit_log enable trigger fail_audit`)
	grants := f.count(t, `select count(*) from identity.oauth_grants`)
	if g, err := a.OAuth.Redeem(ctx, "code-2", t0, issuing(pairOf("x")), func(app.OAuthGrant) []kernel.AuditEntry { return rec }); err == nil || g != nil {
		t.Fatalf("a failed audit insert did not fail the redemption: %v %v", g, err)
	}
	if n := f.count(t, `select count(*) from identity.oauth_grants`); n != grants {
		t.Fatal("a chain was created although the redemption rolled back")
	}
	if n := f.count(t, `select count(*) from identity.oauth_codes where hash = 'code-2'`); n != 1 {
		t.Fatal("the code is gone although the redemption rolled back")
	}

	// A live chain (pair "live"): a refresh, a reuse, a revocation by token and by the person, each
	// with a failing audit insert, change nothing.
	sqlExec(t, pool, `alter table platform.audit_log disable trigger fail_audit`)
	live, err := a.OAuth.Redeem(ctx, "code-2", t0, issuing(pairOf("live")), nil)
	if err != nil || live == nil {
		t.Fatalf("redeem %v %v", live, err)
	}
	sqlExec(t, pool, `alter table platform.audit_log enable trigger fail_audit`)
	if _, err := a.OAuth.Refresh(ctx, "refresh-live", t0, judgeAt(time.Hour), func() (app.TokenPair, error) { return pairOf("three"), nil },
		func(app.RefreshOutcome) []kernel.AuditEntry { return rec }); err == nil {
		t.Fatal("a failed audit insert did not fail the refresh")
	}
	if n := f.count(t, `select count(*) from identity.oauth_tokens where hash = 'refresh-live' and used_at is null`); n != 1 {
		t.Fatal("the refresh token was used although the refresh rolled back")
	}
	if n := f.count(t, `select count(*) from identity.oauth_tokens where hash in ('access-three', 'refresh-three')`); n != 0 {
		t.Fatal("a pair was stored although the refresh rolled back")
	}
	sqlExec(t, pool, `update identity.oauth_tokens set used_at = $1 where hash = 'refresh-live'`, t0)
	if _, err := a.OAuth.Refresh(ctx, "refresh-live", t0, judgeAt(time.Hour), nil,
		func(app.RefreshOutcome) []kernel.AuditEntry { return rec }); err == nil {
		t.Fatal("a failed audit insert did not fail the reuse revocation")
	}
	sqlExec(t, pool, `update identity.oauth_tokens set used_at = null where hash = 'refresh-live'`)
	if err := a.OAuth.RevokeByToken(ctx, "refresh-live", f.client, func(app.OAuthGrant) []kernel.AuditEntry { return rec }); err == nil {
		t.Fatal("a failed audit insert did not fail the revocation by token")
	}
	if ok, err := a.OAuth.RevokeGrant(ctx, f.u.ID, live.ID, rec); err == nil || ok {
		t.Fatalf("a failed audit insert did not fail the revocation: %v %v", ok, err)
	}
	if n := f.count(t, `select count(*) from identity.oauth_grants where id = $1 and revoked_at is null`, live.ID); n != 1 {
		t.Fatal("the chain was revoked although every revocation rolled back")
	}
	if acc := must(a.OAuth.FindAccess(ctx, "access-live")); acc == nil {
		t.Fatal("the access token is gone although every revocation rolled back")
	}
}

// Redeem and DisableTx take the person's row before the code's: run together over and over they
// never deadlock, and a disabled person never keeps a chain or a code.
func TestRedeemAndDisableNeverDeadlock(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	for i := range 50 {
		u := newUser(t, f.a, fmt.Sprintf("race-%d", i))
		req, code := fmt.Sprintf("req-race-%d", i), fmt.Sprintf("code-race-%d", i)
		if err := f.a.OAuth.SaveRequest(ctx, req, f.request(t0.Add(time.Minute)), t0); err != nil {
			t.Fatal(err)
		}
		c := f.code(code, t0.Add(time.Minute))
		c.UserID = u.ID
		if ok, err := f.a.OAuth.Decide(ctx, req, t0, true, c, nil); err != nil || !ok {
			t.Fatalf("decide %v %v", ok, err)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		var redeemErr, disableErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, redeemErr = f.a.OAuth.Redeem(ctx, code, t0, issuing(pairOf(fmt.Sprintf("race-%d", i))), nil)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, disableErr = f.a.Users.DisableTx(ctx, u.ID, u.ID, t0, records(auditEntry(nil, "user.disable", u.ID)))
		}()
		close(start)
		wg.Wait()
		if redeemErr != nil || disableErr != nil {
			t.Fatalf("iteration %d: redeem %v, disable %v", i, redeemErr, disableErr)
		}
		if n := f.count(t, `select (select count(*) from identity.oauth_grants where user_id = $1) + (select count(*) from identity.oauth_codes where user_id = $1)`, u.ID); n != 0 {
			t.Fatalf("iteration %d: the disabled person keeps %d chains or codes", i, n)
		}
	}
}

func TestAuditViaOAuthIsAccepted(t *testing.T) {
	f := newOAuthFixture(t)
	g := f.redeemed(t, "one")
	ctx := kernel.WithAuditContext(context.Background(), kernel.AuditContext{Via: kernel.AuditViaOAuth})
	if ok, err := f.a.OAuth.RevokeGrant(ctx, f.u.ID, g.ID, records(auditEntry(&f.u.ID, "oauth.revoke", g.ID))); err != nil || !ok {
		t.Fatalf("revoke %v %v", ok, err)
	}
	rows := auditRows(t, f.pool)
	if len(rows) != 1 || rows[0].Via == nil || *rows[0].Via != "oauth" {
		t.Fatalf("records %+v", rows)
	}
}

// With a maximum session, Prune also drops every chain started that long ago or earlier, with its
// tokens; a younger chain stays. Without one (0) no chain goes for its age.
func TestPruneDropsChainsOlderThanTheMaxSession(t *testing.T) {
	ctx := context.Background()
	f := newOAuthFixture(t)
	old := f.redeemed(t, "old")
	young := f.redeemed(t, "young")
	sqlExec(t, f.pool, `update identity.oauth_grants set started_at = $2 where id = $1`, old.ID, t0.Add(-30*24*time.Hour))
	if err := f.a.OAuth.Prune(ctx, t0, 0); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, `select count(*) from identity.oauth_grants`); n != 2 {
		t.Fatalf("chains after a prune without a maximum session %d", n)
	}
	s := &pgOAuthStore{pool: f.pool, batch: 1}
	if err := s.Prune(ctx, t0, 30*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, `select count(*) from identity.oauth_grants where id = $1`, old.ID); n != 0 {
		t.Fatal("a chain as old as the maximum session was kept")
	}
	if n := f.count(t, `select count(*) from identity.oauth_tokens where grant_id = $1`, old.ID); n != 0 {
		t.Fatal("the old chain's tokens were kept")
	}
	if acc := must(f.a.OAuth.FindAccess(ctx, "access-young")); acc == nil || acc.GrantID != young.ID {
		t.Fatal("a younger chain was pruned")
	}
	if n := f.count(t, `select count(*) from identity.oauth_tokens where hash = 'refresh-young'`); n != 1 {
		t.Fatal("a younger chain's refresh token was pruned")
	}
}
