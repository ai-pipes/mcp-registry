# Changelog

All notable changes to this project are documented in this file. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses [semantic versioning](https://semver.org). What stays stable within a major version is described in the README, section "Versioning and upgrades".

## [Unreleased]

**2.3.0 migrates the database: there is no going back to 2.2.x without the dump taken before the upgrade.** Its migration `0016_audit_context.sql` adds the request context to the audit log; once 2.3.0 has started on a database, 2.2.x refuses it ("the database was migrated by a newer version of mcp-registry"). Take a dump before upgrading (README, "Upgrading").

### Added

- Every audit record carries the request context it was written in: `ip` (the client address, by the `TRUST_PROXY` rule of the rate limiters), `requestId` (the `X-Request-Id` of the request, `reqId` in the access log) and `via` (`session`, `token`, `cli`, `scheduler` or `system`; null for an anonymous request such as a sign-in). `GET /api/audit` returns the three fields (null where there is none, and for every record written before 2.3.0) and filters by `actor` (a person's id), `action` (exact), `from` and `to` (inclusive ISO date-times with an offset); a bad filter is 422 `invalid_request` naming the parameter (`actor: must be a UUID`, `action: must be at most 100 characters`, `from: must be an ISO date-time with an offset`, `to: must not be before from`). The README has a new section "Audit log"; SECURITY.md says how long the client addresses are kept (`AUDIT_RETENTION_DAYS`).
- New audit records. An OIDC sign-in records what it changed about the person, in the sign-in's transaction, by the person about themselves: `user.create` on the first one (meta `sub`, `via: oidc`), `user.role_changed` (`from`, `to`) and `user.groups_changed` (`added`, `removed`; sorted, at most 50 names each, `truncated: true` when cut) when the identity provider's groups changed them. The failed `sk_` token check that locks an address out (the 31st within a minute) writes `auth.token_ip_locked` once per lock (no actor, the address as `ip`, meta `retryAfterSec`); at most 60 of them a minute per process, the lockouts past that still apply.
- Local groups: groups the gateway keeps itself, named `local:<lower-case-words-with-dashes>` (at most 100 characters). Their members (people and service accounts) get the name among their groups, so server access lists name them like a provider group. Admins manage them through `GET /api/groups` (with the members), `POST /api/groups` (201; a taken name is 409 `group_exists`), `PUT /api/groups/:id/members` (replaced whole; an unknown user is 422 `members: unknown user <id>`), `DELETE /api/groups/:id` and `GET /api/groups/known` (local groups and the groups people and service accounts have, sorted); audited as `group.create`, `group.delete` and `group.members` (`added`, `removed`). `create-user --group local:<name>` (repeatable) adds the person, creating the group when missing; a bad name is exit 2. Migration `0018_local_groups.sql` adds `identity.local_groups` and `identity.local_group_members`. README, "Local groups".
- A server can be granted to named people: its `access` of kind `groups` takes `users`, a list of user ids (people or service accounts, at most 100), besides `groups`, and a member listed there may use the server as a member of one of its groups may; `groups` may be empty when someone is named. An id nobody has is refused with 422 `invalid_access` `unknown user <id>` (`POST`/`PUT /api/servers`, `create-server`). `ServerView.access` carries `users` only when someone is named, and servers saved before 2.3.0 read as they were. README, "Adding upstream servers".
- The published image is signed and attested: the release workflow signs the digest of the manifest list the tags point to with cosign (keyless, Sigstore certifies the release workflow's identity for the tag) and attaches a build provenance and an SPDX SBOM attestation (`gh attestation verify`). Both architectures are scanned with Grype before anything is pushed; a critical vulnerability with a fix available stops the release, and the report is in the run's summary. How to check an image before deploying it: README, "Verifying the image". Releases up to 2.2.1 are not signed.
- Probes for orchestrators on the main port: `GET /readyz` answers `ok` 200 when the database answers within 1 s and `fail` 503 when it does not or once a shutdown has begun (before the port closes, so a load balancer takes traffic away first); `GET /livez` always answers `ok` 200 without asking the database, so a database outage never restarts the gateway. Both are `text/plain` and also answer `HEAD`; `/healthz` and the image's `HEALTHCHECK` are unchanged. Until 2.2.1 these paths served the web UI's shell (with `Accept: text/html`) or a 404. The names and meaning of `/readyz` and `/livez` are part of what stays stable within 2.x (README, "Probes").
- The access log record of each request (`msg: request`) names who made it: `userId` (the person, also a service account) and `tokenId` (the `sk_` token; empty for a session), both empty for an anonymous or refused request. The ids are database ids, never a credential.
- Prometheus metrics: with the new variable `METRICS_PORT` set, a second listener serves `GET /metrics` on that port (Prometheus text format, no authentication: keep the port on an internal network). It counts `call_tool` calls and their duration by catalog server and outcome (`mcp_registry_calls_total`, `mcp_registry_call_duration_seconds`), upstream errors (`mcp_registry_upstream_errors_total`), limiter refusals (`mcp_registry_limiter_hits_total{limiter}`: `token_auth`, `link_login`, `callback_audit`, `concurrency`, `quota`) and failed call log writes, and reports the pending outbox events, the database pool and `mcp_registry_build_info{version}`, plus the standard `go_*` and `process_*` series. Not set: nothing changes. The variable and the metric names and labels are stable within 2.x (README, "Metrics").
- Each call log row (`gateway.calls`) stores the `request_id` of the HTTP request it came in on, the `reqId` of the access log and the `requestId` of the audit records, so a call can be traced across the three. `GET /api/calls` does not return it.
- Web UI: the Audit page filters by person, action and time range (kept in the address, `?actor=&action=&from=&to=`, so a filtered view can be bookmarked or shared; the dates are taken in the browser's time zone and the end of the range includes the minute it names), "Show more" keeps the filters, and a filter the server refuses is shown under its field. Two new columns, "IP" and "Via", and the request id of a record in the row's tooltip.

### Changed

- A group name starting with `local:` (in any case) is reserved for local groups: it is dropped from the identity provider's group claim at sign-in (it no longer reaches the person's groups, server access or `user.groups_changed`) and from the groups of `create-service-account`; `PUT /api/users/:id/groups` and `POST /api/users/service-accounts` refuse it with 422 `groups: local groups are managed under /admin/groups`. Such a name stored before 2.3.0 no longer counts as a group.
- The server closes a keep-alive connection after 75 seconds without a request (was 60). A load balancer or reverse proxy in front of the gateway must close idle connections sooner (AWS ALB and nginx default to 60 s); README, "Probes".
- Migration `0017_call_request_id.sql`: the column `request_id` on `gateway.calls`. Rows written before keep their content and have none.
- Migration `0016_audit_context.sql`: the columns `ip`, `request_id` and `via` and three indexes on `platform.audit_log` (by time, by actor, by action). Existing records keep their content. Going back to 2.2.x needs the dump taken before the upgrade (README, "Going back").
- The catalog writes its audit records (`server.*`, `tool.hide`/`tool.unhide`, `server.sync`) in the transaction of the change they describe. A failed audit write still fails the request (HTTP 500, CLI exit 1) but now undoes the change instead of leaving it in place without its record; a scheduled synchronisation still keeps its result and logs `scheduled sync audit not written`.
- Identity writes its audit records (`user.*`, `token.create`/`token.rotate`/`token.revoke`, `auth.login`, `auth.logout`, `auth.logout_all`, `auth.link_issued`, `auth.access_suspended`, `auth.access_restored`) in the transaction of the change they describe, `user.disable` together with the disabling and its outbox event. A failed audit write still fails the request (HTTP 500, CLI exit 1) but now undoes the change. After an OIDC sign-in that lifts a suspension, `auth.access_restored` is now recorded before `auth.login`. `auth.login_failed` is written as before.
- Connections writes its audit records (`connection.connect`, `connection.pat_saved`, `connection.disconnect`, `connection.expired`, and the `connection.disconnect` records of a disabled person) in the transaction of the change they describe, on the same database connection. A failed audit write still fails the request (HTTP 500, callback `?error=internal`) but now undoes the change: no connection is stored (the grant just issued is revoked), none is removed, none expires; the handler of a disabled person retries and writes the records then. A connection a disable caught right after it was stored is now recorded as `connection.connect` followed by `connection.disconnect` (no actor, meta `via: connect_check`) instead of leaving no record.
- The image links `github.com/go-jose/go-jose/v4` 4.1.6 (was 4.1.4; 4.1.5 fixed a vulnerability of medium severity that the image scan reports).

### Security

- Both compose files harden their containers. The app runs with a read-only root filesystem (`read_only: true`; it writes nothing, the embedding model included, so there is no `tmpfs`), without Linux capabilities (`cap_drop: [ALL]`) and with `no-new-privileges:true`; Postgres with `no-new-privileges:true` (it keeps its capabilities and a writable filesystem, which its entrypoint needs); the quick start's `init` with `cap_drop: [ALL]` and `no-new-privileges:true`. `pgvector/pgvector:pg17` is pinned by the digest of its multi-arch index, and Dependabot proposes new digests (`docker-compose` ecosystem). A compose file of your own that mounts something the app writes into, or runs `docker compose cp` into the app, needs a writable mount for it; the CLI reads a server file from stdin (`create-server --json /dev/stdin`, README, "A server with a shared key").

## [2.2.1] - 2026-12-04

### Changed

- `create-user` that lifts a suspension (a person suspended by a refused OIDC sign-in) now records it as `auth.access_restored` too, with no actor, the person as the target and meta `via: cli`, after the `user.provision` record.
- Creating a service account whose sub a person already holds is refused with the same `service_account_exists` (409, exit 1) but the text `the name "<name>" is taken: its sub "<sub>" is already in use` instead of calling the person a service account. The web UI's text for that refusal no longer says it is a service account either.
- Web UI: after "New service account" the account's page opens without showing "Service account not found" for a moment; a name or groups refused by the server (422) is shown under its field in the dialog and in the account page's groups editor; an OAuth connect that comes back for a service account disabled meanwhile now shows its error on the account's page, saying the account (not the administrator's session) refused it; a sign-in link refused because `LOGIN_LINKS=off` says so instead of "Sign-in failed".
- The image is rebuilt on the current `debian:bookworm-slim` base image and with updated Go dependencies (`golang.org/x/net` 0.63.0, `golang.org/x/oauth2` 0.38.0, `golang.org/x/sys` 0.50.0, `golang.org/x/term` 0.48.0, `golang.org/x/text` 0.44.0); the licence notices in `/usr/share/licenses/mcp-registry/` follow. Other dependency updates (build images, web UI build tooling, GitHub Actions). No change in behaviour, configuration or the database.

### Fixed

- An OIDC sign-in that races the creation of a service account of the same sub is refused with `not_allowed` and audited as `auth.login_failed` (meta `reason: service_account`, `sub`), like a sign-in with a service account's sub, instead of failing with an unexpected error.
- When storing a new connection fails after the provider issued the grant (the database lock, write or commit fails), the grant is revoked at the provider, as it is when the person turns out to be disabled.

### Security

- Documented: the session rows created under the other cookie name (`mcp_session` before the 2.2.0 rename to `__Host-mcp_session`, or the reverse after switching `COOKIE_SECURE`) are not ended on the server when the name changes; they stay until their idle or absolute limit and the daily `session-retention` prunes them, and switching `COOKIE_SECURE` back makes such a session valid again for a browser that kept the cookie. "Sign out everywhere" ends them. SECURITY.md describes the cookie prefixes.

## [2.2.0] - 2026-12-04

**Upgrading to 2.2.0 revokes every API token, and there is no going back to 2.1.x without the dump taken before the upgrade.** 2.2.0 adds the first database migrations of 2.x: once it has started on a database, 2.1.x and 2.0.x refuse that database ("the database was migrated by a newer version of mcp-registry"), so take a dump before upgrading. With `COOKIE_SECURE=true` (the default) everyone also signs in to the web UI again after the upgrade, because the session cookie is renamed to `__Host-mcp_session`.

### Added

- `OIDC_MAX_LOGIN_AGE_DAYS` (1-3650, not set by default): with OIDC configured, a person whose last sign-in to the web UI is older than that many days cannot use their `sk_` tokens; `/mcp` answers 401 with `error_description="sign in to the web UI to keep your tokens working"` and signing in again brings the tokens back (nothing is revoked). Without OIDC the setting is ignored and the server logs one warning at start.
- API tokens expire. `API_TOKEN_MAX_DAYS` (default `90`, 1-3650) is the longest and the default lifetime of a new `sk_` token; `POST /api/tokens` takes an optional `days` (an integer from 1 to `API_TOKEN_MAX_DAYS`, otherwise 422 `invalid_request` `days: must be from 1 to <max>`) and `mcp-registry create-token <sub> --name <name> [--days <days>]` the option `--days` (outside that range: exit 2, `--days must be an integer from 1 to <max>`). The created token and the token list carry `expiresAt`, and the `token.create` audit record names it. The output of `create-token` is unchanged.
- The Tokens page shows when each token expires (column "Expires", an "Expired" status) and warns about tokens that expire within 14 days; the create dialog takes an optional "Expires in (days)" (empty means the server's maximum, `API_TOKEN_MAX_DAYS`).
- `/mcp` explains two refusals of a token: an expired token is answered 401 with `WWW-Authenticate: Bearer error="invalid_token", error_description="token expired"`, a token the upgrade revoked with `error_description="token revoked by the upgrade to 2.2: create a new one at <PUBLIC_URL>/tokens"` (the same text is the message of the JSON error). An unknown, revoked or disabled person's token is refused as before (plain `Bearer`, `invalid token`).
- A refused OIDC sign-in suspends access (migration `0013_access_suspension.sql`). When the provider's groups refuse a person who already exists (`not_allowed`), their API tokens are answered 401 with `error_description="access suspended: sign in to the web UI to restore it"` and their web sessions are refused, until their next successful sign-in through the provider or a sign-in link lifts it; no token is revoked. `GET /api/users` and the Users page show `accessSuspendedAt`; the audit log records `auth.access_suspended` (target the person, meta `reason: not_allowed`, once per suspension) and `auth.access_restored` (actor the person, meta `via: oidc` or `link`). `create-user` for a suspended person also lifts it. A suspended administrator no longer lends their personal credential to the scheduled catalog sync until they sign in again, and `create-token` for a suspended person still creates the token but prints a `warning:` line that it is refused until the person signs in again.
- Service accounts (migration `0014_service_accounts.sql`): `mcp-registry create-service-account --name <name> [--group <group> ...]` creates an account for a bot or CI job and prints its sub, `svc-<name>` (lower case, other characters as `-`, at most 50 after `svc-`); `create-token <sub>` gives it a token. It is a member with exactly the groups given, never signs in (`login-link` answers exit 1 `service_account: service accounts cannot sign in`, an OIDC sign-in with its sub is refused with `not_allowed` and audited as `auth.login_failed` reason `service_account`, `create-user` refuses its sub) and is exempt from `OIDC_MAX_LOGIN_AGE_DAYS` and the suspension after a refused sign-in. A repeated name is exit 1 `service_account_exists`. `GET /api/users` carries `kind` (`person` or `service`); the creation is audited as `user.service_account_create`.
- Admins connect services for a service account (migration `0015_pending_started_by.sql`). The page of a service account (`/admin/service-accounts/:id`) has a Connections section: an admin saves a personal access token for a `pat_user` server, or starts the OAuth connect of an `oauth_user` server, signs in at the provider as the account the bot should use, and the callback returns to that page; the connection belongs to the service account and its API token reaches the upstream with it. Servers are those the account's groups open. REST, admins only: `GET /api/users/:id/connections`, `PUT /api/users/:id/connections/:server/pat`, `POST /api/users/:id/connections/:server/start`, `DELETE /api/users/:id/connections/:server` (a person's id is 404). Only the admin who started a connect can finish it, and only while still an enabled admin; the audit records (`connection.connect`, `connection.pat_saved`, `connection.disconnect`) name the admin as the actor with meta `userId` of the account. The OAuth callback limitation applies to the admin's browser as it does to a person's (the provider must be on the gateway's site).
- Service accounts in the web UI: the Users page lists them apart from people (name, sub, groups, status) with a "New service account" button (name 1 to 100 characters, groups comma-separated); the account's page `/admin/service-accounts/<id>` edits its groups, lists and revokes its tokens, creates a token (shown once, as on the Tokens page) and disables it. The account is owned by the administrator who created it, for information only: disabling that administrator leaves it working. New admin routes: `POST /api/users/service-accounts`, `PUT /api/users/<id>/groups` (audited as `user.groups_set`), `POST /api/users/<id>/tokens` (audited as `token.create` by the administrator with `meta.for` the account). `GET /api/users` carries `sub`. Both the page and `create-service-account` refuse a name longer than 100 characters (`invalid_input`).
- Token rotation: `mcp-registry rotate-token <sub> --name <name> [--days <days>] [--grace-hours <hours>]` replaces the person's live tokens of that name by a new token with the same name and prints only the new token (stderr: `The earlier token(s) named "<name>" stop working at <ISO time>.`). The earlier tokens keep working for `--grace-hours` hours (default 24, 0 to 720), never past their own expiry. No live token of that name is exit 1 (`not_found`), `--grace-hours` outside 0..720 exit 2; for a suspended person it prints the same `warning:` line as `create-token`. In the web UI a "Rotate" button on each live token (Tokens page; for an administrator, a service account's page) asks how long the old token keeps working and shows the new token once. New route `POST /api/tokens/<id>/rotate` (`{days?, graceHours?}`, 201 `CreateTokenResponse`; one's own token, or a service account's for an administrator, anything else 404; `graceHours` outside 0..720 is 422). Audited as `token.rotate` (meta `name`, `prefix`, `replaced`, `graceHours`).
- An administrator sees another person's API tokens on the Users page (button "Tokens" on a person's row: name, prefix, created, last used, expiry, status; never a value) and revokes them there. New route `GET /api/users/<id>/tokens` (admin only; 404 `user not found` for an unknown person); revoking is the existing `DELETE /api/tokens/<id>`.
- `LOGIN_LINKS` (`auto` by default, or `off`): `off` turns one-time sign-in links off for a server that has OIDC. `mcp-registry login-link` then exits 1 with `login links are disabled (LOGIN_LINKS=off)`, `POST /api/auth/link` answers 404 `not_found`, and the sign-in page says links are disabled for a `/login#link=` address. `off` without OIDC is a startup error. `GET /api/auth/methods` now answers `{ "oidc": boolean, "links": boolean }`.
- `SESSION_IDLE_HOURS` (default 12, 1-720) and `SESSION_MAX_DAYS` (default 30, 1-365) set how long a web session lives; the idle time may not exceed the days, or the server refuses to start. The absolute limit applies to sessions started after the change.
- `POST /api/auth/logout-all` and a "Sign out everywhere" button on the Tokens page end every session of the signed-in person and cancel their pending sign-in links (audit `auth.logout_all`); API tokens are not affected.

### Changed

- The upgrade to 2.2.0 revokes every `sk_` token that still worked (migration `0011_token_expiry.sql`): agents get the refusal above and need a new token from the Tokens page or `create-token`. Tokens revoked earlier keep their revocation time.
- Disabling a person also deletes their connections to services: shortly after the disabling (it is delivered through the outbox), each OAuth grant is revoked at the provider where a disconnect would revoke it, and each removal is audited as `connection.disconnect` by the disabling administrator with `meta: {"via": "user_disabled", "userId": ...}`. A connect or token save that completes after the disabling stores nothing (the grant just issued is revoked). After being enabled again the person connects again. The disabling itself (flag, sessions, sign-in links, tokens) is now one transaction. Migration `0012_connection_created_at.sql` adds `connections.connections.created_at`.
- `THIRD_PARTY_NOTICES` records the embedding model's origin (`Xenova/multilingual-e5-small`, a conversion of the MIT-licensed `intfloat/multilingual-e5-small`), its licence basis, revision and the SHA-256 of every file; `third_party/go/NOTICES` names each module's licence and now also carries the licence of go-jose's `json` package (BSD-3-Clause, a fork of `encoding/json`).
- A scheduled catalog synchronisation (and `mcp-registry sync <slug>` without `--as`) that fails writes its `server.sync` audit record only when its failure differs from the server's previous `last_sync_error` (a first failure, one after a success, or a different failure); the same failure repeated writes nothing new, so an upstream that stays down no longer adds a record on every run. `last_sync_at` and `last_sync_error` are still updated every time, and a sync an administrator starts is audited as before.

### Fixed

- The daily retention deletes (call log, quota counters, expired sessions and sign-in links, delivered outbox events, audit records) remove at most 10 000 rows per statement and repeat until done, so a large backlog no longer runs as one long statement that `DB_STATEMENT_TIMEOUT_MS` can cancel or that holds its locks for the whole delete.

### Security

- The MCP transport's own header names are reserved for upstream auth too: `Content-Type`, `Accept`, `Mcp-Session-Id`, `Mcp-Protocol-Version` and `Last-Event-ID`, in any case, are refused when a server is created or its header name is changed (422 `invalid_auth`, `header name <Name> is reserved`). A server already stored with such a name keeps working, and saving it with the name unchanged is accepted.
- Revoking another person's API token as a member (`DELETE /api/tokens/<id>`) is answered 404 `not_found` `token not found`, the same as an unknown token, instead of 403 `not your token`, so token ids of other people cannot be probed. Administrators still revoke any token.
- A token is no longer issued to a person disabled while the request was in flight: the owner's state is checked in the same statement that stores the token, and `POST /api/tokens` (or `create-token`) answers 403 `forbidden` `account is disabled`.
- With `COOKIE_SECURE=true` (the default) the session cookie is named `__Host-mcp_session` and the sign-in binding cookie `__Secure-mcp_login`: a browser accepts them only from a secure origin (HTTPS, or `http://localhost`), the session cookie only with `Path=/` and no `Domain`, so another host of the same site can no longer set or overwrite the session. The old name `mcp_session` is not read with the setting on, so **everyone signs in again once** after the upgrade. With `COOKIE_SECURE=false` the names stay `mcp_session` and `mcp_login` (browsers refuse the prefixes without `Secure`).

## [2.1.0] - 2026-12-03

### Added

- With OIDC configured, a start logs one `warn` record while `local-admin` still exists and is enabled: `local-admin is enabled while OIDC is configured: disable it once an OIDC admin can sign in`. Nothing else changes.
- `OIDC_CLIENT_SECRET_FILE`: the OIDC client secret can be read from a file (for Docker secrets), with the same rules as `SECRETS_KEY_FILE` (not together with `OIDC_CLIENT_SECRET`, an unreadable or empty file is a startup error). It counts as `OIDC_CLIENT_SECRET` for the rule that the three OIDC client variables are set together or not at all.
- Delivered outbox events older than 7 days are deleted daily (job `outbox-retention`); pending events are never deleted. New optional `AUDIT_RETENTION_DAYS` (1-36500, not set by default): audit records older than that are deleted daily; unset keeps them for good.
- `SYNC_MAX_TOOLS` (default 2000, 1-100000): an upstream that lists more tools fails its synchronisation with "Upstream lists more tools than SYNC_MAX_TOOLS allows" and its stored tools stay as they were.
- `MCP_MAX_CONCURRENT_PER_USER` (default `8`, `0` = no cap, at most `1000`): how many `call_tool` calls one person may have in flight at once, per gateway process. A call over the cap is refused at once, before credentials and the daily limit (it spends no quota), with "Too many calls in progress for you (limit N). Try again when one finishes.", and logged as `denied:quota`. 2.0.x had no cap; set `0` to keep that.
- `DB_POOL_MAX` (default 10, 2-200) sets the size of the database connection pool, and `DB_STATEMENT_TIMEOUT_MS` (default `0` = off, up to 3600000) makes Postgres cancel a statement of the server that runs longer. The defaults change nothing. When the timeout is set it is sent as a startup parameter (behind PgBouncer: `ignore_startup_parameters`); migrations and the CLI send no limit of their own.

### Changed

- `call_tool` now caps each person's calls in flight at 8 by default (`MCP_MAX_CONCURRENT_PER_USER`); set `MCP_MAX_CONCURRENT_PER_USER=0` for the 2.0.x behaviour (no cap).
- Scheduled catalog synchronisations (and `mcp-registry sync <slug>` without `--as`) leave an audit trail: a `server.sync` record without an actor, with `via: scheduler`, when the run failed (`error`) or changed tools (the counts and up to 50 names each of the added, changed and removed tools), and an info log record `catalog sync` per server that changed. A run that changed nothing and skipped no tool writes nothing. An administrator's sync keeps its record as before.
- A tool whose description is longer than 8000 UTF-16 code units is skipped by a synchronisation: a tool already in the catalog keeps its stored version (it is not removed), a new one is not added, the other tools are synchronised, and the record of the run names it under `skipped`.
- Licensing: the copyright holder in `LICENSE` (and `/usr/share/licenses/mcp-registry/LICENSE` in the image) is Aleksandr Melnik; the licence stays MIT. Contributions now require signing the Contributor License Agreement (`CLA.md`) through CLA Assistant. The published image's `org.opencontainers.image.licenses` label is set to `MIT` explicitly.

### Fixed

- The "connected" toast after an OAuth callback names only a server the connections list knows; an unknown `?connected=` value in the URL no longer shows a toast with that text.
- A hung OAuth provider no longer stalls the server. A token renewal held a database connection for the whole request to the provider (up to its 10 s timeout), so more renewals at once than the pool has connections left sign-in, the web UI and `/mcp` without an answer. The renewal now holds a connection only briefly, before and after the request. Two replicas may now both renew the same person's token at once; with a provider whose refresh tokens are one-time, the replica the provider refused no longer costs the person the connection.

### Security

- An upstream auth header name that the HTTP layer, a proxy or request tracing owns is refused when a server is created or its header name is changed: `Host`, `Cookie`, `Content-Length`, `Transfer-Encoding`, `Connection`, `Upgrade`, `TE`, `Trailer`, `Keep-Alive`, `X-Request-Id` and every `Proxy-*` and `X-Forwarded-*` name, in any case (422 `invalid_auth`, `header name <Name> is reserved`). A server already stored with such a name keeps working, and saving it with the name unchanged is accepted.
- New setting `UPSTREAM_DENY_PRIVATE` (default `false`, no change): when `true`, the gateway refuses to connect to loopback, private, link-local, CGNAT, unspecified, multicast, reserved and broadcast addresses, and IPv6 addresses that embed an IPv4 one (NAT64, 6to4, IPv4-compatible, Teredo) or are site-local, whatever their zone, for upstream MCP servers and their OAuth endpoints. The check is made on the address each connection is really opened to, after name resolution, so a name that resolves to a private address is refused too. The OIDC sign-in provider and the embedder are not affected.
- The Content-Security-Policy adds `base-uri 'none'` and `form-action 'self'`: an injected `<base>` or `<form>` can no longer redirect relative URLs or form posts to another origin.

### Removed

- Support for 1.x: there is no documented upgrade from 1.x and no rollback to it. The README promises a cheap rollback only within 2.0.x, and only while no migration exists. The compatibility suite now judges the image against the published 2.0.1.

## [2.0.1] - 2026-12-02

### Security

- The local embedder's ONNX Runtime no longer sends telemetry. ONNX Runtime 1.30.0 carries Microsoft's telemetry client, on by default on Linux: 2.0.0 sent its events to `mobile.events.data.microsoft.com` about ten seconds after the start (the image has CA certificates, so the upload could succeed). It is now switched off before the runtime starts; nothing else changes (the vectors are the same). 1.x made no such connection in the same test.

## [2.0.0] - 2026-11-27

The gateway is rewritten in Go. Same environment variables, same database (no migration: 1.0.x tables are read as they are, and 1.0.1 can still start on the database afterwards), same `/mcp`, web UI, tokens, sessions and connections. Upgrading: back up the database and the key, change the CLI calls in your scripts (below), replace the image, start. The README section "Upgrading from 1.x to 2.0" walks through it, "Going back" covers 2.0.0 -> 1.0.1. The 1.x line receives no further releases.

### Breaking

- The operator CLI is `mcp-registry <command>` (on the `PATH` of the image): `docker compose exec app mcp-registry login-link <sub>`. `node dist/cli.js <command>` fails, because the image has no Node.
- The image contains no `node`, `curl` or `wget`. A compose `command:` or `healthcheck:` override, or a platform health probe, that runs one of them breaks; the image's own `HEALTHCHECK` runs `mcp-registry healthcheck`.

### Added

- `mcp-registry healthcheck`: exit 0 when `GET /healthz` on `127.0.0.1:$PORT` answers 200, else exit 1 with one short line on stderr. Needs no configuration, no database and no key; the image's `HEALTHCHECK` uses it (every 10 s, 5 s timeout, 30 s start period, 3 retries, as in 1.x).
- `create-user --member` demotes an existing admin (see "Changed").
- The licence texts of everything the image redistributes are in `/usr/share/licenses/mcp-registry/` (`THIRD_PARTY_NOTICES` and `third_party/`).

### Changed

- The quick start's default image is `ghcr.io/ai-pipes/mcp-registry:2` (the compose file of `v2.0.0`). The tag `1` stays on 1.0.1, so an installation on `1` moves to 2.x only when its tag is changed; `latest` moves to 2.0.0.
- `create-user` keeps an existing person's role unless `--admin` (promote) or `--member` (demote) is given; 1.x demoted an existing admin when `--admin` was missing. A new person is still a member without `--admin`.
- `create-server` exits with code 1 when the first sync fails; the server is still created and the output says the sync failed (1.x exited 0).
- `reindex` prints `reindexed <N> tool(s)`, N being the number of indexed tools (1.x printed the same number as `server(s)`). When the embedder fails it prints `error: unexpected failure` and exits 1 instead of a stack trace; the text rows are written either way.
- The server does not listen until the embedding model is loaded, so until then every request, not only `/healthz`, is refused at the TCP level (normally a couple of seconds; the wait is bounded at 2 minutes, then the start goes on, the port opens and search stays text-only until the model loads, with one `warn` record `search: local embedder unavailable, ...`), and the first search after a start already uses vectors; 1.x listened at once and searched by text alone until its model had loaded. The image's `HEALTHCHECK` reports `starting` during its 30 s start period and `unhealthy` only if the load hangs, after about a minute. A model that fails to load is retried after a pause (5 s, doubling up to 5 minutes) instead of on every call.
- `EMBEDDER=openai-compatible` without `EMBEDDER_URL` or `EMBEDDER_MODEL` is an ordinary `Invalid configuration:` error naming both variables (1.x crashed with an unhandled exception); `OIDC_SCOPES` is validated only when OIDC is configured.
- The `auth.login` audit record of an OIDC sign-in carries `via: "oidc"` (1.x: empty meta).
- Every response carries `X-Request-Id`, the refusal of a foreign `Host` on `/mcp` included; the `429` for repeated failed token checks on `/mcp` carries `Retry-After`.
- An OAuth callback that arrives under another person's session is refused (`invalid_state`) without spending the starter's pending connect, so the starter can still complete it. A forged OIDC callback no longer breaks a sign-in in progress: the browser's sign-in binding is cleared only by a callback whose `state` matches it.
- Search keeps a tool's stored vector when re-embedding it fails (the text is updated and the vector is re-made later), and a late or repeated "tools removed" event no longer deletes a tool that came back.
- The working directory of the image is `/` (1.x: `/app/apps/server`): relative paths for `create-server --json` or a `*_FILE` variable resolve from `/`.
- The image no longer sets `PORT`, `MODEL_DIR`, `NODE_ENV` or `HF_HUB_OFFLINE` (the defaults are unchanged: port 3000, the model in `/app/models`, no network for the model); it sets `MALLOC_ARENA_MAX=2`. It still runs as uid and gid 1000.
- Outbound TLS trusts the image's system CA store. `NODE_EXTRA_CA_CERTS` has no effect any more; mount a CA bundle and set `SSL_CERT_FILE` (or `SSL_CERT_DIR`).
- On `SIGTERM` the server stops accepting at once, gives calls in flight 5 s to finish (the rest answer `<Server> is unavailable.` and are logged as `transport_error`), cancels a running scheduled sync and exits within 10 s. Both compose files set `stop_grace_period: 15s`; give `docker run` `--stop-timeout 15`.
- `sync`, `create-server`, `reindex`, `rotate-secrets-key` and `reset-key-check` stop cleanly on Ctrl-C or `SIGTERM` (`error: interrupted`, exit 1; each says what was already written) instead of being killed wherever they were; Ctrl-C at the `create-server` secret prompt creates nothing. An unexpected CLI error prints `error: unexpected failure` instead of a stack trace.
- The `SECRETS_KEY_OLD is set` start warning names `mcp-registry rotate-secrets-key`.
- `call_tool` argument validation (advisory: the upstream validates too) uses another JSON Schema validator: refusal messages carry the location (a JSON pointer) and the library's wording but never an argument value; `uniqueItems`, `multipleOf` and some formats are not checked (`pattern` stays unchecked, as in 1.x). A schema that is very large or deep (over 256 KiB, over 100 levels, over 10 000 nodes after expanding references), recursive, or uses `$dynamicRef`/`$recursiveRef`, and arguments over 256 KiB or too costly to check against their schema, are passed on unchecked instead of risking a slow check.
- `/mcp` answers a classic `POST` with `application/json` instead of an SSE stream, runs the requests of a batch one after another (at most 100 per batch) and echoes request ids exactly as the client wrote them.
- Log records have no `pid` and `hostname`; error fields are `{type, label}` without the message (a stack only for panics); a failed start is one `fatal` record and exit code 1.
- Database connection through `pgx`: more `PG*` environment variables are read, without an `sslmode` the connection tries TLS first and falls back (`prefer`), URL options of the 1.x client (`max`, `prepare`, `ssl`, ...) are dropped or translated, and the pool holds 10 connections.
- HTTP: request headers must arrive within 10 s, idle keep-alive connections close after 60 s; paths are not normalised (`/assets/../index.html` is 404), and dotfiles in the web root are not served. `PUBLIC_URL`, `OIDC_ISSUER` and `EMBEDDER_URL` need a host (`http:example.com` or `file:///x` is a configuration error).
- OIDC: the token exchange, key set and UserInfo time out after 10 s (1.x: 30 s); a wrong `iss` on the callback is refused before the code is spent; the ID token needs no `iat` and its `exp` gets no clock tolerance.
- A sync takes at most 10 000 tools from one upstream; an upstream that sends more than 32 requests of its own during one operation fails it.
- The image is about 300 MB (1.x: about 890 MB). Measured on one arm64 machine, it uses less memory and answers concurrent `call_tool` and `search_tools` faster than 1.0.0 (`make load-compare`; CONTRIBUTING.md has the numbers).

### Removed

- The TypeScript server and the Node runtime from the image; `node dist/cli.js`.

### Security

- The OIDC ID token's signature is verified against the provider's key set (1.x did not verify it).
- Secrets, tokens, sign-in codes, keys and sealed values are held in types that print as `[Redacted]` in any log record, error or dump; a repository test fails on a code path that would pass one to a printer or the database driver unrevealed.
- The argument validator's bounds above keep one hostile tool schema or argument from tying up the server, and its refusals never repeat a value the agent sent.
- `call_tool` reads a shared secret together with the server configuration it belongs to, in one read: an administrator's edit between two reads can no longer send a new secret to an old address (or the reverse).

## [1.0.1] - 2026-11-20

Patch release, no migrations. After you change a server's address or OAuth endpoints you enter its secret again (see "Security").

### Fixed

- The audit page (`GET /api/audit`) sorted entries by the text of their id, so entry 99 appeared above entry 100 and paging with `before` skipped entries. It now sorts by the numeric id, newest first.
- The call log page (`GET /api/calls`) broke ties between entries that started at the same moment by the text of their id and, with "Load more", skipped entries that shared the start time of the last entry on the previous page. It now sorts by start time and then by the numeric id, and pages with a (start time, id) cursor (new optional `beforeId` query parameter next to `before`).
- The "Done" button of the new-token dialog did nothing when it was clicked right after the token was created, while the token list was still refreshing. It closes the dialog at once; the token is still shown only once.
- `GET /` is answered with `Cache-Control: no-cache`, like the other pages of the web UI, so a browser does not keep an old page after an upgrade. Files under `/assets/` stay cached for a year.

### Security

- A server's stored secret is cleared when the place it is sent to changes, so an edit can no longer make the gateway send it to a new address. For a `shared_secret` server that is the upstream URL; for an `oauth_user` server (the secret is the OAuth client secret) the token URL, the revoke URL or the client ID. Changing the authorization method already cleared it. Other edits keep the secret. After such a change enter the secret again in the form (it warns before saving and reminds afterwards) or with `PUT /api/servers/:slug/secret`. Until then: for a `shared_secret` server, synchronisation fails with "The server secret is not set" without contacting the upstream, and tool calls to that server fail with "<Server> rejected the gateway credentials. Ask the administrator to check the server key." (the upstream is not called). For an `oauth_user` server the gateway sends no client authentication to the token endpoint, so at a provider that requires the client secret, connecting fails and refreshing a person's token fails; the connection is kept (not marked expired), a still-valid access token keeps working, and once it cannot be used agents see "<Server> is unavailable."
- Anonymous requests can no longer pile up expired pending sign-ins, and failed sign-in callbacks are audited at most 20 times per minute per client address (the sign-in itself is still checked, and a valid one always succeeds; starting a sign-in is not limited). Expired pending sign-ins are now deleted each time a sign-in starts (they used to stay for an hour after their 10 minutes), so that table holds what was started in the last 10 minutes or so; it is bounded by the request rate, not by a cap. Behind a reverse proxy without `TRUST_PROXY` all callers share one address, so audit records of failed sign-ins can stop after 20 in a minute.

## [1.0.0] - 2026-11-17

Upgrading from 0.1.0: back up the database and `SECRETS_KEY`, replace the image, start. Two migrations (`0009`, `0010`) run at startup. The first start records a check value for the configured `SECRETS_KEY` (see "Added"), so start with the key you have been using. If you set `PGSSLMODE`, read the entry under "Changed".

### Added

- Sign in without an OIDC provider. With none of `OIDC_ISSUER`, `OIDC_CLIENT_ID` and `OIDC_CLIENT_SECRET` set, people sign in to the UI with one-time links (valid 15 minutes, used once; stored only as a SHA-256 hash, removed when used, failed attempts rate-limited per client IP). On the first start with an empty database the server creates the admin `local-admin` and logs one link at `warn` level; a new link is logged on each start until that admin has signed in once. New CLI command `login-link <sub>` prints a link for an existing person; it also works with OIDC configured, as emergency access. While the first-start link is valid, anyone who can read the container log can use it; see [SECURITY.md](SECURITY.md#running-without-oidc).
- `SECRETS_KEY_FILE` and `PGPASSWORD_FILE` read the secrets key and the database password from files (Docker secrets, generated volumes). A variable together with its `_FILE` twin, or an unreadable or empty file, is a startup error that names the variable and the path, never the content.
- Secrets key check. The database keeps a small value sealed with the key recorded on the first start with this version (also the first start after upgrading from 0.1.0). On every start the server compares the configured key with it: it continues if the key opens it, warns while only `SECRETS_KEY_OLD` does, and otherwise logs one fatal record and exits with code 1 instead of running with secrets it cannot read, which would otherwise fail later on each call. CLI commands warn on a mismatch, and `create-server` is refused. New CLI command `reset-key-check --yes` removes the check so the next start records the configured key; the README section "Recovering from a key mismatch" describes when to use it.
- `quickstart.compose.yml`: a Compose file that starts the gateway and Postgres with no settings and no `.env`. A one-shot service generates the secrets key and the database password once into a `secrets` volume. The port is published on `127.0.0.1` by default (`BIND_ADDRESS`); optional settings pass through from the environment.
- The gateway version: `node dist/cli.js --version`, a line under the person's name in the web UI sidebar, `GET /api/version` (session required), and the `serverInfo.version` that `/mcp` reports to MCP clients (it was `0.0.0`). Every start now logs `starting` with the `version` field as its first record, so a failed start shows which version failed; `listening` keeps it too.
- A database that was migrated by a newer version is refused: if `platform.schema_migrations` holds a migration this build does not ship, the server logs one fatal record (`the database was migrated by a newer version of mcp-registry (unknown migration: <name>); ...`) and exits with code 1, and the CLI fails the same way, instead of running on a schema it does not know. Going back to an older version means restoring the backup taken before the upgrade; see the README, section "Versioning and upgrades".

### Changed

- `OIDC_ISSUER`, `OIDC_CLIENT_ID` and `OIDC_CLIENT_SECRET` are optional. Set all three or none; a partial set stops the server at startup and names the missing ones. Installations that already set all three behave as before.
- `rotate-secrets-key` prints an extra `key check:` line (`re-sealed`, `already current`, `none stored` or `cannot be read with either key`) and exits with code 1 if the check value cannot be read with either key. It also re-seals the check value.
- The `postgres` client is upgraded from 3.4.9 to 4.1.1. The client now reads `PGSSLMODE`; 3.x ignored it. An installation that sets `PGSSLMODE` may now be required to use TLS when connecting to the database: `require` uses TLS and fails against a server without it, and `verify-ca` and `verify-full` check the certificate against Node's CA store and also the host name, except when the root certificate file is given as `sslrootcert` in `DATABASE_URL`: then `verify-ca` does not check the host name. `PGSSLROOTCERT` and `~/.postgresql/root.crt` are not read: a private CA goes into `DATABASE_URL` as `?sslrootcert=<path>`. A TLS setting in `DATABASE_URL` still takes precedence. If the database connection fails after the upgrade, check `PGSSLMODE` first. The bundled Compose files do not set it.
- Release images are built and tested (version, quick-start smoke test, compose smoke test) before they are published to GHCR.
- Other dependency updates (`hono`, `@tanstack/react-query`, `tailwindcss`, `cn`, and the GitHub Actions used for builds).

### Security

- `@hono/node-server` is updated from 2.1.5 to 2.1.8, which fixes GHSA-qv5m-9pm6-hqp3 (an unhandled `ECONNRESET` during an asynchronous WebSocket upgrade could crash the process) and GHSA-jpvv-r467-5p4w (a backslash in the request path was parsed as a path separator, bypassing path-based access control at a reverse proxy).

### Fixed

- The call log filters on the admin page (server and outcome) violated the strict Content Security Policy in WebKit browsers (Safari). They now use the same select component as the rest of the UI.

## [0.1.0] - 2026-10-30

Initial public release.

- Four meta-tools on `/mcp` (`list_servers`, `search_tools`, `describe_tool`, `call_tool`) instead of the upstream tools; hybrid search (full-text and vector) with a similarity floor.
- Web UI login through any OIDC provider that supplies groups or roles; personal API tokens (`sk_...`) for `/mcp`.
- Server catalog with group access, hidden tools, call timeouts and per-person daily limits; synchronisation with upstream every 6 hours and on demand.
- Per-user credentials (OAuth 2.0 Authorization Code with PKCE and automatic refresh, or personal access tokens) or one shared secret per server.
- Secrets encrypted at rest with AES-256-GCM; key rotation without downtime.
- Local embeddings (`multilingual-e5-small`, baked into the image) or an OpenAI-compatible embeddings API.
- Call log and audit log of admin actions; strict CSP web UI.

[Unreleased]: https://github.com/ai-pipes/mcp-registry/compare/v2.1.0...HEAD
[2.1.0]: https://github.com/ai-pipes/mcp-registry/compare/v2.0.1...v2.1.0
[2.0.1]: https://github.com/ai-pipes/mcp-registry/compare/v2.0.0...v2.0.1
[2.0.0]: https://github.com/ai-pipes/mcp-registry/compare/v1.0.1...v2.0.0
[1.0.1]: https://github.com/ai-pipes/mcp-registry/compare/v1.0.0...v1.0.1
[1.0.0]: https://github.com/ai-pipes/mcp-registry/compare/v0.1.0...v1.0.0
[0.1.0]: https://github.com/ai-pipes/mcp-registry/releases/tag/v0.1.0
