package infra

import (
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Adapters is every port implementation of the module that needs no identity provider.
type Adapters struct {
	Users             app.UserRepository
	Groups            app.GroupRepository
	Directory         app.DirectoryRepository
	Tokens            app.TokenRepository
	Sessions          app.SessionRepository
	PendingLogins     app.PendingLoginRepository
	LoginLinks        app.LoginLinkRepository
	OAuth             app.OAuthStore
	EcosystemLinks    app.EcosystemLinkRepository
	EcosystemAgents   app.EcosystemAgents
	Bridge            app.BridgeRepository
	BridgeDelegations app.BridgeDelegations
	BridgeConsents    app.BridgeConsents
	BridgeLogins      app.BridgeLogins
	Hasher            app.Hasher
	Random            app.Random
	TokenLimiter      app.RateLimiter
	LinkLimiter       app.RateLimiter
	CallbackLimiter   app.RateLimiter
	// TokenLockAuditLimiter caps the auth.token_ip_locked records of the process (one key).
	TokenLockAuditLimiter app.RateLimiter
	// OAuthRegisterLimiter counts OAuth client registrations per client address (every one).
	OAuthRegisterLimiter app.RateLimiter
	// CIMDURLLimiter allows one fetch of a client ID metadata document per URL and minute.
	CIMDURLLimiter app.RateLimiter
	// OAuthTokenLimiter counts failed requests to the OAuth token endpoint per client address.
	OAuthTokenLimiter app.RateLimiter
}

// NewPg builds the adapters on one pool. The limiters of token checks, link attempts and failed OAuth
// token requests count in identity.rate_limits (shared by every replica); the others stay in memory.
// Their numbers are those of v1.0.1:apps/server/src/modules/identity/infrastructure/compose.ts does: token checks
// 30 per 60 s (lock 60 s), link attempts 10 per 60 s (lock 60 s), failed callbacks 20 per 60 s (lock 60 s);
// recorded token lockouts 60 per 60 s over all addresses (domain.TokenLockAuditLimit); OAuth client
// registrations 20 per 60 s and failed OAuth token requests 30 per 60 s per address (lock 60 s).
// The limiters take their time from clock; the composition must pass the system clock (the
// TypeScript limiters always use the wall clock).
func NewPg(pool *pgxpool.Pool, clock kernel.Clock) Adapters {
	return Adapters{
		Users:             &pgUserRepository{pool},
		Groups:            &pgGroupRepository{pool},
		Directory:         &pgDirectoryRepository{pool},
		Tokens:            &pgTokenRepository{pool},
		Sessions:          &pgSessionRepository{pool: pool, batch: kernel.RetentionBatch},
		PendingLogins:     &pgPendingLoginRepository{pool},
		LoginLinks:        &pgLoginLinkRepository{pool: pool, batch: kernel.RetentionBatch},
		OAuth:             &pgOAuthStore{pool: pool, batch: kernel.RetentionBatch},
		EcosystemLinks:    &pgEcosystemLinkRepository{pool},
		EcosystemAgents:   &pgEcosystemAgents{pool: pool, batch: kernel.RetentionBatch},
		Bridge:            &pgBridge{pool},
		BridgeDelegations: &pgBridgeDelegations{pool},
		BridgeConsents:    &pgBridgeConsents{pool},
		BridgeLogins:      &pgBridgeLogins{pool},
		Hasher:            NewSHA256Hasher(),
		Random:            NewCryptoRandom(),
		TokenLimiter:      NewPgLimiter(pool, kernel.LimiterTokenAuth, tokenAuthRule, clock),
		LinkLimiter:       NewPgLimiter(pool, kernel.LimiterLinkLogin, linkLoginRule, clock),
		CallbackLimiter:   NewLimiter(domain.FailedCallbackAuditLimit, domain.FailedCallbackWindowSec, domain.FailedCallbackWindowSec, clock),
		TokenLockAuditLimiter: NewLimiter(domain.TokenLockAuditLimit, domain.TokenLockAuditWindowSec,
			domain.TokenLockAuditWindowSec, clock),
		OAuthRegisterLimiter: NewLimiter(20, 60, 60, clock),
		CIMDURLLimiter:       NewLimiter(1, 60, 60, clock),
		OAuthTokenLimiter:    NewPgLimiter(pool, kernel.LimiterOAuthToken, oauthTokenRule, clock),
	}
}
