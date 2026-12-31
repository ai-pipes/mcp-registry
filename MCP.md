# MCP clients and protocol versions

## Sign in from an MCP client (OAuth)

The gateway is the OAuth 2.1 authorization server of its own `/mcp` (on unless `MCP_OAUTH=off`), so an MCP client that implements the MCP authorization specification signs the person in without an `sk_` token: give it only the address.

```sh
claude mcp add --transport http mcp-registry https://mcp.example.com/mcp
# then, in Claude Code: /mcp, pick mcp-registry, "Authenticate"
```

```toml
# Codex, ~/.codex/config.toml; then: codex mcp login mcp-registry
[mcp_servers.mcp-registry]
url = "https://mcp.example.com/mcp"
```

```jsonc
// opencode, opencode.json; then: opencode mcp auth mcp-registry
{
  "mcp": {
    "mcp-registry": { "type": "remote", "url": "https://mcp.example.com/mcp" },
  },
}
```

What happens: `/mcp` answers the client's first request with 401 and `WWW-Authenticate: Bearer resource_metadata="<origin of PUBLIC_URL>/.well-known/oauth-protected-resource<path of PUBLIC_URL>/mcp", scope="mcp"` (for `https://example.com`: `https://example.com/.well-known/oauth-protected-resource/mcp`); the client reads that document and the authorization server metadata, registers itself (dynamic client registration, RFC 7591: a public client with a loopback `http://127.0.0.1`/`localhost` or an `https` redirect address, no secret) and opens `/oauth/authorize` in the browser. The person signs in to the web UI as usual (OIDC or a sign-in link) and sees a consent page naming the client and the host it will return to; **Allow** sends the client back with a one-time code (PKCE S256, valid 60 seconds), which it exchanges for an access token (`oat_...`, one hour) and a refresh token (`ort_...`). Every refresh issues a new pair and spends the old refresh token; presenting a spent one again revokes the whole chain (the client signs in again). A chain lasts at most `OAUTH_MAX_SESSION_DAYS` days (default 30) from the consent: then its access token is refused too, even within its hour. The tokens act exactly as the person's `sk_` token would: the same servers, the same per-call checks, refused while the person is disabled, suspended or past `OIDC_MAX_LOGIN_AGE_DAYS`; service accounts cannot allow clients. The Tokens page lists the person's **Connected clients** with a **Revoke** button; disabling a person ends all their clients.

The paths (see [What stays stable within 3.x](UPGRADING.md#what-stays-stable-within-3x) for which of them are a promise):

| Path                                                                 | What                                                                                |
| -------------------------------------------------------------------- | ----------------------------------------------------------------------------------- |
| `GET /.well-known/oauth-protected-resource/mcp` (and without `/mcp`) | protected-resource metadata (RFC 9728): the resource `<PUBLIC_URL>/mcp`             |
| `GET /.well-known/oauth-authorization-server`                        | authorization server metadata (RFC 8414): the issuer is `PUBLIC_URL`                |
| `POST /oauth/register`                                               | dynamic client registration (RFC 7591), anonymous, 20 per minute per address        |
| `GET /oauth/authorize`                                               | starts a sign-in; redirects to the consent page `/consent`                          |
| `POST /oauth/token`                                                  | `authorization_code` and `refresh_token` grants; 30 failures per minute per address |
| `POST /oauth/revoke`                                                 | revocation (RFC 7009): ends the chain; needs `client_id` (else 400)                 |

The metadata documents, `/oauth/register`, `/oauth/token` and `/oauth/revoke` answer browser clients with `Access-Control-Allow-Origin: *` (no credentials); `/mcp` and `/api` get no CORS. **A reverse proxy must route `/.well-known/oauth-*` and `/oauth/*` to the gateway.** With a path in `PUBLIC_URL` (`https://example.com/mcp-gw`) the documents are at the inserted paths of RFC 8414 and RFC 9728, `/.well-known/oauth-protected-resource/mcp-gw/mcp` and `/.well-known/oauth-authorization-server/mcp-gw`, at the **root of the host**: route those to the gateway as well. The audit log records `oauth.grant` and `oauth.deny` (by the person, the client as target), `oauth.revoke` (from the Tokens page by the person; through `/oauth/revoke`, after a chain grew older than `OAUTH_MAX_SESSION_DAYS` or for a refused person with no actor and `meta.reason`) and `oauth.refresh_reuse` (a spent refresh token presented again); registration is not audited. `MCP_OAUTH=off` removes all of it: the paths answer as in 2.3.0 and `/mcp` sends the plain `Bearer` challenge; `sk_` tokens work either way.

**Client ID Metadata Documents.** An MCP client may also skip registration and use an `https` URL as its `client_id` (MCP 2026-07-28; the metadata says `client_id_metadata_document_supported: true`). At `GET /oauth/authorize` the gateway fetches the JSON document at that URL: only from a public address (never loopback, private, link-local or the other ranges `UPSTREAM_DENY_PRIVATE` denies, whatever that variable says), without a proxy, cookies or redirects, within 5 s and 16 KiB, with a JSON content type. The document must name that URL as its `client_id` byte for byte, be a public client (`token_endpoint_auth_method` absent or `none`, no `client_secret`) and list 1 to 10 `redirect_uris`, each a loopback `http` address (any port; a loopback address is `http` only, as at registration, and an `https` loopback address is refused) or an `https` address on exactly the host and port of the `client_id`. The gateway keeps it as the client and fetches it again at a sign-in once its `Cache-Control` `max-age` has passed (5 minutes to 24 hours; `no-store`, `no-cache` 5 minutes; default 1 hour); when that fetch fails the stored document serves for at most 24 hours after its last successful fetch, then the client is unknown. Fetches count against the caller's address together with registrations (20 a minute) and at most one per document URL a minute. The token and revocation endpoints never fetch, so a refresh never checks the document again: a grant keeps working after its document is removed until it reaches `OAUTH_MAX_SESSION_DAYS` or is revoked. A `client_id` whose host is not ASCII is refused (a lookalike name); a punycode host (`xn--...`) is accepted and shown as written. A document that cannot be used is logged as one `warn` record `oauth: client metadata document unusable` with `clientHost` and `reason` (a label such as `timeout`, `status`, `denied_address` or `invalid_document`), at most once per document URL a minute. The consent page shows the host of the `client_id` and, when the browser returns to a loopback address, warns that the code goes to an app on the person's computer. Audit records name such a client by its URL (`meta.clientId`). `MCP_OAUTH_CIMD=off` turns it off: a URL `client_id` is then unknown everywhere (a sign-in is refused, a refresh `invalid_client`, a revocation revokes nothing), so clients that signed in this way stop at their next refresh and their access tokens end within the hour.

## Agents from an agents registry

An A2A agent registered in an agents registry needs no `sk_` token here once an administrator has set this up ([OPERATIONS.md](OPERATIONS.md#agents-from-an-agents-registry)). It asks the registry's token service for a token with `grant_type=client_credentials`, its client assertion (signed with its key, or its Kubernetes ServiceAccount token) and `resource=<the gateway's audience>`: `CALL_TOKEN_AUDIENCE`, or `urn:uuid:<resource id>` of a linked gateway. The agents registry's documentation and SDKs describe the request. The token's `scope` must name each server the agent uses as `mcp:<slug>` (`mcp` is the resource's name: `CALL_TOKEN_RESOURCE_NAME`, or the one it was linked under). The agent then sends that call token as the bearer of every request to `/mcp`:

```http
POST /mcp HTTP/1.1
Authorization: Bearer <call token>
```

The token is short-lived: the agent gets a new one when it expires. It works only at `/mcp` (elsewhere 401). An agent acting on its own sees the servers that are both in its `scope` and open to the agents ecosystem, and the skills its account may see. A W3C `traceparent` may go as an HTTP header or in `params._meta` of a request of either era ([Trace context](#protocol-versions-towards-upstream-servers)).

**Acting for a person.** When a person has delegated to the agent in the registry and the gateway has [`CALL_TOKEN_ON_BEHALF=on`](CONFIGURATION.md#calls-on-behalf-of-a-person), the agent sends the token issued for that person the same way (the registry's documentation and SDKs describe how to get it). The call runs as the person: the agent sees the person's servers that are also in the token's `scope` and open to the agents ecosystem, the tools the person may use there, and the skills the person may see; an administrator's extra reach is left out. A refusal is 401 `invalid_token`; these texts (in `error_description`) need the person, so pass them on:

- `the person this token acts for has not signed in to this gateway yet: they sign in to the web UI once`;
- `access suspended: sign in to the web UI to restore it`;
- `sign in to the web UI to keep your tokens working` (the person's last sign-in is too old).

## Agents as tools

An agent of the agents registry can be a server of this gateway (kind `a2a`): each skill of its card is a tool `<server>.<skill>`, found with `search_tools` and called with `call_tool` like any other. The gateway calls the agent over A2A with a token of the person who calls, issued by the registry for that one call and that one skill; the gateway is named in it as the acting agent (the **bridge**). What an administrator sets up first is in [OPERATIONS.md](OPERATIONS.md#agents-as-tools-the-bridge).

**Who sees these tools.** People in the groups (or named) in the server's access, narrowed by the access rules of its tools. An administrator of the gateway is judged like anyone else there, and there is no "open to everyone". Agents, with their own call tokens or on behalf of a person, never see them. A service account named by the access sees the tools but cannot allow the gateway to act for it, so its calls end in `needs_delegation`.

**Arguments and answer.** Every such tool takes `text` (required, the request in plain language) and `data` (an optional object, sent as a data part). The result holds the agent's text and data parts (the first data object of a completed task is also `structuredContent`); a file is named as `[file: ...]`, not delivered. A task that failed, was canceled or rejected is `isError`. The gateway waits for a running task, polling it, up to the server's call timeout; it does not turn it into an MCP task and cannot pass on a request of the agent for more input.

**Allowing the gateway to act for you.** A person's first call ends with:

> needs_delegation: to use `<name>`, allow mcp-registry to act on your behalf: open `<PUBLIC_URL>/delegate/<server>`, sign in and allow it in the agents registry, then call the tool again.

1. Open the link in a browser. Sign in to the gateway if asked, then the identity provider asks for a **fresh sign-in** (an existing session there is not enough).
2. The agents registry shows its consent page with the skills asked for: those of this agent that you may use here. Allow them.
3. Call the tool again. The gateway notices the consent within a few seconds (a retry also asks once).

One delegation covers the gateway for the person; visit `/delegate/<server>` for each further agent to add its skills. You see and revoke it on **My delegations** of the agents registry (`<registry>/me/delegations`), not in the gateway: after that no new token is issued, and a token already issued for a running call lives until it expires (the registry's `TOKEN_TTL`, 1 minute by default).

You may be sent to the link again: when the delegation expires, when an administrator adds any agent or skill (the registry then asks **every** person to consent again), when you are given more tools of a server, and, if your identity provider gives the registry no refresh token, when the registry's presence window has passed since your last fresh sign-in (`DELEGATION_SESSION_WINDOW`, at most 1 hour).

**The other answers** of such a call (`<name>` is the server's display name):

| Text                                                                                                                            | What it means and who acts                                                                                |
| ------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------- |
| `needs_confirmation: <name> needs your confirmation for this call: open <link> and approve it, then call the tool again.`       | The registry asks for a confirmation of this call. It does not do so for agents' skills today.            |
| `You refused to let mcp-registry use <name> on your behalf. To allow it, open <link>.`                                          | You refused the consent; open the link to allow it after all.                                             |
| `<name> is waiting for the agents registry to approve mcp-registry's agent card.`                                               | Registry administrator: approve the bridge's card.                                                        |
| `You have no access to the agents registry, which <name> needs. Ask your administrator.`                                        | Your identity provider groups give you no role in the registry.                                           |
| `<name> is unavailable.`                                                                                                        | The agent or the bridge cannot be used (see [troubleshooting](OPERATIONS.md#agents-as-tools-the-bridge)). |
| `<name> is temporarily unavailable. Try again later.`                                                                           | A passing failure of the registry, its rate limit included.                                               |
| `<name> refused the call (HTTP <status>).`                                                                                      | The agent answered with an HTTP status that refuses the request.                                          |
| `<name> did not accept the token mcp-registry got for you from the agents registry. Try again later or ask your administrator.` | The agent answered 401 twice.                                                                             |
| `<name> asked for more input, which this gateway cannot pass on.`                                                               | The agent's task wants input or authorisation.                                                            |

The quota and timeout texts are those of other servers. A tool outside your access is `not found`, as everywhere. The `traceparent` of an MCP client is not forwarded to an agent: the gateway starts a trace per call (`txn`) and records the client's trace beside it in the call log.

## Protocol versions at `/mcp`

`/mcp` serves both eras of the protocol on one address: the classic handshake (`initialize`, revisions `2024-11-05` to `2025-11-25`) and the stateless revision `2026-07-28` (`server/discover`, the per-request `_meta` envelope with the `MCP-Protocol-Version` and `Mcp-Method` headers). An agent needs no setting for either.

- JSON-RPC batches are served only to clients of a revision that still had them: a batch sent with `MCP-Protocol-Version: 2025-06-18` or a later revision is refused with HTTP 400 and `-32600`, as those revisions removed batches. Without the header (the specification then assumes `2025-03-26`) batches work as before.
- An `initialize` with invalid parameters is answered `-32602` (Invalid params).
- `subscriptions/listen` (`2026-07-28`) is acknowledged with an empty filter and completed at once in one event stream: the list of tools never changes, so there is nothing to notify. A client that sees the completion does not need to reconnect.
- `io.modelcontextprotocol/logLevel` is accepted when it names a log level and ignored (the gateway sends no log notifications); any other value is refused with `-32602`. Other `_meta` keys are ignored.
- An upstream tool that asks for the person's input (MCP `2026-07-28` multi round-trip requests: elicitation, sampling, roots) is relayed to an agent that speaks `2026-07-28` and declared that capability: `call_tool` answers `resultType: input_required` with the upstream's `inputRequests` and a `requestState`, and the agent retries `call_tool` with its `inputResponses` and that `requestState`. The `requestState` is the gateway's own, sealed with `SECRETS_KEY` and bound to the person, the token, the tool and its arguments; it lasts 10 minutes from the first round, and an exchange relays at most 10 input requests, then stops. Each round is one call in the call log and counts against the daily limit. An agent on a classic revision, or one that did not declare the capability asked for, gets a tool error instead; so does any agent when the upstream speaks a classic revision.
- Long-running upstream tools as tasks (the MCP `2026-07-28` extension `io.modelcontextprotocol/tasks`, which `server/discover` advertises): an agent that speaks `2026-07-28` and declares the extension on its `call_tool` request may get a task instead of a result, under a `taskId` of the gateway's own (sealed with `SECRETS_KEY`, bound to the person, valid for the upstream's `ttlMs` and at most 7 days), and follows it with `tasks/get`, `tasks/update` and `tasks/cancel`; the gateway checks the person's access to the tool again on each of them and sends the upstream its own id. The call log has a row `task` for the call and one per `tasks/get` that finds the task ended (`ok`, `upstream_error` or `cancelled`); task requests spend no daily limit but count against `MCP_MAX_CONCURRENT_PER_USER`.
- `call_tool` checks the arguments against the tool's `inputSchema` before calling the upstream (JSON Schema 2020-12, 2019-09 or draft-07, read from `$schema`). The check is advisory, since the upstream validates too: a schema with a remote `$ref`, a cyclic reference or an oversized body is not enforced, and the arguments go to the upstream unchecked.

## Skills at `/mcp`

From 3.0.0 the gateway also keeps skills (a `SKILL.md` with its files) and subagents, in folders, and gives an agent the skills it may see. `tools/list` names seven tools: the four meta-tools and then

- `search_skills` (`query`, optional `limit` 1 to 25 and `folders`): the skills that match, best first, with their slug, name, description, folder and score;
- `list_folders`: the active folders the person sees, with their number of skills;
- `get_skill` (`slug`, optional `path`): the skill's `SKILL.md` and the list of its other files, or one of those files. A skill that does not exist and one the person may not see get the same answer, `Skill "<slug>" not found.`

The instructions gain one paragraph telling the agent to search for a skill before a task that needs specialized knowledge. A subagent is never served over MCP, and only the published version of a skill is: a version waiting for review never reaches an agent.

**MCP Skills Extension (SEP-2640).** `initialize` and `server/discover` declare the capability `resources` (`listChanged: false`) and the extension `io.modelcontextprotocol/skills`, and `/mcp` serves `skills/list`, `skills/get`, `resources/list`, `resources/templates/list` (always empty) and `resources/read`, in both protocol eras.

- A skill's file is `skill://<folder>/<slug>/<path>`, each path segment percent-encoded; the skill itself is named by its `SKILL.md` (`skill://general/deploy-docker/SKILL.md`). Only that exact spelling names the file.
- A skill entry is `{uri, frontmatter, resources: [{uri, digest, size}]}` with every file of the published version (`SKILL.md` included) and its `digest` `sha256:` followed by 64 lower-case hex digits, so a client can cache files and fetch only what changed.
- `skills/list` and `resources/list` (pages of 50, `nextCursor`) give the person's **skill set**: the required baselines, the default baselines the person has not hidden and the skills and folders they subscribed to, limited to what they may see (an admin sets baselines; a person manages subscriptions and hidden skills in the web UI or through `/api/skill-set`). Never the whole catalog. A cursor counts positions, so a set that changes between two pages may skip or repeat an entry.
- `skills/get` and `resources/read` serve any skill the person may see, in their set or not. An unknown or hidden skill is `-32602` (`Unknown skill`, `Resource not found`), the same answer for both. Under `2026-07-28` the `Mcp-Name` header of `resources/read` must be its `params.uri`.

**Frontmatter, for authors.** `SKILL.md` starts with a `---` block of YAML: `name` (equal to the skill's slug: lower-case words joined by dashes, at most 64 characters) and `description` (non-blank, at most 1024 characters) are required, and other keys are kept and served in `frontmatter`. Keys must be strings, a key may not repeat and the YAML merge key `<<` is refused; anchors and aliases are followed (at most 10 000 nodes). Values are stored as JSON: numbers come back as numbers, booleans as booleans, and dates (or any other YAML value JSON has no type for) as text, as they were written. `skills/list` and `skills/get` serve that decoded JSON, not the frontmatter text, so `updated: 2026-01-02` arrives as the string `"2026-01-02"`; a host that checks the frontmatter strictly against SEP-2640 may refuse such a skill, so keep extra keys to strings, numbers, booleans and lists when the skill must load everywhere.

## Protocol versions towards upstream servers

The gateway speaks MCP revision `2026-07-28` to upstream servers, and the classic revisions `2025-11-25`, `2025-06-18`, `2025-03-26`, `2024-11-05` and `2024-10-07` as before; agents may use either era against the gateway's own `/mcp`. Nothing is configured: the gateway asks the upstream with a `server/discover` request at every synchronisation and uses the newest era it answers in (a server that does not know the request is spoken to the classic way). The era found is remembered per upstream URL for calls, and when a call meets a refusal that shows the server changed, the gateway probes again once and carries on in the era it then finds. Gitea, YouTrack, Grafana and Coolify, for example, answer in the new era; Gitea and Grafana keep serving the classic one too.

An admin sees the version in use on the server's page, in the row **MCP protocol**, once a synchronisation has found it. A server that lists no revision the gateway knows fails its synchronisation with `the server supports no MCP version the gateway knows (server: <versions>)` (audit `server.sync` `error: unsupported_protocol`); its tools stay as they were.

In the new era the gateway sets the headers `MCP-Protocol-Version`, `Mcp-Method`, `Mcp-Name` and `Mcp-Param-*` itself, and its values win over an auth header of the same name. A server whose auth header is named `Mcp-Method`, `Mcp-Name` or `Mcp-Param-*` therefore loses that credential header towards a new-era upstream: edit the server and give the header another name (the names are refused for new servers and for edits that change the header). A tool whose schema carries an invalid `x-mcp-header` annotation is left out of the catalog in the new era, and the synchronisation lists it as skipped.

**Tool-list changes.** When an upstream announces `tools.listChanged` at a synchronisation, the replica that leads keeps one change stream open to it (`subscriptions/listen` in the new era, the session's event stream in the classic one) and synchronises the server about 10 seconds after the upstream reports a change, so new or changed tools appear without waiting for `SYNC_INTERVAL_HOURS` or pressing Sync. The synchronisation is the scheduler's (audit `server.sync` with `via: scheduler`, written only when something changed); its `catalog sync` log record carries `via: list_changed`. An upstream that refuses the credential, answers 401 or offers no stream is not watched until its next successful synchronisation; a broken stream is reopened after 5 seconds, doubling to 5 minutes, and once a reopened stream is up the server is synchronised once, since the upstream does not announce what changed while no stream was open (a redeploy). Every edit reopens the stream once, and so does a synchronisation that changes the administrator whose credential the stream uses; a synchronisation that changes nothing the stream depends on keeps it open. `UPSTREAM_WATCH=off` turns it off.

**Trace context.** An agent that sends a W3C trace context (`traceparent` and `tracestate`, in the `params._meta` of a request (either era) or as HTTP headers) has it forwarded to the upstream of its `call_tool`: as headers in both eras and in `_meta` in the new one. `baggage` is never forwarded, an invalid `traceparent` is dropped, and a synchronisation sends none. The access log record of the request and the records of a failed call name its `traceId`. `traceparent`, `tracestate` and `baggage` cannot be chosen as a server's auth header name.
