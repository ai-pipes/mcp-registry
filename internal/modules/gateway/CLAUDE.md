# gateway

`/mcp`, the four meta-tools, `call_tool`, quotas and the call log. Schema `gateway.*`.

## `/mcp` handler (`http`)

- A hand-written JSON-RPC handler, no MCP SDK on the server side: the SDK could not reproduce capabilities, error bodies and results byte for byte. It serves both protocol eras on one address (classic `initialize` and the 2026-07-28 envelope). `testdata/reference` holds recorded answers as regression data; `acceptedDifferences` lists what differs on purpose.
- Guards in order: body limit -> Host -> Origin -> bearer token -> handler.
- The tool set and schemas never depend on the catalog, and `tools/list` plus `instructions` stay under 8000 characters: that budget is the reason for meta-tools.
- Keys are read by exact name, last duplicate wins. Batches are refused from protocol revision 2025-06-18 on, served before it and without a version header.
- `subscriptions/listen` is acknowledged with an empty filter and completed: the gateway sends no change notifications.
- **Extensions** (`extensions.go`): another module adds tools and methods through `MCPExtension`, whose types are standard library and `identity` only, so the module does not import the gateway. The constructor panics on a name taken twice. Without an extension every answer stays byte-identical.
- Unexpected errors are `Internal error.` to the agent, logged without arguments.

## `call_tool` (`app/calltool.go`)

- Order: may the person use the tool now -> arguments against the schema -> calls in flight -> credentials -> daily limit -> one upstream call. Credentials come before the quota, so an unconnected service spends none. Hidden, removed, disabled and forbidden give the same `not_found`.
- Arguments are forwarded as the bytes the agent sent, duplicate keys and number spelling included.
- The result is projected to `content`, an object `structuredContent` and `isError`; everything else, `_meta` included, is dropped.
- Upstream 401: an OAuth credential is renewed and the call retried once; a second 401 expires the connection. If the renewal returns the very secret that was rejected, it is not sent again and nothing expires (owner decision): the answer is "unavailable".
- The call and its log row are detached from the request: a client that leaves changes neither. A failed log write never changes the answer.
- The call log has no column for arguments or results, on purpose.
- The argument validator is **advisory** (the upstream validates too): a schema that is too large, recursive, uses `pattern`-like keywords or an unknown dialect is partly or wholly not enforced rather than risk the server's CPU. Its messages never repeat an argument's value or key.

## A person's own calls (`GET /api/usage`)

- Only for a session, never for a token, and with no way to name another person: an agent must not read what a person's other agents did.
- What an outcome counts as is `CallOutcome.Kind` in `domain`; the queries only take its lists. An interim record (`input_required`, `task`) is no call in the numbers, yet it makes `hasCalls` true: the agent has reached the gateway, which is all the guide on Home asks.
- Home asks every few seconds while a new person waits for the first call, so a person without calls must stay cheap on a full log. The index of 0031 does that only with a plan made for that person (`pg_usage.go`).

## Everyone's calls (`GET /api/calls/summary`, `GET /api/calls/failing`)

- For administrators with a session. Two requests, because Home asks only for the failing servers and must not count a week for them.
- When a server is failing is `ServerDay.Failing` in `domain`; the SQL only counts. A refusal of the gateway (`denied:*`) does not count against a server, though the week shows it. A `transport_error` always does, also when the call never left the gateway: the shared secret is not set, the credential is unavailable, the gateway itself failed. "Failing" has two limits because an ordinary "no such issue" is an `upstream_error` too.
- The log knows names, not states: a failing server may have been disabled or removed since, and a caller may be gone. Whoever shows them compares with the catalog and the people.

## Relays (2026-07-28)

- **Input requests and tasks** of an upstream are relayed only to an agent that declared the capability. The upstream's `requestState` or task id never reaches the agent in the clear: it gets an envelope sealed with `SECRETS_KEY`, bound to the person (input: also to the token, the tool and the arguments) and with an expiry. The gateway keeps no state for either.
- Every round of input is one log row and one unit of quota, at most 10 rounds. Task requests spend no quota; each fetch of a finished task writes a row.
- A classic upstream's result is projected whatever its `resultType` says.

## Limits

- The daily limit is one atomic upsert per UTC day in Postgres. The cap on calls in flight is per process.
