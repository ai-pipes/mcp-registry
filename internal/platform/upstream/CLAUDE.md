# Upstream MCP client

Implements `kernel.UpstreamClient` and `kernel.UpstreamWatcher`; the only importer of the MCP Go SDK. The process has ONE client, shared by catalog and gateway.

## Two protocol eras

- Modern is MCP `2026-07-28` (stateless, `server/discover`, `_meta`); legacy is everything before (`initialize`, sessions). One `server/discover` probe detects the era. A sync always probes; a call uses the era cached for the URL, else the version stored by the last sync, else probes. A call never writes the database.
- Falling back to legacy needs evidence: a 5xx, a 429 or no answer at all is a transport failure and caches nothing.
- **Re-probe** at most once per operation, and only for an era that was assumed. The request is sent again only when it was refused before execution, so a call is never executed twice. The codes that trigger it (`-32000` and `-32600` with a 400) are what the TypeScript and Python SDKs' legacy servers answer to a modern request.
- The body of a 4xx is read (bounded) because the SDK replaces a plain refusal with an error of its own; a 5xx or 429 body is never read, since a stalled one would hold the call.
- In the modern era the protocol's headers win over a server's configured auth header of the same name. That is why the catalog reserves those names.
- `noRetries` is -1: the SDK reads 0 as its default of 5.
- A trace context (`traceparent`, `tracestate`) is forwarded as that of the gateway's own span. Without one (tracing off) a call forwards the agent's and a sync nothing: a sync never sends an agent's bare context, nor its `tracestate` beside the span's `traceparent`. `baggage` never. The requests that set a change stream up follow the rule of a sync.
- Change streams (`WatchTools`) are bounded only while they are set up; afterwards only each event's size is.

## Connections

- One `http.Transport` per exact upstream URL, never shared between URLs. Different people's requests follow each other on one connection, so an upstream that authenticates the connection (NTLM-style) is not supported.
- **HTTP/1.1 only, and ALPN must offer exactly `http/1.1`.** Over HTTP/2 every call to an upstream would ride one TCP connection: one silently dead connection would time out all of them. Cloning `http.DefaultTransport`'s TLS configuration offers `h2` and broke every operation behind Coolify's proxy (2.6.0, fixed in 2.6.1); offering no ALPN breaks `tailscale serve`.
- Idle connections are closed after 4 s because Node servers close them after 5 s: a POST written on a connection being closed fails with an EOF nobody retries. A sweep closes idle ones about once a minute, so DNS changes are picked up.
- `TCP_USER_TIMEOUT` (Linux) fails a request on a silently dropped connection after about 30 s; keep-alive does not probe while data is unacknowledged. It does not limit a slow upstream.
- The end of an operation waits up to 10 ms for its response bodies: the SDK returns before it has drained an SSE answer, and cancelling at once made every such connection unusable.
- A legacy session the upstream opened is ended with one background `DELETE`, never waited for by the call, never sent once `Close` has begun.
- Limits: one timeout per operation, response bytes counted as a stream, no redirects. Error messages never contain a body or a credential.

## Findings the auth modes rest on

Gitea and YouTrack accept a different person's bearer token on every request to one process, take OAuth tokens and PATs in the same header, and answer an invalid one with 401. `tools/list` does not depend on the user there, so syncing with an administrator's credential is correct.
