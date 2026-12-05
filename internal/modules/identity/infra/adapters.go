package infra

import (
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Adapters is every port implementation of the module that needs no identity provider.
type Adapters struct {
	Users           app.UserRepository
	Groups          app.GroupRepository
	Tokens          app.TokenRepository
	Sessions        app.SessionRepository
	PendingLogins   app.PendingLoginRepository
	LoginLinks      app.LoginLinkRepository
	OAuth           app.OAuthStore
	Hasher          app.Hasher
	Random          app.Random
	TokenLimiter    app.RateLimiter
	LinkLimiter     app.RateLimiter
	CallbackLimiter app.RateLimiter
	// TokenLockAuditLimiter caps the auth.token_ip_locked records of the process (one key).
	TokenLockAuditLimiter app.RateLimiter
}

// NewPg builds the adapters on one pool, with the limiters set up as v1.0.1:apps/server/src/modules/identity/infrastructure/compose.ts does: token checks
// 30 per 60 s (lock 60 s), link attempts 10 per 60 s (lock 60 s), failed callbacks 20 per 60 s (lock 60 s);
// recorded token lockouts 60 per 60 s over all addresses (domain.TokenLockAuditLimit).
// The limiters take their time from clock; the composition must pass the system clock (the
// TypeScript limiters always use the wall clock).
func NewPg(pool *pgxpool.Pool, clock kernel.Clock) Adapters {
	return Adapters{
		Users:           &pgUserRepository{pool},
		Groups:          &pgGroupRepository{pool},
		Tokens:          &pgTokenRepository{pool},
		Sessions:        &pgSessionRepository{pool: pool, batch: kernel.RetentionBatch},
		PendingLogins:   &pgPendingLoginRepository{pool},
		LoginLinks:      &pgLoginLinkRepository{pool: pool, batch: kernel.RetentionBatch},
		OAuth:           &pgOAuthStore{pool: pool, batch: kernel.RetentionBatch},
		Hasher:          NewSHA256Hasher(),
		Random:          NewCryptoRandom(),
		TokenLimiter:    NewLimiter(30, 60, 60, clock),
		LinkLimiter:     NewLimiter(10, 60, 60, clock),
		CallbackLimiter: NewLimiter(domain.FailedCallbackAuditLimit, domain.FailedCallbackWindowSec, domain.FailedCallbackWindowSec, clock),
		TokenLockAuditLimiter: NewLimiter(domain.TokenLockAuditLimit, domain.TokenLockAuditWindowSec,
			domain.TokenLockAuditWindowSec, clock),
	}
}
