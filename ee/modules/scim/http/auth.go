// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package http

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

type callerKey struct{}

// CallerOf is the SCIM client RequireSCIMToken let through on r's context.
func CallerOf(ctx context.Context) (app.Caller, bool) {
	c, ok := ctx.Value(callerKey{}).(app.Caller)
	return c, ok
}

// RequireSCIMToken is the guard of /scim/v2: the Authorization header is the only credential, as
// "Bearer scim_..." (the scheme in any case) or the bare token (Okta's "HTTP Header" mode sends the
// field as the operator typed it); a session cookie is ignored. A missing or malformed header is a
// 401 SCIM error that is not counted; any other bearer value that is not a live SCIM token (an sk_ or oat_ token
// included) is a 401 counted against the client address (httpx.ClientIPOf) by the scim_auth
// limiter, and a locked-out address gets a 429 with Retry-After. A request let through carries the
// Caller (CallerOf), the audit via scim, and the token's id in the access record (never its value).
// An unexpected failure is a 500 logged on logger without its text.
func RequireSCIMToken(d app.Deps, logger *slog.Logger) httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := credentialOf(r.Header.Get("Authorization"))
			if !ok {
				w.Header().Set("WWW-Authenticate", "Bearer")
				writeError(w, domain.Unauthorized("bearer token required"))
				return
			}
			caller, err := app.Authenticate(r.Context(), d, kernel.NewSecret(token), httpx.ClientIPOf(r))
			if err != nil {
				var refused domain.Error
				if !errors.As(err, &refused) {
					writeInternal(w, r, logger, err)
					return
				}
				if refused.Status == http.StatusUnauthorized {
					w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
				}
				writeError(w, refused)
				return
			}
			httpx.SetLogIdentity(r, "", caller.TokenID)
			ctx := kernel.WithAuditVia(context.WithValue(r.Context(), callerKey{}, caller), kernel.AuditViaSCIM)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// credentialOf reads the token of an Authorization header: "Bearer <token>" (bearerToken), else a
// bare value with no white space in it that is not the scheme alone.
func credentialOf(header string) (string, bool) {
	if token, ok := bearerToken(header); ok {
		return token, true
	}
	if header == "" || strings.ContainsAny(header, " \t\r\n") || strings.EqualFold(header, "bearer") {
		return "", false
	}
	return header, true
}

// bearerToken reads "Bearer <token>": the scheme in any case, then spaces or tabs, then one
// non-empty token with no white space in it.
func bearerToken(header string) (string, bool) {
	const scheme = "bearer"
	if len(header) <= len(scheme) || !strings.EqualFold(header[:len(scheme)], scheme) {
		return "", false
	}
	rest := header[len(scheme):]
	token := strings.TrimLeft(rest, " \t")
	if len(token) == len(rest) || token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}
	return token, true
}

// RequireFeature answers every request 403 (a SCIM error, `the licence does not include scim`)
// while allowed reports false. The composition runs it AFTER RequireSCIMToken, so only an
// authenticated identity provider learns of it (an anonymous caller gets the plain 401, which the
// limiter counts): the licence that allowed scim at the start has expired past its grace since. It is judged on
// every request.
func RequireFeature(allowed func() bool) httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !allowed() {
				writeError(w, domain.FeatureNotLicensed())
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
