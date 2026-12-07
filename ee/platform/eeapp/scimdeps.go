// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	scimapp "github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	sciminfra "github.com/ai-pipes/mcp-registry/ee/modules/scim/infra"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	idinfra "github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
)

// scimDeps are the SCIM module's ports over the runtime: its token, User and Group stores in
// ee_scim on scim (the module's own pool, newSCIMPool, never the runtime's: see scimPool), the
// runtime's audit log (for refusals that write nothing), the core's SHA-256 and crypto/rand
// implementations (the edition's modules import no crypto), and the failed-authentication limiter
// scim_auth, counted in identity.rate_limits like the core's token_auth so every replica shares one
// budget per client address. People (identity's root package) is set where the core is known.
func scimDeps(rt app.Runtime, scim sciminfra.DB) scimapp.Deps {
	return scimapp.Deps{
		Tokens:      sciminfra.NewPgTokens(scim),
		Users:       sciminfra.NewPgUsers(scim),
		Groups:      sciminfra.NewPgGroups(scim),
		Audit:       rt.Audit,
		Hasher:      idinfra.NewSHA256Hasher(),
		Random:      idinfra.NewCryptoRandom(),
		AuthLimiter: idinfra.NewPgLimiter(rt.Pool, kernel.LimiterSCIMAuth, idinfra.SCIMAuthRule, rt.Clock),
		Clock:       rt.Clock,
		Metrics:     rt.Metrics,
	}
}
