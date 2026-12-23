# connections

A person's credentials for a server: OAuth tokens or a PAT, only sealed. Schema `connections.*`. A connection is `ready` or `expired`; no row means `needs_connection`.

## Where a credential may go

- **Fingerprint** (`domain/fingerprint.go`): upstream URL, auth kind, authorize and token URL, client id, i.e. everywhere a token or code is sent. It is stored with the connection and must stay **byte for byte stable**: one different byte expires every stored connection. If an admin changes one of these fields, the token is never sent to the new place; people reconnect.
- **`ResolveForSending` is the only way to get a secret that will be sent.** It takes the server configuration the caller read, so a change in between answers `unavailable` instead of leaking the secret.
- The client secret is read together with the configuration it belongs to, in one read.
- The revoke URL of the time of issue is stored apart: a grant is revoked only there, and only if it still equals the current one.

## Renewal (`renewUnderLock`)

- Single-flight per person, server and fingerprint in the process, a row lock across replicas, in three steps: decide under a short lock, ask the provider with **no lock and no database connection held**, write under a second short lock.
- A row that changed meanwhile wins and this answer is dropped. Exception: with one-time refresh tokens, the replica that got `invalid_grant` may settle first and expire the row; the winner's success revives it.
- Accepted: two replicas may both send the same refresh token. The windows where a rotated token can be lost (answer cut off, a failed write, a killed process) cost a reconnect.
- Under `WithLock` touch only that row: read configuration and secrets before it, and write audit records on its transaction.
- Only an answer that really rejects the grant expires a connection. Network errors, 5xx and a refused client (the gateway's fault, not the person's) store nothing; a still valid access token is used while the provider is down.
- After an upstream 401 a PAT expires at once; an OAuth connection only when a freshly renewed token is refused too.

## Connecting

- **Callback without a session:** the cookie is `SameSite=Strict`, so a browser coming from a provider on another site does not bring it. The callback then answers once with a page of ours that opens it again (`resumed=1`), and that navigation carries the cookie. The first pass spends nothing (Firefox may send it twice); any answer to `resumed` is final. The cookie stays Strict.
- A provider may refuse with HTTP 200 and an `error` in the body (GitHub); its `bad_refresh_token` ends the connection like `invalid_grant`. A refused exchange is logged with a label from a fixed list, never the provider's text.
- A pending attempt is consumed only by its starter; a stranger's callback leaves it for them.
- An administrator may connect a service account: the account is the principal, the admin the actor, and only that admin can complete it.
- **A disabled person keeps no connection.** The person is checked right before the write and right after its commit, and the `identity.user_disabled` handler deletes the rest. Times come from the database's clock (`created_at`), so a replica's clock or a late event does not matter. One accepted window: disable, then enable, both between the first check and the second.
- When a connection is not kept, the grant just issued is revoked.

## OAuth client (`infra/oauth_client.go`)

Hand-written on `net/http`, no discovery, no `golang.org/x/oauth2`: the encoding of the Basic header and the classification of token answers must match what earlier releases did, and no Go library reproduces them. Its tests pin every class of answer. Gitea keeps an old refresh token working by default; Hub reuses the same one and issues it only with `access_type=offline`.
