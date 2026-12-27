# Contributing

Thanks for helping. Bug reports, fixes and small focused features are welcome. For larger changes, open an issue first to agree on the approach.

## Setup

You need Go (the version in `go.mod`; cgo is used only for the local embedder, behind the build tag `onnx`), Node 22 and pnpm (the version pinned in `package.json`; `corepack enable` picks it up) for the web UI and its tooling, and Docker (integration tests start Postgres through Testcontainers; the image, the smoke tests and the compatibility suite run in Docker).

```sh
pnpm install          # web tooling; also installs the lefthook git hooks
make go-verify        # the server: must be green before you open a PR
pnpm verify           # the web UI and the contracts: must be green before you open a PR
```

Optional, for changes that affect the image or the UI end to end:

```sh
bash scripts/smoke.sh             # builds the image, runs CLI -> MCP search -> describe -> call
bash scripts/quickstart-smoke.sh  # quickstart.compose.yml from stdin against the image built from this tree
make helm-lint                    # helm lint and the values schema of deploy/helm/mcp-registry (pinned helm)
HELM_SMOKE_IMAGE=mcp-registry:compat bash scripts/helm-smoke.sh  # the chart in a throwaway kind cluster
bash scripts/helm-cluster-smoke.sh  # its cluster mode under load, about 15 minutes; builds its own images
bash scripts/helm-failover-smoke.sh # failovers of the database under load; needs about 8 GB of memory and of disk for Docker
bash scripts/e2e-image.sh         # Playwright (e2e/csp.spec.ts) against the built image (pnpm exec playwright install chromium)
pnpm visual                       # screenshots of the UI kit and single pages in a pinned browser image (CI: visual.yml); pnpm visual:update rewrites them
```

## How we work

- **`make go-verify` and `pnpm verify` must pass.** `make go-verify`: golangci-lint, the architecture rules (`go-arch-lint`, depguard, `internal/archtest`), the coverage gate (`make go-cover`), `go vet` with every build tag, the unit tests, the Docker-free tests of the suite and the integration tests (`-tags integration`, real Postgres). `pnpm verify`: format, lint, types, the dependency-cruiser rules of the web UI, knip, the web tests and the UI build (no Docker). The pre-push hook runs both; do not skip hooks with `--no-verify`.
- **Tests first.** Write the failing test, then the code. Domain rules get a unit test next to the code (`domain`); use cases are tested with fake ports (`app`); adapters get an integration test against real Postgres (`*_int_test.go`, build tag `integration`, `internal/platform/pgtest`). Coverage of every module's `domain` and `app` must stay at or above 90 % of statements, per package (`make go-cover`).
- **Respect the architecture.** The server is a modular monolith with DDD layers; import rules are enforced by `.go-arch-lint.yml`, depguard and `internal/archtest`, each with failing fixtures, and each module owns its database schema. Read [CLAUDE.md](./CLAUDE.md) before your first change: it lists the layers, the rules and the recipe for a new use case, and points to the `CLAUDE.md` of each area with its vocabulary, invariants and accepted risks.
- **Never weaken a rule to get green.** No `//nolint` without a stated reason, no `t.Skip` without an environment condition, no `eslint-disable`, no `@ts-ignore`, no edits to `.go-arch-lint.yml`, `.golangci.yml`, `.dependency-cruiser.cjs` or the coverage threshold to get green, no `it.skip`, no CSP exceptions. Fix the code. If you believe a rule is wrong, propose the change in a separate PR with its reasoning.
- **UI** uses shadcn/ui on Base UI (no Radix); all strings live in `apps/web/src/strings.ts`; the CSP forbids inline scripts and `<style>` elements.
- **Never log secrets, tokens, or call arguments and results.** Hold a secret in `kernel.Secret`/`kernel.SecretBytes` (CLAUDE.md, "Secret-carrying types").
- **Changelog.** A change an operator can see (a setting, a CLI command, an upgrade step, a changed default, a fix they would notice) adds a line to `CHANGELOG.md` in the same pull request.
- Keep docs in step: a new command, setting or visible behaviour updates the user documentation (`README.md`, `CONFIGURATION.md`, `OPERATIONS.md`, `MCP.md`, `UPGRADING.md`, `ee/README.md`, the chart's README) and `.env.example` in the same PR.

## Screenshots of the web UI

`pnpm visual` draws the UI kit and single pages with stubbed answers in a pinned browser image and compares them with `e2e/visual/__screenshots__`, pixel by pixel. It needs Docker and no server; a Mac and CI draw the same pixels.

- A failed run leaves the expected, the actual and the difference picture in `node_modules/.cache/playwright/visual-results`; in CI they are the artifact `visual-results`. Extra arguments go to Playwright: `pnpm visual servers.spec`.
- A new page has no picture yet, so its test fails until the owner has approved how it looks. Then `pnpm visual:update` writes it.
- After an intended change of the look, run `pnpm visual:update`, look at every changed picture and commit it with the change. Never update a picture to get green.
- After an update of `@playwright/test`, set the version and the digest of the image in `scripts/visual.sh`, run `pnpm visual:update` and look at every changed picture: a new browser may draw the same page differently.

## Migrations

**The previous version must run on the new schema.** During a rolling upgrade the first new process migrates the database while processes of the previous version still serve, so within 3.x every release works on the schema of the next one. Expand first, contract later:

- A new column is nullable or has a default; a new table or index is free.
- Removing or renaming a column or table, `SET NOT NULL`, changing a column's type and narrowing a check wait for the minor release after the one whose code stopped relying on the old form.

`TestNoMigrationBreaksThePreviousVersion` (`internal/archtest`) refuses `DROP TABLE`, `DROP SCHEMA`, `DROP COLUMN`, `RENAME`, `ALTER COLUMN ... TYPE` and `SET NOT NULL` in `migrations/` from `0030` and in `ee/migrations/` from `ee_0005`. It reads the text only: a narrowed check, a new `NOT NULL` column without a default or a change of what a value means is for the review to catch, and `scripts/helm-cluster-smoke.sh` upgrades a running cluster from the last release.

A statement whose release already followed the rule (the previous version no longer uses the column), or an agreed exception, carries its reason on the line before it:

```sql
-- breaks-previous: 3.1 stopped reading the column
alter table demo.a drop column unread;
```

An exception that does break the previous version needs all three, in the same pull request: the owner's decision, an entry in `CHANGELOG.md` that starts with "Needs downtime", and a section in `UPGRADING.md` that says to stop every replica before the upgrade.

## Fuzzing

The parsers of untrusted input have Go fuzz targets: `FuzzMCPPost` (`internal/modules/gateway/http`, the `/mcp` JSON-RPC handler), `FuzzRedirectURI` and `FuzzClientRegistration` (`internal/modules/identity/domain`, MCP OAuth's redirect addresses) and `FuzzParse` (`ee/platform/license`, the licence key). Their seed inputs run in every `go test`; `.github/workflows/fuzz.yml` fuzzes each for three minutes every night. To fuzz one locally:

```bash
go test -run '^$' -fuzz '^FuzzMCPPost$' -fuzztime 2m ./internal/modules/gateway/http
```

A failing input lands in the package's `testdata/fuzz/<Name>/`: commit it together with the fix, and it runs in every `go test` from then on.

## The compatibility suite

`compat/` is the black-box suite the server is judged by (its rules and traps: [compat/CLAUDE.md](./compat/CLAUDE.md)). It runs the image built from this tree and compares it, where the answer depends on the machine, with the reference: the last release, the published 2.4.0, pinned by digest. A change in 2.x that would drift from the reference without an owner decision fails here; the upgrade from the reference and the hand-over with it in both directions are judged too. 1.x is not judged anywhere (unsupported: no upgrade from it, no rollback to it, no parity with it).

```sh
make go-verify              # Go lint, architecture rules, coverage gate, vet, unit and integration tests (CI job `go`); needs no native library
make go-cover               # the coverage gate: domain and app of every module >= 90 % of statements, per package, from unit tests (part of go-verify)
make native-libs            # downloads the pinned ONNX Runtime and tokenizers libraries for this platform into .cache/native (SHA-256 checked)
make go-verify-onnx         # vet, lint and tests of the code behind the build tag `onnx`, the local embedder (CI job `go-onnx`, arm64 and amd64)
make compat-reference       # pulls the reference, the published 2.4.0 pinned by digest (REFERENCE_IMAGE in the Makefile), and checks the digest
make compat-image           # builds mcp-registry:compat from this tree (the Dockerfile's default target, the image a release ships)
make compat                 # the whole suite against mcp-registry:compat with every decided deviation and the upgrade from the reference (CI job `compat`, arm64 and amd64)
make compat-reference-run   # the same suite with the reference under test: its CLI, no decided deviation (CI job `compat-reference`, arm64 and amd64)
make compat-selfcheck       # proves the suite fails on a deliberately broken image (daily in CI)
make e2e-flows              # the web UI's browser flows (Playwright, Chromium) against mcp-registry:compat (CI job `e2e-flows`)
```

A full `make compat` took 15 minutes on a busy arm64 laptop (`-p 1`: the test packages one after another), `make compat-reference-run` 16 minutes. `make e2e-flows` needs `pnpm install` and `pnpm exec playwright install chromium`. The flows describe the web UI of this tree and run only against the image built from it: a flow changes in the same commit as the page it uses. The API, `/mcp` and the CLI are still judged against the reference. The flows (`e2e/flows/*.spec.ts`) cannot run on their own: the Go test `TestBrowserFlows` (`compat/e2e`) boots the stacks and the fakes and passes a control API (127.0.0.1, per-run bearer token, fixed operations only) to them. A failed run leaves traces and screenshots in `node_modules/.cache/playwright/flows-results` (`pnpm exec playwright show-trace <dir>/trace.zip`). A new flow goes in `e2e/flows/NN-name.spec.ts`, takes texts from `apps/web/src/strings.ts`, uses role-based locators, never waits for a fixed time, and is shown to fail when its expectation is broken.

- **What the image under test must be.** The suite runs an IMAGE: it starts the server with the image's default command (so the image declares `CMD`, not `ENTRYPOINT`: the harness runs the operator CLI in the same image by replacing the command with `COMPAT_CLI` plus the arguments), listening on port 3000 inside the container (the harness publishes it; `PORT` is set only by the one scenario that moves it), configured through the environment variables of the README ("Configuration"). The database is `pgvector/pgvector:pg17`, started by the harness. It must serve the UI shell on `GET /` (the harness probe after every start asks for it with `Accept: text/html`). For another image run `COMPAT_IMAGE=<tag> COMPAT_CLI=<cli invocation> make compat` (and `COMPAT_FIXED=<ids>` for the decided behaviours it has); the image from this tree is `make compat-image` (the Dockerfile builds the server for Linux with cgo against glibc and the tag `onnx`, so vectors work). `make go-build` is not a substitute: on macOS it produces a darwin binary that cannot run in the image, and without `-tags onnx` the server has no local embedder (text-only search), so the search scenarios would fail. A binary built outside Docker needs `GOOS=linux`, `CGO_ENABLED=1` against glibc and `-tags onnx` with the native libraries in the image; the Dockerfile is the supported way.
- Defaults: `COMPAT_IMAGE` `mcp-registry:compat`, `COMPAT_CLI` `mcp-registry`, `COMPAT_FIXED` unset = `all`. To keep the app log of failed tests, set `COMPAT_LOG_DIR=<dir>`; `COMPAT_APP_ENV=NAME=value,...` adds non-secret variables to the app container.
- Other variables: `COMPAT_UPGRADE_FROM` (the image that creates the state in the upgrade scenario, default `COMPAT_IMAGE`, which makes it a restart test; `make compat` and `make compat-reference-run` set the reference, and `make compat COMPAT_UPGRADE_FROM=` leaves it unset) with `COMPAT_UPGRADE_FROM_CLI` (its CLI invocation, `mcp-registry`; the scenario assumes nothing else about the source), `COMPAT_REFERENCE_IMAGE` (another reference, see goldens below), `SELFCHECK_BASE` (the image `make compat-selfcheck` derives its broken image from, default the reference image), `E2E_PLAYWRIGHT_ARGS` (selects flows for `make e2e-flows`, options that could hide a failure are refused, see `compat/e2e`), `COMPAT_ARGS` (extra `go test` arguments) and `COMPAT_PKGS` (the packages, default `./compat/...`).
- **Decided deviations (`COMPAT_FIXED`).** Where the image under test deliberately differs from the reference (an owner decision), a scenario has two expectations, `if s.Fixed(harness.DevX) { the decided behaviour } else { the reference behaviour }` (`compat/harness/deviations.go`: the `Deviation` constants, the registry `AllDeviations`, `Stack.Fixed`). `COMPAT_FIXED` selects the decided behaviours: `all`, a comma-separated list of ids, or empty for none; an unknown id is an error when the stack starts. **Unset means all (the image built from this tree); the reference runs with `COMPAT_FIXED` set and empty (`make compat-reference-run`) and passes through the reference branches, which are never weakened.** The output of a command whose decided behaviour cannot be recorded from the reference image has no golden: the fixed branch asserts exit code, effect and the stated texts. A test checks that every id in `AllDeviations` is used by a scenario file. **A new deviation needs the owner's decision;** never add one (or move a scenario to the fixed branch) to make the server pass. The twelve deviations decided against 1.x, the four 2.1.0 decided against 2.0.1 (`csp-base-uri-form-action`, `scheduler-sync-audit`, `concurrent-call-limit`, `reserved-header-names`) and the fifteen 2.2.0 decided against 2.1.0 (`scheduler-sync-failure-once`, `reserved-transport-headers`, `token-expiry`, `tokens-revoked-by-upgrade`, `migrations-2-2`, `foreign-token-not-found`, `admin-lists-tokens`, `disable-deletes-connections`, `suspend-on-refused-login`, `max-login-age`, `service-accounts`, `token-rotation`, `login-links-setting`, `logout-all`, `host-cookie-prefix`), the seven 2.3.0 decided against 2.2.1 (`migrations-2-3`, `audit-context`, `audit-login-changes`, `ready-live-probes`, `local-groups`, `metrics-endpoint`, `access-users`) and the two 2.4.0 decided against 2.3.0 (`mcp-oauth`, `migrations-2-4`) are the reference's behaviour (their scenarios keep only the decided branch); a deviation a later 2.x decides against the reference goes there, with a table like the one the history of this file shows. Those decided against the present reference are listed with their reasons in `AllDeviations` (`compat/harness/deviations.go`); among them `ee-downgrade-guard` (`DevEEDowngradeGuard`, `TestPlatformRefusesToLiftEERestrictions`): a database whose `ee_platform.restrictions` row is active is started by the reference (it does not read the table) and refused by the image under test (exit 1, one fatal record) unless `ALLOW_EE_DOWNGRADE=true`, which starts it with one warn record; and `migration-sets` (`DevMigrationSets`, `TestPlatformIgnoresAnotherEditionsMigrations`): a database with a recorded `ee_0001_platform.sql` is refused by the reference (exit 1, one fatal `unknown migration`), and started by the image under test, which skips the row; and `migrations-2-6` (`DevMigrations26`, `TestPlatformStartsOnReferenceDatabase`, `TestPlatformReverseHandOver`, `TestUpgradeKeepsEverything`): this tree adds `0020_replicas.sql`, so the image under test applies exactly the migrations of the tree the reference lacks (`withTreeMigrations`), and the reference refuses a database the image under test migrated (exit 1, one fatal `unknown migration: 0020_replicas.sql`; the reverse hand-over then gives the database back to the image under test); others are `cli-own-usage` (the CLI's own usage text and `help`), `mcp-2026` (MCP 2026-07-28 inbound and towards upstreams), `artifacts-mcp` (the skill tools and resources of 3.0.0 on `/mcp`) and `security-headers` (the HSTS, CSP and `Cache-Control` of 3.0.0). A response contract such a deviation changes needs the reference's schema for the reference branch (2.3 kept a frozen copy of the 2.2.1 schemas, `compat/schemas-2.2.1`, chosen per image by `frozenContracts` in `compat/harness/contract.go` and stated by `harness.ContractFor`; all were removed when the reference became 2.3.0).

  How a fixed branch is proven: a `COMPAT_FIXED=all` run against the reference image fails exactly at the deviation sites (each failure carries that deviation's own reason, nothing else fails); that run, with `COMPAT_LOG_DIR` set, is how to check a new deviation (and its fixed branch must fail against the reference before it counts).

- **`UPSTREAM_DENY_PRIVATE` is not judged by the suite.** The fakes live on Docker's private network, so a stack with it on could reach none of them. It is covered by Go tests: `internal/platform/netguard` (the address table), `internal/platform/upstream/denyprivate_test.go` and `internal/modules/connections/infra/oauth_denyprivate_test.go` (a server on 127.0.0.1, by address and by the name `localhost`, gets no request) and `internal/platform/app/denyprivate_test.go` (the setting reaches both clients).

- **Not fixed, recorded.** Behaviour kept on purpose, so that it can be judged later: (1) a server secret whose compare-and-set is lost three times in a row (a concurrent writer) is listed under `error: neither key opens (left as they were):` although the key opens it; (2) a key check whose update touches no row (another process re-sealed it first, or a concurrent `reset-key-check` removed it, so the check is absent) is reported `key check: already current`, not an error; (3) a server disabled between the gateway's read of the call target and its read of the secret still gets that one call (the secret read does not judge the status). A repeat of `rotate-secrets-key` settles (1).

- **The row lock during a token renewal (2.1.0, accepted).** 2.0.1 held the row lock (`select ... for update`, one pooled connection) for the whole refresh request, up to the provider's 10 s timeout: more renewals at a hung provider than the pool has connections stalled every request that needs the database; of two replicas one asked the provider and the other waited and took its token. Now the lock is taken twice, briefly: to decide, and to write once the provider has answered; the request runs with no lock and no database connection held (`renewUnderLock`). A row another process changed in between wins and this answer is dropped (a refusal then expires nothing; a row issued for another configuration is `unavailable`, nothing written). Accepted consequence: two replicas may both send the same refresh token. Gitea and Hub accept that (the first stored wins). A provider with one-time refresh tokens refuses the loser: if the winner settles first the loser takes its token; if the loser settles first it expires the row, and the winner, finding the row expired and still holding the refresh token it redeemed, revives it with its answer (the loser's `connection.expired` record stays). When the losing replica settles first, its caller, and any resolve before the winner settles, is told `expired` briefly, and a stray `connection.expired` audit record remains. A provider that detects refresh-token reuse and revokes the whole family may revoke both, and the person connects again.

- **A disconnect while a renewal asks the provider (2.1.0, accepted).** In 2.0.1 the renewal held the row lock, so the disconnect waited for it and then deleted the renewed row and revoked its refresh token. Now the disconnect deletes the row at once (revoking the stored token where allowed); the renewal then finds no row and stores nothing: the grant the provider issued meanwhile is dropped, not revoked (it is never stored or used).

- **Operational note.** `rotate-secrets-key` visits the rows present when it lists them and assumes every running instance already has `SECRETS_KEY` = the new key (with the old one in `SECRETS_KEY_OLD`); a row written under the old key during or after the run needs a second run.

- Run a subset: `make compat COMPAT_ARGS='-run ^TestPlatform'`. The `-run` patterns per area:

  | Area                                                                       | `-run` pattern                                             |
  | -------------------------------------------------------------------------- | ---------------------------------------------------------- |
  | platform (headers, CSRF, static files, migrations, key check, first start) | `^(TestPlatform\|TestFirstStart)`                          |
  | identity (OIDC, link sign-in, sessions, rate limits)                       | `^TestIdentity`                                            |
  | catalog (servers, sync, concurrency, validation)                           | `^TestCatalog(Servers\|OptimisticConcurrency\|Validation)` |
  | search (index, recorded queries, filters, stored vectors)                  | `^(TestCatalogSearch\|TestSearch)`                         |
  | connections (OAuth, PAT, refresh)                                          | `^TestConnections`                                         |
  | MCP (protocol, surface, meta-tools)                                        | `^TestMCP`                                                 |
  | gateway (call_tool, faults, REST calls and audit)                          | `^TestGateway`                                             |
  | CLI                                                                        | `^TestCLI`                                                 |
  | upgrade                                                                    | `^TestUpgrade`                                             |
  | config (refused settings, `*_FILE`, ports, hosts, embedder)                | `^TestConfig`                                              |

- **What the switchover scenarios prove.** `TestUpgradeKeepsEverything` is the real upgrade under `make compat`: the reference creates the state an operator has (servers of every auth kind with their secrets, a member's PAT and OAuth connection, an `sk_` token, an indexed catalog, the call log and quota, audit records, a pending sign-in link, and the unusual rows of `compat/handover_edges_test.go`), the image under test takes over the same database without a reindex, a reconnect or a new token, every credential reaches its upstream, a refresh uses the stored refresh token, and its last subtest rotates the key with the CLI of the image under test, then starts on the new key alone. `TestPlatformStartsOnReferenceDatabase` (the reference creates, the image under test takes over: no migration applied, key check untouched, another key and an unknown migration refused with exit 1) and `TestPlatformReverseHandOver` (the rollback within 2.0.x while no migration exists: the image under test creates, the reference takes over, applies nothing and ends with a key rotation by the reference's CLI) hand over people, session cookies, API tokens, connections (with the rows of `compat/handover_edges_test.go`) and a catalog server with a hidden tool, in both directions. `TestSearchStoredVectors` judges the embedder: a second stack booted from the reference image with the same fixtures stores its vectors at test time, and every vector the image under test stores must equal its counterpart within 1e-6; CI runs it on both architectures. `Stack.Answers`, the probe after every start or swap, asks for `GET /` with `Accept: text/html` and judges the status only.
- **A scenario changes only together with confirmation against the reference image (currently the published 2.4.0).** A release of the reference (an owner-approved change of its behaviour) is the one case where a scenario changes to judge the new behaviour: strictly, with the deviation it satisfied removed from the registry. Never edit a scenario or a golden to make the image under test pass; if it differs, it is wrong unless the owner decides otherwise.
- Goldens are rewritten only against the reference image, after `make compat-reference`: `make compat-reference-run COMPAT_REFERENCE=1 COMPAT_PKGS=./compat/ COMPAT_ARGS='-run ^<the test that owns it>$$ -update'` (the target sets `COMPAT_IMAGE` to the pinned reference, `COMPAT_CLI=mcp-registry`, `COMPAT_FIXED=` and the upgrade source with its CLI). `-update` is refused unless `COMPAT_REFERENCE=1`, the image under test is the reference image (the published 2.4.0 pinned by digest, or exactly the value of `COMPAT_REFERENCE_IMAGE` when that is set, which must then be pinned by digest, `<name>@sha256:<64 hex>`; a tag alone is refused) AND `COMPAT_FIXED` selects no deviation. `make compat` sets none of these, so `-update` there is refused. `-update` rewrites every golden of the tests it runs, so restrict it with `-run` to the one scenario, in the one package `./compat/`.
- Vectors and rankings have no committed golden: q8 vectors differ between CPUs of the same architecture by up to about 0.015, so `TestSearchStoredVectors` and `TestCatalogSearch/the_recorded_queries` compare at test time with a second stack booted from the reference image on the same machine with the same fixtures. The reference image is `COMPAT_REFERENCE_IMAGE`, else the published 2.4.0 pinned by the digest of its multi-arch index (`defaultReferenceImage` in `compat/harness/stack.go`, `REFERENCE_IMAGE` in the `Makefile`, the default base of `compat/selfcheck/Dockerfile`; its CLI is `mcp-registry`). A Docker-free test keeps every pin equal. It must exist locally: the harness never pulls, `make compat-reference` pulls it and checks the digest (the tests fail naming it otherwise). With the reference under test (`make compat-reference-run`) both comparisons are determinism checks; with the image built from this tree they are the real comparison. A few queries with CPU-independent first hits are also asserted as literals. The tokenizer and the normaliser are judged on committed expectations (`internal/modules/search/infra/onnx/testdata`, `make go-verify-onnx`).
- A new check in the suite should have a matching distortion in `compat/selfcheck` when it guards a property a broken server could plausibly lose.

## Load comparison

`make load-compare` boots one stack per image, one after another, and reports a Markdown table (stdout and `LOAD_OUT`, default a file under the system temp dir). It needs the two images: A, the reference (`make compat-reference`), and B, the image built from this tree (`make compat-image`); `LOAD_IMAGE_A`, `LOAD_CLI_A`, `LOAD_IMAGE_B`, `LOAD_CLI_B`, `LOAD_FIXED_A` and `LOAD_FIXED_B` (default `all`) override them. It runs `compat/load_test.go` (build tags `compat load`: neither `make compat` nor `go-verify` runs it, `go-verify` only vets it) and takes about 3 minutes. It reports and asserts nothing; it fails only when a stack does not boot or an image answers an error while nothing else runs.

Same fixtures for both: the recorded Gitea and YouTrack tools (84 indexed documents) and an echo tool on a fake upstream that holds each call for 5 ms, one admin, one `sk_` token, no daily limit (none is set by default) and no rate limit on valid tokens. Measured after a warm-up: idle memory (`docker stats`, three samples 30 s after the warm-up), sequential latency (200 `search_tools` over 18 rotating queries and 200 `call_tool`, one reused session, p50/p95/max), and 5 rounds of 50 concurrent calls of each (errors, percentiles, peak memory from a roughly 1 Hz `docker stats` stream, and one `/healthz` probe per round for event-loop responsiveness). Raw numbers depend on the CPU and are not committed.

Two runs, on 2026-11-27, on a shared developer laptop (Apple M1 Pro, 10 CPUs, Docker 29.4.0 with a 10 CPU / 8 GB VM, other containers running, load average about 8; both images linux/arm64). A is the published TypeScript 1.0.0 (`sha256:9966fa11e597b45fe27ad916b4121a312c624232a1855d922c1f1946f7c09d72`), B the Go image built from this tree (image id `sha256:79e044ae527f`). Each cell is A vs B.

| Metric                                               | Run 1                                       | Run 2                                     |
| ---------------------------------------------------- | ------------------------------------------- | ----------------------------------------- |
| Idle memory (MiB)                                    | 593 / 540 / 541 vs 498                      | 588 vs 485                                |
| `search_tools` sequential p50 / p95 / max (ms)       | 21.5 / 33.9 / 63 vs 21.8 / 40.1 / 63        | 23.5 / 40.3 / 65 vs 19.4 / 33.0 / 45      |
| `call_tool` sequential p50 / p95 / max (ms)          | 16.5 / 21.3 / 28 vs 12.3 / 17.8 / 37        | 17.2 / 24.0 / 38 vs 11.9 / 15.9 / 28      |
| `call_tool` 50 x 5 p50 / p95 / max (ms), errors      | 243 / 311 / 319 vs 51 / 78 / 82, 0 / 0      | 213 / 511 / 525 vs 54 / 137 / 143, 0 / 0  |
| `call_tool` 50 x 5 `/healthz` median / max (ms)      | 45 / 97 vs 4 / 10                           | 44 / 142 vs 6 / 11                        |
| `search_tools` 50 x 5 p50 / p95 / max (ms), errors   | 646 / 1067 / 1093 vs 265 / 507 / 593, 0 / 0 | 514 / 740 / 748 vs 281 / 545 / 594, 0 / 0 |
| `search_tools` 50 x 5 `/healthz` median / max (ms)   | 126 / 232 vs 20 / 50                        | 83 / 332 vs 18 / 41                       |
| `search_tools` 50 x 5 peak memory, approximate (MiB) | 651 vs 506                                  | 753 vs 492                                |

Read it as indicative only. Run-to-run differences are large on this machine: between the two runs the 50-concurrent `call_tool` p95 moved from 311 to 511 ms (A) and from 78 to 137 ms (B), A's `/healthz` median during the search rounds from 126 to 83 ms, and A's concurrent search p95 from 1067 to 740 ms; only large gaps (the concurrent `call_tool` figures, `/healthz` under search, A's higher memory) held in both runs, while the sequential figures overlap. The load driver runs on the same host as the containers and competes with them for CPU. Memory is the figure `docker stats` reports (the cgroup's usage minus the inactive file cache: checked on this Docker VM, where a container that had read a 100 MiB file showed 5 MiB in `docker stats` against 106 MiB in `memory.current`; not checked on other Docker versions or on cgroup v1). Peak memory is the maximum of a stream sampled about once a second, so it can miss a shorter spike; it is reported only for the search rounds, because the `call_tool` rounds last about a second, too short for that sampler.

## Third-party notices

The Go image ships the licence texts of everything it redistributes in `/usr/share/licenses/mcp-registry/`: `THIRD_PARTY_NOTICES` (the hand-written overview) and the generated files under `third_party/`. Regenerate them from the repository root when what they describe changes; the tests in `tools/notices` (part of `go test ./...` and so of `make go-verify`) fail until you do:

- A Go dependency changes (`go.mod`): `go run ./tools/notices go` (offline once the module cache has the modules, `go mod download`), and `go run ./tools/notices cli` for `third_party/cli/NOTICES`, the notices of the client CLI's release binaries (`make cli-dist` copies it next to them).
- A dependency of the web UI changes (`apps/web/package.json`, the lockfile): `pnpm install`, then `go run ./tools/notices web`. The file records a hash of the lockfile entries it was made from, so a transitive change fails too. A Dependabot pull request of either kind stays red until a maintainer pushes the regenerated file to it.
- The ONNX Runtime pin changes (`pins.env`): set `ORT_NOTICES_WHEEL_URL` and `ORT_NOTICES_WHEEL_SHA256` to a PyPI wheel of the same release (any platform: the two text files are the same), then `go run ./tools/notices onnxruntime`.
- The tokenizers pin changes (`pins.env`): `git clone --depth 1 --branch v<version> https://github.com/daulet/tokenizers <dir>`, then `go run ./tools/notices rust <dir>` (needs `cargo`, which downloads the crate sources).
- The embedding model pin changes (`MODEL_*` in `pins.env`): update section 4 of `THIRD_PARTY_NOTICES` (revision, every file with its SHA-256, and the licence basis if the source model or its licence changed); `TestTheOverviewRecordsTheModelPins` fails until it matches.

Nothing is downloaded at image build time. A component that is not covered by a generated file (a new kind of native dependency, a crate without a licence file) gets an entry in `THIRD_PARTY_NOTICES` by hand.

### Licence policy

Every component the image redistributes must carry a licence the project allows. Each generated heading names the component, its version and its licence as an SPDX expression: for Go modules the tool identifies it from the licence texts (`github.com/google/licensecheck`; `NOASSERTION` when a licence file is not recognised), for Rust crates it is the manifest's `license`, for npm packages what `pnpm licenses list` reports; ONNX Runtime's `LICENSE` is identified when the test runs. `TestEveryShippedComponentHasAnAllowedLicence` (in `make go-verify`) judges them with the core policy (`corePolicy` in `tools/notices/licences.go`):

- Allowed: `MIT`, `Apache-2.0`, `BSD-2-Clause`, `BSD-3-Clause`, `ISC`, `Zlib`, `Unicode-3.0`, `Unicode-DFS-2016`, `MPL-2.0`. MPL-2.0 is allowed in the MIT core only; a future enterprise edition gets its own, stricter `Policy` value.
- `A OR B` passes when one part is allowed, `A AND B` only when every part is. GPL, LGPL, AGPL, SSPL, anything else and anything unidentified fails, naming the package and its version.
- Accepted one by one (`corePolicy.Exceptions`, exact name and version, with the reason): `@fontsource-variable/inter@5.3.0` under `OFL-1.1` (the Inter font of the web UI; the SIL Open Font License governs the font files and permits bundling them with any software). A new version of an excepted package is judged again; an exception that no longer matches fails as stale.

When a new or updated dependency fails:

1. Read the message: it names the component, its version, the file it comes from and the licence expression.
2. `NOASSERTION` or an obviously wrong id is an identification miss: look at the licence files the notices list for it. Fix the identification in the tool (a licence file the classifier cannot read, a notice file mistaken for a licence), never by editing the generated file.
3. A correctly identified licence outside the list is a decision for the maintainer, not for the pull request: pick another package or version, or ask for the licence to be allowed (or for a per-package exception with its reason). Do not add it to `Allowed` or `Exceptions` to get green.

## Releasing

1. Rehearse: `gh workflow run release --ref <branch>` (once the workflow file with the `workflow_dispatch` trigger is on `main`) and wait for a green result. A pull request that touches the release path (workflow, Dockerfile, compose files, the Helm chart, smoke and release scripts, lockfiles, the Go sources and `go.mod`, the notices, the `VERSION` file, `CHANGELOG.md`) rehearses automatically. A rehearsal builds and tests everything on both architectures, each on its own native runner (`--version`, both smoke tests), and assembles a manifest list with `--dry-run`, but never publishes and needs no secrets.
2. Date the changelog entry (`## [<version>] - YYYY-MM-DD`; `Unreleased` blocks the release) and add the compare link at the bottom.
3. Make sure the `VERSION` file has the version, and `deploy/helm/mcp-registry/Chart.yaml` the same as `version` and `appVersion` (the release check and `make go-verify` refuse a mismatch), and update every place that pins the release tag: the quick-start and installer commands in `README.md` and `AGENTS.md`, the usage line in the header of `quickstart.compose.yml`, the header and `RELEASE=` of `scripts/install.sh`, the client CLI's install commands in `README.md` and `UPGRADING.md` and the headers of `scripts/install-cli.sh` and `scripts/install-cli.ps1` (whose `MAJOR=` and `$Major` follow the major of `VERSION`: they install the newest release of it, so a new minor or patch changes only their URLs) (`TestTheInstallCommandsPinTheRelease` in `make go-verify` refuses a stale one).
4. Make sure the quick start image's major matches `VERSION`: the default image of `quickstart.compose.yml` is `${MCP_REGISTRY_IMAGE:-ghcr.io/ai-pipes/mcp-registry:<major>}` and its `-ee` example names `:<major>` too (`TestTheInstallCommandsPinTheRelease` refuses another tag; `scripts/quickstart-smoke.sh` asserts the default). A new major changes it in the release-prep pull request.
5. Before tagging, confirm the rehearsal on the release-prep pull request is green and shows no warning from the strict check ("a tag ... pushed now would be refused").
6. Before tagging, go through the open Dependabot alerts (`gh api repos/ai-pipes/mcp-registry/dependabot/alerts?state=open`) and pull requests: merge the security updates into the release, or name in the release-prep pull request why one waits (for example `govulncheck` shows the code is not reached). The release's own checks (`govulncheck`, `pnpm audit --audit-level=high`) pass on a vulnerable version whose code is not reached or whose severity is moderate, so they do not replace this step.
7. Merge to `main` (a release of an older line: to `release/<major>.x`, see below).
8. Tag `v<version>` on `main` (or on `release/<major>.x`) and push the tag. The release workflow checks the tag, the changelog entry and that the commit is on `main` or on `release/<major>.x` of the tag's own major, builds the image natively on an amd64 and an arm64 runner and tests each (version printed by the image, quick-start smoke, compose smoke), and only then pushes each architecture by digest (refused unless its layers and its configuration, such as user, command, environment and healthcheck, are the tested ones) and merges the two into one manifest list under the tags, checked to hold exactly those two images: always `<major>.<minor>.<patch>`, and each of `<major>.<minor>`, `<major>` and `latest` only if no released `v*` tag in its series is higher (`scripts/release-tags.mjs`; a tag never moves back). It signs and attests that list, then packages the Helm chart at `VERSION`, pushes it to `oci://ghcr.io/ai-pipes/charts/mcp-registry` and signs it (the chart has only version tags), and attests the build provenance of the client CLI's binaries and `SHA256SUMS` (job `attest-cli`) before the GitHub Release attaches them. If the push step reports that the pushed image is not the tested one (the build cache was evicted), re-run all jobs, not only the failed ones.
9. After the workflow finishes, confirm an anonymous pull works (`docker logout ghcr.io; docker pull ghcr.io/ai-pipes/mcp-registry:<version>`) and that the package is public and linked to the repository; the same for the chart (`helm pull oci://ghcr.io/ai-pipes/charts/mcp-registry --version <version>`, package `charts/mcp-registry`: the first release creates it private, make it public once). Then raise `OLD_IMAGE` in `scripts/helm-cluster-smoke.sh` to it on `main`: the next rolling upgrade starts from this release.

Recovery and order:

- If `publish` or one `push-digest` leg fails midway, re-run the failed job(s). Pushing by digest and creating the manifest list are idempotent, and a version tag is only ever written as the complete two-architecture list (after the merge, by one `imagetools create`), so a half-finished run never leaves a tag pointing at one architecture. Per-architecture digests pushed without a tag are harmless.
- A published version tag is never moved or re-pushed. A fix after publication is a new patch version (for example 2.0.1).
- Order for a maintainer: merge the release PR; wait for CI on the merge commit on `main` (or `release/<major>.x`) to be green; tag that commit `v<version>` and push the tag; watch the workflow; then verify with an anonymous pull that `<version>` and each moving tag the release took (`<major>.<minor>`, `<major>`, `latest`) name one digest, and that tags of other majors did not move. Announce only after that: the quick-start URL in the README and the `:<major>` image exist only once the workflow has finished.

### Releases of an older line

2.x ended with 2.6.2 and no further 2.x release is planned (SECURITY.md). Should the owner decide to make one, the workflow supports it from a branch `release/2.x` cut at `v2.6.2`:

1. Fix on `main` first when the bug is there too, then cherry-pick to a branch off `release/2.x` and open the pull request against `release/2.x` (its CI and the release rehearsal run there). Fix only on `release/2.x` when 3.x is not affected.
2. In that pull request: `VERSION` and `Chart.yaml` at `2.6.<n>`, a dated `## [2.6.<n>] - YYYY-MM-DD` entry in that branch's `CHANGELOG.md`, the release pins of step 3 at `v2.6.<n>`; the quick start's default image stays `:2`.
3. Merge to `release/2.x`, tag `v2.6.<n>` on it and push the tag. The ancestry check accepts a `v2.*` tag only on `main` or `release/2.x` (a `v3.*` tag only on `main` or `release/3.x`).
4. What moves: `2.6.<n>` is published; `2.6` and `2` move to it (they only move forward: a 2.x release older than the newest of its line moves neither); `latest` stays on the highest release (3.x), as do `3`, `3.<minor>` and the Helm chart's newer versions. The GitHub Release is created for the tag; the client CLI exists from 3.0.0 only, so a 2.x release has no CLI assets.
5. Then add the same entry to `main`'s `CHANGELOG.md` under its own heading, so the history there lists every release.

### An actively exploited vulnerability (maintainers)

When a vulnerability is known to be exploited in the wild, or an incident affects the security of the enterprise edition, the EU Cyber Resilience Act sets deadlines from the moment a maintainer becomes aware of it:

1. Within 24 hours: an early warning on ENISA's single reporting platform (enterprise edition).
2. Within 72 hours: the notification with what is known (affected versions, severity, mitigation).
3. Publish the fixed release and the GitHub Security Advisory, which informs users.
4. The final report on the same platform: for a vulnerability, within 14 days of the fix; for an incident, within one month of the notification.

The core alone is not covered as long as it is not sold; follow step 3 for it anyway.

## Commits

[Conventional Commits](https://www.conventionalcommits.org/), as in the git log:

```
feat(mcp): own body limit for /mcp, MCP_MAX_BODY_BYTES (default 10 MiB)
fix(http): browser callbacks redirect with 'internal' on unexpected errors
refactor(catalog): sync owner rule into catalog
docs: ...
```

Types: `feat`, `fix`, `refactor`, `test`, `docs`, `chore`, `ci`, `build`, `perf`. The scope is the module or area (`identity`, `catalog`, `connections`, `search`, `gateway`, `mcp`, `http`, `web`, `cli`...). Use the imperative mood and keep the subject short.

## Pull request checklist

- [ ] `make go-verify` and `pnpm verify` are green locally (and the suites the change touches: `make compat`, `make e2e-flows`, the smoke scripts, `bash scripts/helm-smoke.sh` for the chart).
- [ ] New behaviour is covered by tests written first; bug fixes include a regression test.
- [ ] No architecture, lint or coverage rule was weakened.
- [ ] No secrets, tokens or call payloads are logged or returned to clients.
- [ ] The user documentation (README and the files it lists under "Documentation") and `.env.example` are updated if behaviour or configuration changed; the nearest `CLAUDE.md` if an invariant, a decision or an accepted risk did.
- [ ] Database changes come as a new migration in `migrations/` (never edit an applied one) and stay inside the module's own schema, and the previous version runs on the new schema (see [Migrations](#migrations)). A new migration ends the cheap way back within 2.0.x (UPGRADING.md, "Going back"): say so in the changelog.
- [ ] The [Contributor License Agreement](./CLA.md) is signed (CLA Assistant asks on your first pull request).

## Contributor License Agreement

The project is MIT licensed ([LICENSE](./LICENSE)). Every contribution requires the [Contributor License Agreement](./CLA.md): you keep the copyright in your contribution and grant the project owner a licence to use it, including the right to relicense it, and a patent licence. You sign it once, through CLA Assistant: on your first pull request a bot comments with a link, you sign with your GitHub account, and the check turns green. A pull request is merged only when the check is green.
