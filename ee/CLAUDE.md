# ee: the enterprise edition

Under `ee/LICENSE`, not MIT. Every `.go` and `.sql` file starts with the licence header (`internal/archtest/ee_header.go`). The web side is `apps/web/src/ee`.

- The core never imports `ee/`; `ee/platform/**` is the edition's composition and may reach into the core the way `internal/platform/app` does. `cmd/mcp-registry-ee` runs `eeapp.Edition()`.
- **Without a valid licence the edition runs as the core.** Nothing is blocked beyond the licensed features; exceeding the seats only logs a warning. A seat is an enabled person who signed in at least once.
- A new paid feature: a module `ee/modules/<m>` with the core's layers, its own components in `.go-arch-lint.yml` (copy the `ee-scim-*` set), a schema `ee_<m>`, an entry in `GatedEEModules` (coverage 90 %), a licence feature name, and its extension in `ee/platform/eeapp`. Enterprise modules do not import each other.
- `ee/modules/**` may not use `crypto/*`: put it behind a port implemented in `ee/platform/eecrypto`. `ee/platform/license` may use `crypto/ed25519` only.
- Migrations are the set `ee` (`ee/migrations/ee_NNNN_*.sql`), applied whether or not a feature is on. `ee_platform.restrictions` marks a database whose restrictions the core must not lift.
- The edition links no third-party module beyond the core's (a test in `tools/notices`); adding one is the owner's decision, not a regeneration.
- Licence judgement: whether a feature exists is decided once, when the modules are built; whether it still counts is judged again at each use. A lapse therefore stops a feature without a restart, and a renewal of a missing licence needs one.
- Licence key: checked offline (Ed25519). `keys.go` holds the owner's public key alone; the private key and the issuing tool are never in the repository, and tests sign with their own pair. Neither the key nor a piece of it appears in an error or a log.
- Commands stay available without the licence where that helps: a SCIM token can be prepared before the licence, and an auditor can run `verify-audit` on a lapsed install.
- `CLUSTER_MODE` changes neither readiness nor leadership. Without the licence feature `ha`, or after it lapses, the server only warns: several replicas on the core stay free (owner decision).
