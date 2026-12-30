// Package http holds the REST routes of the identity module: sign-in (OIDC and one-time links),
// sessions, API tokens and people. The session guards and the principal are the identity root
// package's.
package http

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// Options configure the routes.
// COOKIE_SECURE is not among them: it is the service's (identity.Options), so the cookies set here
// and the session the guards read always agree on the name.
type Options struct {
	// OIDCConfigured says whether OIDC_* is set; without it people sign in with a one-time link.
	OIDCConfigured bool
	// Logger receives the unexpected error of the login callback; nil is slog's default.
	Logger *slog.Logger
	// Version is the version the bridge card names; "" is "dev".
	Version string
}

type handlers struct {
	d   app.Deps
	o   Options
	svc *identity.Service
	// secure is COOKIE_SECURE, read from the service.
	secure bool
}

// Routes is everything identity serves under /api: auth, tokens, users, local groups; with OAuth on
// (Deps.OAuthEnabled) also the authorization server under /oauth and /.well-known and the consent
// API under /api/oauth (session). The prefixes
// guard every path under /api/tokens (session) and /api/users, /api/groups and /api/ecosystem (session, then admin), so an unknown path there
// is answered by the guard, not by a 404. /api/auth has no prefix guard. The guards are the identity
// root package's (this layer may import its own root).
func Routes(svc *identity.Service, d app.Deps, o Options) ([]httpx.Route, []httpx.Prefix) {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	h := &handlers{d: d, o: o, svc: svc, secure: svc.CookieSecure()}
	fn := func(f func(http.ResponseWriter, *http.Request)) http.Handler { return http.HandlerFunc(f) }
	routes := []httpx.Route{
		{Method: "GET", Path: "/api/auth/methods", Handler: fn(h.methods)},
		{Method: "POST", Path: "/api/auth/link", Handler: fn(h.link)},
		{Method: "GET", Path: "/api/auth/login", Handler: fn(h.login)},
		{Method: "GET", Path: "/api/auth/callback", Handler: fn(h.callback)},
		{Method: "POST", Path: "/api/auth/logout", Handler: fn(h.logout)},
		{Method: "POST", Path: "/api/auth/logout-all", Handler: httpx.Chain(fn(h.logoutAll), svc.RequireSession())},
		{Method: "GET", Path: "/api/auth/me", Handler: httpx.Chain(fn(h.me), svc.RequireSession())},
		{Method: "GET", Path: "/api/tokens", Handler: fn(h.listTokens)},
		{Method: "POST", Path: "/api/tokens", Handler: fn(h.createToken)},
		{Method: "DELETE", Path: "/api/tokens/{id}", Handler: fn(h.revokeToken)},
		{Method: "POST", Path: "/api/tokens/{id}/rotate", Handler: fn(h.rotateToken)},
		{Method: "GET", Path: "/api/users", Handler: fn(h.listUsers)},
		{Method: "POST", Path: "/api/users/service-accounts", Handler: fn(h.createServiceAccount)},
		{Method: "GET", Path: "/api/users/{id}/tokens", Handler: fn(h.listUserTokens)},
		{Method: "POST", Path: "/api/users/{id}/tokens", Handler: fn(h.createServiceAccountToken)},
		{Method: "PUT", Path: "/api/users/{id}/groups", Handler: fn(h.setServiceAccountGroups)},
		{Method: "POST", Path: "/api/users/{id}/disabled", Handler: fn(h.setDisabled)},
		{Method: "POST", Path: "/api/users/{id}/unlink", Handler: fn(h.unlinkUser)},
		{Method: "GET", Path: "/api/groups", Handler: fn(h.listGroups)},
		{Method: "POST", Path: "/api/groups", Handler: fn(h.createGroup)},
		{Method: "GET", Path: "/api/groups/known", Handler: fn(h.knownGroups)},
		{Method: "DELETE", Path: "/api/groups/{id}", Handler: fn(h.deleteGroup)},
		{Method: "PUT", Path: "/api/groups/{id}/members", Handler: fn(h.setGroupMembers)},
		{Method: "GET", Path: "/api/ecosystem", Handler: fn(h.ecosystemStatus)},
		{Method: "POST", Path: "/api/ecosystem/link", Handler: fn(h.linkEcosystem)},
		{Method: "POST", Path: "/api/ecosystem/unlink", Handler: fn(h.unlinkEcosystem)},
		{Method: "GET", Path: "/api/ecosystem/bridge", Handler: fn(h.bridgeStatus)},
		{Method: "POST", Path: "/api/ecosystem/bridge", Handler: fn(h.registerBridge)},
		{Method: "DELETE", Path: "/api/ecosystem/bridge", Handler: fn(h.removeBridge)},
		{Method: "GET", Path: "/api/ecosystem/agents", Handler: fn(h.registryAgents)},
		// The agents registry reads the card and may call the interface it names: neither has a
		// credential. A person who has no session on /delegate is sent to sign in.
		{Method: "GET", Path: "/bridge/agent-card.json", Handler: fn(h.bridgeCard)},
		{Method: "POST", Path: "/bridge/a2a", Handler: fn(h.bridgeA2A)},
		{Method: "GET", Path: "/delegate/{server}", Handler: fn(h.delegate)},
	}
	session := svc.RequireSession()
	prefixes := []httpx.Prefix{
		{Path: "/api/tokens", Middleware: []httpx.Middleware{session}},
		{Path: "/api/users", Middleware: []httpx.Middleware{session, identity.RequireAdmin()}},
		{Path: "/api/groups", Middleware: []httpx.Middleware{session, identity.RequireAdmin()}},
		{Path: "/api/ecosystem", Middleware: []httpx.Middleware{session, identity.RequireAdmin()}},
	}
	if d.OAuthEnabled {
		r, p := h.oauthRoutes()
		routes, prefixes = append(routes, r...), append(prefixes, p...)
	}
	return routes, prefixes
}

func (h *handlers) principal(w http.ResponseWriter, r *http.Request) (domain.Principal, bool) {
	p, ok := identity.PrincipalOf(r)
	if !ok {
		httpx.WriteError(w, "unauthenticated", "sign in required")
	}
	return p, ok
}

// writeJSON writes v like JSON.stringify: no HTML escaping, no trailing newline.
func writeJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		httpx.WriteError(w, "internal", "Internal error")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(bytes.TrimRight(buf.Bytes(), "\n"))
}

func noContent(w http.ResponseWriter) { w.WriteHeader(http.StatusNoContent) }

// redirect answers 302. Like the TypeScript framework, a location with a character above U+00FF
// (which a header cannot carry) is percent-encoded as JavaScript's encodeURI does; one within
// Latin-1 is sent as it is (an accepted difference: the bytes are UTF-8 here).
func redirect(w http.ResponseWriter, location string) {
	for _, r := range location {
		if r > 0xFF {
			location = encodeURI(location)
			break
		}
	}
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusFound)
}

// iso is JavaScript's Date.toISOString: milliseconds and a Z.
func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func isoPtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := iso(*t)
	return &s
}

// uuidShape is zod's z.uuid() (RFC 9562 versions 1-8 and the nil and max UUIDs).
var uuidShape = regexp.MustCompile(`^(?:[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)

// parseID answers an id that is not a UUID with the route's 404: such an id cannot exist, and this
// keeps it away from Postgres.
func parseID(w http.ResponseWriter, r *http.Request, what string) (string, bool) {
	id := httpx.PathParam(r, "id")
	if !uuidShape.MatchString(id) {
		httpx.WriteError(w, domain.CodeNotFound, what+" not found")
		return "", false
	}
	return id, true
}

func itoa(n int) string { return strconv.Itoa(n) }

// encodeURI is JavaScript's encodeURI: everything but letters, digits and ;,/?:@&=+$-_.!~*'()# is
// percent-encoded as UTF-8 bytes.
func encodeURI(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte(";,/?:@&=+$-_.!~*'()#", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}
