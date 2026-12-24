package app

import (
	"context"
	"errors"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// Clients known by a client ID metadata document (MCP 2026-07-28, "Client Registration"): the
// client_id is an https URL, the gateway fetches the document at /oauth/authorize only (never at
// the token or revocation endpoint) and keeps it as an identity.oauth_clients row.

// storedClient is the client a client_id names without fetching anything: a registered client by
// its id (never a metadata-document client's internal id), a metadata-document client by its URL
// while OAuthCIMD is on. nil: unknown.
func storedClient(ctx context.Context, deps Deps, clientID string) (*OAuthClient, error) {
	if domain.ClassifyClientID(clientID) == domain.ClientIDMetadataURL {
		if !deps.OAuthCIMD {
			return nil, nil
		}
		return deps.OAuth.FindClientByMetadataURL(ctx, clientID)
	}
	c, err := deps.OAuth.FindClient(ctx, clientID)
	if err != nil || c == nil || c.MetadataURL != "" {
		return nil, err
	}
	return c, nil
}

// authorizeClient is the client of an authorization request: as storedClient, except that a
// metadata document not fresh any more is fetched again (the fetch counted against ip and the
// URL). A document that cannot be fetched or is refused leaves a stored one serving while
// domain.MetadataUsable; past that the client is unknown.
func authorizeClient(ctx context.Context, deps Deps, ip, clientID string) (*OAuthClient, error) {
	if !deps.OAuthCIMD || domain.ClassifyClientID(clientID) != domain.ClientIDMetadataURL {
		return storedClient(ctx, deps, clientID)
	}
	c, err := deps.OAuth.FindClientByMetadataURL(ctx, clientID)
	if err != nil {
		return nil, err
	}
	now := deps.Clock.Now()
	if c != nil && domain.MetadataFresh(c.MetadataFetchedAt, c.MetadataMaxAge, now) {
		return c, nil
	}
	reg, maxAge, ok, err := fetchDocument(ctx, deps, ip, clientID)
	switch {
	case err != nil:
		return nil, err
	case ok:
		return deps.OAuth.UpsertMetadataClient(ctx, clientID, reg, now, maxAge)
	case c != nil && domain.MetadataUsable(c.MetadataFetchedAt, now):
		return c, nil
	}
	return nil, nil
}

// fetchDocument fetches and validates the document of url within the budgets (RegisterLimiter per
// address, CIMDURLLimiter per URL). ok is false when a budget refuses, the fetch fails or the
// document is refused; err only comes from a limiter.
func fetchDocument(ctx context.Context, deps Deps, ip, url string) (reg domain.ClientRegistration, maxAge time.Duration, ok bool, err error) {
	if deps.ClientMetadata == nil {
		return reg, 0, false, nil
	}
	if deps.RegisterLimiter != nil {
		allowed, _, _, err := deps.RegisterLimiter.Hit(ctx, ip)
		if err != nil || !allowed {
			if err == nil {
				kernel.MetricsOr(deps.Metrics).LimiterHit(kernel.LimiterOAuthRegister)
			}
			return reg, 0, false, err
		}
	}
	if deps.CIMDURLLimiter != nil {
		allowed, _, _, err := deps.CIMDURLLimiter.Hit(ctx, url)
		if err != nil || !allowed {
			return reg, 0, false, err
		}
	}
	doc, ferr := deps.ClientMetadata.Fetch(ctx, url)
	reason := ""
	if ferr != nil {
		reason = "error"
		var fe FetchError
		if errors.As(ferr, &fe) {
			reason = fe.Reason
		}
	} else if reg, ferr = domain.NewClientMetadata(url, doc.Body); ferr != nil {
		reason = "invalid_document"
	}
	if ferr != nil {
		// Once per fetch the URL budget allowed, so at most once per URL per minute; the host and the
		// label only, never the body, the address dialled or the whole URL.
		if deps.Logger != nil {
			deps.Logger.WarnContext(ctx, "oauth: client metadata document unusable",
				"clientHost", domain.MetadataClientHost(url), "reason", reason)
		}
		return reg, 0, false, nil
	}
	return reg, domain.MetadataMaxAge(doc.CacheControl), true, nil
}
