# identity

People, service accounts, sessions, tokens, groups and the gateway's own OAuth server. Schema `identity.*`.

## Vocabulary

- **User**: a person from the OIDC provider or `create-user`, identified by `oidc_sub`; no passwords. Role `admin` or `member`.
- **Service account**: a row of the same table with `kind = service`, for bots. It never signs in and acts only through `sk_` tokens. Its sub is derived from the name on purpose (`svc-ci-bot`).
- **Login link** (`ll_`): a one-time sign-in code, 15 minutes, for installs without OIDC and as break-glass access with it.
- **API token** (`sk_`), **OAuth access / refresh token** (`oat_` / `ort_`), **authorization code** (`oac_`). Only SHA-256 is stored.
- **Local group**: a group the gateway keeps itself, always named `local:...`. The prefix is reserved: such names coming from a provider's claim are dropped.
- **Principal**: who acts, with effective groups and `Via` (`session`, `token`, `oauth`).

## Sign-in

- OIDC is optional, configured all or nothing. Discovery is lazy: the server starts and `/mcp` works while the provider is down.
- Role and groups are refreshed at every OIDC sign-in. A link sign-in uses what is stored.
- A person refused by the group policy is **suspended**: tokens and sessions stop working but nothing is revoked, and the next successful sign-in lifts it. A suspended admin is not an active admin, so sync borrows nothing from them.
- Disabling a person is one transaction: sessions, links, tokens and OAuth grants end and `identity.user_disabled` is emitted (connections deletes their credentials). Enabling restores nothing.
- The link code rides in the URL fragment and the SPA never sends it without a click: this closes login CSRF. Unknown, expired and used codes are indistinguishable.
- `identity.oidc_pending` and `oauth_requests` can be filled anonymously. Expired rows go on every insert, but an unexpired one is never evicted: a cap would let a stranger cancel other people's sign-ins.
- The session cookie is `SameSite=Strict` and gets the `__Host-` prefix with `COOKIE_SECURE`; changing that setting signs everyone out.
- A browser coming from another site brings no session: a new callback route has to deal with that (see `connections/CLAUDE.md`).
- First start without OIDC creates `local-admin` and logs a link at every start until it has signed in once.

## Tokens

- A token works on `/mcp` and, for `sk_`, on the artifact REST prefixes; never on the rest of `/api`. Actions guarded by `SessionOnly` refuse even an administrator's token.
- Rotation shortens the old tokens' expiry to the grace window and never extends one.
- Whoever warns about an expiry counts the tokens of one owner and name as one agent: a rotation leaves the old one behind, live or expired, and it needs nobody (`domain.ExpiringTokens` for service accounts, `newestByName` in the web UI for one's own). The two must agree on the choice among live tokens and on the merged last use; the web UI drops expired tokens on purpose, the server reports them.
- `OIDC_MAX_LOGIN_AGE_DAYS` refuses tokens of people who have not signed in lately; service accounts are exempt from it and from suspension.
- Failed checks are limited per client address in Postgres, shared by the replicas. The registration, failed-callback and concurrency limiters are per process on purpose. A valid credential from a locked address: a link code still signs in.

## Groups and access

- `EffectiveGroups` = stored provider groups + local groups. **Exception (owner decision):** a person the directory owns (linked and directory mode on) gets no local group and no grant by name. The identity provider is the one source of their access; the memberships are kept for when they are unlinked.

## Directory calls (SCIM's seam)

- The core holds the rules, the enterprise module only speaks SCIM. Everything the provider "owns" applies only while directory mode is on (`domain.IDPOwns`); it is switched on at wiring and never off. The enterprise CLI has it on too, but judges the licence afresh at every run, so after a lapse it may be off there while a running server still has it on; the core edition runs with it off.
- People are linked by exact subject, never by email. `local-admin` cannot be provisioned.
- After adoption the claim keeps deciding groups and role until the directory's first group push (`DirectoryOwnsGroups`), or adopting an admin would demote them.
- An admin's **block** is separate from the directory's `active`: the directory never lifts a block, and unblocking does not re-enable a person it deactivated.
- **Last-admin guard:** a directory change that would leave no active admin is refused whole. It locks the active admins in id order, so concurrent batches are judged one after the other.
- A stored role is never trusted at sign-in: it is computed from the stored groups inside the statement, so a directory change committed meanwhile wins.

## MCP OAuth

- The gateway is the authorization server and resource of its own `/mcp`: public clients, PKCE S256, one scope `mcp`. `MCP_OAUTH=off` registers no route at all.
- An unknown client or redirect goes to the consent error page, never to the unverified address. The consent request's id never appears in an API path (the access log records paths).
- Using a refresh token twice revokes the whole chain; so does its maximum age. The holder is judged like the owner of an `sk_` token at every use.
- **Client ID Metadata Documents:** only `GET /oauth/authorize` fetches one, always through `netguard` whatever `UPSTREAM_DENY_PRIVATE` says, with no redirects and small limits. The host must be ASCII: a lookalike name would show on the consent page. Accepted: a chain survives the removal of its document until it ages out or is revoked.
- Metadata paths under `/.well-known` are stable surface; the endpoints under `/oauth/` are not.
