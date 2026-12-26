# mcp-registry: guide for agents and contributors

Self-hosted MCP gateway: a Go server (DDD modular monolith, Postgres + pgvector) with a TypeScript web UI. An agent connected to `/mcp` sees seven tools, never the upstream tools themselves: `list_servers`, `search_tools`, `describe_tool`, `call_tool`, and for the skills kept here `search_skills`, `list_folders`, `get_skill` (plus the MCP Skills Extension, SEP-2640).

This file holds what every change needs. Details live next to the code, in nested `CLAUDE.md` files. Claude Code loads them when it works in that directory; **with any other agent, read the one for the area before changing it**:

| Area                                                                                       | File                                     |
| ------------------------------------------------------------------------------------------ | ---------------------------------------- |
| Composition, lifecycle, outbox, audit, migrations, keys, HTTP layer, metrics, operator CLI | `internal/platform/CLAUDE.md`            |
| Upstream MCP client (protocol eras, connection pool, change streams)                       | `internal/platform/upstream/CLAUDE.md`   |
| Sign-in, sessions, tokens, groups, service accounts, directory, MCP OAuth                  | `internal/modules/identity/CLAUDE.md`    |
| Servers, tools, access, sync, change watcher                                               | `internal/modules/catalog/CLAUDE.md`     |
| People's credentials for servers                                                           | `internal/modules/connections/CLAUDE.md` |
| `/mcp`, `call_tool`, quotas, call log                                                      | `internal/modules/gateway/CLAUDE.md`     |
| Index, embeddings, ranking                                                                 | `internal/modules/search/CLAUDE.md`      |
| Skills, subagents, folders, reviews                                                        | `internal/modules/artifacts/CLAUDE.md`   |
| Enterprise edition (each module there has its own file)                                    | `ee/CLAUDE.md`                           |
| Client CLI `skills-registry`                                                               | `cmd/skills-registry/CLAUDE.md`          |
| Web UI                                                                                     | `apps/web/CLAUDE.md`                     |
| Compatibility suite, browser flows                                                         | `compat/CLAUDE.md`                       |
| CI and release workflow                                                                    | `.github/workflows/CLAUDE.md`            |
| Helm chart                                                                                 | `deploy/CLAUDE.md`                       |

User documentation: `README.md`, `CONFIGURATION.md`, `OPERATIONS.md`, `MCP.md`, `UPGRADING.md`, `SECURITY.md`, `ee/README.md`, the chart's README. Procedures (running the suites, licences, releasing, commits) are in `CONTRIBUTING.md`. 1.x (a TypeScript server) is unsupported: no upgrade from it, no rollback to it, no parity with it.

## Keeping these files small

Write here only what the code, its tests and the user documentation do not show: invariants that span files, the reason behind a surprising choice, an owner decision, an accepted risk, a trap someone already fell into. Do not restate signatures, SQL, field lists, constants, error texts, test names or version history: they go stale and are one search away. Put a note in the file closest to the code it is about; the root is only for what concerns every change. Rewrite or delete an entry instead of appending to it. Keep the root under about 15 KB and a nested file under about 10 KB.

## Layout and layers

```
cmd/mcp-registry, cmd/mcp-registry-ee   main only; both run cmd/internal/entry
cmd/skills-registry                     the client CLI (talks REST, imports nothing of the server)
internal/kernel                         shared kernel: errors, events, ports, Secret, JS-compatible helpers
internal/modules/<m>                    identity, catalog, connections, search, gateway, artifacts
internal/platform                       composition (platform/app) and cross-cutting infrastructure; no business logic
internal/archtest                       the architecture rules and their failing fixtures
migrations                              core SQL migrations (embedded)
ee                                      enterprise edition, its own licence
apps/web, packages/contracts            SPA; zod schemas of the REST API
compat, e2e                             black-box suite; Playwright specs
tools/notices, third_party              generated licence texts
```

Inside a module (`internal/modules/<m>`; the root package is its only public surface):

```
http    routes, handlers, input validation (httpx)
app     use cases and queries; declares the ports (app/ports.go)
domain  aggregates, value objects, events, invariants: plain Go, no I/O, no third-party packages
infra   port implementations: pgx repositories, HTTP clients, embedders
```

Rules, enforced by `.go-arch-lint.yml`, depguard (`.golangci.yml`) and `internal/archtest`:

- `domain` imports only itself and `kernel`; `app` adds other modules' root packages; neither imports `infra`, `http` or `platform`. A module reaches another one only through its root package or outbox events.
- A module's `http` and `infra` may use the platform leaves (`httpx`, `outbox`, `auditlog`, `logging`, `db`); `netguard` only `infra` and the upstream client. Leaves import neither modules nor the composition.
- Drivers stay where they belong: `pgx` and OIDC in `infra`/`platform`, the MCP Go SDK only in `platform/upstream`, JSON Schema only in `gateway/infra`, the embedder's libraries only in `search/infra`, YAML only in `artifacts/infra` and the client CLI, Prometheus only in `platform/metrics`, `crypto/*` never in `domain` or `app`.
- **Schema ownership:** a module reads and writes only its own schema (`identity.*`, `catalog.*`, ...), not even another's in a join. Cross-cutting tables are in `platform.*`; enterprise modules own `ee_<m>.*`. User ids in other schemas are `uuid` without a foreign key.
- The core never imports `ee/**`; the client CLI imports nothing of `internal/**` or `ee/**`.
- **A rule without a failing fixture does not count: add both together** (`internal/archtest/testdata/<rule>/`).

Business rules live in `domain`; a use case only orchestrates ports and the domain.

## Design decisions

- **Modular monolith.** One process, one repository, hard machine-checked boundaries: simple deployment and in-process transactions, at the cost of ports and fakes even for simple cases.
- **Postgres + pgvector is the only store**, through pgx and plain SQL; no ORM, no message broker, no Redis. Schema changes are forward-only SQL files in `migrations/`; never edit an applied one. A new migration ends the cheap rollback to the previous release: say so in the changelog.
- **The previous version runs on the next schema** within 3.x, for rolling updates: expand first, contract a minor release later (`CONTRIBUTING.md`, "Migrations").
- **Transactional outbox.** Domain events are written in the transaction of the change and delivered at least once, so handlers are idempotent.
- **Audit in the transaction of the change.** A use case that writes data passes its audit records to the repository through `kernel.Effects` (or the repository method's audit argument), so a record commits or rolls back with the change. `kernel.AuditLog.Record` is only for a record that goes with no write. No linter checks this; review does.
- **Several replicas may run on one database.** One of them holds the leader lease and runs the scheduled jobs; every one serves requests and delivers events. Do not add state that must be shared but lives in memory.
- **Strict CSP**, no inline scripts or styles, no hashes, nonces or `unsafe-*`. A dependency that breaks it is configured or dropped; the policy is never weakened.
- **Hidden and missing look the same.** What a person may not see is answered exactly like what does not exist, over REST and MCP.
- **Stored errors and logs carry neutral labels**, never upstream or provider text, which may quote values.

## Secret-carrying types

- A plaintext secret, token, code, key or ciphertext in a struct field is a `kernel.Secret` or `kernel.SecretBytes`, never a `string` or `[]byte`: they print `[Redacted]` in fmt, slog and JSON. `Reveal()` only at the boundary that sends, seals, hashes or stores the value; a wire format that must carry it uses a named DTO.
- A Secret passed where `any` is accepted compiles but silently carries the marker, not the value (pgx would store it). `internal/archtest` refuses it, as it refuses plain secret-named fields; its allowlist needs a reason per entry.
- Never put a revealed secret into a test assertion or its message: reflection-based diffs print it.
- Never log or return secrets, tokens, call arguments or call results. Tokens and codes are stored only as SHA-256, credentials only sealed (AES-256-GCM, `SECRETS_KEY`).

## How to add a use case

1. Domain test first, next to the code in `domain`, red then green.
2. The use case in `app`, tested with fake ports (no database, no Docker).
3. The adapter in `infra` with an integration test (`*_int_test.go`, `//go:build integration`, `pgtest.StartMigrated`).
4. Expose it on the module's root package if another module or the composition needs it; HTTP in `http`.
5. Wire it in the module's file of `internal/platform/app`, never in a module.
6. If it is visible over HTTP, `/mcp` or the CLI, a compat scenario judges it. A behaviour that differs from the reference release needs an owner decision first (`compat/CLAUDE.md`).

In the same change: the user documentation, `.env.example` and `quickstart.compose.yml` for a new setting, a line in `CHANGELOG.md` for anything an operator can see, `make compat-schemas` after changing `packages/contracts`.

## What stays stable within 3.x

UPGRADING.md, "What stays stable within 3.x", is the list: environment variables, operator CLI commands and exit codes, the seven `/mcp` tools and the skills methods, probes, metric names and labels, OAuth metadata paths, the audit export formats, the client CLI and the REST routes it uses (a 3.x CLI works with any 3.x server). Names may be added there, never renamed or removed. The rest of `/api/**` and the database tables are internal.

## Never

- Bypass the harness: no `--no-verify`, no `//nolint` or `@ts-expect-error` without a reason, no `eslint-disable`, no `t.Skip` without an environment condition, no `it.skip`, no edits to `.go-arch-lint.yml`, `.golangci.yml`, `.dependency-cruiser.cjs`, the coverage thresholds or the licence policy to get green. Fix the code, not the rule.
- Change a compat scenario or golden to make the server pass.
- Put anything outside `ee/` and `apps/web/src/ee` under the enterprise licence, or import `ee/` from the core. Security fixes go to the core.

## Commands

```sh
make go-verify            # the server: lint, architecture, coverage gate, vet, unit and integration tests (Docker)
pnpm verify               # web UI and contracts: format, lint, types, architecture, knip, tests, both builds
pnpm visual               # screenshots of the web UI in a pinned browser image (Docker)
pnpm test:e2e             # CSP check of every page in a browser; build the image first: bash scripts/e2e-image.sh
make go-verify-onnx       # the local embedder (tag onnx); `make native-libs` first
make compat-image && make compat   # the compatibility suite; make compat-reference once before; also make compat-image-ee
make e2e-flows            # browser flows against the real image
make helm-lint; bash scripts/helm-smoke.sh
bash scripts/smoke.sh; bash scripts/quickstart-smoke.sh; bash scripts/install-smoke.sh
make go-build | go-build-ee | go-build-cli
```

**Before finishing a task or opening a pull request run `make go-verify`, `pnpm verify` and `pnpm test:e2e`**; for a change that touches behaviour, the image or `compat/`, also the suites it touches. Coverage gate: at least 90 % of statements in `domain` and `app` of every module, per package, from unit tests alone (85 % in the client CLI's packages).

## Running locally

- `make go-build` builds without the embedder (cgo, tag `onnx`): search is then text-only and the log says so (`not_built`). It needs `DATABASE_URL` (Postgres with pgvector), `PUBLIC_URL` and `SECRETS_KEY`. The UI is served from `/app/web`, absent outside the image: use `pnpm dev:web`, which proxies `/api` and `/mcp` to port 3000.
- Full box: `cp .env.example .env`, fill it in, `docker compose up -d --build`. `docker-compose.yml` builds from source; `quickstart.compose.yml` uses the published image and generates its own keys.
- `up -d` succeeds even when the app loops on a key mismatch: check `logs app`.
- Safari and plain http on a LAN address need `COOKIE_SECURE=false`; Chrome and Firefox accept the Secure cookie on `http://localhost`.
- Both compose files run the app read-only with no capabilities, so nothing can be written into its container: pass files to the CLI on stdin (`--json /dev/stdin`). The Postgres image digest is pinned in the compose files, `compat/harness/stack.go` and `internal/platform/pgtest`: change them together.
- The version is the root `VERSION` file, the only source; `Chart.yaml` and the pinned install commands follow it (a test checks). The image's `runtime` target is the core, `runtime-ee` the enterprise edition; both use `CMD`, not `ENTRYPOINT`, since the suite replaces the command.
- A dependency change needs its notices regenerated (`CONTRIBUTING.md`, "Third-party notices").
