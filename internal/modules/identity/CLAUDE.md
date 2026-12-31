# identity

People, service accounts, sessions, tokens, groups and the gateway's own OAuth server. Schema `identity.*`.

## Vocabulary

- **User**: a person from the OIDC provider or `create-user`, identified by `oidc_sub`; no passwords. Role `admin` or `member`.
- **Service account**: a row of the same table with `kind = service`, for bots. It never signs in and acts only through `sk_` tokens and, if named after an agent, call tokens. Its sub is derived from the name on purpose (`svc-ci-bot`).
- **Login link** (`ll_`): a one-time sign-in code, 15 minutes, for installs without OIDC and as break-glass access with it.
- **API token** (`sk_`), **OAuth access / refresh token** (`oat_` / `ort_`), **authorization code** (`oac_`). Only SHA-256 is stored.
- **Call token**: a short-lived EdDSA `at+jwt` of the configured agents registry; accepted at `/mcp` only. Each agent has the service account `svc-agent-<client_id>`, **managed** by the registry from its first token.
- **Local group**: a group the gateway keeps itself, always named `local:...`. **Ecosystem group**: a group of the agents registry, `ar:...`. Both prefixes are reserved: such names from a provider or the directory give no access.
- **Principal**: who acts, with effective groups and `Via` (`session`, `token`, `oauth`, `call_token`).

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
- `OIDC_MAX_LOGIN_AGE_DAYS` refuses tokens of people who have not signed in lately; service accounts are exempt from it and from suspension.
- Failed checks are limited per client address in Postgres, shared by the replicas. The registration, failed-callback and concurrency limiters are per process on purpose. A valid credential from a locked address: a link code still signs in.

## Call tokens

Owner decisions (2026-12-24, spec 17.1.7 and 17.1.10):

- The first **valid** token creates the account; a hand-made `svc-agent-<id>` is adopted, not duplicated. A local disable beats anything the registry says.
- `ar:*` groups come only from the token and only for managed accounts. The stored copy is for display and group pickers; a request takes its groups from the token.

How it works:

- **What is trusted** is read per request as `app.EcosystemSnapshot` (cached per replica): the link row, or the `CALL_TOKEN_*` variables with the state and threshold of their row. A failed read keeps the last snapshot; with none, 503, or the `sk_` path when nothing says call tokens are configured.
- Before any account, link and feed judge **every agent the token names** (`client_id` and each `act.sub`): suspended, retired or not linked is the generic refusal, older than a threshold is answered as expired. `delegation.revoked` is not read yet: such a token works until `exp` (accepted for the pilot).
- **Autonomous** (no `sub_profile` = contract v1, or `ai_agent`) acts as the agent's account. **On behalf** (`sub_profile=user`, `CALL_TOKEN_ON_BEHALF`) acts as the person whose subject is `idp.sub`, with `idp.iss` equal to `OIDC_ISSUER` byte for byte. The agent's account is still created and checked (its local disable wins in both modes), nobody is provisioned from a token, the token's `groups` are ignored for the person and the person's admin right is never delegated (owner decision). Refused as an OAuth holder is; only those texts and "never signed in" reach the agent.
- **The feed** is read by the leader (`app.PollEcosystemFeed`). A refused resource is lifted only after a poll that reached the end of the backlog. Its log records never carry an event's values.
- **What the IP limiter counts**: failures before or at the claim rules (a value that does not verify, an `iss` or `aud` mismatch from a misconfiguration included, claims outside the rules, and any value while call tokens are off). Outage, expiry, feed, link, account and person refusals, and contract values not served (another `sub_profile`, autonomous chains), are not counted. Counting them would lock out a legitimate agent's address. The account refusal is generic, so it does not tell which accounts exist.
- `TokenID` is the thumbprint of the agent's key (`cnf.jkt`), so a `requestState` bound to it survives a renewal. Without `cnf` it is the `jti`, and a retry with a new token is refused (accepted: the agent calls again).
- The audit `via` is `token` on purpose: a new value would need a migration.
- The key set is our own, not go-oidc's `RemoteKeySet`, which fetches on every bad signature. Every fetch waits its turn. An unknown `kid` while the throttle is closed is **unavailable (503), not invalid**: nothing was learnt about the token, and a key rotation must not get agents counted.
- A cached set has a maximum age and, while fetches fail, a hard staleness limit, so neither a removal nor an outage keeps a revoked key alive. An empty `keys` array revokes every key; a non-JWKS document replaces nothing.
- Controller ruling (not an owner decision): a SCIM write is refused only when it introduces an `ar:` name, and the directory path drops such names instead of failing: a legacy one must never block a revocation.
- **Revocation in the registry is seen through the feed**: usually within about 7 seconds; a change of leader can stretch one refusal to nearly 30 seconds. Accepted: with the variables and no resource key there is no feed, and an issued token works until it expires. Disabling the account is the immediate stop.
- Accepted: **an unknown `kid` makes the gateway fetch the JWKS**, anonymously; bounded by the adapter's one-fetch-per-10 s throttle (failures still counted by the IP limiter).

Link and feed decisions (2026-12-25; flows in OPERATIONS.md):

- A link or the variables, never both (beside a standing link the variables stop the start). The gateway makes the resource key and stores it sealed only.
- **The kill switch is `not_before`, not a copy of the registry's rules**: the gateway asks for a new token and the STS judges it; a threshold refusal is worded as expiry so clients renew.
- Agent state is a table by agent UUID, not columns of the account: an event about an unseen agent counts. Unlinking disables no account, so relinking needs no manual re-enable.
- **Fail closed where revocations could be missed**: refused resource, unreadable key, a row the variables did not store. An unreachable feed keeps the last state.
- A refused or missing cursor is a **resync** (head, link threshold floor(now)+2): missed polls cannot be told from a new link. Link, unlink and reset raise the threshold too, as does an event without a usable `not_before`.
- Link attempts and feed writes compare-and-set the **generation** (a sequence, never reused). `retired` is terminal. Thresholds are capped a few minutes ahead; the sweep forgets `active` agents 121 min past theirs.

## Bridge

The gateway as an agent of the registry, calling agents for people (flows in OPERATIONS.md).

- `/api/auth/callback` with a `dlg.` state is the delegation branch: it needs **no session** (the cross-site return sends none), judges by the pending row, the binding cookie and "ID token `sub` is the starter's", and never signs anybody in.
- The ID token is exchanged once and never stored. `delegation_id` and `consent_request_id` are not secrets and are stored in clear; one of each per person.
- The bridge's key is sealed like the resource key and re-sealed by `rotate-secrets-key`. A registration answer is written only for the thumbprint that was sent.
- Only `auth_time` proves a fresh sign-in; `iat` stands in only with `BRIDGE_PRESENCE_FROM_IAT`.
- The card is public: its `reason` is a fixed text and names no server.
- Disabled people's rows are neither written nor read.

## Groups and access

- `EffectiveGroups` = stored provider groups + local groups (+ the token's `ar:` groups under a call token). **Exception (owner decision):** a person the directory owns (linked and directory mode on) gets no local group and no grant by name. The identity provider is the one source of their access; the memberships are kept for when they are unlinked.

## Directory calls (SCIM's seam)

- The core holds the rules, the enterprise module only speaks SCIM. Everything the provider "owns" applies only while directory mode is on (`domain.IDPOwns`); it is switched on at wiring and never off, and the CLI and the core edition run with it off.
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
