# internal/platform

Composition and cross-cutting infrastructure. `app` wires every module (one file per module: `identity.go`, `catalog.go`, ...) and is the only place where modules meet.

## Composition (`app`)

- A module's wiring returns an `app.Module` (routes, guarded prefixes, reserved paths, jobs, outbox handlers, sweeps, hooks, closers, CLI commands). `modules(rt)` is the one list the server AND the CLI build, for every command: a module constructor does no I/O and starts no goroutine.
- A duplicate command, route, prefix, event handler, reserved path or audit retention policy is a fatal start error, so an extension can never replace a core one. Extensions (`Options.Extensions`, the enterprise edition) are merged after the core modules and get the very same service pointers (`app.Core`).
- `Module.Emits` lists the event types a module writes. Once any handler is registered, each needs one: the worker marks an event of an unhandled type as processed, so a partial table would lose events.
- Catalog and connections need each other (sync borrows a person's credential): the catalog is built with `lateSyncCredentials`, bound right after. Search and artifacts are tied the same way (`lateArtifactSearch`).
- Bearer tokens work on `/mcp` and, for an `sk_` token without cookie or `Origin`, on the artifact prefixes (`Module.TokenPrefixes`). Every other `/api` route is session-only.

## Lifecycle

Start: downgrade guard -> migrations -> key check -> first try for the leader lease -> `FirstStart` (if leading) -> `BeforeServing` -> outbox worker -> listeners -> scheduled jobs.

- **Leader lease** (`leader`): a row with an expiry judged by the database's clock, no advisory lock and no held connection, so a transaction-mode pooler works. A holder trusts its lease for less time than it lasts, so a replica cut off from the database steps down before another can take over. The leader alone runs the jobs, the sweeps and `FirstStart`; every lead starts the schedule afresh, at-start runs included.
- `FirstStart` runs once per process, on its first lead, which may come after the listener opened: a killed holder's lease must lapse first (about 20 s). Tests that read first-start records after a restart must poll.
- The lease is renewed from before `FirstStart`, since loading the model may take longer than the lease.
- Shutdown: `/readyz` 503 first -> listeners, jobs and worker stop -> lease released -> closers -> pool. Calls in flight get 5 s, the rest are cancelled and still write their log row, so the pool closes last. If a stop failed, the lease is left to lapse.
- `http.Server.Shutdown` and `SetKeepAlivesEnabled(false)` close idle connections at once and cut a request already on its way, so the server first answers `Connection: close` for up to 2 s. The compat suite kills containers and does not test this.
- `/healthz` asks the database (the image's `HEALTHCHECK`), `/readyz` also fails while draining, `/livez` never touches the database: an outage must not restart the process and lose its limiters and running renewals.
- Idle timeout is 75 s, above the 60 s of AWS ALB and nginx: the balancer must close an idle connection first.

## Outbox, audit, retention

- Events of one key (`Module.EventKey`: a server, an artifact) are delivered in id order; different keys run in parallel. After 10 failed attempts a periodic sweep takes over.
- An event written inside a span carries its trace context in the payload under `_trace`, so the delivery continues the trace of the change. A key and no column: a migration would end the cheap rollback. Handlers must ignore payload keys they do not know, since a replica of the previous release sees it.
- A long-lived context (a job that runs until the stop, an open stream) must hold no span: everything started from it would hang under one that ended long ago. `scheduler.Job.OwnSpans` is for such jobs and for those that mostly poll; their failure is logged after its span has ended, so the work calls `kernel.KeepFailedSpan`. A job that logs its own failure and returns nil calls `kernel.FailJobRun`, or its span stays green.
- `auditlog.Append` writes records on the caller's `pgx.Tx`. Never call `AuditLog.Record` under a row lock: it takes a second connection and can deadlock the pool.
- The request context of a record (address, request id, `via`) comes from `kernel.WithAuditContext`, set by the path (HTTP, CLI, scheduler, system), not by the use case.
- Retention deletes run in batches (`kernel.InBatches`), so `DB_STATEMENT_TIMEOUT_MS` never meets one huge delete.
- Audit retention is off by default (records are kept for good). An extension may supply one policy: rules by action prefix, and a hold that stops deletion of records it has not sealed yet.

## Database and migrations

- Migration sets: `core` (`NNNN_*.sql`) and those an edition adds (`<set>_NNNN_*.sql`), recorded by file name. A name of a shipped set that the build lacks means a newer database: refuse to start. A name of a set the build does not ship is ignored.
- The core refuses a database whose `ee_platform.restrictions` is active (it would silently lift the restrictions) unless `ALLOW_EE_DOWNGRADE=true`. The check runs before any migration.
- Nothing may hold a pooled connection while waiting for the network: a hung provider would starve the pool. Migrations run without the statement timeout, and the CLI pool does not set it (`reindex` and key rotation are long).
- **A database server that vanishes** closes nothing: `db/deadconn.go` bounds dialing, pings and unanswered data, or the pool would wait about 15 minutes. There is no limit on a query itself: while the kernel of a frozen server still answers, running requests keep their connections.
- `migrate` checks the key before it migrates. Behind a transaction-mode pooler the migration lock needs the direct address (`DATABASE_MIGRATION_URL`).

## Keys

- `platform.key_check` holds a known text sealed with the key of the first start. A start with another key refuses instead of running with unreadable secrets. It is an operational guard, not a security boundary. The server never generates or replaces the key, and the CLI never creates the check.
- `rotate-secrets-key` uses two single-key boxes: the process's own box also opens with the old key and would report everything as already re-sealed. Every item is idempotent, so a repeat finishes an interrupted run. A replica still sealing with the old key needs a second run. Kept oddities are in `CONTRIBUTING.md`, "Not fixed, recorded".
- `NAME` and `NAME_FILE` together, or an unreadable or empty file, is a startup error naming the variable and the path, never the content.

## Operator CLI (`app/cli.go`, `*_cli.go`)

- Exit codes: 0 done, 1 operation failed, 2 bad invocation (with that command's own usage). `RunCLI` maps errors in one place; an unexpected error's text is never printed.
- Stdout carries only the result (a token, a link, a sub), warnings go to stderr, so scripts can capture it. Secrets come from stdin or a variable named by `--secret-env`, never from an argument, and are never printed.
- `CLICommand.Guard` says what a key mismatch does: warn (default), refuse (a command that seals a new secret), none (the key commands).
- On a signal: nothing half-done is reported as done; once the state change is complete its audit record is still written, on a detached context.
- `import-skills-registry` reads another product's database whose schema names collide with ours. That is why its SQL lives in the composition, in one read-only transaction. A re-run is the verification: what exists is compared, never overwritten; repeat the same `--map-author` flags.

## HTTP layer (`httpx`)

- Router: exact paths and whole-segment parameters, no 405, no redirects. Prefix guards run before route lookup, so an unknown path under a guarded prefix gets the guard's answer. `Unguarded` routes (the browser callbacks) read the session themselves and always answer a redirect, also on an unexpected error.
- Body limits run before routing: 1 MiB, `MCP_MAX_BODY_BYTES` for `/mcp`, and a larger cap for the artifact upload prefix, which must match the path both decoded and as sent.
- `/api` mutations check `Origin`. A Bearer token on a session route is refused.
- Validation problems use the wording and semantics of zod and JavaScript (`httpx.Fields`, `kernel.JSTrim`, `JSNumber`): the contract predates the Go server and is judged by the compat suite. Limits count code points where zod sets them and UTF-16 units in the catalog domain.
- The client address follows `TRUST_PROXY` (`ClientIPOf`). The access log records paths and ids only, never a query string or a credential.

## Other packages

- `metrics`: names, labels and `limiter` values are stable surface. No label carries a person, token, argument, tool name or a server name an agent made up. The registry exists only with `METRICS_PORT`; `/metrics` has no authentication.
- `tracing`: a child span needs an active one, so polling, probes and the lease stay silent without a list of exceptions; only a unit of work opens a root. No global OpenTelemetry provider is set, or libraries such as the MCP SDK would add spans that nobody has checked for private values. Why the exporter is our own: the package comment.
- `netguard` (`UPSTREAM_DENY_PRIVATE`) checks the address each connection is really opened to, so DNS rebinding is caught; IPv6 forms that embed an IPv4 address are denied outright. It covers the upstream client and the connections' OAuth client, not the OIDC provider or the embedder. The compat suite cannot judge it (the fakes are on a private network): Go tests only.
- No outbound client of the server uses proxy variables; those that carry a credential to an upstream or an OAuth or OIDC provider do not follow redirects.
