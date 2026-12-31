package app_test

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// fakeOAuthToken is a stored access or refresh token of a chain (by hash).
type fakeOAuthToken struct {
	grantID   string
	access    bool
	expiresAt time.Time
	usedAt    *time.Time
}

// fakeOAuth mirrors the Postgres OAuthStore: the same consumption, rotation and revocation rules,
// each write's audit records committed with it (store.commit) or the write not applied.
type fakeOAuth struct {
	s        *store
	clock    *fakeClock
	clients  map[string]*app.OAuthClient
	requests map[string]app.OAuthRequest
	codes    map[string]app.OAuthCode
	grants   []*app.OAuthGrant
	tokens   map[string]*fakeOAuthToken
	next     int
	// fail makes every call fail; calls lists the calls in order.
	fail  error
	calls []string
}

func newFakeOAuth(s *store, clock *fakeClock) *fakeOAuth {
	return &fakeOAuth{
		s: s, clock: clock, clients: map[string]*app.OAuthClient{}, requests: map[string]app.OAuthRequest{},
		codes: map[string]app.OAuthCode{}, tokens: map[string]*fakeOAuthToken{},
	}
}

func (o *fakeOAuth) call(name string) error {
	o.calls = append(o.calls, name)
	return o.fail
}

func (o *fakeOAuth) grant(id string) *app.OAuthGrant {
	for _, g := range o.grants {
		if g.ID == id {
			return g
		}
	}
	return nil
}

// revoke revokes a live chain and deletes its access tokens.
func (o *fakeOAuth) revoke(g *app.OAuthGrant, at time.Time) {
	g.RevokedAt = &at
	for h, t := range o.tokens {
		if t.grantID == g.ID && t.access {
			delete(o.tokens, h)
		}
	}
}

func (o *fakeOAuth) storePair(grantID string, p app.TokenPair) {
	o.tokens[p.AccessHash] = &fakeOAuthToken{grantID: grantID, access: true, expiresAt: p.AccessExpiresAt}
	o.tokens[p.RefreshHash] = &fakeOAuthToken{grantID: grantID}
}

func (o *fakeOAuth) RegisterClient(_ context.Context, c domain.ClientRegistration) (string, error) {
	if err := o.call("registerClient"); err != nil {
		return "", err
	}
	o.next++
	id := fmt.Sprintf("client-%d", o.next)
	o.clients[id] = &app.OAuthClient{ID: id, Name: c.Name, ClientURI: c.ClientURI, RedirectURIs: slices.Clone(c.RedirectURIs), ApplicationType: c.ApplicationType}
	return id, nil
}

func (o *fakeOAuth) FindClient(_ context.Context, id string) (*app.OAuthClient, error) {
	if err := o.call("findClient"); err != nil {
		return nil, err
	}
	if c := o.clients[id]; c != nil {
		cp := *c
		return &cp, nil
	}
	return nil, nil
}

func (o *fakeOAuth) SaveRequest(_ context.Context, idHash string, r app.OAuthRequest, now time.Time) error {
	if err := o.call("saveRequest"); err != nil {
		return err
	}
	for h, q := range o.requests {
		if !now.Before(q.ExpiresAt) {
			delete(o.requests, h)
		}
	}
	o.requests[idHash] = r
	return nil
}

func (o *fakeOAuth) FindRequest(_ context.Context, idHash string, now time.Time) (*app.OAuthRequest, error) {
	if err := o.call("findRequest"); err != nil {
		return nil, err
	}
	r, ok := o.requests[idHash]
	if !ok || !now.Before(r.ExpiresAt) {
		return nil, nil
	}
	return &r, nil
}

func (o *fakeOAuth) Decide(_ context.Context, idHash string, now time.Time, allow bool, code *app.OAuthCode, audit []kernel.AuditEntry) (bool, error) {
	if err := o.call("decide"); err != nil {
		return false, err
	}
	r, ok := o.requests[idHash]
	if !ok || !now.Before(r.ExpiresAt) {
		return false, nil
	}
	if allow && code == nil {
		return false, fmt.Errorf("allow without a code")
	}
	if err := o.s.commit("oauth.decide", audit); err != nil {
		return false, err
	}
	delete(o.requests, idHash)
	if allow {
		o.codes[code.Hash] = *code
		if c := o.clients[r.ClientID]; c != nil {
			at := o.clock.Now()
			c.LastGrantedAt = &at
		}
	}
	return true, nil
}

func (o *fakeOAuth) Redeem(_ context.Context, codeHash string, now time.Time, issue func(app.OAuthCode) (app.TokenPair, error), audit kernel.AuditFor[app.OAuthGrant]) (*app.OAuthGrant, error) {
	if err := o.call("redeem"); err != nil {
		return nil, err
	}
	c, ok := o.codes[codeHash]
	if !ok {
		return nil, nil
	}
	delete(o.codes, codeHash) // strictly one-time
	if u := o.s.userByID(c.UserID); u == nil || u.Disabled || !now.Before(c.ExpiresAt) {
		return nil, nil
	}
	pair, err := issue(c)
	if err != nil {
		return nil, err
	}
	o.next++
	g := app.OAuthGrant{ID: fmt.Sprintf("grant-%d", o.next), UserID: c.UserID, ClientID: c.ClientID, Scope: c.Scope, Resource: c.Resource, StartedAt: now}
	if err := o.s.commit("oauth.redeem", auditOf(audit, g)); err != nil {
		o.codes[codeHash] = c // rolled back: the code stays
		return nil, err
	}
	o.grants = append(o.grants, &g)
	o.storePair(g.ID, pair)
	out := g
	return &out, nil
}

func (o *fakeOAuth) Refresh(_ context.Context, refreshHash string, now time.Time, judge func(app.RefreshRow) domain.RefreshVerdict, issue func() (app.TokenPair, error), audit kernel.AuditFor[app.RefreshOutcome]) (app.RefreshOutcome, error) {
	if err := o.call("refresh"); err != nil {
		return app.RefreshOutcome{}, err
	}
	t := o.tokens[refreshHash]
	if t == nil || t.access {
		return app.RefreshOutcome{}, nil
	}
	g := o.grant(t.grantID)
	out := app.RefreshOutcome{Grant: *g}
	out.Verdict = judge(app.RefreshRow{
		GrantID: g.ID, UserID: g.UserID, ClientID: g.ClientID, Scope: g.Scope, Resource: g.Resource,
		StartedAt: g.StartedAt, UsedAt: t.usedAt, RevokedAt: g.RevokedAt,
	})
	switch out.Verdict {
	case domain.RefreshRotate:
		pair, err := issue()
		if err != nil {
			return app.RefreshOutcome{}, err
		}
		out.Pair = &pair
		if err := o.s.commit("oauth.refresh", auditOf(audit, out)); err != nil {
			return app.RefreshOutcome{}, err
		}
		used := now
		t.usedAt = &used
		o.storePair(g.ID, pair)
	case domain.RefreshReused, domain.RefreshChainTooOld:
		at := now
		out.Grant.RevokedAt = &at
		if err := o.s.commit("oauth.refresh", auditOf(audit, out)); err != nil {
			return app.RefreshOutcome{}, err
		}
		o.revoke(g, now)
	}
	return out, nil
}

func (o *fakeOAuth) FindAccess(_ context.Context, accessHash string) (*app.AccessRow, error) {
	if err := o.call("findAccess"); err != nil {
		return nil, err
	}
	t := o.tokens[accessHash]
	if t == nil || !t.access {
		return nil, nil
	}
	g := o.grant(t.grantID)
	name := ""
	if client := o.clients[g.ClientID]; client != nil {
		name = client.Name
	}
	return &app.AccessRow{ClientID: g.ClientID, ClientName: name, GrantID: g.ID, UserID: g.UserID, Resource: g.Resource, ExpiresAt: t.expiresAt, StartedAt: g.StartedAt, GrantRevoked: g.RevokedAt != nil}, nil
}

func (o *fakeOAuth) RevokeByToken(_ context.Context, tokenHash, clientID string, audit kernel.AuditFor[app.OAuthGrant]) error {
	if err := o.call("revokeByToken"); err != nil {
		return err
	}
	t := o.tokens[tokenHash]
	if t == nil {
		return nil
	}
	g := o.grant(t.grantID)
	if g.ClientID != clientID || g.RevokedAt != nil {
		return nil
	}
	at := o.clock.Now()
	revoked := *g
	revoked.RevokedAt = &at
	if err := o.s.commit("oauth.revokeByToken", auditOf(audit, revoked)); err != nil {
		return err
	}
	o.revoke(g, at)
	return nil
}

func (o *fakeOAuth) ListGrants(_ context.Context, userID string, now time.Time, maxSession time.Duration) ([]app.GrantSummary, error) {
	if err := o.call("listGrants"); err != nil {
		return nil, err
	}
	var out []app.GrantSummary
	for i := len(o.grants) - 1; i >= 0; i-- {
		g := o.grants[i]
		if g.UserID == userID && g.RevokedAt == nil && !domain.ChainTooOld(g.StartedAt, now, maxSession) {
			c := o.clients[g.ClientID]
			out = append(out, app.GrantSummary{ID: g.ID, ClientName: c.Name, ClientURI: c.ClientURI, StartedAt: g.StartedAt, LastUsedAt: g.StartedAt})
		}
	}
	return out, nil
}

func (o *fakeOAuth) RevokeGrant(_ context.Context, userID, grantID string, audit []kernel.AuditEntry) (bool, error) {
	if err := o.call("revokeGrant"); err != nil {
		return false, err
	}
	g := o.grant(grantID)
	if g == nil || g.UserID != userID || g.RevokedAt != nil {
		return false, nil
	}
	if err := o.s.commit("oauth.revokeGrant", audit); err != nil {
		return false, err
	}
	o.revoke(g, o.clock.Now())
	return true, nil
}

func (o *fakeOAuth) Prune(context.Context, time.Time, time.Duration) error { return o.call("prune") }

// liveGrants counts the chains not revoked.
func (o *fakeOAuth) liveGrants() int {
	n := 0
	for _, g := range o.grants {
		if g.RevokedAt == nil {
			n++
		}
	}
	return n
}

// s256Hasher is the fake hasher whose PKCE transform stays in the unreserved alphabet, so the
// challenges it makes are well formed (the real one is SHA-256 in infra).
type s256Hasher struct{ fakeHasher }

func (s256Hasher) Base64URL(s string) string { return "b-" + s }

func (o *fakeOAuth) FindClientByMetadataURL(_ context.Context, u string) (*app.OAuthClient, error) {
	if err := o.call("findClientByMetadataURL"); err != nil {
		return nil, err
	}
	for _, c := range o.clients {
		if c.MetadataURL == u {
			cp := *c
			return &cp, nil
		}
	}
	return nil, nil
}

func (o *fakeOAuth) UpsertMetadataClient(_ context.Context, u string, reg domain.ClientRegistration, fetchedAt time.Time, maxAge time.Duration) (*app.OAuthClient, error) {
	if err := o.call("upsertMetadataClient"); err != nil {
		return nil, err
	}
	var c *app.OAuthClient
	for _, existing := range o.clients {
		if existing.MetadataURL == u {
			c = existing
		}
	}
	if c == nil {
		o.next++
		id := fmt.Sprintf("client-%d", o.next)
		c = &app.OAuthClient{ID: id, MetadataURL: u, CreatedAt: fetchedAt}
		o.clients[id] = c
	}
	c.Name, c.ClientURI, c.RedirectURIs, c.ApplicationType = reg.Name, reg.ClientURI, slices.Clone(reg.RedirectURIs), reg.ApplicationType
	c.MetadataFetchedAt, c.MetadataMaxAge = fetchedAt, maxAge
	cp := *c
	return &cp, nil
}
