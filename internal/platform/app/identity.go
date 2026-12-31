package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	idhttp "github.com/ai-pipes/mcp-registry/internal/modules/identity/http"
	idinfra "github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
	"github.com/ai-pipes/mcp-registry/internal/platform/scheduler"
)

// Operator-facing texts of the reference v1.0.1:apps/server/src/platform/{bootstrap,scheduler}.ts.
const (
	msgFirstStartLink        = "first start: open this one-time link within 15 minutes to sign in as admin"
	msgFirstStartFailed      = "first start: could not issue the sign-in link"
	msgMaxLoginAgeIgnored    = "OIDC_MAX_LOGIN_AGE_DAYS is ignored: OIDC is not configured"
	msgLocalAdminEnabled     = "local-admin is enabled while OIDC is configured: disable it once an OIDC admin can sign in"
	msgLocalAdminCheckFailed = "first start: could not check whether local-admin is enabled"
	msgSessionRetentionDone  = "session retention: done"
	msgSessionRetentionFail  = "session retention: run failed"
	msgRateLimitDone         = "rate limit retention: done"
	msgRateLimitFail         = "rate limit retention: run failed"
)

// errEnvBesideLink stops a start with the CALL_TOKEN_* variables and a link made with a link string.
var errEnvBesideLink = errors.New("CALL_TOKEN_ISSUER is set but the gateway is linked to an agents registry: unset CALL_TOKEN_* or run mcp-registry ecosystem unlink")

// sessionRetentionEvery is the period of the pruning job (DAY_MS in v1.0.1:apps/server/src/platform/scheduler.ts).
const sessionRetentionEvery = 24 * time.Hour

// rateLimitRetentionEvery is the period of the job that drops finished identity.rate_limits rows:
// short, so many source addresses cannot grow the table for a day.
const rateLimitRetentionEvery = time.Minute

// ecosystemFeedEvery is the period of the poll of the agents registry's events feed, and
// ecosystemAgentsRetentionEvery that of the job that forgets agents it says nothing about any more.
const (
	ecosystemFeedEvery            = 5 * time.Second
	ecosystemAgentsRetentionEvery = time.Hour
)

// bridgeConsentsEvery is the period of the poll of the consents people were sent to give, and
// bridgeCardEvery that of the registration of the bridge card, which sends a request only while
// something of it waits.
const (
	bridgeConsentsEvery = 5 * time.Second
	bridgeCardEvery     = time.Minute
)

// feedMetrics counts the feed's polls in the process's metrics.
type feedMetrics struct{ m kernel.Metrics }

func (f feedMetrics) Poll(outcome string)  { f.m.EcosystemFeedPolled(outcome) }
func (f feedMetrics) Success(at time.Time) { f.m.EcosystemFeedSucceeded(at) }

// identityWiring is the identity module built from the runtime. Building it makes no request.
type identityWiring struct {
	rt   Runtime
	deps idapp.Deps
	// env is the agents registry of the CALL_TOKEN_* variables; nil while they are unset.
	env   *idinfra.EnvTrust
	links idapp.EcosystemLinkRepository
	// bridge stores the gateway's registration as an agent of the registry, its key included.
	bridge idapp.BridgeRepository
	// catalog is what the bridge asks of the catalog, which is built after identity.
	catalog *lateBridgeCatalog
	// resourceTokens are the resource's access tokens, one cache for every client of the registry.
	resourceTokens *idinfra.ResourceTokens
	service        *identity.Service // built once; identity's routes and the platform's routes share it
}

// unconfiguredOIDC is the provider of a server without OIDC_*: all methods fail with a plain
// error (v1.0.1:apps/server/src/platform/container.ts unconfiguredOidc), which is not the module's idp_unavailable.
type unconfiguredOIDC struct{}

var errOIDCNotConfigured = errors.New("OIDC provider is not configured")

func (unconfiguredOIDC) AuthorizationURL(context.Context, idapp.OIDCAuthorizationInput) (*url.URL, error) {
	return nil, errOIDCNotConfigured
}

func (unconfiguredOIDC) Exchange(context.Context, idapp.OIDCExchangeInput) (domain.OIDCClaims, error) {
	return domain.OIDCClaims{}, errOIDCNotConfigured
}

func (unconfiguredOIDC) ExchangeIdentity(context.Context, idapp.OIDCExchangeInput) (idapp.OIDCIdentity, error) {
	return idapp.OIDCIdentity{}, errOIDCNotConfigured
}

// oidcConfigFor is what the provider adapter gets from the configuration: the client, the redirect
// URI (`new URL('/api/auth/callback', PUBLIC_URL)`), the scopes and the groups claim.
func oidcConfigFor(cfg config.Config, logger *slog.Logger) idinfra.OIDCConfig {
	return idinfra.OIDCConfig{
		Issuer:       cfg.OIDC.Issuer,
		ClientID:     cfg.OIDC.ClientID,
		ClientSecret: cfg.OIDC.ClientSecret,
		RedirectURI:  resolveURL(cfg.PublicURL, "/api/auth/callback"),
		Scopes:       cfg.OIDCScopes,
		GroupsClaim:  cfg.OIDCGroupsClaim,
		SubjectClaim: cfg.OIDCSubjectClaim,
		Logger:       logger,
	}
}

func newIdentityWiring(rt Runtime) identityWiring {
	cfg := rt.Config
	// The limiters count in wall-clock time, as the TypeScript ones do: the system clock.
	pg := idinfra.NewPg(rt.Pool, rt.Clock)
	var provider idapp.OIDCProvider = unconfiguredOIDC{}
	if cfg.OIDC != nil {
		provider = idinfra.NewOIDCProvider(oidcConfigFor(cfg, rt.Logger))
	}
	return identityWiringOver(rt, pg, provider)
}

// identityWiringOver builds the module over the given adapters and provider: the one place that
// decides which limiter serves which use case, and the one place the *identity.Service is built.
// Tests hand it in-memory adapters (with the real limiters of idinfra.NewPg).
func identityWiringOver(rt Runtime, pg idinfra.Adapters, provider idapp.OIDCProvider) identityWiring {
	cfg := rt.Config
	deps := idapp.Deps{
		Users: pg.Users, Groups: pg.Groups, Directory: pg.Directory, DirectoryMode: &idapp.DirectoryMode{}, Tokens: pg.Tokens, Sessions: pg.Sessions, PendingLogins: pg.PendingLogins,
		LoginLinks: pg.LoginLinks, OAuth: pg.OAuth, OIDC: provider,
		Policy:       domain.GroupPolicy{LoginGroup: cfg.OIDCLoginGroup, AdminGroup: cfg.OIDCAdminGroup},
		Hasher:       pg.Hasher,
		Random:       pg.Random,
		TokenLimiter: pg.TokenLimiter, LinkLimiter: pg.LinkLimiter, CallbackLimiter: pg.CallbackLimiter,
		TokenLockAuditLimiter: pg.TokenLockAuditLimiter,
		Metrics:               rt.Metrics,
		Audit:                 rt.Audit, Clock: rt.Clock,
		TokenMaxDays: cfg.APITokenMaxDays, MaxLoginAge: maxLoginAge(cfg), TokensURL: resolveURL(cfg.PublicURL, "/tokens"),
		LinksDisabled: cfg.LoginLinks == "off",
		SessionPolicy: sessionPolicyOf(cfg),
		// MCP_OAUTH: the gateway is the authorization server of its own /mcp, the issuer PUBLIC_URL
		// and the resource <PUBLIC_URL>/mcp (both without trailing slashes).
		OAuthEnabled:         oauthEnabled(cfg),
		OAuthIssuer:          oauthIssuer(cfg),
		OAuthResource:        oauthIssuer(cfg) + "/mcp",
		OAuthMaxSession:      time.Duration(cfg.OAuthMaxSessionDays) * 24 * time.Hour,
		RegisterLimiter:      pg.OAuthRegisterLimiter,
		TokenEndpointLimiter: pg.OAuthTokenLimiter,
		// MCP_OAUTH_CIMD: a client_id may be the URL of a client ID metadata document, fetched
		// through netguard only (whatever UPSTREAM_DENY_PRIVATE says).
		OAuthCIMD:      oauthEnabled(cfg) && cfg.MCPOAuthCIMD == "on",
		ClientMetadata: idinfra.NewClientMetadataFetcher(),
		CIMDURLLimiter: pg.CIMDURLLimiter,
	}
	if rt.Logger != nil {
		deps.Logger, deps.FeedLogger = rt.Logger, rt.Logger
	}
	// CALL_TOKEN_ON_BEHALF: the person of such a token is one of OIDC_ISSUER's. Without OIDC every
	// such token is refused, so the registry is not told to issue them (contract 2).
	deps.OnBehalf = cfg.CallTokenOnBehalf
	if cfg.OIDC != nil {
		deps.PersonIssuer = cfg.OIDC.Issuer
	} else if cfg.CallTokenOnBehalf && rt.Logger != nil {
		rt.Logger.Warn("call tokens: on behalf of a person needs OIDC; such tokens are refused and contract 2 is not declared")
	}
	deps.FeedMetrics = feedMetrics{kernel.MetricsOr(rt.Metrics)}
	// Trust is the CALL_TOKEN_* variables or a link; both at once stop the start (checkEcosystem).
	// Without the variables nothing is logged: the start log stays as it was.
	env := envTrustOf(rt)
	tokens := idinfra.NewResourceTokens()
	deps.EcosystemAgents = pg.EcosystemAgents
	deps.Trust = idinfra.NewEcosystemTrust(idinfra.EcosystemTrustConfig{
		Env: env, Links: pg.EcosystemLinks, Box: rt.Box, Clock: rt.Clock, Logger: rt.Logger,
		Verifiers: func(issuer, audience, jwks string) idapp.CallTokenVerifier {
			return idinfra.NewCallTokenVerifier(idinfra.CallTokenConfig{
				Issuer: issuer, Audience: audience, JWKSURL: jwks, Logger: rt.Logger, Clock: rt.Clock,
			})
		},
	})
	// A link made with a link string (the ecosystem command and /api/ecosystem); refused beside
	// the variables.
	deps.Links, deps.Box, deps.EnvTrust = pg.EcosystemLinks, rt.Box, env != nil
	deps.NewResourceKey = idinfra.GenerateResourceKey
	deps.Registry = idinfra.NewRegistryClient(idinfra.RegistryClientConfig{
		Logger: rt.Logger, Clock: rt.Clock, Tokens: tokens,
	})
	deps.Sections = idinfra.NewResourcePublisher(idinfra.ResourcePublisherConfig{
		Logger: rt.Logger, Clock: rt.Clock, Tokens: tokens,
		OnBehalf: cfg.CallTokenOnBehalf && cfg.OIDC != nil,
	})
	// The bridge: the gateway as an agent of the registry. Without a registration each of its
	// use cases answers that there is none.
	late := &lateBridgeCatalog{}
	deps.Bridge, deps.BridgeDelegations = pg.Bridge, pg.BridgeDelegations
	deps.BridgeConsents, deps.BridgeLogins = pg.BridgeConsents, pg.BridgeLogins
	deps.BridgeRegistry = idinfra.NewBridgeClient(idinfra.RegistryClientConfig{
		Logger: rt.Logger, Clock: rt.Clock, Tokens: tokens,
	})
	deps.BridgeTargets, deps.BridgeNeedsSource = late, late
	deps.BridgePresenceFromIAT = cfg.BridgePresenceFromIAT
	deps.PublicURL = cfg.PublicURL
	deps.OpenKey = func(sealed kernel.SecretBytes) (idapp.ResourceKey, error) {
		return idinfra.OpenResourceKey(rt.Box, sealed)
	}
	return identityWiring{
		rt: rt, deps: deps, env: env, links: pg.EcosystemLinks, bridge: pg.Bridge, resourceTokens: tokens,
		catalog: late,
		service: identity.New(deps, identity.Options{CookieSecure: cfg.CookieSecure}),
	}
}

// envTrustOf is the agents registry of the CALL_TOKEN_* variables, nil while they are unset. The
// resource is the audience's UUID. Load has checked the key, so a failure to parse it cannot
// happen; publishing would then stay off, with a warning.
func envTrustOf(rt Runtime) *idinfra.EnvTrust {
	t := rt.Config.CallTokens
	if t == nil {
		return nil
	}
	env := &idinfra.EnvTrust{
		Issuer: t.Issuer, Audience: t.Audience, JWKSURL: t.JWKSURL, ResourceName: t.ResourceName,
		RegistryURL: t.RegistryURL,
	}
	if rt.Logger != nil {
		rt.Logger.Info(fmt.Sprintf("call tokens: accepting tokens of %s for audience %s", t.Issuer, t.Audience))
	}
	if !t.ResourceKey.IsSet() {
		return env
	}
	key, err := config.ParseResourceKey(t.ResourceKey)
	if err != nil {
		if rt.Logger != nil {
			rt.Logger.Warn("call tokens: not publishing sections: the resource key cannot be used")
		}
		return env
	}
	env.Key = idinfra.NewResourceKey(key)
	if rt.Logger != nil {
		rt.Logger.Info(fmt.Sprintf("call tokens: publishing sections to %s as resource %s",
			t.Issuer, strings.TrimPrefix(t.Audience, "urn:uuid:")))
	}
	return env
}

// oauthEnabled is MCP_OAUTH=auto (config.Load's default; the zero configuration of a test is off).
func oauthEnabled(cfg config.Config) bool { return cfg.MCPOAuth == "auto" }

// oauthIssuer is PUBLIC_URL without trailing slashes: the OAuth issuer.
func oauthIssuer(cfg config.Config) string { return strings.TrimRight(cfg.PublicURL, "/") }

// oauthReserved are the prefixes of the authorization server that are never the web UI while
// MCP_OAUTH is on; with it off they are not reserved, as in 2.3.0.
func oauthReserved(cfg config.Config) []string {
	if !oauthEnabled(cfg) {
		return nil
	}
	return []string{"/oauth", "/.well-known"}
}

// maxLoginAge is OIDC_MAX_LOGIN_AGE_DAYS as the use cases' rule; without OIDC the setting has no
// effect (firstStart says so).
func maxLoginAge(cfg config.Config) time.Duration {
	if cfg.OIDC == nil {
		return 0
	}
	return time.Duration(cfg.OIDCMaxLoginAgeDays) * 24 * time.Hour
}

// module is what identity adds to the server: its routes with the session guards injected, the
// pruning job and the first-start admin.
func (w identityWiring) module() Module {
	routes, prefixes := idhttp.Routes(w.service, w.deps, idhttp.Options{
		OIDCConfigured: w.rt.Config.OIDC != nil,
		Logger:         w.rt.Logger,
		Version:        w.rt.Version,
	})
	return Module{
		Routes:   routes,
		Prefixes: prefixes,
		Jobs: []scheduler.Job{{
			Name: "session-retention", Every: sessionRetentionEvery, Run: w.pruneSessions,
		}, {
			Name: "rate-limit-retention", Every: rateLimitRetentionEvery, Run: w.pruneRateLimits,
		}, {
			Name: "ecosystem-feed", Every: ecosystemFeedEvery, Run: w.service.PollEcosystemFeed,
		}, {
			Name: "ecosystem-agents-retention", Every: ecosystemAgentsRetentionEvery, Run: w.service.SweepEcosystemAgents,
		}, {
			Name: "bridge-consents", Every: bridgeConsentsEvery, Run: w.service.PollBridgeConsents,
		}, {
			Name: "bridge-card", Every: bridgeCardEvery, Run: w.service.SyncBridgeCard,
		}},
		FirstStart:         w.firstStart,
		BeforeServingCheck: w.checkEcosystem,
		Commands:           w.commands(),
		// Disabling a person writes identity.user_disabled in its transaction (connections handles it).
		Emits: identity.EventTypes(),
	}
}

// checkEcosystem stores what the CALL_TOKEN_* variables configure as the link's row, so that the
// feed has somewhere to keep what it learns, and refuses the start beside a link made with a link
// string. Without the variables it does nothing.
func (w identityWiring) checkEcosystem(ctx context.Context) error {
	if w.env == nil {
		return nil
	}
	conflict, err := w.links.SyncEnv(ctx, w.env.Link(), w.env.Key != nil)
	if err != nil {
		return &startError{text: "cannot store the agents registry configuration", cause: err}
	}
	if conflict {
		return errEnvBesideLink
	}
	return nil
}

// firstStart is announceFirstStart (v1.0.1:apps/server/src/platform/bootstrap.ts): without OIDC,
// BootstrapLocalAdmin decides whether a sign-in link is due and this only logs it. The one-time
// code appears in this single record (field url), never in audit records, errors or other log
// lines. With OIDC configured nobody is created and no link is printed; an enabled local-admin
// gets one warning. A failure is logged without its text and the server still starts; without
// OIDC the next start tries again while local-admin has never signed in.
func (w identityWiring) firstStart(ctx context.Context) {
	if w.rt.Config.OIDC == nil && w.rt.Config.OIDCMaxLoginAgeDays != 0 {
		w.rt.Logger.Warn(msgMaxLoginAgeIgnored)
	}
	if w.rt.Config.OIDC != nil {
		on, err := idapp.LocalAdminEnabled(ctx, w.deps)
		if err != nil {
			w.rt.Logger.Error(msgLocalAdminCheckFailed, logging.ErrAttr(err))
		} else if on {
			w.rt.Logger.Warn(msgLocalAdminEnabled)
		}
		return
	}
	code, issued, err := idapp.BootstrapLocalAdmin(ctx, w.deps)
	if err != nil {
		w.rt.Logger.Error(msgFirstStartFailed, logging.ErrAttr(err))
		return
	}
	if !issued {
		return
	}
	w.rt.Logger.Warn(msgFirstStartLink, "url", domain.LoginLinkURL(w.rt.Config.PublicURL, code))
}

// pruneSessions is the job of v1.0.1:apps/server/src/platform/scheduler.ts pruneSessions: expired
// login links, dead OAuth state and dead sessions, at start and then daily. A failure is logged here and does not stop the schedule; one caused by
// the shutdown is left to the scheduler, which does not log it.
func (w identityWiring) pruneSessions(ctx context.Context) error {
	n, err := idapp.PruneExpiredSessions(ctx, w.deps)
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		w.rt.Logger.Error(msgSessionRetentionFail, logging.ErrAttr(err))
		return nil
	}
	w.rt.Logger.Info(msgSessionRetentionDone, "sessions", n)
	return nil
}

// pruneRateLimits deletes the finished rows of identity.rate_limits. Like the other retention
// jobs it logs a failure (without its text) and lets the schedule continue. It runs every minute,
// so a run that deleted nothing logs nothing.
func (w identityWiring) pruneRateLimits(ctx context.Context) error {
	n, err := idinfra.PruneRateLimits(ctx, w.rt.Pool, w.rt.Clock.Now())
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		w.rt.Logger.Error(msgRateLimitFail, logging.ErrAttr(err))
		return nil
	}
	if n > 0 {
		w.rt.Logger.Info(msgRateLimitDone, "deleted", n)
	}
	return nil
}

// sessionPolicyOf is the configured session lifetime; an unset configuration (tests) leaves the
// zero policy, which the identity use cases read as the default.
func sessionPolicyOf(cfg config.Config) domain.SessionPolicy {
	if cfg.SessionIdleHours == 0 || cfg.SessionMaxDays == 0 {
		return domain.SessionPolicy{}
	}
	return domain.SessionPolicy{
		Idle:     time.Duration(cfg.SessionIdleHours) * time.Hour,
		Absolute: time.Duration(cfg.SessionMaxDays) * 24 * time.Hour,
	}
}
