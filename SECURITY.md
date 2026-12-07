# Security policy

## Reporting a vulnerability

Please report vulnerabilities privately through GitHub: open the repository's **Security** tab and choose **Report a vulnerability** (private vulnerability reporting / security advisories). Do not open a public issue for a security problem.

Include what you found, how to reproduce it, the affected version or commit, and the impact you expect. You will get an acknowledgement as soon as a maintainer sees the report; fixes are released as a new version and disclosed in a security advisory once a fix is available.

## Supported versions

Only the latest 2.x release receives security fixes. The 1.x line ended with 1.0.1 and receives no further releases, security fixes included; it is unsupported, and neither an upgrade from it nor a return to it is supported. Upgrade before reporting if you can.

| Version | Supported |
| ------- | --------- |
| 2.x     | yes       |
| 1.x     | no        |
| 0.x     | no        |

## Threat model

mcp-registry is designed for individuals and small teams running it inside a private network, behind a TLS-terminating reverse proxy, with a trusted operator. Within that scope:

- **Stored secrets.** Upstream server secrets (shared keys, OAuth client secrets) and people's OAuth tokens and personal access tokens are encrypted at rest with AES-256-GCM under `SECRETS_KEY`. Anyone who has both the database and the key can read them. Keep the key out of the database backups' storage location and restrict access to the host.
- **The secrets key is checked at every start.** The server keeps a value sealed with `SECRETS_KEY` in `platform.key_check` and refuses to start (one fatal log record, exit code 1) when neither `SECRETS_KEY` nor `SECRETS_KEY_OLD` opens it. The check proves that the key is the one recorded on the first start with the check, not that it opens the stored secrets; it is an operational guard against a wrong key, not a security boundary: someone with write access to the database can remove the row (and `mcp-registry reset-key-check --yes` does it on purpose). The server never generates or replaces the key itself. For recovery see "Recovering from a key mismatch" in the README. The key can also be given as a file (`SECRETS_KEY_FILE`, and `PGPASSWORD_FILE` for the database password); errors name the variable and the path, never the content.
- **Back up the database and the key together.** One without the other is useless: a database without its key has no readable secrets or connections, a key without the database protects nothing.
- **No secret leaves the server.** Upstream secrets and personal tokens are never returned to the browser or to MCP clients and never written to logs; admin forms treat them as write-only. In the server they are held in types that print as `[Redacted]`, and repository tests fail on code that would hand one to a printer or the database driver unrevealed.
- **The image.** It runs as an unprivileged user (uid and gid 1000) with no setuid or setgid binaries, has no Node, `curl` or `wget`, and needs no writable directory. Its base images are pinned by digest; ONNX Runtime and the embedding model are verified by SHA-256 at build time. From 2.3.0 on, every published image is scanned with Grype before it is pushed (a critical vulnerability with a fix available stops the release), signed with cosign (keyless, the identity of the release workflow for a `v*` tag) and carries a build provenance and an SPDX SBOM attestation; check them with the commands in the README, section "Verifying the image", before you deploy. Every GitHub Action the workflows use is pinned by commit SHA.
- **No payload logging.** `call_tool` arguments and results are not logged or stored; the call log records who called which tool, when, how long it took and the outcome.
- **Personal data in the audit log.** Since 2.3.0 every audit record keeps the client address (`ip`) and the request id of the request it was written in, next to the person's id; with `TRUST_PROXY` the address is the `X-Forwarded-For` hop the proxy reported. The audit log is the only place the server stores client addresses (the access log writes them to stdout). They stay as long as the records: for good by default, or `AUDIT_RETENTION_DAYS` days. Set it if your data protection rules limit how long such addresses may be kept.
- **The metrics port.** With `METRICS_PORT` set (2.3.0), `GET /metrics` on that port answers anyone who reaches it, without authentication. Its labels hold only server slugs and fixed values (no person, token, argument or tool name), but the counts reveal usage and the version: keep the port on an internal network, never publish it to the internet.
- **API tokens.** Personal `sk_` tokens are stored only as SHA-256 hashes, grant access to `/mcp` only (not the REST API), and are revoked when a person is disabled.
- **Per-call access checks.** Every call re-checks that the person may use the server and the tool right now (server enabled, group access, tool not hidden) before any credential is used.
- **Web UI.** OIDC login with PKCE (or a one-time sign-in link, see below), `SameSite=Strict` session cookies, `Origin` checks on mutations, and a strict Content Security Policy (`default-src 'self'`, no inline scripts or styles).
- **Upstream calls.** Redirects are refused, responses are size-limited, and an OAuth token is never sent to an upstream or token endpoint other than the one it was issued for (a changed server configuration expires the connection).

### OAuth for MCP clients

With `MCP_OAUTH=auto` (the default) the gateway is the OAuth 2.1 authorization server of its own `/mcp` (README, "Sign in from an MCP client"). Know what it means:

- **Registration is anonymous.** Anyone who reaches the gateway can register a client (`POST /oauth/register`, RFC 7591): it is how MCP clients find their way in without an operator. Registrations are limited per client address (20 a minute, counted by each replica on its own when several run; behind a reverse proxy set `TRUST_PROXY`, otherwise all clients share one budget) and a client nobody allowed is removed by the periodic clean-up once it is a day old. A registered client has no secret and proves nothing about itself: it is a public client, and its name is whatever it said. Nothing is granted by registering; only a signed-in person's consent issues tokens, and only for that person.
- **Consent phishing.** An attacker can register a client named like a real one, with an `https` redirect address of their own, and send a person the authorization link. If the person signs in and presses **Allow**, the attacker's site gets a code and, with its own PKCE verifier, tokens that act as that person on `/mcp`. The consent page names the client and the host it will return to, and the person should allow only a sign-in they started from their own MCP client, whose return host is `127.0.0.1` or `localhost` for desktop clients. Allowing only loopback redirect addresses would close this, but would also shut out clients that return over `https`; that residual risk stays. A person sees and revokes every client they allowed on the Tokens page ("Connected clients"); the audit log has `oauth.grant` with the client.
- **Token storage.** Access tokens (`oat_`), refresh tokens (`ort_`), authorization codes (`oac_`) and consent request ids are random 256-bit values stored only as SHA-256 hashes, and never written to the audit log or the access log. Codes live 60 seconds and are single-use (PKCE S256 is required), access tokens one hour, a chain of refresh tokens at most `OAUTH_MAX_SESSION_DAYS` days (default 30). `oat_` tokens open `/mcp` only, never `/api/**`, and are judged like the person's `sk_` tokens: refused while the person is disabled, suspended or past `OIDC_MAX_LOGIN_AGE_DAYS`; disabling a person deletes all their chains.
- **Refresh token reuse.** A refresh token is single-use: each refresh issues a new pair. Presenting a spent one again (a stolen copy, or a client that lost its newest token) revokes the whole chain, the thief's and the legitimate client's tokens alike, and records `oauth.refresh_reuse`; the client then signs in again.
- **Turning it off.** `MCP_OAUTH=off` removes the metadata, the endpoints and the consent API: the paths answer as in 2.3.0 and only `sk_` tokens open `/mcp`.

### SCIM provisioning (enterprise edition)

With `SCIM=on` and a licence that includes `scim`, an identity provider manages people through `/scim/v2` (README, "SCIM provisioning"). Know what it guarantees:

- **Deprovisioning is immediate.** When the provider deactivates a person (`active: false`) or deletes them, the person is disabled in one transaction: their web sessions and pending sign-in links are deleted, their `sk_` API tokens are revoked, and their OAuth grants and codes for MCP clients (`oat_`, `ort_`) are deleted, so the next request with any of them is refused. Their stored connections to services are deleted right after, through the outbox (at-least-once, retried until done), and an OAuth grant at a service's provider is revoked where it was issued. Removing a person from the groups that give access suspends them at once (tokens and sessions refused, nothing revoked), as a refused sign-in does. A person who had signed in before the provider linked them keeps the groups and role of their sign-ins until the provider's first group change names them (also one setting no group): until then their next sign-in's groups claim decides, so an admin removed from the admin group only in the claim loses the role at that sign-in, not at once. Provision the access groups through SCIM so that every linked person's groups come from the provider.
- **The provider cannot undo an administrator's block, and cannot remove the last administrator.** An admin's Block of a provisioned person holds whatever the provider sends; a SCIM change that would leave no enabled, unblocked, unsuspended admin is refused and audited (`scim.change_refused`). `local-admin`, `mcp-registry login-link` and the CLI keep working whatever the provider does: `local-admin` cannot be provisioned.
- **People are matched by subject only.** A provisioned person is linked to an existing person only by the exact subject (`externalId`, else `userName`), never by email, since addresses are reused. Choose a subject the provider never reassigns (README, `OIDC_SUBJECT_CLAIM`).
- **Token storage.** SCIM tokens (`scim_`, 256 random bits) are shown once and stored only as SHA-256 hashes; they never appear in logs or the audit log (records name the token by its name and id). A SCIM token opens `/scim/v2` only, never `/api/**` or `/mcp`, and a session, `sk_` or `oat_` token never opens `/scim/v2`. Whoever holds a SCIM token can create people and give them any group, the admin group included: treat it like an admin credential, keep it in the provider only, and revoke it (`revoke-scim-token`) when it may have leaked.
- **Guessing is limited and recorded.** Failed bearer checks on `/scim/v2` are limited per client address (30 a minute, then 429 for 60 seconds, counted in the database and shared by the replicas; behind a reverse proxy set `TRUST_PROXY`). Each lock writes one `scim.token_ip_locked` audit record with the address (at most 60 a minute per replica; the lockouts past that still apply).
- **What SCIM requests write.** Every change is audited with `via: scim` and the provider's client address. Attribute values and group names are never logged; logs carry ids and counts only.

### Running without OIDC

OIDC is optional. Without `OIDC_ISSUER`, `OIDC_CLIENT_ID` and `OIDC_CLIENT_SECRET`, people sign in with one-time links (`ll_...`, valid 15 minutes, used once, only the SHA-256 stored). This mode is meant for one person or a small trusted team; OIDC is recommended for a team. Know what it means:

- On the first start without OIDC the server creates the administrator `local-admin` and writes a sign-in link into the container log. After every start the log contains an administrator credential for up to 15 minutes, until `local-admin` has signed in for the first time. Anyone who can read the logs in that window, including a log collector, can become admin. Sign in promptly; each new start invalidates the previous link. Someone who works only through the CLI and `/mcp` and never signs in to the UI gets a new link logged on every start; signing in once stops it.
- A sign-in link is as powerful as its owner's session. Whoever holds an unused link becomes that person. Hand links over only through a private channel and do not paste them into chats or tickets. A new link for the same person invalidates the earlier one.
- A link signs in whoever opens it and confirms. The UI always asks for confirmation and names the current account when one is signed in, but a person who confirms a link they did not ask for ends up in someone else's account and may store their own service credentials there. Open only links you requested or received from your operator.
- Links are issued only by someone with access to the container (`mcp-registry login-link <sub>`); there is no self-service. The command also works when OIDC is configured, as break-glass access.
- After 10 failed link sign-ins per minute from one client IP, further failed attempts answer 429 (the count is kept in the database, so it is the same on every replica and a lock survives a restart; the same holds for failed `sk_` and `oat_` tokens at `/mcp`, 30 per minute, and failed requests to `/oauth/token`, 30 per minute); a valid link is still accepted. The protection against guessing is the code's 256 bits and 15-minute life, not the limiter. Behind a reverse proxy set `TRUST_PROXY` (and `TRUST_PROXY_HOPS`); without `TRUST_PROXY=true` all clients share that failure budget.
- There is no group management beyond what `create-user` assigns: admins see every active server, members see servers open to everyone or to the login group.

#### Switching to OIDC later

`local-admin` and every person created with `create-user` remain as they are. OIDC people are matched by the provider's `sub` (or the claim `OIDC_SUBJECT_CLAIM` names: use an immutable identifier the provider never reassigns, `sub` or `oid` on Microsoft Entra ID, never `email` or `preferred_username`, which can be edited or reassigned and would let one account take over another); a local person whose `sub` equals a provider `sub` becomes that provider account and keeps its `sk_` tokens and stored service connections. After enabling OIDC, disable `local-admin` and other locally created people (Users page), or create local people with the provider's real `sub` from the start.

### Quick start compose file

`quickstart.compose.yml` generates its secrets on the first start: a one-shot `init` service writes `secrets_key` (the secrets key, base64 of 32 random bytes) and `pg_password` (the database password) into the Docker volume `secrets`, only if they do not exist yet, and never rewrites them. The files are world-readable inside the containers that mount the volume (mode 0444, mounted read-only into `db` and `app`), so anyone who can run a container with that volume, or who is root on the Docker host, can read them. Data lives in the volume `pgdata`. Know what that means:

- `docker compose down -v` removes both volumes, so it destroys the data and the key. Plain `docker compose down` keeps them.
- Back up the `secrets` volume together with `pgdata` (or the database dump and the key file); keep the backup of the key apart from the database backup's storage location.
- A database kept with a lost or replaced key makes the server refuse to start (the key check above; see the recovery steps in the README). With the quick start, losing the `secrets` volume while keeping `pgdata` also generates a new database password, so the app cannot connect to Postgres either.
- Postgres is not published to the host; only the app is, and by default on `127.0.0.1` only (`BIND_ADDRESS=0.0.0.0` exposes it; do that only with a real `PUBLIC_URL` behind HTTPS).
- The session cookie keeps the `Secure` flag by default. Chrome and Firefox accept it on `http://localhost`; Safari does not, and plain http on a LAN address needs `COOKIE_SECURE=false`. Run anything beyond localhost behind HTTPS.
- With `COOKIE_SECURE=true` (the default) the cookies carry the browser-enforced prefixes: the session is `__Host-mcp_session` (only from a secure origin, `Path=/`, no `Domain`, so another host of the same site cannot set or overwrite it) and the sign-in binding `__Secure-mcp_login`. With `COOKIE_SECURE=false` they are `mcp_session` and `mcp_login`, without that protection. The server reads the session only under the name of the current setting, so switching the setting signs everyone out once; the sessions stored under the other name are not ended on the server (see the CHANGELOG of 2.2.1).

### Out of scope

- Multi-tenant isolation: all people share one installation and one admin group.
- Hostile admins: an admin can point a server at any URL (`UPSTREAM_DENY_PRIVATE=true` refuses upstream, token and revoke addresses in private and reserved ranges), read the call log and the audit log, and an operator with host access can read the database and the key.
- Exposure to the public internet without TLS, or without a reverse proxy in front.
- The security of upstream MCP servers and OAuth providers themselves.
