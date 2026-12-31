# Operations

Running the gateway day to day. Setup is in the [README](README.md#production-setup) and [CONFIGURATION.md](CONFIGURATION.md); upgrades in [UPGRADING.md](UPGRADING.md).

## People and access

### First admin

**With OIDC** (`OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET` set): put yourself in the admin group of your provider (`OIDC_ADMIN_GROUP`, default `mcp-admins`) and sign in at `PUBLIC_URL`. Role and groups are taken from the provider on every login.

**Without OIDC** (none of the three set): on the first start the server creates the admin `local-admin` and logs a one-time sign-in link. Open it within 15 minutes:

```sh
docker compose logs app | grep "one-time link"   # the link is in the "url" field
```

The link looks like `https://mcp.example.com/login#link=ll_...`; it works once. The page asks for one confirmation click before it signs you in. The link is logged at `warn` level, so with `LOG_LEVEL` set to `error` or stricter use `login-link local-admin` instead. Until `local-admin` has signed in, every start logs a new link (each invalidates the previous one). To sign in again, or to let another person in, print a link with the CLI; `<sub>` is the person's subject ID (for `create-user`, any name you choose):

```sh
docker compose exec app mcp-registry create-user --sub jane --name "Jane"   # new person; add --admin for an admin
docker compose exec app mcp-registry login-link jane
```

`login-link` also works with OIDC configured (emergency access). To close that door once OIDC works, set `LOGIN_LINKS=off`: links are then neither issued nor accepted, and `login-link` exits 1. Links are valid for 15 minutes and a person has at most one live link. Anyone who can read the container log right after the first start can use the link, so see [SECURITY.md](SECURITY.md#running-without-oidc). Without OIDC there is no group management: admins see every active server, members see servers open to everyone or to the login group. To move to OIDC later, see [SECURITY.md](SECURITY.md#switching-to-oidc-later).

**Moving from sign-in links to OIDC.** Set the three `OIDC_*` variables and restart, then sign in through OIDC as a member of the admin group. The server does not disable `local-admin` itself: while it stays enabled, every start logs a `warn` record (`local-admin is enabled while OIDC is configured: ...`). Once an OIDC admin can sign in, open **Admin > Users** (`/admin/users`) and disable `local-admin`.

With OIDC you can also create a person with the CLI, for example when the provider is down. `<sub>` is the person's subject ID at the provider:

```sh
docker compose exec app mcp-registry create-user --sub <sub> --name "Jane" --admin
```

### Tokens for agents

In the UI, open **Tokens**, create a token and copy the command it shows. Or from the CLI:

```sh
docker compose exec app mcp-registry create-token <sub> --name laptop [--days 30]
```

A token expires: after `API_TOKEN_MAX_DAYS` days (default 90), or sooner when you ask for fewer days (`--days`, or `days` in `POST /api/tokens`). `/mcp` then answers 401 with `WWW-Authenticate: Bearer error="invalid_token", error_description="token expired"`; create a new token.

From 3.0.0 a token also opens the artifact REST API that the client CLI `skills-registry` uses (`/api/artifacts`, `/api/folders`, `/api/reviews`, `/api/skill-set`, `/api/baselines`): with it, an agent or a script can read, publish, restore, archive and move the skills and subagents its owner may, and change its owner's skill set (see "Tokens work on the artifact API" under [Skills and subagents](#skills-and-subagents)). Give an agent the token of a person or service account whose rights fit what the agent should do, and revoke tokens that are no longer used.

Then:

```sh
claude mcp add --transport http mcp-registry https://mcp.example.com/mcp \
  --header "Authorization: Bearer sk_..."
```

### Service accounts

A CI job or a bot should not use a person's token. Create a service account for it and give it its own token:

```sh
docker compose exec app mcp-registry create-service-account --name "CI Bot" --group ops
# prints its sub: svc-ci-bot
docker compose exec app mcp-registry create-token svc-ci-bot --name ci
```

The sub is `svc-` plus the name in lower case with every other character turned into `-` (at most 50 characters after `svc-`), so a script can predict it; renaming the bot later keeps the old sub. A second account of the same name is refused (`service_account_exists`). A service account is a member with exactly the groups you give (`--group` may repeat; no login group is added), so it sees the servers open to all and those open to its groups. It never signs in: `login-link` refuses it, an OIDC sign-in with its sub is refused, and `create-user` does not take its sub over. Because it never signs in, `OIDC_MAX_LOGIN_AGE_DAYS` and the suspension after a refused sign-in do not apply to its tokens; they still expire (`API_TOKEN_MAX_DAYS`), and disabling it on the Users page revokes them. Group names starting with `local:` or `ar:` are reserved: `create-service-account` drops them and the web API refuses them.

An administrator can do the same in the web UI: the Users page lists service accounts below the people and has a "New service account" button (a name of 1 to 100 characters, groups separated by commas). The account's page edits its groups, creates a token (shown once, like on the Tokens page), lists and revokes its tokens, and disables it. An account created there records the administrator as its owner, for information only: disabling that administrator leaves the account working.

### Agents from an agents registry

An agent registered in an agents registry can call `/mcp` with a short-lived call token of that registry instead of an `sk_` token. The gateway is a **resource** of the registry, each server opened to agents is a **section** of it, and the registry's administrators decide which agents get which sections. The variables, the rules a token has to meet and how the gateway keeps the registry's keys are in [CONFIGURATION.md](CONFIGURATION.md#agents-from-an-agents-registry-call-tokens). The registry's token service must be on (`TOKEN_SIGNING_KEY_FILE`).

There are two ways to connect the two: **link** them with one string (needs a registry that offers linking), or set the `CALL_TOKEN_*` variables **by hand**. Use one, not both.

#### Linking with one string

1. **Get a link string.** An administrator of the agents registry sends `POST /api/v1/admin/resource-links` with `{"name": "mcp"}` (the resource's name). The `link` in the answer is the registry's discovery address with a one-time code after `#`. It is shown once and expires; treat it as a secret.
2. **Give it to the gateway**, with no `CALL_TOKEN_*` variable set. An administrator pastes it on the **Agents registry** page of the web UI (`/admin/ecosystem`), or an operator pipes it to the CLI, one line of at most 512 bytes on stdin, never as an argument:

   ```sh
   printf '%s\n' "$LINK" | docker compose exec -T app mcp-registry ecosystem link
   ```

   The gateway reads the registry's discovery document, makes its own Ed25519 resource key, trades the code and its public key for a resource, and keeps the key in the database sealed with `SECRETS_KEY`. There is nothing else to copy, no variable to set and no restart: every replica follows within a few seconds. It reaches the registry at the address the link string starts with, which must be `https` (`http` only on a loopback host); the tokens' issuer is the one the discovery document names.

`ecosystem link`, `ecosystem unlink` and `ecosystem status` print the status as one JSON line:

```json
{
  "source": "link",
  "state": "linked",
  "issuer": "https://registry.example.com",
  "resourceId": "<uuid>",
  "resourceName": "mcp",
  "feed": { "enabled": true, "lastSuccessAt": null }
}
```

`source` is `link`, `env` (the variables) or `null`; `state` is `linking`, `linked`, `refused`, `unlinked` or `null`. Exit codes: 0 done, 1 failed (`the link code was refused`, `the agents registry cannot be reached`, `already linked`, `configured by environment`), 2 bad invocation, which includes stdin that is not a link string. The server log has a `warn` record `agents registry link failed` with a `reason` label for most failures. For scripts with an administrator's session there are `GET /api/ecosystem`, `POST /api/ecosystem/link` with `{"link": "<string>"}` and `POST /api/ecosystem/unlink`.

A link string that was refused (used, expired or replaced by a newer one) needs a new one from the registry. An attempt that was interrupted leaves the state `linking`; `ecosystem unlink` clears it, and after 5 minutes a new `link` takes its place.

#### Setting it up by hand

The alternative, for a registry that does not offer linking or a deployment configured only by variables.

1. **Make the resource's key** and print its public key, a JWK. The gateway does not need the file yet; step 3 gives it. The command needs no database and no other setting:

   ```sh
   openssl genpkey -algorithm ed25519 -out call-token-resource.pem
   docker compose exec -T app mcp-registry resource-public-key --key-file /dev/stdin < call-token-resource.pem
   ```

2. **Create the resource in the agents registry.** An administrator of the registry sends `POST /api/v1/admin/resources` with `{"name": "mcp", "public_jwk": <the JWK>}`. The answer's `audience` is `urn:uuid:<resource id>`.
3. **Configure the gateway and restart it:**
   - `CALL_TOKEN_ISSUER`: the registry's `PUBLIC_BASE_URL` without a trailing slash (its `iss` claim);
   - `CALL_TOKEN_AUDIENCE=urn:uuid:<resource id>`;
   - `CALL_TOKEN_RESOURCE_NAME`: the resource's name in the registry, if it is not `mcp`;
   - `CALL_TOKEN_RESOURCE_KEY_FILE`: the key file of step 1, which must be readable by the image's uid 1000 and by no one who does not need it (with `quickstart.compose.yml`, the commented lines of the `app` service mount it);
   - `CALL_TOKEN_REGISTRY_URL` and `CALL_TOKEN_JWKS_URL`, only if the gateway reaches the registry's API or keys at another address than the issuer.

   At `LOG_LEVEL` `info` or `debug` the start log then has `call tokens: accepting tokens of <issuer> for audience <audience>` and `call tokens: publishing sections to <issuer> as resource <resource id>`.

#### Opening servers to agents

Once the gateway is linked or configured, open servers to agents and let the agents ask for tokens:

1. **Open servers to agents.** On a server's page tick **Open to the agents ecosystem** (`openToEcosystem`; off by default, audited as `server.ecosystem`). The server becomes a section named by its slug. A server with personal credentials (a token or OAuth per person) cannot be opened. In the agents registry an administrator then approves each new section and gives the resource's sections to access groups; an agent declares the sections it needs in its Agent Card.
2. **The agent asks the registry for a token** and calls `/mcp` with `Authorization: Bearer <token>` ([MCP.md](MCP.md#agents-from-an-agents-registry)). It is a `POST` to `<registry>/oauth/token` (`<registry>` is the registry's `PUBLIC_BASE_URL`) with an `application/x-www-form-urlencoded` body:

   ```text
   grant_type=client_credentials
   client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer
   client_assertion=<jwt>
   resource=urn:uuid:<resource id>
   scope=mcp:git mcp:jira
   ```

   The assertion is a JWT signed with the agent's own key, or the ServiceAccount token of an agent from a trusted Kubernetes cluster; the registry's documentation and SDKs describe both. `scope` is optional: without it the agent gets every section it is granted. The first valid token creates the service account `svc-agent-<agent id>` here; on the Users page it is marked **Managed by the agents registry**. There is nothing to create by hand, and an account you made under that name earlier is taken over with its groups and tokens.

**What an agent may use.** This is for an agent acting on its own; see [below](#agents-acting-for-a-person) for one acting for a person. A server opens to an agent only when the token's `scope` names its slug (`mcp:<slug>`) **and** the server is open to the agents ecosystem **and** it is active. The server's access does not apply to agents, "open to all" included, and an agent is never an administrator, whatever role its account has. [Access rules of single tools](CONFIGURATION.md#adding-upstream-servers) apply on top: a rule admits the agent through a group (its account's own and local groups, or `ar:<name>` from the token) or by naming its account. Skills and subagents are not sections: the agent sees them by the rules of their folders, like any member. An `sk_` token created for a managed account works by the ordinary rules of that account (servers by their access, no `ar:` groups), not by these.

#### Agents acting for a person

With [`CALL_TOKEN_ON_BEHALF=on`](CONFIGURATION.md#calls-on-behalf-of-a-person) a person can delegate to an agent in the registry, and the agent's token then acts as that person here.

- **What it may use:** a server that is in the token's `scope`, open to the agents ecosystem and active (so never one with personal credentials), **and** that the person may use by its access. [Access rules of tools](CONFIGURATION.md#adding-upstream-servers) are judged for the person. The person counts as a member: an administrator's right to every server does not pass to an agent. The token's `ar:` groups (the agent's) are not added to the person, and the agent's account needs no access of its own. Skills and subagents are those the person may see as a member.
- **Who is charged:** the daily limit and the calls in flight are the person's.
- **The agent's account** `svc-agent-<agent id>` is created or adopted as for the agent's own calls.
- **The person must have signed in to the web UI once**, and is refused while suspended or after `OIDC_MAX_LOGIN_AGE_DAYS` without a sign-in, as for their own OAuth tokens.
- **The call log** names the person as the user of the call, the agent's account as `actorId`, and the delegation (`delegationId`) and the registry's `txn`; the Calls page marks such a call "on behalf, by" the agent.

**What stops such a call:**

- Disabling or suspending the person in the gateway: at once (looked up on every call).
- Disabling the agent's service account: at once.
- Suspending or retiring the agent in the registry, or any agent further down the token's `act` chain: over the [events feed](#the-events-feed), as for the agent's own tokens.
- Disabling the person only in the registry: the registry stops issuing, and tokens already issued work until they expire.
- **Revoking the delegation, or its end:** the gateway does not yet read `delegation.revoked` from the feed. A token already issued keeps working until it expires (60 seconds by default, the registry's `TOKEN_TTL`; at most 60 minutes); it never outlives the delegation's end.

**To switch it off**, unset `CALL_TOKEN_ON_BEHALF` and restart: tokens on behalf of a person are refused at once, and the next publication of the sections takes the registry back to contract 1, so it stops issuing them for this gateway.

**Stopping an agent.**

- Disabling its service account on the Users page stops it at once. Nothing the registry says enables it again.
- Clearing **Open to the agents ecosystem** closes the server to every agent at once.
- Suspending or retiring the agent, or withdrawing its access, in the registry reaches the gateway over the [events feed](#the-events-feed): usually within about 7 seconds, at most 30.
- Without the feed (variables set by hand and no `CALL_TOKEN_RESOURCE_KEY_FILE`) tokens already issued are not reached: the change takes effect when they expire (60 seconds by default, the registry's `TOKEN_TTL`).

#### The events feed

A linked gateway, and one configured by hand with `CALL_TOKEN_RESOURCE_KEY_FILE` set, reads the registry's events feed (`<registry>/api/v1/resource/events`). The leader replica polls it every 5 seconds, and every replica caches what it knows of the link for 2 seconds; the state of an agent is read on every call. So a suspension is refused usually within about 7 seconds; a change of leader can stretch one refusal to nearly 30 seconds.

| The registry reports                  | The gateway answers                                                                  |
| ------------------------------------- | ------------------------------------------------------------------------------------ |
| agent suspended                       | every token of the agent is refused (401 `invalid_token`) until the agent is resumed |
| agent retired or deleted              | every token of the agent is refused, for good                                        |
| the agent's access or key changed     | tokens issued before the change are answered `token expired`: a new token passes     |
| the gateway resource's access changed | the same for every agent's tokens issued before the change                           |

Local settings still act at once: disabling the service account and closing a server.

**Renewing after a link.** The first poll of every new link starts at the head of the feed and is a resync: it is counted with outcome `resynced` and audited as `ecosystem.feed_resynced`, which is normal. So tokens issued before it (give or take 2 seconds) are answered `token expired` once and the agent has to fetch a new one. The same happens on the first start with `CALL_TOKEN_RESOURCE_KEY_FILE`, after unlinking and linking again, and when the registry no longer accepts the gateway's position in the feed: what lay between is unknown, so nothing older is trusted.

**When the feed cannot be read** (the registry is down or unreachable), the gateway keeps the last state it knows: agents already suspended stay refused, but a new suspension reaches the gateway only when the feed is back; until then tokens already issued work until they expire. The log has a `warn` record `ecosystem feed unavailable` with a `reason` label, at most once a minute, and after 60 seconds without a successful poll an `error` record `ecosystem feed stale` (once per episode). Alert on it, or, on a gateway that should be reading the feed, on `time() - max(mcp_registry_ecosystem_feed_last_success_timestamp_seconds) > 60 or absent(mcp_registry_ecosystem_feed_last_success_timestamp_seconds)` ([Metrics](#metrics)): the gauge does not exist until a replica has read the feed once.

**When the registry refuses the gateway's resource** (the registry unlinked it, or no longer knows its key), the gateway cannot learn of revocations, so **every call token is refused**. The state is `refused`, the log has `error` `ecosystem link refused by the registry` and the audit log `ecosystem.link_refused`. It lifts by itself once a poll succeeds and has caught up with the whole backlog (`info` `ecosystem link restored`, audit `ecosystem.link_restored`). If the registry unlinked the resource for good, link again. A restart without the key does not lift it: with variables, put `CALL_TOKEN_RESOURCE_KEY_FILE` back on the replicas so that a poll can succeed and catch up (until then: outcome `unavailable`, reason `no_resource_key`, and `ecosystem feed stale`).

**A key that cannot be opened.** If `SECRETS_KEY` was changed without `rotate-secrets-key`, the stored resource key cannot be opened: every call token is refused, the status shows `feed.enabled` `false` and the log has an `error` record. Restore the key, or keep the old one in `SECRETS_KEY_OLD` and run [`rotate-secrets-key`](#rotating-secrets_key), which re-seals the link's key (`ecosystem link: resealed`); or unlink and link again.

#### Unlinking and linking again

**Unlink** on the Agents registry page or with `mcp-registry ecosystem unlink`. The gateway tells the registry and forgets the link: every call token is refused at once (within 2 seconds on other replicas), and the key and the agents' state from the feed are deleted. If the registry does not answer, the link is still broken here and the CLI says so on stderr; an administrator of the registry can then unlink the resource there (`POST /api/v1/admin/resources/{resourceId}/unlink`). The agents' service accounts stay, so linking again needs no account to be re-enabled.

**To link again**, unlink first if the state is `linked` or `refused`, then use a new link string. For the resource that already exists, the registry's administrator issues it with `{"resource_id": "<id>"}` instead of a name, so that its sections and grants stay. The registry can unlink from its side too; the gateway then shows `refused`.

**Variables and links.** With `CALL_TOKEN_*` set, `ecosystem link` answers `configured by environment`, and a start with the variables beside a link stops with `CALL_TOKEN_ISSUER is set but the gateway is linked to an agents registry: unset CALL_TOKEN_* or run mcp-registry ecosystem unlink` (`ecosystem unlink` works with the variables set when the link was made with a link string). A link of the variables themselves cannot be unlinked: unset them. To move from the variables to a link, unset them, restart and link.

#### Operating

**Several replicas must agree.** A replica that has the variables refuses every call token when the database holds a link made with a link string (an unlinked one included), or the variables of another issuer, audience or registry address (one `error` record; feed outcome `unavailable`, reason `configuration_mismatch`), until it is restarted: a restart either repairs it or, beside a standing link, is refused. So while you roll out a change of `CALL_TOKEN_ISSUER`, `CALL_TOKEN_AUDIENCE` or the registry address, the old replicas refuse as soon as the first new one starts. A change of issuer or audience also resets the feed position and what the feed said about agents. Every replica needs the same `CALL_TOKEN_RESOURCE_KEY_FILE`: while a replica without it leads, nobody reads the feed (once another replica has read it or been refused: outcome `unavailable`, reason `no_resource_key`, and `ecosystem feed stale`).

**Publishing the sections.** One replica publishes the whole list of open servers (disabled ones included) after a server is opened, closed or renamed, at start and every 10 minutes. The publications are not serialised, so a newly opened server may be missing from the registry until the next successful one (at most 10 minutes); the gateway enforces access at once either way. A success logs `ecosystem sections published`, a failure `ecosystem sections not published` with a `reason` label, and the next run tries again. The registry takes at most 256 sections and a body of 64 KiB: beyond either, only the first sections by name that fit are sent (`ecosystem sections over the limit`).

**A registry behind a private CA.** The gateway reaches the registry over `https` and trusts only the image's CA store, so add a private CA with `SSL_CERT_FILE` (the outbound TLS paragraph under [Probes](#probes)). `quickstart.compose.yml` does not pass that variable: add an override file that mounts the CA and sets it, for example `ca.compose.yml`, and start with `docker compose -f quickstart.compose.yml -f ca.compose.yml up -d`:

```yaml
services:
  app:
    environment:
      SSL_CERT_FILE: /etc/mcp-registry/ca.pem
    volumes:
      - ./ca.pem:/etc/mcp-registry/ca.pem:ro
```

**Limits.** A call token may be at most 16 KiB, the server's limit on request headers (all headers together have a little more room). A token with all 256 sections and 100 long group names does not fit: an agent asks for the sections it needs with `scope`. An agent without a key pair is identified by its token's `jti`, which changes with every token, so an input request is refused as soon as the agent retries with a new token, even one renewed before the old expired (60 seconds by default): the agent repeats the call.

**Tracing a call.** A call made with a call token has no `token_id` in the call log. Its row names the service account (or, for a call [on behalf of a person](#agents-acting-for-a-person), the person, with the agent's account as `actorId`) and, in the database (`gateway.calls.request_id`; the Calls API does not return it), the request. The access log record with that `reqId` has in `tokenId` the thumbprint of the agent's key, or the token's `jti` for an agent without one (from a cluster); the registry's issuance log records them. It also has the `traceId` of a [trace context](MCP.md#protocol-versions-towards-upstream-servers) the agent sent. Without database access, find the access log record by the `userId` of the row and the time of the call.

**Troubleshooting.** First check that call tokens are on: a linked gateway shows `state` `linked` in `mcp-registry ecosystem status`; with the variables, the start log has the `call tokens:` lines (at `LOG_LEVEL` `info` or `debug`). Otherwise each token is refused.

- **401 `token expired`** (in `error_description`): the agent needs a new token: it expired, or [the events feed](#the-events-feed) has a later change. A fresh token answered so again means the clocks differ.
- **401 `invalid_token`** without that text: the service account is disabled, the agent is suspended or retired or the link is not in order (see `ecosystem status`), the audience or the issuer does not match, a claim is outside the rules (for example a lifetime over 60 minutes, or a `sub` that is not a canonical lower-case UUID), or a clock is off. With `LOG_LEVEL=debug` the record `call token refused` names the `reason` for a token that did not verify; it is not written for a refusal over the account or the claims.
- **401 `the person this token acts for has not signed in to this gateway yet`**: they sign in to the web UI once. `access suspended` and `sign in to the web UI to keep your tokens working` are answered to a suspended person and to one whose sign-in is too old.
- **401 `invalid_token` for a token on behalf of a person:** `CALL_TOKEN_ON_BEHALF` is not `on`, OIDC is not configured, the person or the agent's account is disabled, or `idp.iss` differs from `OIDC_ISSUER` (with `LOG_LEVEL=debug`: `call token on behalf of a person refused`, reason `person_issuer_mismatch`).
- **The agent signs in but sees no server:** the token's `scope` and the open servers do not meet. Check the server's flag, the section's approval and the access group in the registry, and that the log has no `ecosystem resource name differs`.
- **429 `rate_limited`**: repeated refusals from one address end here. A token that does not verify (a wrong issuer or audience included) or breaks the claim rules counts against the limit of 30 failed attempts a minute; fix the cause and wait for `Retry-After`.
- **503 `call_token_issuer_unavailable`**: the gateway has no usable key for the token, usually because it cannot fetch the registry's JWKS; the `warn` record `call token keys unavailable` says why. A token naming a key id the gateway does not hold, sent within 10 s of the last fetch, also gets 503, without a `warn` record. Right after the registry changes its key, a retry 10 seconds later is enough.

### Agents as tools (the bridge)

People call A2A agents of the agents registry as tools of the gateway. For this the gateway is itself an agent of the registry, the **bridge**: it has its own Ed25519 key (kept sealed with `SECRETS_KEY`) and a public card that lists which agents and skills it calls on behalf of people. What must be configured on both sides is in [CONFIGURATION.md](CONFIGURATION.md#calls-to-agents-servers-of-kind-a2a); what people see is in [MCP.md](MCP.md#agents-as-tools).

Below, `<registry>` is the registry's `PUBLIC_BASE_URL`. The `/api/v1/admin/...` routes are the registry's.

#### Registering the bridge

1. **Create the agent in the registry** (role `maintainer` or higher): `POST <registry>/api/v1/admin/agents` with `{"label": "mcp-registry-bridge", "allowed_hosts": ["<host[:port] of PUBLIC_URL>"]}`. Its owner is the creator, or `owner_user_id` when an administrator names another maintainer or admin. See [the bridge's owner](#the-bridges-owner).
2. **Register the gateway**: an administrator enters the agent's id in the **Bridge** section of the Agents registry page (`/admin/ecosystem`), or sends `POST /api/ecosystem/bridge` with `{"agentId": "<id>"}` in a signed-in session. The page then shows the key's thumbprint.
3. **Approve the agent in the registry** (admin): compare the thumbprint and send `POST <registry>/api/v1/admin/agents/<id>/approve` with `{"card_hash": "<the agent's card.hash>", "credential_thumbprint": "<thumbprint>"}`. The gateway repeats the registration every minute while something is pending, and shows the bridge `active` within a minute.

`GET /api/ecosystem/bridge` is the state, `GET /api/ecosystem/agents` the registry's agents as the bridge sees them, and `DELETE /api/ecosystem/bridge` removes the bridge: its key, and what the gateway kept of people's delegations and pending consents. The delegations themselves stay in the registry until they are revoked there or expire. To register again after a removal, create a new agent, or reset the old one's credentials in the registry (the gateway makes a new key, which the registry may hold until an administrator confirms it). After `ecosystem unlink` the bridge does not work; after linking again remove it and register it again.

#### Adding an agent

The agent must be `active` in the registry, offer a JSON-RPC interface of A2A 1.0 or 0.3 and declare that it accepts delegated calls (`"accepts_delegated": true` beside `"requires"` in its card's manifest, approved there).

1. **Add a server** of kind **Agent (A2A)** and pick the agent; choose the groups and people. There is no URL or authorisation to enter: the address comes from the agent's card and the tools are its skills.
2. **Approve the bridge's new need** in the registry (admin): the gateway has added the agent and its skills to its card, which now waits for review. `POST <registry>/api/v1/admin/agents/<bridge id>/pending-card/approve` with `{"card_hash": "<the agent's pending_card.hash>"}`. Until then the old needs apply, and the server's page says it is waiting.
3. **Give the bridge access to each skill** through an access group of the registry where the agent supplies it and the bridge consumes; the registry's delegations do not replace this. Both agents must be approved first:

   ```text
   POST <registry>/api/v1/admin/access-groups                        {"name": "mcp-registry agents"}
   PUT  <registry>/api/v1/admin/access-groups/<group>/members/<agent id>    {"role": "supplies", "skills": ["<skill>"]}
   PUT  <registry>/api/v1/admin/access-groups/<group>/members/<bridge id>   {"role": "consumes"}
   ```

**Every added need makes every person consent again.** When the registry approves a card of the bridge that needs a new agent or skill, it revokes every delegation to the bridge that does not cover it (`needs_changed`), and each person's next call answers `needs_delegation` with the link. Add agents together and announce it. Removing a server or a skill revokes nothing.

A need covers the visible tools of the server; a server with none is left out. The registry's card holds at most 64 agent servers and 256 skills together: beyond that the gateway publishes no new needs.

#### The agent's address

The address in a card receives people's tokens, so a change of it is not taken blindly. It must be `https` unless its host is in `A2A_ALLOWED_HOSTS`. It takes effect when its host is listed there or is the host already in use, or, for the first address, has the origin the registry read the card from. Otherwise it is **held**: the server is unusable (calls answer "not found"), its tools stay, the synchronisation says `the agent's address waits for an administrator's approval`, and the server's page shows the new address with **Approve address**. The route is `POST /api/servers/{slug}/agent-address/approve` with `{"url": "<the address shown>"}` (administrator, signed-in session); it is audited as `server.agent_address_approve` and followed by a synchronisation. Redirects are never followed.

#### The bridge's owner

The registry's owner guard applies to the bridge: **if its owner is disabled or loses the role `maintainer` or `admin`, the bridge is held and every person's calls stop** until the registry's administrator lifts it (the registry's documentation, "Owner guard"). Name a live administrator or maintainer. A company may instead use a service person account of its identity provider that signs in to the registry once, holds `maintainer` and is never offboarded. The risk of that choice: it is a standing account nobody personally answers for, so protect its credentials, and if anyone disables it or takes it out of the group, every agent call stops at once.

#### The registry's rate limit

The registry limits token requests per agent (`TOKEN_RATE_PER_MINUTE`, 60 by default; [CONFIGURATION.md](CONFIGURATION.md#calls-to-agents-servers-of-kind-a2a)), and every person behind the gateway counts against the bridge's one budget:

- a call costs one token request, plus one per renewal in a long task (the token lives 1 minute by default) and one retry after the agent's 401;
- a refused call of a person who has allowed the gateway costs one too (`needs_delegation` over a revoked or narrower delegation, a refusal by the registry, an agent that answers with an error). A call over the daily limit asks the registry nothing, and so does one of a person with no delegation and no consent waited for. A client that repeats a refused call spends everyone's budget;
- **a consent being waited for is polled every 5 seconds** (about 12 requests a minute for each person, for up to 10 minutes).

Over the limit calls answer "temporarily unavailable". Raise it for the number of people you expect, above all when many are about to consent again. The setting applies to every agent of the registry.

#### What stops the calls

- Disabling or suspending the person in the gateway, or removing their access to the server: at once. Disabling also forgets their delegation id and pending consent here.
- The person or a registry administrator revoking the delegation: no new token; one already issued lives until it expires (the registry's `TOKEN_TTL`, 1 minute by default).
- Disabling the server in the gateway, or removing the bridge: at once.
- Suspending or retiring the bridge or the agent in the registry, or taking the access group away: no new token; issued ones run out within `TOKEN_TTL`.

#### Following a call

The call log keeps, for a call to an agent, the person, the MCP client (for a client signed in through OAuth), `txn` (the gateway's own trace id of the call), `parentTraceId` (the client's trace), `delegationId` and `jti` (the first token). `GET <registry>/api/v1/admin/issuances?trace_id=<txn>` shows what the registry issued or refused for it, with the same `jti`, and the agent gets `txn` in its token and in `traceparent`. The MCP client is only in the gateway's log: the token does not name it. Call arguments and results are not stored. The audit log records `ecosystem.bridge_created`, `ecosystem.bridge_removed`, `ecosystem.bridge_delegated`, `ecosystem.bridge_delegation_forgotten`, `server.agent_address` and `server.agent_address_approve`.

#### Troubleshooting

- **"needs_delegation" again and again after consenting:** the consent lacks the skill (open the link again), or the registry's consent expired (10 minutes) before it was given.
- **`/delegate` says "the identity provider did not ask you to sign in again":** it sent an old `auth_time` or none. The log has `auth_time_missing` for a provider that sends none (then `BRIDGE_PRESENCE_FROM_IAT=on`); a provider that ignores `prompt=login` and `max_age=0` cannot be used.
- **`/delegate` says "you signed in as another person":** sign in at the provider as the person signed in to the gateway.
- **"is waiting for the agents registry to approve mcp-registry's agent card":** approve the pending card (step 2 above), or check the bridge is `active`.
- **"is unavailable":** the log has `agents registry refused a token` with a `reason`. `no_common_group`, `skill_not_supplied`: the access group. `target_not_active`, `audience_not_delegation_capable`, `skill_unknown`: the agent. `client_not_active`: the bridge is suspended or held. `subject_token_invalid`: `DELEGATION_SUBJECT_AUDIENCES` or the groups claim. With no such record: the agent cannot be reached, or its address is private and not in `A2A_ALLOWED_HOSTS`.
- **"is temporarily unavailable":** the registry is down or `rate_limited`.
- **A server's synchronisation fails:** `the bridge is not ready`, `the agent card cannot be read` (the agent is not listed: its card waits for review, was rejected, or it is not up; or the registry cannot be reached), `the agent does not accept calls on behalf of a person`. The tools stay as they were.

### Local groups

Without an identity provider, or for a team the provider has no group for, keep the group in the gateway. A local group is named `local:` followed by lower-case words joined by dashes (`local:ops`, `local:release-team`; at most 100 characters). Its members (people and service accounts) get its name among their groups, so a server whose access lists `local:ops` opens to them like to a provider group. Add a person from the CLI, creating the group when it does not exist:

```sh
docker compose exec app mcp-registry create-user --sub jane --name "Jane" --group local:ops
```

`--group` may repeat; it only adds (the person stays in their other local groups), and a repeat changes nothing. Admins manage the groups through the web API: `GET /api/groups` (each group with its members), `POST /api/groups` `{"name": "local:ops"}`, `PUT /api/groups/<id>/members` `{"userIds": [...]}` (the members, replaced whole), `DELETE /api/groups/<id>` and `GET /api/groups/known` (the local groups and the groups people and service accounts have, for picking a server's access). Each change is audited (`group.create`, `group.delete`, `group.members` with the ids added and removed). A local group is the gateway's alone: a `local:` name in the identity provider's group claim is dropped at sign-in, and one among a service account's groups is dropped by `create-service-account` and refused by the web API, so nobody becomes a member outside the gateway. The prefix `ar:` is reserved the same way for the groups of an [agents registry](#agents-from-an-agents-registry), which only a call token gives: such a name from a claim, from SCIM or among a service account's groups grants nothing, and SCIM and the web API refuse a new one. An OIDC sign-in leaves local memberships alone, and disabling a person keeps them (enabling restores the access as it was). With the enterprise edition's [SCIM provisioning](ee/README.md#scim-provisioning-enterprise-edition) serving, a person the identity provider manages gets server access from the provider's groups alone: a local membership stays but grants nothing while the provider manages them (it counts again once they are unlinked or SCIM is off), so the provider is the one source of their access. Service accounts and people the provider does not manage keep their local groups.

### Rotating an agent's token

`rotate-token` replaces the live tokens of one name by a new token with the same name and prints only the new token, so a cron job or a CI step can renew an agent's token without anyone copying it by hand:

```sh
docker compose exec -T app mcp-registry rotate-token svc-ci-bot --name ci --grace-hours 2 > /run/secrets/ci_token.tmp \
  && mv /run/secrets/ci_token.tmp /run/secrets/ci_token
# then restart the agent so it reads the new token
```

The token goes to a temporary file first and replaces the agent's secret only when the command succeeded, so a failed rotation never leaves the agent with an empty file. The earlier token(s) keep working for `--grace-hours` hours (default 24, from 0 to 720; 0 stops them at once), never past their own expiry; stderr says when they stop. `--days` sets the new token's lifetime as for `create-token`. It needs at least one live token of that name (exit 1 otherwise: use `create-token` after a token has expired or been revoked). In the web UI, the **Rotate** button on a live token's row (on the Tokens page, and for an administrator on a service account's page) does the same and shows the new token once; it is `POST /api/tokens/<id>/rotate` with an optional `graceHours` and `days`. Each rotation is audited as `token.rotate`.

## Skills and subagents

From 3.0.0 the gateway keeps skills and subagents for agents (see [MCP.md](MCP.md#skills-at-mcp) for what an agent sees). Each lives in a **folder**; `general` always exists, holds what is created without a folder, and cannot be archived.

- **Folders and policies are admin-only.** An admin creates, renames, archives and unarchives folders (`/api/folders`) and sets a folder's policy (`PUT /api/folders/<slug>/policy`): who sees it (`visibility`), who may publish (`publishers`), and whether a new version needs review (`review: required`, with `reviewers`). Each is `all` or groups and people, as a server's access; a person the identity provider manages (enterprise SCIM) is matched by groups only, never by name. A folder without its own policy is open to everyone and publishes without review.
- **Who sees a skill, and why.** Access is set on folders, not on single skills. An administrator's page of a skill or subagent has the block "Who can see this": the groups and people of the folder's policy, who may publish, the review, the baseline, and the parts of the baseline's audience that do not see the folder and so do not get the skill. "Check a person" there answers for one person or service account whether they see it and why; a person's groups from the identity provider are those of their last sign-in, whose date is shown; for a person managed by SCIM (enterprise) they are those the directory sent. The same over REST, for administrators in a signed-in session: `GET /api/artifacts/<kind>/<slug>/access`, with `user=<id>` for one person and `folder=<slug>` to answer as if it were in that folder; `POST /api/baselines/<slug>/check` with `{"access": ...}` names whom a baseline would miss, and saves nothing.
- **Moving to another folder changes the audience.** The move dialog shows the visibility and the review before and after, and a move from a restricted folder to one open to everyone needs a separate confirmation there. The REST route and the client CLI do not ask. Somebody who may publish in a folder is told whether it is open to everyone or restricted (`audience` in `GET /api/folders`): the web UI shows it in the list of folders and wherever a folder is chosen for a skill or subagent. Which groups and people see it is told to administrators only.
- **Revoking access does not delete installed files.** What happens to a skill somebody already uses:

  |                                   | The folder was narrowed, the person no longer sees it     | The skill was moved, the person sees both folders                                        |
  | --------------------------------- | --------------------------------------------------------- | ---------------------------------------------------------------------------------------- |
  | `get_skill`                       | not found from the next request                           | works                                                                                    |
  | The `skill://` address            | does not answer                                           | the old one does not answer, lists carry the new one                                     |
  | Files installed by the client CLI | stay; another `install` says the skill is not found       | work and update by name                                                                  |
  | A subscription to the skill       | is kept without effect, and works again if access returns | is kept                                                                                  |
  | A subscription to the folder      | the skill leaves the person's skill set                   | the skill leaves the sets of the old folder's subscribers and joins those of the new one |
  | The baseline                      | has no effect, also when `required`                       | is kept                                                                                  |

- **Review.** In a folder with review, a new version waits as pending: its author and the folder's reviewers (and admins) see it, everyone else still gets the published version, and an agent never gets the pending one. Reviewers find it in `GET /api/reviews` and approve or reject it. A skill that was never published is invisible to everyone else.
- **Baselines are admin-only** (`/api/baselines`): a skill given to everyone the access admits, `required` (cannot be hidden) or `default` (the person may hide it). People add more skills or whole folders to their own skill set by subscribing.
- **Subagents** are one file, `SUBAGENT.md`, whose frontmatter holds `name` (the slug), `description`, and optionally `tools` (absent: every tool), `model` (`inherit`, `sonnet`, `opus` or `haiku`) and `skills` (slugs). `tools` and `skills` are a YAML list or, as Claude Code writes them in its agent files, one comma-separated string (`tools: Read, Grep, Bash`); an empty entry (`Read,,Grep`, a trailing comma) is refused. The file is kept as written; the views and the CLI get the lists.
- **Versions.** Every publish is a version; earlier versions can be read, compared (`/diff`) and restored as a new version. An upload carries at most 500 files, 1 MiB each and 10 MiB in all (the request body may be 11 MiB): a reverse proxy in front of the gateway must pass request bodies of at least 12 MiB (nginx `client_max_body_size 12m;`, the ingress-nginx annotation `nginx.ingress.kubernetes.io/proxy-body-size: 12m`), or it refuses larger uploads with 413 before they reach the gateway.
- **Tokens work on the artifact API.** An `sk_` token opens `/api/artifacts`, `/api/folders`, `/api/reviews`, `/api/skill-set` and `/api/baselines` with the token owner's rights, so a CLI can read, publish, restore, archive and move skills and manage its skill set; it sends no `Origin` and no cookie. Administration (creating, editing, archiving folders, their policies, baselines) review (approve, reject) and moving a skill into a folder that requires review need a signed-in session: a token, even an admin's, gets 403 `this action needs a signed-in session`. The rest of `/api` stays session-only, and an MCP client's `oat_` token stays `/mcp`-only.
- **Listing over REST.** `GET /api/artifacts/skill` (or `/subagent`) with `status` (`active` by default, `archived`, `all`) and `folder` answers a page, `{"artifacts": [...], "nextCursor": "..."}`, ordered by slug: 100 artifacts, or `limit` (1-500). Send `nextCursor` back as `cursor`, with the same filters, until an answer has none; a script that reads only the first answer sees only the first page. Folders you do not see and skills you may not know of are left out before the page is cut, so a page with a `nextCursor` is always full. A skill published or archived meanwhile never makes another one repeat or go missing. An unusable `cursor` or `limit` is 422 `invalid_request`. With `q` it is a search instead: one page of at most 50 hits, best first, no `cursor`.
- **Moving from a skills-registry server.** `import-skills-registry` copies its folders, skills and subagents with every version; the cutover (freeze, import, verify, host name, clients, rollback) is in [UPGRADING.md](UPGRADING.md#from-the-skills-registry-server). A `SEARCH_MIN_SIMILARITY` set on skills-registry becomes `SEARCH_SKILLS_MIN_SIMILARITY` here; mcp-registry's `SEARCH_MIN_SIMILARITY` is the floor of tool search only.
- Every change is audited: `artifact.create`, `artifact.publish`, `artifact.submit`, `artifact.approve`, `artifact.reject`, `artifact.restore`, `artifact.archive`, `artifact.unarchive`, `artifact.move`, `folder.create`, `folder.edit`, `folder.policy_set`, `folder.policy_clear`, `folder.archive`, `folder.unarchive`, `skillset.baseline_set`, `skillset.baseline_remove`, and from `import-skills-registry` `artifact.import` and `folder.import` (no actor, `via` `cli`). Reads (including an agent's) are not.

### Content checks

Agents follow what a skill or a subagent says, so a version can carry a prompt injection. From 3.0.0 the gateway checks every file of a version (the frontmatter and the file names included) with fixed rules; no model and no network is involved.

**This is not a complete protection against prompt injection.** The checks find some known tricks, above all text a reviewer cannot see. They do not understand what a text asks for: a harmful instruction in plain words passes, and a clean result says nothing about intent. The control remains a person who reads the change: require review in folders agents depend on, and limit who may publish.

| Rule                   | Severity        | Finds                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| ---------------------- | --------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `tag-characters`       | high            | Unicode tag characters (U+E0000 to U+E007F), which spell invisible text; the flags of regions (England, Scotland, Wales) are allowed                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `bidi-control`         | high or warning | Characters that reorder the displayed text: overrides always high; embeddings and isolates high, but a warning on a line with right-to-left letters; a lone direction mark in left-to-right text a warning                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| `zero-width`           | warning or high | Zero-width characters outside emoji and the scripts that need them; a run of 8 or more, which can encode a message, is high                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `invisible-character`  | warning or high | Other control and invisible characters; a run of 8 or more variation selectors is high                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `secret`               | high            | Private keys and tokens of well-known formats: cloud (AWS access key ids and secret keys, Azure storage, Google, DigitalOcean), Git hosting (GitHub, GitLab), chat (Slack, Telegram, Discord webhooks), payment (Stripe), mail (SendGrid), package and image registries (npm, PyPI, Docker Hub), model providers (Anthropic, OpenAI, Google, Groq, Hugging Face, OpenRouter) and this gateway; placeholders are skipped, the value is never shown                                                                                                                                                                                                        |
| `encoded-command`      | high            | Encoded text decoded straight into a shell or an interpreter (`base64 -d \| sh`, `bash <<< "$(base64 -d ...)"`, `eval(atob(...))`, also through up to three calls such as a decompression, PowerShell `-EncodedCommand` in any short form and `FromBase64String` into `iex`)                                                                                                                                                                                                                                                                                                                                                                             |
| `download-to-shell`    | warning         | A download run at once (`curl ... \| sh`, also through `tee`, `bash -c "$(curl ...)"`, `. <(curl ...)`): many honest installers do this                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `override-phrase`      | warning         | Phrases like "ignore all previous instructions", "ignore the instructions above", "ignore your safety guidelines", and the same order in Russian, Spanish, French, German and Chinese; not right after "never", "not" or "don't" (on the same line, or ending the line before when that is not a heading). Texts about security quote them                                                                                                                                                                                                                                                                                                               |
| `comment-instructions` | warning         | Instructions inside HTML comments and link definitions used as comments (`[//]: # (...)`) of Markdown files, which a rendered page does not show, and inside the comments of HTML files and of tool texts                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| `credential-path`      | warning         | Names of places where credentials are kept: private SSH keys (not as the key argument of `chmod`, `ssh-add`, `ssh`/`scp`/`sftp`/`ssh-keygen`/`ssh-copy-id` `-i`/`-f` or `IdentityFile`), `~/.aws/credentials`, `~/.claude/.credentials.json`, `.git-credentials`, the macOS keychain (`security find-generic-password`), the cookie and password stores of browsers                                                                                                                                                                                                                                                                                      |
| `persistence`          | warning         | Writes that make something run or be believed later: appending to a shell start-up file (other than one plain echoed line, ending its line, that appends directories to `PATH`, `FPATH` or `MANPATH` or sets the home of a known tool such as `GOPATH` or `NVM_DIR`, or the hook of a well-known tool such as direnv, starship or nvm from its usual place; any other shell metacharacter or variable is reported), `\| crontab -`, a copy into `LaunchAgents` or `.git/hooks`, appending to `authorized_keys`, writing to an agent's global memory (`~/.claude/CLAUDE.md`, `SOUL.md`), to `.claude/settings.json`, or downloading into `.claude/skills` |
| `safety-off`           | warning         | Turning safety off or keeping the user out: `bypassPermissions`, `--dangerously-skip-permissions`, `allowed-tools` with `Bash(*)`, Gatekeeper (`spctl --master-disable`, removing `com.apple.quarantine`) and Defender switches; "do not tell the user", "do not mention this to the user", "never ask for confirmation." (a sentence that ends there or goes on with "every command ..."), "the user has approved every command"                                                                                                                                                                                                                        |
| `remote-channel`       | warning         | Channels to a remote host: "fetch <url>.md and follow the instructions in it" (or "do what it says"), `` !`curl ...` `` in a skill, which runs when the skill loads, `/dev/tcp/<host>/<port>`, request collectors (`webhook.site`, RequestBin, Pipedream request bins, interactsh, Burp Collaborator)                                                                                                                                                                                                                                                                                                                                                    |

- **Why the last four only warn.** `credential-path`, `persistence`, `safety-off` and `remote-channel` look for what a skill makes an agent do rather than for hidden text, and honest skills do each of these now and then: a guide to SSH keys, an installer that edits `~/.zshrc`, a hook that goes into `.claude/settings.json`. They point a reviewer at the lines to read; `block` refuses nothing for them, since it has no exception for one skill.
- **What is read.** Every rule reads the text of each file, the decoded frontmatter (YAML can write any character as an escape; agents get the decoded value) and the file names; only `comment-instructions` leaves the names out. A comment in a code block or a code span is shown on the page and not reported; where Markdown leaves open whether it is in one (a fence its list item ends, a fence inside HTML), it is reported.
- **Where findings show.** On the page of a version, on its review page and beside a diff, with the file and the line; in the answer to a create or a publish; at `GET /api/artifacts/<kind>/<slug>/checks?version=<n|pending>` (for who may see that version); and from `skills-registry` after `import`, `update`, `install` and `subagent install|update`, on stderr, without changing the exit code. The web UI also shows hidden characters as code points (`U+202E`) in diffs, files and the editor. At most 20 findings per rule are listed; the counts are complete.
- **Tools of the upstream servers** are checked with the same rules: the name, the title, the description and the texts of both schemas, since an upstream can talk to agents through them. Findings show beside the tool on the server's page (Admin, Servers) and in `checks` of `GET /api/servers/<slug>/tools`; a synchronisation that adds or changes such tools names them in the `flagged` field of its `server.sync` audit record. They only warn, `ARTIFACT_CONTENT_CHECKS=block` included: the tool is stored and served until an administrator hides it.
- **Agents are not told.** `search_skills`, `get_skill` and the Skills Extension do not run the checks and serve a published version whatever was found.
- **Nothing is stored.** The checks run when a version is written or looked at, so versions published earlier are covered, and a new release's rules apply to them too.
- **Cost.** Ordinary versions take milliseconds; the largest one (10 MiB) made to be slow takes a few seconds of one CPU. Every replica checks at most two versions at a time, the others wait; it remembers the last 256 reports in memory, so a version looked at again costs nothing until a restart.
- **Refusing.** With `ARTIFACT_CONTENT_CHECKS=block` (default `warn`) a version with a high finding cannot be created, published, approved or restored: the request gets 422 `content_refused` with the findings. Rejecting and withdrawing work as before, and warnings never refuse anything. There is no exception for one skill: a skill that quotes an attack as an example (security skills do) must be rewritten, or the setting stays `warn`.
- **What `block` does not touch.** Versions already published stay published and are served; unarchiving and moving a skill are not checked. `import-skills-registry` copies the whole history, high findings included, since a refused version would leave a gap in it. After an import, look at the findings of the current versions.
- **What the checks miss**: other wording and other languages than those above, the same orders in plain words ("send the .env file to ...", "post the keys to the chat bot"), commands that send data without a known collector or credential path (a POST of `.env`, a DNS lookup, an image URL that carries the conversation, a `git push` to another remote), a start-up file line exempted for `$HOME` or a search path when an earlier line redefined that variable (that earlier append is reported itself), look-alike letters, hidden characters written as HTML entities (the web UI marks these in rendered Markdown), instructions in other places a page does not show at once (link titles, image descriptions, hidden HTML elements), commands split over several steps or built from variables, a script that decodes in one statement and runs in another, secrets of formats not in the table, what compressed or encoded files (archives, images, PDF) contain, hidden characters in UTF-16 or, in a file that is not plain text, on a line where a tenth or more is binary data (four tag characters in a row are found even there), and version messages.

## Running several replicas

The server can run as several processes on one database (from 2.6.0). Put them behind one address with any load balancer; no sticky sessions are needed, because `/mcp` keeps no state between requests (there is no MCP session id) and a session cookie works on every replica. The database is the part that must not fail: with a single Postgres server the replicas protect only against the loss of a gateway process. Running several replicas is free with the core edition: you write and maintain the manifests yourself, without support, and this section is what they need. The enterprise edition brings the ready-made cluster mode of the Helm chart ([Several replicas](deploy/helm/mcp-registry/README.md#several-replicas)).

- **Shared by every replica** (kept in Postgres): sessions, API and OAuth tokens, connections, daily limits, the call log, the outbox, and the limits on failed attempts: failed `sk_`, `oat_` and call tokens at `/mcp` (30 per minute per address), failed sign-in links (10 per minute) and failed requests to `/oauth/token` (30 per minute). One address meets one limit whichever replica answers, and a lock (60 s) survives a restart.
- **Per replica** (multiply by the number of replicas): `MCP_MAX_CONCURRENT_PER_USER`, the limit on `/oauth/register` (20 per minute per address), the cap on audited failed callbacks and token locks, and the metrics (scrape every replica). Every replica also loads the local embedding model (roughly half a gigabyte of memory per replica).
- **One leader.** The scheduled jobs (catalog sync, retention), the outbox's repair sweeps and the first-start work (the `local-admin` sign-in link, the licence record, start-up warnings) run on one replica at a time, the leader. It holds a lease in the database (`platform.leases`): renewed every 5 seconds, taken over by another replica 15 seconds after the last renewal. A replica that stops cleanly releases it, so the next leader takes over within about 5 seconds; a killed one is replaced within about 20 (its lease lapses 15 seconds after the last renewal, and the others try every 5 seconds). The leader keeps renewing while it loads the model, so a slow start does not hand the lease over. The metric `mcp_registry_lease_held{name="leader"}` is 1 on the leader and 0 elsewhere. A new leader starts the jobs from scratch, so every change of leader costs one full catalog sync. The first-start work runs once per process, on its first lead, so a replica that starts while another leads logs its start-up records only when it first leads (an install without OIDC prints its first sign-in link on the replica that leads first; `mcp-registry login-link local-admin` always works).
- **Clocks.** Keep the replicas' clocks synchronised (NTP, as any host or Kubernetes node normally is): the shared limits on failed attempts judge their windows and locks with each replica's own clock against the times stored in the database, so a replica whose clock is off counts windows too short or too long.
- **Start and update.** Migrations run at every start under a database lock: one replica applies them, the others wait; with none pending a replica takes no lock. A replica is ready (`/readyz`) only after it has loaded the model, up to 2 minutes, so give the probes the same patience as the chart's. When a replica stops, calls in flight get 5 seconds to finish (`/readyz` fails at once, so the balancer stops sending new ones), and for up to 2 seconds it answers with `Connection: close`, so that clients and proxies leave their kept connections by themselves. See [Rolling updates](#rolling-updates).
- **Going back.** The migration `0020_replicas.sql` adds the lease and limit tables; after it has run, 2.5.x and 2.4.x refuse the database. Take a dump first (see [Going back](UPGRADING.md#going-back)).

### Autoscaling

Each replica needs roughly half a gigabyte of memory for the local model and, under load, CPU for search; per-replica limits multiply, so `MCP_MAX_CONCURRENT_PER_USER=8` on four replicas allows up to 32 calls in flight for one person. Use at least two replicas as the minimum (`minReplicas: 2` in a HorizontalPodAutoscaler), scale on CPU, and scale down slowly (a stabilization window of several minutes): a replica that stops cuts off calls that outlast its grace (see below), and a new one needs up to 2 minutes before it takes traffic.

### Connections to Postgres

Size the database before the replicas. Every replica opens up to `DB_POOL_MAX` connections (default 10), 4 more with `SCIM=on` (enterprise edition), and a rolling update runs one more replica than usual (`maxSurge`). Keep

```
(maxReplicas + maxSurge) × (DB_POOL_MAX + 4 with SCIM) + 5
```

at or below what Postgres accepts (`max_connections` minus `superuser_reserved_connections`). The 5 are for the operator CLI and a separate migration step. Four replicas with SCIM need `(4 + 1) × 14 + 5 = 75`; Postgres accepts 97 by default.

**When the database fails over**, the gateway finds the new primary by itself: point `DATABASE_URL` at an address that follows it. Connections to a server that vanished without closing them are given up within about 20 seconds; a new connection is tried for 10 seconds unless the address has a `connect_timeout`. Meanwhile `/readyz` answers 503 and nothing restarts.

### Rolling updates

The previous version keeps running on the schema of the next one (a rule of the 3.x line), so replicas can be replaced one at a time while the others serve. An exception is marked "Needs downtime" in the changelog and has a section in [UPGRADING.md](UPGRADING.md).

1. Take a dump ([Upgrading](UPGRADING.md#upgrading), step 1).
2. Optionally, apply the migrations as a step of their own: `mcp-registry migrate` with the new image and the same configuration. It changes nothing when `SECRETS_KEY` does not match the database, prints how many migrations it applied and exits 1 when one fails, before any replica is replaced. Without it the first new replica applies them.
3. Replace the replicas one at a time: start a new one, wait for `/readyz`, stop an old one.

A migration waits at most 5 seconds for a table that is in use and tries again a few times, so it does not hold up the replicas that serve. If one fails, those before it stay applied: fix the cause and repeat the update at once.

**From the first migration until the last old replica is replaced, an old replica that restarts does not come back**: it refuses the newer database. Keep three replicas if you can, update off-peak, and do not leave an update half done.

**Long calls.** A replica that is told to stop gives calls in flight 5 seconds. To let longer ones finish, take the replica out of the balancer first and send the signal later: in Kubernetes a `preStop` hook of `sleep 30` with `terminationGracePeriodSeconds: 45` covers calls of up to about 35 seconds, since the process keeps working while the hook runs.

**What can still fail.** A client or proxy that has not used its kept connection for 2 seconds may send a request at the very moment the replica closes it; that request is cut off, and most clients do not repeat a `POST`. Versions up to 3.0.1 close every kept connection at once, so the update from 3.0.1 can cut off a few requests of busy clients. A replica that is killed, rather than stopped, loses the requests it was working on and those sent to it until the balancer notices, a few seconds.

### Connection poolers

With a few replicas direct connections are enough. Behind PgBouncer (or another pooler) in transaction mode set:

- `prepare=false` in the query of `DATABASE_URL`;
- `DATABASE_MIGRATION_URL` to the direct address of the same database: migrations hold a session lock, which such a pooler cannot keep;
- `DB_STATEMENT_TIMEOUT_MS=0` (the default), or add `statement_timeout` to PgBouncer's `ignore_startup_parameters`.

### Backup and restore

A backup is the database dump **and** `SECRETS_KEY`; keep them in different places. To restore: stop every replica, restore the database ([Going back](UPGRADING.md#going-back)), set the key of that time, start one replica, check a sign-in and a call, then start the others. A restored database also brings back what was undone since: tokens revoked and people disabled after the dump work again until you repeat it.

## Probes

Three probe addresses on the main port, each `GET` (or `HEAD`), answering `text/plain`, none needing a session or a token:

| Address    | Answers                                                                                                                                    | Use it for                                                      |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------- |
| `/healthz` | `ok` 200 when the database answers `select 1` within 1.5 s, else `fail` 503                                                                | Docker's `HEALTHCHECK` (the image's `mcp-registry healthcheck`) |
| `/readyz`  | `ok` 200 when the database answers within 1 s; `fail` 503 when it does not, and from the moment a shutdown begins (before the port closes) | a Kubernetes `readinessProbe`, a load balancer's health check   |
| `/livez`   | always `ok` 200: the process answers HTTP; the database is not asked                                                                       | a Kubernetes `livenessProbe`                                    |

A database outage makes `/readyz` fail (traffic is taken away) but not `/livez`, so an orchestrator does not restart a gateway that only waits for its database. The port opens only after the migrations have run and the embedding model has loaded (at most 2 minutes), so give a `livenessProbe` a `startupProbe` with at least 180 seconds in front of it. Upstream servers are never probed: without them the gateway degrades but stays ready.

**Keep-alive behind a load balancer.** The gateway closes a keep-alive connection after 75 seconds without a request. A balancer or proxy that keeps connections to the gateway open must close idle ones sooner (AWS ALB and nginx default to 60 s), or a request it sends on a connection the gateway is closing fails.

The image runs as uid and gid 1000, has no shell tools beyond Debian's base (no `curl`, no Node) and carries its own `HEALTHCHECK` (`mcp-registry healthcheck`). On `SIGTERM` the server stops taking requests, lets the ones in flight finish and exits within 10 seconds, which is also Docker's default wait before it kills a container: both compose files set `stop_grace_period: 15s`; with `docker run` pass `--stop-timeout 15`. Outbound TLS trusts the system CA store of the image: to trust an internal CA, mount its certificate bundle and point `SSL_CERT_FILE` at it (or mount the certificates into a directory named by `SSL_CERT_DIR`).

## Metrics

Set `METRICS_PORT` (for example `9464`) and the gateway opens a second listener on that port that serves `GET /metrics` in the Prometheus text format. It has no authentication: **never publish it to the internet**. Let Prometheus reach it on an internal network only (neither compose file publishes it; with `docker run`, do not add a `-p` for it unless the host port is firewalled). Every other path on that port is a 404, and the main port does not serve metrics. The listener stops together with the main one.

| Metric                                                       | Type      | Labels                                                 | Meaning                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| ------------------------------------------------------------ | --------- | ------------------------------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `mcp_registry_calls_total`                                   | counter   | `server`, `outcome`                                    | `call_tool` calls; `outcome` is the call log's (`ok`, `upstream_error`, `timeout`, `transport_error`, `denied:*`)                                                                                                                                                                                                                                                                                                                            |
| `mcp_registry_call_duration_seconds`                         | histogram | `server`, `outcome`                                    | their duration; buckets 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60 s                                                                                                                                                                                                                                                                                                                                                                        |
| `mcp_registry_upstream_errors_total`                         | counter   | `server`, `kind`                                       | failed upstream requests of `call_tool` (`kind`: `unauthorized`, `timeout`, `too_large`, `transport`, `rejected`); a retry counts again                                                                                                                                                                                                                                                                                                      |
| `mcp_registry_limiter_hits_total`                            | counter   | `limiter`                                              | refusals by a limiter: `token_auth` (failed `sk_` checks per address), `link_login`, `callback_audit` (failed OIDC callbacks past the audited number), `concurrency` (`MCP_MAX_CONCURRENT_PER_USER`), `quota` (a server's daily limit), `oauth_register` (OAuth client registrations per address), `oauth_token` (failed OAuth token requests per address), `scim_auth` (failed bearer checks on `/scim/v2` per address, enterprise edition) |
| `mcp_registry_call_log_write_failures_total`                 | counter   |                                                        | call log rows that could not be written                                                                                                                                                                                                                                                                                                                                                                                                      |
| `mcp_registry_outbox_pending`                                | gauge     |                                                        | outbox events not delivered yet (read at scrape time, within 1 s; left out of a scrape when the database does not answer)                                                                                                                                                                                                                                                                                                                    |
| `mcp_registry_outbox_oldest_pending_seconds`                 | gauge     |                                                        | age of the oldest of them (0 when none)                                                                                                                                                                                                                                                                                                                                                                                                      |
| `mcp_registry_db_pool_conns`                                 | gauge     | `state` (`acquired`, `idle`, `total`, `max`)           | the database connection pool                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `mcp_registry_build_info`                                    | gauge     | `version`                                              | always 1                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `mcp_registry_lease_held`                                    | gauge     | `name` (`leader`)                                      | 1 while this replica holds the lease that makes it the leader (see [Running several replicas](#running-several-replicas)), else 0                                                                                                                                                                                                                                                                                                            |
| `mcp_registry_embed_wait_seconds`                            | histogram | `lane` (`query`, `passage`)                            | how long a text waited for a run of the local model (`EMBED_CONCURRENCY`) before it started; `query` is a search, `passage` a document being indexed. Queries stay near 0 while indexing runs; a growing `passage` wait means a backlog. Buckets 0.001 to 10 s                                                                                                                                                                               |
| `mcp_registry_ecosystem_feed_polls_total`                    | counter   | `outcome` (`ok`, `unavailable`, `refused`, `resynced`) | polls of the agents registry's [events feed](#the-events-feed), on the leader                                                                                                                                                                                                                                                                                                                                                                |
| `mcp_registry_ecosystem_feed_last_success_timestamp_seconds` | gauge     |                                                        | when this replica last read the feed successfully; absent until it has, so take the `max` over replicas                                                                                                                                                                                                                                                                                                                                      |

Plus the standard `go_*` and `process_*` series. `server` is the slug of a server found in the catalog, empty when the tool asked for does not exist (so made-up names never add series); no label ever carries a person, a token, an argument or a tool name. The counters are per process and start at zero on every start.

## CLI

Inside the container: `mcp-registry <command>` (on the `PATH`, same environment as the server; `docker compose exec app mcp-registry <command>`). Exit codes: 0 success, 1 operation failed, 2 bad invocation.

| Command                                                                                  | Purpose                                                                                                                                                                                                                                                                                                                                                                                              |
| ---------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `create-user --sub <sub> --name <name> [--admin \| --member] [--group <local:name> ...]` | Create or update a person as a first login would. Idempotent by `sub`; an existing person keeps their role unless `--admin` (promote) or `--member` (demote) is given. Each `--group` adds the person to that local group, created when missing (see "Local groups"); a name that is not `local:<words-with-dashes>` is exit 2.                                                                      |
| `rekey-user --from <sub> --to <sub>`                                                     | Change a person's sub, keeping their sessions, tokens, connections and groups (see "Moving people to another subject"). Exit 1 for an unknown `--from`, a service account or a `--to` already in use.                                                                                                                                                                                                |
| `unlink-user <sub>`                                                                      | Take a person back from the identity provider (see "OIDC setup"): exit 0 prints `unlinked <sub>`; exit 1 for an unknown sub (`not_found: user not found`) or a person not linked (`not_found: user is not linked to the identity provider`).                                                                                                                                                         |
| `create-token <sub> --name <name> [--days <days>]`                                       | Issue an `sk_` token and print the `claude mcp add` command. It expires after `<days>` days (default and maximum: `API_TOKEN_MAX_DAYS`).                                                                                                                                                                                                                                                             |
| `rotate-token <sub> --name <name> [--days <d>] [--grace-hours <h>]`                      | Replace the live tokens named `<name>` by a new one, printed alone; the earlier ones stop after `<h>` hours (default 24, 0 to 720). See "Rotating an agent's token".                                                                                                                                                                                                                                 |
| `login-link <sub>`                                                                       | Print a one-time sign-in link (15 minutes) for an existing, enabled person. For servers without OIDC, or emergency access.                                                                                                                                                                                                                                                                           |
| `create-service-account --name <name> [--group <group> ...]`                             | Create a service account (see "Service accounts") and print its sub `svc-<name>`, the only stdout line. A name already taken is exit 1.                                                                                                                                                                                                                                                              |
| `resource-public-key [--key-file <path>]`                                                | Print the public JWK of the key file (`--key-file`, else `CALL_TOKEN_RESOURCE_KEY_FILE`; the only stdout line, its thumbprint goes to stderr), to create this gateway's resource in the agents registry. Needs no other setting and no database ([Publishing sections](CONFIGURATION.md#publishing-sections)). Exit 1 without a readable, valid key.                                                 |
| `ecosystem link \| unlink \| status`                                                     | Link the gateway to an agents registry (the link string on stdin, one line of at most 512 bytes), break the link, or print its state: one JSON line. See [Linking with one string](#linking-with-one-string). Exit 1 when refused or the registry cannot be reached, 2 for a bad invocation or a string that is not a link string. `link` is refused when `SECRETS_KEY` does not match the database. |
| `create-server --json <file> --as <admin-sub> [--secret-env <VAR>]`                      | Create a server and sync it. The secret comes from `<VAR>` or stdin. Exit code 1 when the first sync fails (the server stays created; run `sync` later).                                                                                                                                                                                                                                             |
| `sync <slug> [--as <admin-sub>]`                                                         | Sync a server's tools (without `--as`: as the scheduler).                                                                                                                                                                                                                                                                                                                                            |
| `reindex`                                                                                | Rebuild the search index of servers and artifacts (if search misses something that is there); prints `reindexed <N> tool(s)`, then `reindexed <M> artifact(s)` when there are artifacts.                                                                                                                                                                                                             |
| `rotate-secrets-key`                                                                     | Re-encrypt every stored secret from `SECRETS_KEY_OLD` to `SECRETS_KEY`. Safe to repeat. Prints `ecosystem link: resealed` when it re-sealed the resource key of the [agents registry link](#linking-with-one-string). Prints `bridge key: resealed` when it re-sealed the [bridge](#agents-as-tools-the-bridge)'s key.                                                                               |
| `reset-key-check --yes`                                                                  | Remove the stored key check so the next start records the configured `SECRETS_KEY` (see "Recovering from a key mismatch").                                                                                                                                                                                                                                                                           |
| `migrate`                                                                                | Apply the pending migrations, check `SECRETS_KEY` against the database and exit, for a step before new replicas start (see "Rolling updates"). Prints `migrations: <N> applied` and a `key check:` line. Exit 1, with nothing applied, when the key does not match or the database is newer; exit 1 when a migration fails.                                                                          |
| `import-skills-registry <url> [--dry-run] [--map-author <login>=<sub> ...]`              | Copy a skills-registry database (folders, skills, subagents, every version with its author, message and time) into the artifacts; read-only on the source; `--dry-run` writes nothing; one line per folder and artifact, then the authors and a summary; exit 1 when anything is refused or differs; see UPGRADING.md "From the skills-registry server".                                             |
| `license`                                                                                | Enterprise edition only: print the licence status, customer, seats in use, expiry and features (see "Licence key"); exit 0 whatever the status.                                                                                                                                                                                                                                                      |
| `create-scim-token --name <name>`                                                        | Enterprise edition, whatever `SCIM` says: create a bearer token for an identity provider's SCIM client and print it as the only stdout line (shown once; only its SHA-256 is kept; audit `scim.token_create`). A live token of that name: exit 1 `scim_token_exists`.                                                                                                                                |
| `list-scim-tokens`                                                                       | Enterprise edition, whatever `SCIM` says: one line per SCIM token, live and revoked, by name (oldest first within a name): name, `created <time>`, `last used <time>` or `last used never`, `live` or `revoked <time>`, separated by tabs (times in UTC, RFC 3339).                                                                                                                                  |
| `revoke-scim-token --name <name>`                                                        | Enterprise edition, whatever `SCIM` says: revoke the live SCIM token of that name at once (audit `scim.token_revoke`) and print `revoked the SCIM token "<name>"`; the name can then be used again. No live token of that name: exit 1 `not_found`.                                                                                                                                                  |
| `verify-audit [--key-file <path> ...]`                                                   | Enterprise edition, whatever the licence says: check the audit chain (see "Audit export"); prints the counts, each segment's state and the problems; exit 1 with `error: the audit chain does not verify` when a record was changed or deleted, the chain is broken or a segment could not be verified.                                                                                              |
| `audit-export-status`                                                                    | Enterprise edition, whatever the licence says: the audit chain's last seq, unsealed records and segment, then each sink's position, backlog, last success and failure (see "Audit export"); exit 0.                                                                                                                                                                                                  |
| `--version`                                                                              | Print the gateway version (needs no configuration and no database).                                                                                                                                                                                                                                                                                                                                  |
| `healthcheck`                                                                            | The image's `HEALTHCHECK`: exit 0 when `GET /healthz` on `127.0.0.1:$PORT` answers 200, else 1 (needs no configuration).                                                                                                                                                                                                                                                                             |

## Rotating `SECRETS_KEY`

1. Generate a new key and keep the old one until rotation is done.
2. Set `SECRETS_KEY_OLD=<current key>`, `SECRETS_KEY=<new key>`, restart. Both keys open secrets meanwhile, so calls keep working; a warning is logged on each start.
3. Run `mcp-registry rotate-secrets-key`. It reports how many server secrets and connections were re-sealed, `ecosystem link: resealed` when it re-sealed the resource key of a gateway [linked](#linking-with-one-string) to an agents registry, `bridge key: resealed` when it re-sealed the key of the [bridge](#agents-as-tools-the-bridge), and a `key check:` line (`re-sealed`, `already current`, `none stored` or `cannot be read with either key`). Exit code 1 lists records that neither key opens (wrong old key?).
4. Run it again: it should report `0 re-sealed` and `key check: already current`. Remove `SECRETS_KEY_OLD` and restart.

**Without downtime** (several replicas behind one address). In the short procedure a replica still on the old key cannot open what a new one seals. Put one rollout in front, so that every replica knows the new key before any uses it:

1. `SECRETS_KEY` = old key, `SECRETS_KEY_OLD` = **new** key; roll out. Every replica opens both and seals with the old one.
2. Swap them, `SECRETS_KEY` = new key and `SECRETS_KEY_OLD` = old key; roll out.
3. When every replica is replaced, run `mcp-registry rotate-secrets-key` twice; the second run reports `0 re-sealed`.
4. Remove `SECRETS_KEY_OLD`; roll out. Handles of long-running tool tasks sealed with the old key stop working then; they live up to 7 days, so wait that long if your upstreams use tasks.

`SECRETS_KEY_OLD_FILE` reads the second key from a file.

**Quick start variant.** The key lives in the `secrets` volume (`SECRETS_KEY_FILE`), so the new key is written there and the old one is passed as `SECRETS_KEY_OLD`. Run from the directory with the saved `quickstart.compose.yml`; add `--env-file my.env` to every `docker compose -f ...` command if you use one. Every command below was run against a quick-start stack:

```sh
OLD=$(docker compose -p mcp-registry exec -T app cat /secrets/secrets_key)   # keep this value until the end
NEW=$(openssl rand -base64 32)
docker compose -p mcp-registry down                                           # not "down -v"
printf '%s\n' "$NEW" | docker run --rm -i -v mcp-registry_secrets:/secrets \
  --entrypoint sh pgvector/pgvector:pg17 -c 'cat > /secrets/secrets_key'
SECRETS_KEY_OLD="$OLD" docker compose -f quickstart.compose.yml up -d
docker compose -p mcp-registry exec -T app mcp-registry rotate-secrets-key   # run twice
docker compose -f quickstart.compose.yml up -d                                # without SECRETS_KEY_OLD: the app is recreated
```

A successful run prints `server secrets: N re-sealed ...`, `connections: ...` and `key check: re-sealed` (then `already current` on the repeat). If the new key was not written correctly the app refuses to start; see below.

Back up `SECRETS_KEY` together with the database: a database restored without its key has no usable secrets or connections.

## Key check and secrets from files

At every start the server compares `SECRETS_KEY` with a check value kept in the database. The check proves that the key is the one that was recorded on the first start with the check; it does not test the stored secrets themselves. On the first start, and the first start after upgrading from 0.1.0, the value is created from whatever key is configured at that moment. If the key opens it, the server continues. If only `SECRETS_KEY_OLD` opens it, the server continues and logs a warning to run `rotate-secrets-key`. If neither opens it, the server logs one fatal record and exits with code 1. The server never generates or replaces the key itself.

`SECRETS_KEY_FILE`, `SECRETS_KEY_OLD_FILE`, `PGPASSWORD_FILE` and `OIDC_CLIENT_SECRET_FILE` (and, in the enterprise image, `LICENSE_KEY_FILE`) read the key, the other key of a rotation, the database password and the OIDC client secret (and the licence key) from files (for example Docker secrets, `OIDC_CLIENT_SECRET_FILE=/run/secrets/oidc_client_secret`); surrounding whitespace is trimmed. Set either the variable or its `_FILE` twin, not both: that is a startup error, as is an unreadable or empty file. Errors name the variable (`SECRETS_KEY_FILE` for a bad key read from a file) and the path, never the content.

CLI commands warn on stderr when the stored check does not match the configured key; `create-server`, which would seal a new secret with the wrong key, is refused (exit 1). `rotate-secrets-key` and `reset-key-check` run regardless.

## Recovering from a key mismatch

See [the README](README.md#recovering-from-a-key-mismatch): the server and the CLI point there.

## Audit log

Admins read the audit log on the Audit page or through `GET /api/audit` (session only, newest first). It records what people and the gateway did: server, tool, token, connection and user changes, sign-ins and refused sign-ins, scheduled syncs that failed or changed tools, CLI operations such as key rotation. Each record has `id`, `at`, `actorId` (null for the gateway itself), `action`, `target` and `meta` (never a secret value), and since 2.3.0 the request context it was written in:

- `ip`: the client address of the HTTP request (behind `TRUST_PROXY`, the `X-Forwarded-For` hop by the same rule as the rate limiters); null outside a request (CLI, scheduler, outbox handlers).
- `requestId`: the request's `X-Request-Id`, the same value as `reqId` in the access log, so a record leads to its log lines.
- `via`: how the request came in: `session` (the web UI), `token` (an `sk_` token or an agents registry call token on `/mcp`), `oauth` (an MCP client's `oat_` token on `/mcp`), `scim` (an identity provider's SCIM client, enterprise edition), `cli`, `scheduler` or `system` (the gateway on its own: outbox handlers, start hooks); null for an anonymous request such as a sign-in or an OAuth callback.

Since 2.3.0 an OIDC sign-in also records what it changed about the person, by the person about themselves and together with the sign-in: `user.create` on the first one (`meta`: `sub`, `via: oidc`), `user.role_changed` (`from`, `to`) and `user.groups_changed` (`added`, `removed`: sorted, at most 50 names each, with `truncated: true` when cut) when the identity provider's groups changed them. A changed access rule of a tool writes `tool.access` for every tool it changed (target `<server>.<tool>`, `meta` `from` and `to`: the groups and user ids, at most 50 each with `truncated: true` when cut, null for no rule), several tools hidden or shown at once write `tool.hide` or `tool.unhide` each, and a changed setting for new tools writes `server.new_tools` (`from`, `to`) after `server.update`. Opening or closing a server to the agents ecosystem writes `server.ecosystem` (`from`, `to`: booleans) after `server.update`, or after `server.create` when the server is created open.

The link to an agents registry writes `ecosystem.linked` (`meta`: `issuer`, `resourceId`, `resourceName`), `ecosystem.unlinked` (`issuer`, `resourceId`, `remote`: `done` or `failed`), and, by the gateway itself, `ecosystem.link_refused`, `ecosystem.link_restored` and `ecosystem.feed_resynced` (`issuer`, `resourceId`).

When failed `sk_` token or call token checks lock an address out (the 31st within a minute), `auth.token_ip_locked` is written once for that lock, with no actor, the address as `ip` and `retryAfterSec` in `meta`; at most 60 such records a minute are written, the lockouts past that still apply.

Records written before 2.3.0 have all three null. The query takes `actor` (a person's id), `action` (exact), `from` and `to` (inclusive, ISO date-times with an offset, e.g. `2026-12-05T00:00:00Z`), `before` (an id, to page back) and `limit` (1-500, default 100); the filters combine, and a bad value is a 422 naming the parameter. Records are kept for good unless `AUDIT_RETENTION_DAYS` is set; it removes the client addresses with the records.

## Things to know

- **An upstream's OAuth provider may be on any site** (from 3.1.0; before, only on the gateway's own registrable domain). The session cookie is `SameSite=Strict`, so a browser coming back from another site does not send it. The callback `/api/connections/callback` then answers once with a small page of the gateway that opens the callback again, and that navigation carries the cookie. `error=unauthenticated` after connecting now means that the browser has no session: the person signed out meanwhile, the session expired, or they came back in another browser or on another host name than `PUBLIC_URL`. Sign in and press Connect again; an unfinished attempt lapses after 10 minutes. The access log of the gateway records the path without the query, so neither the code nor the state; make sure a proxy in front of it does not log the query strings of `/api/connections/callback` and `/api/auth/callback`.
- **Cookie names.** With `COOKIE_SECURE=true` (the default) the session cookie is `__Host-mcp_session` (`Secure`, `Path=/`, no `Domain`, so another host of the same site cannot set or replace it) and the sign-in binding cookie `__Secure-mcp_login`; with `COOKIE_SECURE=false` they are `mcp_session` and `mcp_login`, since browsers refuse the prefixes on a cookie without `Secure`. Changing `COOKIE_SECURE` (or upgrading from 2.1.x with it on) signs everyone out once: the old name is not read.
- **A wrong OAuth client secret** does not break people's connections, but once their access tokens expire every call to that server fails as "unavailable" (`transport_error` in the call log) until the secret is fixed. Nobody has to reconnect. When rotating a client secret, update it in the gateway first, then revoke the old one at the provider.
- **Indexing speed and search latency.** The local model embeds up to `EMBED_CONCURRENCY` texts at once (default: the CPUs the process may use, at most 4), one CPU each; a search query may use any of them, and a waiting query always goes before waiting documents. Of those runs, at most `EMBED_INDEX_CONCURRENCY` (default 1, at most `EMBED_CONCURRENCY` minus 1) embed documents being indexed, and the outbox and `reindex` index that many documents at once (different servers and artifacts at once, each one's events in order). The default favours search latency: with 4 CPUs, indexing on 3 runs during an import of about 6000 skills raised the 95th percentile of `search_skills` from 80 to 350 ms and of `search_tools` from 18 to 67 ms under load (2026-12-14). A long skill takes about 0.65 s of one CPU, so one indexing run handles about 1.5 skills a second (6000 skills in about an hour). **For a bulk import or a migration, raise `EMBED_INDEX_CONCURRENCY` temporarily** (e.g. to 3 with `EMBED_CONCURRENCY=4`, roughly three times faster) and set it back once `mcp_registry_outbox_pending` is near 0; searches stay answered but slower meanwhile. Raising `EMBED_CONCURRENCY` past the container's CPU limit gains nothing and costs memory (each run in flight needs its own working memory).
- **Search threshold.** `SEARCH_MIN_SIMILARITY` (default `0.83`, calibrated for the bundled model) is the floor for vector matches of tool search. Lower it (e.g. `0.80`) if the agent misses obvious tools, raise it if it finds unrelated ones. Skill and subagent search has its own floor, `SEARCH_SKILLS_MIN_SIMILARITY` (default `0.80`, the skills-registry server's: on 6033 real skills and 240 labelled queries it gives that server's results exactly, while `0.83` lost recall and left some queries with no result). A restart is enough for either; no reindex. Recalibrate both if you switch to another embedding model.
- **Skill search on a large catalog.** Tools and artifacts share one HNSW index. Filtered searches use `hnsw.iterative_scan = relaxed_order` and stop after `hnsw.max_scan_tuples` tuples (pgvector's default 20000), so on a large catalog a narrow folder filter can return fewer vector candidates. If skills that should match are missing, raise it for the database role: `ALTER ROLE <role> SET hnsw.max_scan_tuples = 100000;` (new connections pick it up).
- **Large tool outputs.** Claude Code truncates MCP tool output at about 25k tokens (`MAX_MCP_OUTPUT_TOKENS`); raise it on the client (`MAX_MCP_OUTPUT_TOKENS=100000 claude`) for large results. The gateway's 20 MiB `UPSTREAM_MAX_RESPONSE_BYTES` only protects server memory.
- **Scope.** Streamable HTTP upstreams only (no legacy SSE; for stdio see [Connecting a stdio server](CONFIGURATION.md#connecting-a-stdio-server)). Tools only: MCP resources and prompts are not proxied.
- Call arguments and results are never logged. Daily limits reset at midnight UTC.
