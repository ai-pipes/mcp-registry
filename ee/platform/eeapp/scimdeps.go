// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	scimapp "github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	sciminfra "github.com/ai-pipes/mcp-registry/ee/modules/scim/infra"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	iddomain "github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	idinfra "github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
)

// scimDeps are the SCIM module's ports over the runtime: its token, User and Group stores in
// ee_scim on scim (the module's own pool, newSCIMPool, never the runtime's: see scimPool), the
// runtime's audit log (for records that go with no write: refusals, lockouts), the core's SHA-256
// and crypto/rand implementations (the edition's modules import no crypto), the failed-
// authentication limiter scim_auth, counted in identity.rate_limits like the core's token_auth so
// every replica shares one budget per client address, and the cap on scim.token_ip_locked records
// (the core's auth.token_ip_locked cap: 60 per 60 s for the process, in memory). People
// (identity's root package) and GroupName are set where the core and the settings are known.
func scimDeps(rt app.Runtime, scim sciminfra.DB) scimapp.Deps {
	return scimapp.Deps{
		Tokens:      sciminfra.NewPgTokens(scim),
		Users:       sciminfra.NewPgUsers(scim),
		Groups:      sciminfra.NewPgGroups(scim),
		Audit:       rt.Audit,
		Hasher:      idinfra.NewSHA256Hasher(),
		Random:      idinfra.NewCryptoRandom(),
		AuthLimiter: idinfra.NewPgLimiter(rt.Pool, kernel.LimiterSCIMAuth, idinfra.SCIMAuthRule, rt.Clock),
		LockAuditLimiter: idinfra.NewLimiter(iddomain.TokenLockAuditLimit, iddomain.TokenLockAuditWindowSec,
			iddomain.TokenLockAuditWindowSec, rt.Clock),
		Clock:   rt.Clock,
		Metrics: rt.Metrics,
	}
}
