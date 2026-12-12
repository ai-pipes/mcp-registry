# mcp-registry

[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/ai-pipes/mcp-registry/badge)](https://scorecard.dev/viewer/?uri=github.com/ai-pipes/mcp-registry)

A self-hosted MCP gateway: one MCP endpoint for your AI agents (Claude Code and other MCP clients) in front of all the MCP servers your team uses.

## Quick start

You need Docker with Compose. Run this in an empty directory. Compose also reads a `.env` file from the directory it runs in, so settings left there by another project would apply.

```sh
curl -fsSL https://raw.githubusercontent.com/ai-pipes/mcp-registry/v2.6.0/quickstart.compose.yml | docker compose -f - up -d
```

This starts the gateway and Postgres with no `.env` and no identity provider. The secrets key and the database password are generated into a Docker volume, and the port is published on `127.0.0.1` only, so the gateway is reachable from this machine at <http://localhost:3000>. On a remote machine, forward the port with `ssh -L 3000:localhost:3000 <host>` and open the link on your own machine; it works as is, because `PUBLIC_URL` is `http://localhost:3000`. To expose the gateway for real, see [Production setup](#production-setup).

On the first start the gateway creates the admin `local-admin` and logs a one-time sign-in link. Print it:

```sh
docker compose -p mcp-registry logs app | grep "one-time link"
```

If it prints nothing, wait a few seconds and run it again: the link is logged after the database migrations.

The link is in the `url` field of the log record and looks like `http://localhost:3000/login#link=ll_...`. Open it within 15 minutes; the page asks for one click on **Sign in with the link**, then you are signed in as an admin. The link works once.

- **Port 3000 is taken.** Set `PORT` on the `docker compose` side of the command, for example:

  ```sh
  curl -fsSL https://raw.githubusercontent.com/ai-pipes/mcp-registry/v2.6.0/quickstart.compose.yml | PORT=8080 docker compose -f - up -d
  ```

  The sign-in link then points to that port. Settings are not remembered between commands: repeat `PORT` whenever you run `up` again.

- **Safari** does not accept the `Secure` session cookie on plain `http://localhost`. Use another browser, or start with `COOKIE_SECURE=false` (same place as `PORT`).
- **A new link**, if the first one expired or was used by mistake:

  ```sh
  docker compose -p mcp-registry exec app mcp-registry login-link local-admin
  ```

  Until `local-admin` has signed in once, every start also logs a new link.

To stop the gateway, run `docker compose -p mcp-registry down`; your data stays in the volumes, and running the quick-start command again starts it with the same data. `docker compose -p mcp-registry down -v` also deletes the volumes: the database and the generated secrets key are gone for good.

The quick start is for trying the gateway and for a single machine. For a permanent installation behind HTTPS with your own identity provider, see [Production setup](#production-setup).

## Add your first server

The example uses [DeepWiki](https://deepwiki.com), a public MCP server for questions about GitHub repositories. It needs no key. It is a third-party service: the questions your agent asks through it are sent to that server and leave your machine. Any other MCP server that speaks Streamable HTTP is added the same way (see [Adding upstream servers](#adding-upstream-servers) for the ones that need credentials).

1. In the web UI, open **Servers** under Administration and press **Add server**.
2. Fill in the form. The slug is the prefix of the tool names (`deepwiki.ask_wiki_question`) and cannot be changed later.

   | Field         | Value                                                  |
   | ------------- | ------------------------------------------------------ |
   | Slug          | `deepwiki`                                             |
   | Name          | `DeepWiki`                                             |
   | Description   | `Documentation and Q&A for public GitHub repositories` |
   | URL           | `https://mcp.deepwiki.com/mcp`                         |
   | Authorization | No authorization                                       |
   | Access        | Everyone                                               |

   Leave the call timeout and the daily limit as they are, and press **Save**.

3. The gateway creates the server and reads its tools at once. The server page lists them, and **Catalog** shows the same three as of writing: `deepwiki.ask_wiki_question`, `deepwiki.read_wiki_contents` and `deepwiki.read_wiki_structure`. If no tools appear, the server page shows the **Last sync error**; fix the cause (for example the URL) and press **Sync now**. The gateway then re-reads this server's tool list on its sync schedule (every 6 hours by default) until the server is disabled.

![The form for a new server filled in with the DeepWiki values](.github/assets/server-form.png)

![The catalog listing the three DeepWiki tools](.github/assets/catalog.png)

## Connect an agent

1. Open **Tokens**, press **Create token**, give it a name such as `laptop`, press **Create** and copy the command from the dialog. The token is shown once.
2. Run the command. It registers the gateway in Claude Code:

   ```sh
   claude mcp add --transport http mcp-registry http://localhost:3000/mcp \
     --header "Authorization: Bearer sk_..."
   ```

   Claude Code registers it for the current directory only: start `claude` in the same directory, or add `--scope user` to the command to make the gateway available in every project.

![The new token dialog: the token field and the start of the claude mcp add command, with the token replaced by a placeholder](.github/assets/connect-agent.png)

Other MCP clients work the same way: the endpoint is `<your URL>/mcp` and the token goes in an `Authorization: Bearer` header. A client that supports MCP's OAuth sign-in needs no token at all: register the address without the header and the client opens the gateway's sign-in and consent page in your browser (see [Sign in from an MCP client](#sign-in-from-an-mcp-client-oauth)). The agent sees four tools, whatever the catalog holds: `list_servers`, `search_tools`, `describe_tool` and `call_tool` (see [How it works](#how-it-works)).

Now ask the agent something that needs the server:

> Using the gateway, ask DeepWiki how routing works in the `honojs/hono` repository.

The agent typically makes three calls (it may call `list_servers` first):

1. `search_tools` with a short description such as "ask a question about a GitHub repository". It returns `deepwiki.ask_wiki_question` first.
2. `describe_tool` for `deepwiki.ask_wiki_question`, which returns its description and input schema (`repoName` and `question`).
3. `call_tool` for `deepwiki.ask_wiki_question` with `repoName` `honojs/hono` and the question. The gateway forwards the call to DeepWiki and returns its answer unchanged.

The call log in **Call log** (admins) shows who called which tool, the outcome and the duration, never the arguments or the results.

## About

Instead of loading hundreds of upstream tools into the agent's context, the gateway exposes four meta-tools. The agent searches for the tool it needs, reads its schema, and calls it through the gateway. Each call is made on behalf of the person: with their own OAuth token or personal access token for that service, or with a shared server secret that never leaves the gateway.

**Who it is for.** Individuals and small teams who run their own services (Gitea, YouTrack, internal tools) inside their own network and want one place to manage MCP access. It is a single container plus Postgres. It is **not** an enterprise product: no multi-tenancy, no HA clustering, no fine-grained RBAC beyond "member / admin / server visible to groups".

## How it works

```mermaid
flowchart LR
  A[Claude Code<br/>Bearer sk_...] -->|/mcp| G[mcp-registry]
  B[Browser] -->|OIDC or<br/>one-time link| G
  G -->|person's OAuth token / PAT<br/>or shared secret| U1[Gitea MCP]
  G --> U2[YouTrack MCP]
  G --> U3[Other MCP servers]
  G --- DB[(Postgres + pgvector)]
```

The agent sees exactly four tools, whatever the catalog contains:

| Tool            | What it does                                                                                  |
| --------------- | --------------------------------------------------------------------------------------------- |
| `list_servers`  | Servers the person may use, and whether they still need to connect an account (with a link).  |
| `search_tools`  | Hybrid search (full-text + vector) over tool descriptions; returns `<server>.<tool>` refs.    |
| `describe_tool` | Full description and `inputSchema` of one tool.                                               |
| `call_tool`     | Calls the upstream tool with the person's credentials; the upstream result is returned as is. |

Search returns an empty list when nothing is relevant enough, rather than padding results with near misses.

## Features

- UI login through any OIDC provider that can put the person's groups or roles into a claim of the ID token or UserInfo, or, with no provider, through one-time sign-in links; no passwords stored.
- Personal API tokens (`sk_...`) for `/mcp`; the UI shows a ready-to-paste `claude mcp add` command.
- MCP clients can also sign in without a token: the gateway is the OAuth 2.1 authorization server of its own `/mcp` (dynamic client registration, PKCE, a consent page, rotating refresh tokens).
- Server catalog: add upstream MCP servers, restrict them to groups, hide individual tools, set per-call timeouts and per-person daily limits.
- Per-user credentials: OAuth 2.0 (Authorization Code + PKCE, automatic refresh) or personal access tokens; or one shared secret per server.
- Secrets encrypted at rest with AES-256-GCM; key rotation without downtime.
- Catalog synchronisation with upstream every 6 hours (configurable) and on demand.
- Local embeddings (`multilingual-e5-small`, baked into the image; no external service, works offline). An OpenAI-compatible embeddings API can be used instead.
- Call log (who, which tool, outcome, duration; never arguments or results), audit log of admin actions.
- Strict CSP web UI (`default-src 'self'`, no inline scripts or styles).

## Production setup

This is the permanent installation: your own `.env`, a TLS-terminating reverse proxy and, if you want, your own OIDC provider. Plan upgrades with [Versioning and upgrades](#versioning-and-upgrades), and read [SECURITY.md](SECURITY.md) before exposing the gateway beyond localhost. The `quickstart.compose.yml` file can also be saved and kept as a permanent installation; see its header comment and [SECURITY.md](SECURITY.md#quick-start-compose-file).

Requirements: Docker with Compose, and (for anything beyond localhost) a TLS-terminating reverse proxy in front of the gateway.

```sh
git clone https://github.com/ai-pipes/mcp-registry.git && cd mcp-registry
cp .env.example .env
```

Edit `.env`:

```sh
PUBLIC_URL=https://mcp.example.com
TRUST_PROXY=true                       # behind a reverse proxy
POSTGRES_PASSWORD=$(openssl rand -base64 32)
SECRETS_KEY=$(openssl rand -base64 32) # back this up: without it stored secrets are lost
# Optional: sign in through your OIDC provider. Set all three or none (see "First admin").
OIDC_ISSUER=https://id.example.com
OIDC_CLIENT_ID=...
OIDC_CLIENT_SECRET=...
```

(Generate the values with `openssl rand -base64 32` and paste them in; `.env` does not run shell commands.)

Start it:

```sh
docker compose up -d --build
curl http://localhost:3000/healthz   # ok
```

The port stays closed until the embedding model is loaded (a couple of seconds, at most 2 minutes), so `curl` right after `up` can be refused. Wait until `docker compose ps` shows the app as `healthy`, or retry.

Compose runs the app and `pgvector/pgvector:pg17` (pinned by the digest of its multi-arch index, so every start runs the same Postgres image; Dependabot proposes new digests); Postgres is not published. Migrations run on startup. A prebuilt image is published to `ghcr.io/ai-pipes/mcp-registry` for tagged releases.

Both compose files (`docker-compose.yml` and `quickstart.compose.yml`) harden the containers:

- **app**: `read_only: true` (the server keeps its state in Postgres and logs to stdout; nothing it runs, the embedding model included, writes to its filesystem, so there is no `tmpfs`), `cap_drop: [ALL]` (it runs as uid 1000 and listens on port 3000, which needs no capability) and `no-new-privileges:true` (no setuid binary can raise a process's privileges; the image also strips the setuid bits). A compromised process cannot change the image's files, plant something that survives a restart in the container, or gain root.
- **db**: `no-new-privileges:true`. Postgres keeps its capabilities and a writable filesystem: its entrypoint takes ownership of the data directory and drops from root to `postgres`, and the server writes `/var/run/postgresql`.
- **init** (quick start only): `cap_drop: [ALL]` and `no-new-privileges:true`. It runs as root in a volume root owns, so writing and `chmod`-ing its own files needs no capability.

If you add mounts of your own to the app (for example a file to read with `create-server --json`), mount them read-only; pass a file to the CLI on stdin instead (`--json /dev/stdin`, see [A server with a shared key](#a-server-with-a-shared-key-shared_secret)).

### Kubernetes (Helm)

From 2.3.0 a Helm chart is published next to the image, as the OCI artifact `oci://ghcr.io/ai-pipes/charts/mcp-registry`; its version is the gateway's (`2.3.0` installs image `2.3.0`). The database is not part of it: bring Postgres with the [pgvector](https://github.com/pgvector/pgvector) extension (the gateway runs `create extension vector` in its first migration, so the role needs the right to create it, or create it beforehand).

1. A Secret with the secrets key and the database password (and, for OIDC, the client secret; for the enterprise image, the licence key). The chart mounts it read-only at `/run/secrets/mcp-registry` and the gateway reads the files (`SECRETS_KEY_FILE`, `PGPASSWORD_FILE`, `OIDC_CLIENT_SECRET_FILE`, `LICENSE_KEY_FILE`); no secret goes into the pod's environment. Back the key up together with the database.

   ```sh
   kubectl create namespace mcp
   kubectl -n mcp create secret generic mcp-registry-secrets \
     --from-literal=secrets-key="$(openssl rand -base64 32)" \
     --from-literal=pg-password='<the database password>'
   ```

2. Install, with the address people use and the database URL **without** its password:

   ```sh
   helm install mcp-registry oci://ghcr.io/ai-pipes/charts/mcp-registry --version 2.3.0 -n mcp \
     --set publicUrl=https://mcp.example.com \
     --set database.url='postgres://mcp@postgres.db.svc:5432/mcp?sslmode=require' \
     --set existingSecret=mcp-registry-secrets \
     --set env.TRUST_PROXY=true \
     --set ingress.enabled=true --set ingress.className=nginx --set 'ingress.hosts[0]=mcp.example.com'
   ```

   `publicUrl`, `database.url` and `existingSecret` are required (the values schema refuses an install without them, a password in the URL, and secrets or the variables the chart sets in `env`). Every other setting of [Configuration](#configuration) goes under `env` by its variable name; OIDC is `oidc.enabled`, `oidc.issuer`, `oidc.clientId` plus the Secret's key `oidc-client-secret`; the enterprise image (`image.repository=ghcr.io/ai-pipes/mcp-registry-ee`) gets its licence key with `license.enabled=true` plus the Secret's key `license-key` (`LICENSE_KEY` and `LICENSE_KEY_FILE` are refused in `env`). All values: [deploy/helm/mcp-registry/README.md](deploy/helm/mcp-registry/README.md).

3. Without OIDC the first start logs a sign-in link for `local-admin`: `kubectl -n mcp logs deploy/mcp-registry | grep "one-time link"`, or a new one with `kubectl -n mcp exec deploy/mcp-registry -- mcp-registry login-link local-admin`. Every [CLI](#cli) command runs the same way through `kubectl exec`.

What the chart sets up:

- **One replica.** The chart runs one replica, so there is no `replicaCount` (the server itself runs several, see [Running several replicas](#running-several-replicas); several replicas in the chart are planned for the enterprise edition). Updates roll out with `maxSurge: 1`, `maxUnavailable: 0`: the new pod becomes ready (migrations are additive and run under a lock) before the old one goes.
- **Probes:** a `startupProbe` on `/livez` that allows 180 s (the port opens only after the migrations and the model load), then a `livenessProbe` on `/livez` and a `readinessProbe` on `/readyz` (see [Probes](#probes)). Before the server gets `SIGTERM` the pod waits 5 s (`preStop`), so the Service has taken it out of its endpoints when the server closes its port; `terminationGracePeriodSeconds` is 20.
- **Hardening:** uid and gid 1000, `runAsNonRoot`, seccomp `RuntimeDefault`, read-only root filesystem, no privilege escalation, every capability dropped, no service account token mounted.
- **Metrics** (`metrics.enabled`): `METRICS_PORT=9464` on the Service's port `metrics`, never routed by the Ingress; `metrics.serviceMonitor.enabled` adds a ServiceMonitor for the Prometheus Operator. The chart refuses metrics on a `NodePort` or `LoadBalancer` Service, since `/metrics` has no authentication.

Check the chart's signature before installing (keyless cosign, as for [the image](#verifying-the-image)):

```bash
cosign verify ghcr.io/ai-pipes/charts/mcp-registry:2.3.0 \
  --certificate-identity-regexp '^https://github.com/ai-pipes/mcp-registry/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Upgrading is `helm upgrade` with the new `--version` after the backup of [Upgrading](#upgrading) (`pg_dump` of your database and the Secret's `secrets-key`). Rotating `SECRETS_KEY` is not covered by the chart in 2.3.0: the old key (`SECRETS_KEY_OLD`) has no file form yet, and the chart passes no secret through the environment.

### Running several replicas

The server can run as several processes on one database (from 2.6.0). Put them behind one address with any load balancer; no sticky sessions are needed, because `/mcp` keeps no state between requests (there is no MCP session id) and a session cookie works on every replica. The chart installs one replica; several replicas in the chart are planned for the enterprise edition, so until then you bring your own manifests.

- **Shared by every replica** (kept in Postgres): sessions, API and OAuth tokens, connections, daily limits, the call log, the outbox, and the limits on failed attempts: failed `sk_` and `oat_` tokens at `/mcp` (30 per minute per address), failed sign-in links (10 per minute) and failed requests to `/oauth/token` (30 per minute). One address meets one limit whichever replica answers, and a lock (60 s) survives a restart.
- **Per replica** (multiply by the number of replicas): `MCP_MAX_CONCURRENT_PER_USER`, the limit on `/oauth/register` (20 per minute per address), the cap on audited failed callbacks and token locks, and the metrics (scrape every replica). Every replica also loads the local embedding model (roughly half a gigabyte of memory per replica).
- **One leader.** The scheduled jobs (catalog sync, retention), the outbox's repair sweeps and the first-start work (the `local-admin` sign-in link, the licence record, start-up warnings) run on one replica at a time, the leader. It holds a lease in the database (`platform.leases`): renewed every 5 seconds, taken over by another replica 15 seconds after the last renewal. A replica that stops cleanly releases it, so the next leader takes over within about 5 seconds; a killed one is replaced within about 20 (its lease lapses 15 seconds after the last renewal, and the others try every 5 seconds). The leader keeps renewing while it loads the model, so a slow start does not hand the lease over. The metric `mcp_registry_lease_held{name="leader"}` is 1 on the leader and 0 elsewhere. A new leader starts the jobs from scratch, so every change of leader costs one full catalog sync. The first-start work runs once per process, on its first lead, so a replica that starts while another leads logs its start-up records only when it first leads (an install without OIDC prints its first sign-in link on the replica that leads first; `mcp-registry login-link local-admin` always works).
- **Clocks.** Keep the replicas' clocks synchronised (NTP, as any host or Kubernetes node normally is): the shared limits on failed attempts judge their windows and locks with each replica's own clock against the times stored in the database, so a replica whose clock is off counts windows too short or too long.
- **Start and update.** Migrations run at every start under a database lock: one replica applies them, the others wait. A replica is ready (`/readyz`) only after it has loaded the model, up to 2 minutes, so give the probes the same patience as the chart's. When a replica stops, calls in flight get 5 seconds to finish (`/readyz` fails at once, so the balancer stops sending new ones).
- **Going back.** The migration `0020_replicas.sql` adds the lease and limit tables; after it has run, 2.5.x and 2.4.x refuse the database. Take a dump first (see [Going back](#going-back)).

#### Autoscaling

Size the database before the replicas: every replica opens up to `DB_POOL_MAX` connections (default 10), and the CLI and the migrations need 2 more, so `maxReplicas × DB_POOL_MAX + 2` must not exceed Postgres's `max_connections`. Each replica needs roughly half a gigabyte of memory for the local model and, under load, CPU for search; per-replica limits multiply, so `MCP_MAX_CONCURRENT_PER_USER=8` on four replicas allows up to 32 calls in flight for one person. Use at least two replicas as the minimum (`minReplicas: 2` in a HorizontalPodAutoscaler), scale on CPU, and scale down slowly (a stabilization window of several minutes): a replica that stops cuts off calls that outlast the 5 seconds, and a new one needs up to 2 minutes before it takes traffic.

### Probes

Three probe addresses on the main port, each `GET` (or `HEAD`), answering `text/plain`, none needing a session or a token:

| Address    | Answers                                                                                                                                    | Use it for                                                      |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------- |
| `/healthz` | `ok` 200 when the database answers `select 1` within 1.5 s, else `fail` 503                                                                | Docker's `HEALTHCHECK` (the image's `mcp-registry healthcheck`) |
| `/readyz`  | `ok` 200 when the database answers within 1 s; `fail` 503 when it does not, and from the moment a shutdown begins (before the port closes) | a Kubernetes `readinessProbe`, a load balancer's health check   |
| `/livez`   | always `ok` 200: the process answers HTTP; the database is not asked                                                                       | a Kubernetes `livenessProbe`                                    |

A database outage makes `/readyz` fail (traffic is taken away) but not `/livez`, so an orchestrator does not restart a gateway that only waits for its database. The port opens only after the migrations have run and the embedding model has loaded (at most 2 minutes), so give a `livenessProbe` a `startupProbe` with at least 180 seconds in front of it. Upstream servers are never probed: without them the gateway degrades but stays ready.

**Keep-alive behind a load balancer.** The gateway closes a keep-alive connection after 75 seconds without a request. A balancer or proxy that keeps connections to the gateway open must close idle ones sooner (AWS ALB and nginx default to 60 s), or a request it sends on a connection the gateway is closing fails.

The image runs as uid and gid 1000, has no shell tools beyond Debian's base (no `curl`, no Node) and carries its own `HEALTHCHECK` (`mcp-registry healthcheck`). On `SIGTERM` the server stops taking requests, lets the ones in flight finish and exits within 10 seconds, which is also Docker's default wait before it kills a container: both compose files set `stop_grace_period: 15s`; with `docker run` pass `--stop-timeout 15`. Outbound TLS trusts the system CA store of the image: to trust an internal CA, mount its certificate bundle and point `SSL_CERT_FILE` at it (or mount the certificates into a directory named by `SSL_CERT_DIR`).

### Metrics

Set `METRICS_PORT` (for example `9464`) and the gateway opens a second listener on that port that serves `GET /metrics` in the Prometheus text format. It has no authentication: **never publish it to the internet**. Let Prometheus reach it on an internal network only (neither compose file publishes it; with `docker run`, do not add a `-p` for it unless the host port is firewalled). Every other path on that port is a 404, and the main port does not serve metrics. The listener stops together with the main one.

| Metric                                       | Type      | Labels                                       | Meaning                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| -------------------------------------------- | --------- | -------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `mcp_registry_calls_total`                   | counter   | `server`, `outcome`                          | `call_tool` calls; `outcome` is the call log's (`ok`, `upstream_error`, `timeout`, `transport_error`, `denied:*`)                                                                                                                                                                                                                                                                                                                            |
| `mcp_registry_call_duration_seconds`         | histogram | `server`, `outcome`                          | their duration; buckets 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60 s                                                                                                                                                                                                                                                                                                                                                                        |
| `mcp_registry_upstream_errors_total`         | counter   | `server`, `kind`                             | failed upstream requests of `call_tool` (`kind`: `unauthorized`, `timeout`, `too_large`, `transport`, `rejected`); a retry counts again                                                                                                                                                                                                                                                                                                      |
| `mcp_registry_limiter_hits_total`            | counter   | `limiter`                                    | refusals by a limiter: `token_auth` (failed `sk_` checks per address), `link_login`, `callback_audit` (failed OIDC callbacks past the audited number), `concurrency` (`MCP_MAX_CONCURRENT_PER_USER`), `quota` (a server's daily limit), `oauth_register` (OAuth client registrations per address), `oauth_token` (failed OAuth token requests per address), `scim_auth` (failed bearer checks on `/scim/v2` per address, enterprise edition) |
| `mcp_registry_call_log_write_failures_total` | counter   |                                              | call log rows that could not be written                                                                                                                                                                                                                                                                                                                                                                                                      |
| `mcp_registry_outbox_pending`                | gauge     |                                              | outbox events not delivered yet (read at scrape time, within 1 s; left out of a scrape when the database does not answer)                                                                                                                                                                                                                                                                                                                    |
| `mcp_registry_outbox_oldest_pending_seconds` | gauge     |                                              | age of the oldest of them (0 when none)                                                                                                                                                                                                                                                                                                                                                                                                      |
| `mcp_registry_db_pool_conns`                 | gauge     | `state` (`acquired`, `idle`, `total`, `max`) | the database connection pool                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `mcp_registry_build_info`                    | gauge     | `version`                                    | always 1                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `mcp_registry_lease_held`                    | gauge     | `name` (`leader`)                            | 1 while this replica holds the lease that makes it the leader (see [Running several replicas](#running-several-replicas)), else 0                                                                                                                                                                                                                                                                                                            |

Plus the standard `go_*` and `process_*` series. `server` is the slug of a server found in the catalog, empty when the tool asked for does not exist (so made-up names never add series); no label ever carries a person, a token, an argument or a tool name. The counters are per process and start at zero on every start.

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

The sub is `svc-` plus the name in lower case with every other character turned into `-` (at most 50 characters after `svc-`), so a script can predict it; renaming the bot later keeps the old sub. A second account of the same name is refused (`service_account_exists`). A service account is a member with exactly the groups you give (`--group` may repeat; no login group is added), so it sees the servers open to all and those open to its groups. It never signs in: `login-link` refuses it, an OIDC sign-in with its sub is refused, and `create-user` does not take its sub over. Because it never signs in, `OIDC_MAX_LOGIN_AGE_DAYS` and the suspension after a refused sign-in do not apply to its tokens; they still expire (`API_TOKEN_MAX_DAYS`), and disabling it on the Users page revokes them.

An administrator can do the same in the web UI: the Users page lists service accounts below the people and has a "New service account" button (a name of 1 to 100 characters, groups separated by commas). The account's page edits its groups, creates a token (shown once, like on the Tokens page), lists and revokes its tokens, and disables it. An account created there records the administrator as its owner, for information only: disabling that administrator leaves the account working.

### Local groups

Without an identity provider, or for a team the provider has no group for, keep the group in the gateway. A local group is named `local:` followed by lower-case words joined by dashes (`local:ops`, `local:release-team`; at most 100 characters). Its members (people and service accounts) get its name among their groups, so a server whose access lists `local:ops` opens to them like to a provider group. Add a person from the CLI, creating the group when it does not exist:

```sh
docker compose exec app mcp-registry create-user --sub jane --name "Jane" --group local:ops
```

`--group` may repeat; it only adds (the person stays in their other local groups), and a repeat changes nothing. Admins manage the groups through the web API: `GET /api/groups` (each group with its members), `POST /api/groups` `{"name": "local:ops"}`, `PUT /api/groups/<id>/members` `{"userIds": [...]}` (the members, replaced whole), `DELETE /api/groups/<id>` and `GET /api/groups/known` (the local groups and the groups people and service accounts have, for picking a server's access). Each change is audited (`group.create`, `group.delete`, `group.members` with the ids added and removed). A local group is the gateway's alone: a `local:` name in the identity provider's group claim is dropped at sign-in, and one among a service account's groups is dropped by `create-service-account` and refused by the web API, so nobody becomes a member outside the gateway. An OIDC sign-in leaves local memberships alone, and disabling a person keeps them (enabling restores the access as it was). With the enterprise edition's [SCIM provisioning](#scim-provisioning-enterprise-edition) serving, a person the identity provider manages gets server access from the provider's groups alone: a local membership stays but grants nothing while the provider manages them (it counts again once they are unlinked or SCIM is off), so the provider is the one source of their access. Service accounts and people the provider does not manage keep their local groups.

### Rotating an agent's token

`rotate-token` replaces the live tokens of one name by a new token with the same name and prints only the new token, so a cron job or a CI step can renew an agent's token without anyone copying it by hand:

```sh
docker compose exec -T app mcp-registry rotate-token svc-ci-bot --name ci --grace-hours 2 > /run/secrets/ci_token.tmp \
  && mv /run/secrets/ci_token.tmp /run/secrets/ci_token
# then restart the agent so it reads the new token
```

The token goes to a temporary file first and replaces the agent's secret only when the command succeeded, so a failed rotation never leaves the agent with an empty file. The earlier token(s) keep working for `--grace-hours` hours (default 24, from 0 to 720; 0 stops them at once), never past their own expiry; stderr says when they stop. `--days` sets the new token's lifetime as for `create-token`. It needs at least one live token of that name (exit 1 otherwise: use `create-token` after a token has expired or been revoked). In the web UI, the **Rotate** button on a live token's row (on the Tokens page, and for an administrator on a service account's page) does the same and shows the new token once; it is `POST /api/tokens/<id>/rotate` with an optional `graceHours` and `days`. Each rotation is audited as `token.rotate`.

### Sign in from an MCP client (OAuth)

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
{ "mcp": { "mcp-registry": { "type": "remote", "url": "https://mcp.example.com/mcp" } } }
```

What happens: `/mcp` answers the client's first request with 401 and `WWW-Authenticate: Bearer resource_metadata="<origin of PUBLIC_URL>/.well-known/oauth-protected-resource<path of PUBLIC_URL>/mcp", scope="mcp"` (for `https://example.com`: `https://example.com/.well-known/oauth-protected-resource/mcp`); the client reads that document and the authorization server metadata, registers itself (dynamic client registration, RFC 7591: a public client with a loopback `http://127.0.0.1`/`localhost` or an `https` redirect address, no secret) and opens `/oauth/authorize` in the browser. The person signs in to the web UI as usual (OIDC or a sign-in link) and sees a consent page naming the client and the host it will return to; **Allow** sends the client back with a one-time code (PKCE S256, valid 60 seconds), which it exchanges for an access token (`oat_...`, one hour) and a refresh token (`ort_...`). Every refresh issues a new pair and spends the old refresh token; presenting a spent one again revokes the whole chain (the client signs in again). A chain lasts at most `OAUTH_MAX_SESSION_DAYS` days (default 30) from the consent: then its access token is refused too, even within its hour. The tokens act exactly as the person's `sk_` token would: the same servers, the same per-call checks, refused while the person is disabled, suspended or past `OIDC_MAX_LOGIN_AGE_DAYS`; service accounts cannot allow clients. The Tokens page lists the person's **Connected clients** with a **Revoke** button; disabling a person ends all their clients.

The paths (see [What stays stable within 2.x](#what-stays-stable-within-2x) for which of them are a promise):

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

### MCP protocol versions

`/mcp` serves both eras of the protocol on one address: the classic handshake (`initialize`, revisions `2024-11-05` to `2025-11-25`) and the stateless revision `2026-07-28` (`server/discover`, the per-request `_meta` envelope with the `MCP-Protocol-Version` and `Mcp-Method` headers). An agent needs no setting for either.

- JSON-RPC batches are served only to clients of a revision that still had them: a batch sent with `MCP-Protocol-Version: 2025-06-18` or a later revision is refused with HTTP 400 and `-32600`, as those revisions removed batches. Without the header (the specification then assumes `2025-03-26`) batches work as before.
- An `initialize` with invalid parameters is answered `-32602` (Invalid params).
- `subscriptions/listen` (`2026-07-28`) is acknowledged with an empty filter and completed at once in one event stream: the four meta-tools never change, so there is nothing to notify. A client that sees the completion does not need to reconnect.
- `io.modelcontextprotocol/logLevel` is accepted when it names a log level and ignored (the gateway sends no log notifications); any other value is refused with `-32602`. Other `_meta` keys are ignored.
- An upstream tool that asks for the person's input (MCP `2026-07-28` multi round-trip requests: elicitation, sampling, roots) is relayed to an agent that speaks `2026-07-28` and declared that capability: `call_tool` answers `resultType: input_required` with the upstream's `inputRequests` and a `requestState`, and the agent retries `call_tool` with its `inputResponses` and that `requestState`. The `requestState` is the gateway's own, sealed with `SECRETS_KEY` and bound to the person, the token, the tool and its arguments; it lasts 10 minutes from the first round, and an exchange relays at most 10 input requests, then stops. Each round is one call in the call log and counts against the daily limit. An agent on a classic revision, or one that did not declare the capability asked for, gets a tool error instead; so does any agent when the upstream speaks a classic revision.
- Long-running upstream tools as tasks (the MCP `2026-07-28` extension `io.modelcontextprotocol/tasks`, which `server/discover` advertises): an agent that speaks `2026-07-28` and declares the extension on its `call_tool` request may get a task instead of a result, under a `taskId` of the gateway's own (sealed with `SECRETS_KEY`, bound to the person, valid for the upstream's `ttlMs` and at most 7 days), and follows it with `tasks/get`, `tasks/update` and `tasks/cancel`; the gateway checks the person's access to the tool again on each of them and sends the upstream its own id. The call log has a row `task` for the call and one per `tasks/get` that finds the task ended (`ok`, `upstream_error` or `cancelled`); task requests spend no daily limit but count against `MCP_MAX_CONCURRENT_PER_USER`.
- `call_tool` checks the arguments against the tool's `inputSchema` before calling the upstream (JSON Schema 2020-12, 2019-09 or draft-07, read from `$schema`). The check is advisory, since the upstream validates too: a schema with a remote `$ref`, a cyclic reference or an oversized body is not enforced, and the arguments go to the upstream unchecked.

## Configuration

All settings are environment variables (see `.env.example`). An empty value (`KEY=`) counts as unset.

| Variable                      | Default                            | Meaning                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| ----------------------------- | ---------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `PUBLIC_URL`                  | required                           | External URL of the gateway (scheme + host + port). Used for OIDC/OAuth redirect URIs, the `claude mcp add` command and `Origin` checks.                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `DATABASE_URL`                | required (Compose sets it)         | Postgres connection string. Compose defaults to `postgres://mcp@db:5432/mcp` with `POSTGRES_PASSWORD`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `POSTGRES_PASSWORD`           | required by Compose                | Password of the bundled Postgres. Set it before the first start; it is stored in the volume afterwards.                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `PORT`                        | `3000`                             | Listening port (with Compose: the host port; the container always listens on 3000).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `BIND_ADDRESS`                | `127.0.0.1`                        | Host address the port is published on. `quickstart.compose.yml` only; set `0.0.0.0` (with a real `PUBLIC_URL`, behind HTTPS; plain http also needs `COOKIE_SECURE=false`) to expose it.                                                                                                                                                                                                                                                                                                                                                                                             |
| `ALLOWED_HOSTS`               | empty                              | Extra accepted `Host` values for `/mcp`, comma-separated. The `PUBLIC_URL` host, `localhost` and `127.0.0.1` are always accepted.                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `TRUST_PROXY`                 | `false`                            | Take the client IP from `X-Forwarded-For`. Enable only behind a reverse proxy.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `TRUST_PROXY_HOPS`            | `1`                                | Number of trusted proxies in front of the gateway (1-5).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `COOKIE_SECURE`               | `true`                             | `Secure` flag on the session cookie, and with it the cookie names `__Host-mcp_session` and `__Secure-mcp_login` (`mcp_session`, `mcp_login` when `false`). Works with HTTPS and with `http://localhost` in Chrome and Firefox; Safari and plain http on a LAN address need `false`.                                                                                                                                                                                                                                                                                                 |
| `SESSION_IDLE_HOURS`          | `12`                               | A session unused this long ends (1-720). Not above `SESSION_MAX_DAYS` in hours.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `SESSION_MAX_DAYS`            | `30`                               | A session ends this long after sign-in, however active (1-365). Applies to sessions started after the change; "Sign out everywhere" on the Tokens page ends all of your sessions and cancels your pending sign-in links.                                                                                                                                                                                                                                                                                                                                                            |
| `SECRETS_KEY`                 | required unless `SECRETS_KEY_FILE` | AES-256-GCM key, base64 of exactly 32 bytes (`openssl rand -base64 32`). Encrypts server secrets and people's tokens.                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| `SECRETS_KEY_FILE`            | unset                              | Path of a file holding the key instead of `SECRETS_KEY` (not both). `quickstart.compose.yml` sets it; for your own compose file or orchestrator.                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| `PGPASSWORD_FILE`             | unset                              | Path of a file holding the database password (not together with `PGPASSWORD`). `quickstart.compose.yml` sets it; the bundled `docker-compose.yml` cannot use it.                                                                                                                                                                                                                                                                                                                                                                                                                    |
| `SECRETS_KEY_OLD`             | unset                              | Previous key, only during key rotation. Must differ from `SECRETS_KEY`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `OIDC_ISSUER`                 | unset                              | Issuer URL of the OIDC provider. Set all three `OIDC_*` or none; without them people sign in with one-time links. Discovery happens on the first login.                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `OIDC_CLIENT_ID`              | unset                              | Client ID registered for the gateway (with `OIDC_ISSUER` and `OIDC_CLIENT_SECRET`).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `OIDC_CLIENT_SECRET`          | unset                              | Client secret registered for the gateway (with `OIDC_ISSUER` and `OIDC_CLIENT_ID`).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `OIDC_CLIENT_SECRET_FILE`     | unset                              | Path of a file holding the client secret instead of `OIDC_CLIENT_SECRET` (not both); counts as the secret for the all-or-none rule.                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `OIDC_LOGIN_GROUP`            | `mcp-users`                        | Members of this group may sign in.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `OIDC_ADMIN_GROUP`            | `mcp-admins`                       | Members of this group may sign in and are admins.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `OIDC_SCOPES`                 | `openid profile email groups`      | Scopes of the login request, space- or comma-separated; must include `openid`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `OIDC_GROUPS_CLAIM`           | `groups`                           | Claim with the person's groups: a list of names, or an object whose keys are the names.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `OIDC_SUBJECT_CLAIM`          | `sub`                              | ID token claim stored as the person's subject (for example `oid` on Microsoft Entra ID); use an immutable identifier the provider never reassigns (`sub`, or `oid` on Entra ID), never `email` or `preferred_username`, which can be edited or reassigned and would let one account take over another; changing it makes everyone a new person.                                                                                                                                                                                                                                     |
| `OIDC_MAX_LOGIN_AGE_DAYS`     | not set                            | With OIDC: `sk_` tokens stop working for a person who has not signed in to the web UI within this many days (1-3650). Nothing is revoked: signing in again (through the provider or with a sign-in link) brings the tokens back, and so does `create-user` for the person, which also renews the last sign-in. `/mcp` answers 401 with `error_description="sign in to the web UI to keep your tokens working"`. Without OIDC the setting is ignored (one warning at start).                                                                                                         |
| `LOGIN_LINKS`                 | `auto`                             | Exactly `auto` or `off` (lower case; any other value stops the start). `off` refuses one-time sign-in links (`login-link`, `/login#link=`); needs OIDC, otherwise the server does not start.                                                                                                                                                                                                                                                                                                                                                                                        |
| `MCP_OAUTH`                   | `auto`                             | Exactly `auto` or `off` (lower case; any other value stops the start). `auto`: MCP clients can sign in through OAuth ([Sign in from an MCP client](#sign-in-from-an-mcp-client-oauth)); `off`: no OAuth metadata or endpoints, `sk_` tokens only.                                                                                                                                                                                                                                                                                                                                   |
| `OAUTH_MAX_SESSION_DAYS`      | `30`                               | The longest life of an MCP client's sign-in (its chain of refresh tokens), days from the consent (1-365). The client then has to sign in again.                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `MCP_OAUTH_CIMD`              | `on`                               | Exactly `on` or `off` (lower case; any other value stops the start). With `MCP_OAUTH=auto`, `on` lets an MCP client use the `https` URL of its client ID metadata document as its `client_id` ([Sign in from an MCP client](#sign-in-from-an-mcp-client-oauth)); `off` makes such a `client_id` unknown. Means nothing with `MCP_OAUTH=off`.                                                                                                                                                                                                                                        |
| `ALLOW_EE_DOWNGRADE`          | `false`                            | Exactly `true` or `false` (lower case; any other value stops the start). The core edition refuses a database whose enterprise restrictions are active; `true` starts it anyway, without them, with one warning ([Editions](#editions)).                                                                                                                                                                                                                                                                                                                                             |
| `LICENSE_KEY`                 | unset                              | Enterprise image only: the offline licence key ([Licence key](#licence-key-enterprise-edition)). The core image ignores it.                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| `LICENSE_KEY_FILE`            | unset                              | Enterprise image only: path of a file holding the licence key instead of `LICENSE_KEY` (not both; an unreadable or empty file stops the start, as for the other `_FILE` variables).                                                                                                                                                                                                                                                                                                                                                                                                 |
| `SCIM`                        | `off`                              | Enterprise image only: `on` serves SCIM provisioning at `/scim/v2` when the licence includes the feature `scim` (exactly `on` or `off`; any other value stops the start with `SCIM: must be on or off`). See [SCIM provisioning](#scim-provisioning-enterprise-edition). The core image ignores it.                                                                                                                                                                                                                                                                                 |
| `SCIM_GROUP_NAME`             | `displayName`                      | Enterprise image only: which attribute of a SCIM group becomes the group name its members get, `displayName` or `externalId` (any other value stops the start with `SCIM_GROUP_NAME: must be displayName or externalId`). Pick what your provider's groups claim carries.                                                                                                                                                                                                                                                                                                           |
| `AUDIT_CHAIN_KEY`             | unset                              | Enterprise image only: the key of the audit chain, base64 of at least 32 bytes (`openssl rand -base64 32`), or `AUDIT_CHAIN_KEY_FILE` (not both). Not set: records are numbered without a hash. See [Audit export](#audit-export-enterprise-edition).                                                                                                                                                                                                                                                                                                                               |
| `AUDIT_CHAIN_KEY_PREVIOUS`    | unset                              | Enterprise image only: the chain key before a rotation (or `AUDIT_CHAIN_KEY_PREVIOUS_FILE`), same rules.                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `AUDIT_RETENTION`             | unset                              | Enterprise image only, with `audit_export`: retention by action prefix, `<prefix>=<days>,...` (days 1-36500, the longest matching prefix wins); other records follow `AUDIT_RETENTION_DAYS`.                                                                                                                                                                                                                                                                                                                                                                                        |
| `AUDIT_WEBHOOK_URL`           | unset                              | Enterprise image only: the webhook sink, `https://...` (or `http://` to a loopback, private, link-local or `100.64/10` address, or to a host name whose resolved addresses are such); needs `AUDIT_WEBHOOK_SECRET` (at least 16 characters; or `AUDIT_WEBHOOK_SECRET_FILE`); `AUDIT_WEBHOOK_AUTHORIZATION` (or `_FILE`) is sent as the `Authorization` header.                                                                                                                                                                                                                      |
| `AUDIT_SYSLOG_URL`            | unset                              | Enterprise image only: the syslog sink, `tls://host:port` or `tcp://host:port` (`tcp://` to a loopback, private, link-local or `100.64/10` address, or to a host name whose resolved addresses are such); `AUDIT_SYSLOG_CA_FILE` adds a private CA for `tls://`.                                                                                                                                                                                                                                                                                                                    |
| `AUDIT_STDOUT`                | `off`                              | Enterprise image only: `on` writes each sealed record to the process's log (needs `LOG_LEVEL` `info` or `debug`).                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `AUDIT_EXPORT_FROM`           | unset                              | Enterprise image only: `start` makes a sink configured for the first time start from the oldest sealed record instead of the next one.                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `SYNC_INTERVAL_HOURS`         | `6`                                | Catalog synchronisation period, hours (1-8760).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `SYNC_MAX_TOOLS`              | `2000`                             | The most tools one upstream may list (1-100000); a longer list fails that server's synchronisation and leaves its tools as they were.                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| `CALL_LOG_RETENTION_DAYS`     | `90`                               | How long call log entries are kept.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `DB_POOL_MAX`                 | `10`                               | Size of the database connection pool (2-200). Each server process holds up to this many connections: keep `replicas × DB_POOL_MAX + 2` (the CLI and the migrations) at or below Postgres `max_connections`. A `max` in `DATABASE_URL` is ignored. The `mcp-registry` CLI uses the same size. With `SCIM=on` the enterprise edition opens up to 4 more connections per process (the SCIM module's own pool, opened on its first use), so count `DB_POOL_MAX + 4` per replica there, and 4 more for a CLI run of a SCIM token command.                                                |
| `DB_STATEMENT_TIMEOUT_MS`     | `0` (off)                          | Postgres cancels a statement of the server that runs longer than this, milliseconds (0-3600000). Off by default. When set it is sent to Postgres as a startup parameter, so behind PgBouncer either add `statement_timeout` to `ignore_startup_parameters` or leave it `0`. Retention deletes (call log, quota counters, sessions, delivered outbox events, audit records) remove at most 10 000 rows per statement. Migrations and the CLI (`reindex`, `rotate-secrets-key`) send no limit of their own, but a `statement_timeout` set on the database role still applies to them. |
| `AUDIT_RETENTION_DAYS`        | not set                            | How long audit records are kept (1-36500 days). Not set: kept for good.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `UPSTREAM_MAX_RESPONSE_BYTES` | `20971520` (20 MiB)                | Larger upstream responses are refused (memory protection).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| `UPSTREAM_DENY_PRIVATE`       | `false`                            | `true`: deny private, loopback, link-local, CGNAT, reserved, multicast and IPv6 forms that embed an IPv4 address, for upstream, token, revoke URLs; not OIDC or embedder.                                                                                                                                                                                                                                                                                                                                                                                                           |
| `UPSTREAM_WATCH`              | `on`                               | `on`: the leader keeps one change stream open to each active upstream that announced tool-list change notifications at its last sync, and syncs that server about 10 seconds after the upstream reports a change. `off`: tool lists change only through the scheduled and the manual sync.                                                                                                                                                                                                                                                                                          |
| `MCP_MAX_BODY_BYTES`          | `10485760` (10 MiB)                | Request body limit of `/mcp` (tool arguments may carry base64 files). The rest of the HTTP API is limited to 1 MiB.                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `MCP_MAX_CONCURRENT_PER_USER` | `8`                                | `call_tool` calls one person may have in flight at once (0-1000, `0` = no cap), per gateway process. A call over the cap is refused at once and logged `denied:quota`.                                                                                                                                                                                                                                                                                                                                                                                                              |
| `API_TOKEN_MAX_DAYS`          | `90`                               | The longest lifetime of a new API token, in days (1-3650), and the lifetime of one created without `days`/`--days`. Tokens created earlier keep their expiry.                                                                                                                                                                                                                                                                                                                                                                                                                       |
| `EMBEDDER`                    | `local`                            | `local` (bundled model) or `openai-compatible` (`POST <EMBEDDER_URL>/embeddings`).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `EMBEDDER_URL`                | unset                              | Base URL of the embeddings API, only for `openai-compatible`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| `EMBEDDER_MODEL`              | unset                              | Model name for `openai-compatible`. Must produce 384-dimensional vectors.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| `MODEL_DIR`                   | `/app/models`                      | Directory of the local model. The image already contains it.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `SEARCH_MIN_SIMILARITY`       | `0.83`                             | Cosine-similarity floor (0-1) for vector search candidates.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| `LOG_LEVEL`                   | `info`                             | `fatal`, `error`, `warn`, `info`, `debug`, `trace` or `silent`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `METRICS_PORT`                | not set                            | Port of a second listener serving `GET /metrics` in the Prometheus format, without authentication (1-65535, must differ from `PORT`). Not set: no metrics listener. Keep it off the internet; see [Metrics](#metrics).                                                                                                                                                                                                                                                                                                                                                              |

### Editions

mcp-registry has the core edition (everything outside `ee/`, MIT) and an enterprise edition, `mcp-registry-ee`, which runs on the same database and adds its own migrations (files `ee_NNNN_*.sql`, recorded in the same table). Moving between them:

- **Images:** from 2.6.0 on, every release publishes `ghcr.io/ai-pipes/mcp-registry-ee` next to `ghcr.io/ai-pipes/mcp-registry`, with the same tags, architectures, signature and attestations (see [Verifying the image](#verifying-the-image)). The enterprise image takes the same configuration, plus `LICENSE_KEY` or `LICENSE_KEY_FILE` (see below), and its CLI is the same command, `mcp-registry <command>` (`docker compose exec app mcp-registry ...`): to switch an install, change the image name (`MCP_REGISTRY_IMAGE=ghcr.io/ai-pipes/mcp-registry-ee:2` for the quick start, `image.repository` for the chart) and supply the key (see [Licence key](#licence-key-enterprise-edition)). Without a licence key it behaves as the core, apart from its own migrations, one `warn` record at start (`licence none: running as the core edition`) and the licence status it reports: the `license` command, `GET /api/license` and the licence badge in the admins' sidebar. Its `ee/` code is under the enterprise licence, shipped in the image as `/usr/share/licenses/mcp-registry/ee-LICENSE`.
- **Core to enterprise:** start `mcp-registry-ee` on the core's database; it applies its own migrations on top.
- **Enterprise to core:** needs core **2.6.0 or later**. The core skips the recorded migrations of a set it does not ship, so it starts on a database the enterprise edition migrated; 2.4.0 and earlier refuse such a database ("migrated by a newer version"; 2.5.0 was never published). The tables of the enterprise edition stay in the database, unused.
- **Restrictions:** an enterprise feature may restrict what the data allows. While such restrictions are active, the core refuses to start, before it applies any migration (one `fatal` record, exit code 1; the CLI prints the same text and exits 1): `this database carries restrictions of the enterprise edition; the core edition would lift them. Start mcp-registry-ee, or set ALLOW_EE_DOWNGRADE=true to start without them`. Set `ALLOW_EE_DOWNGRADE=true` to start anyway; the restrictions are then not enforced, and each start logs one `warn` record. In 2.5.0 no restrictions exist yet, so this never triggers.

#### Licence key (enterprise edition)

`mcp-registry-ee` reads an offline licence key from `LICENSE_KEY`, or from the file named by `LICENSE_KEY_FILE` (trimmed; setting both, or a file that cannot be read or is empty, stops the start like `SECRETS_KEY_FILE` does). The key is checked on the machine against public keys built into the binary: nothing is sent anywhere. The core image ignores both variables. To supply it:

- **Quick start:** `quickstart.compose.yml` passes `LICENSE_KEY` and `LICENSE_KEY_FILE` through from your shell or `--env-file` (`... | LICENSE_KEY='mrl1....' MCP_REGISTRY_IMAGE=ghcr.io/ai-pipes/mcp-registry-ee:2 docker compose -f - up -d`, the variables on the `docker compose` side as for `PORT`). `LICENSE_KEY_FILE` names a path inside the container, so it needs a read-only mount of your own.
- **`docker-compose.yml`:** put `LICENSE_KEY` (or `LICENSE_KEY_FILE` with a mount) into `.env`.
- **Helm chart:** add the key `license-key` to the existing Secret and set `license.enabled=true`; the chart mounts it with the other secrets and sets `LICENSE_KEY_FILE`. The key never goes into the values or the pod's environment.

- **Statuses:** `none` (no key), `invalid` (the key does not verify: malformed (non-canonical base64url included), unknown key id, bad signature or an unsupported version), `valid` (before its expiry), `grace` (up to 14 days after its expiry; a trial key has no grace) and `expired`. Without a valid key, or in `grace`, nothing stops: with `none`, `invalid` or `expired` the server runs as the core edition, and every status is reported once at start (`licence valid` with the customer and expiry at `info`; otherwise one `warn` record with the reason: `not_set`, `malformed`, `unknown_key_id`, `bad_signature`, `unsupported_version`, `in_grace` or `expired`, such as `licence invalid: running as the core edition`). The key itself is never logged.
- **Seats:** enabled people who have signed in at least once; service accounts, disabled people and people who never signed in take none. A `local-admin` who signed in takes a seat: once an OIDC admin can sign in, disable it ([Moving from sign-in links to OIDC](#first-admin)). More people than seats logs `licence seats exceeded` at start and blocks nothing.
- **See it:** `mcp-registry license` prints the edition, status, customer, seats in use of those granted, expiry, features and the reason when the licence is not valid (exit 0 whatever the status; the core binary does not know the command). Admins get the same as JSON from `GET /api/license`.

#### SCIM provisioning (enterprise edition)

With SCIM 2.0 your identity provider (Microsoft Entra ID, Okta, or another SCIM client) pushes people and their groups to the gateway: a person exists with their groups before their first sign-in, a group change applies at once without a sign-in, and a deactivation in the provider ends the person's access at once. It needs the enterprise image, a licence whose features include `scim` (`mcp-registry license` lists them) and is meant to be used with OIDC: provisioned people sign in through the same provider.

**Before you start.** The provider's provisioning service connects from its own cloud, not from your network: `<PUBLIC_URL>/scim/v2` must be reachable from the internet over HTTPS with a certificate a public CA issued (a self-signed or internal CA certificate fails the provider's connection test), unless you run the vendor's on-premises provisioning agent (Entra's provisioning agent, Okta's On-Premises Provisioning agent) inside your network. Behind a reverse proxy set `TRUST_PROXY` (and `TRUST_PROXY_HOPS`), so the `scim_auth` limiter and the audit log see the provider's address instead of the proxy's: otherwise every failed check counts against the proxy, and one bad token locks out the provider's good one with it.

**Turn it on.** These steps hold for any provider; the [Entra ID](#scim-with-microsoft-entra-id) and [Okta](#scim-with-okta) recipes below follow them with the provider's exact settings.

1. Check the licence: `mcp-registry license` must list `scim` under `features:`.
2. Set `SCIM=on` and restart (leave `SCIM_GROUP_NAME` at its default `displayName` unless **Groups** below says otherwise). Check the start log: with the feature in the licence there is no `scim: the licence does not include scim; /scim/v2 is off` warning, the server serves `<PUBLIC_URL>/scim/v2` and runs in the **directory mode** (the provider owns the people it provisions; see [OIDC setup](#oidc-setup)). With that warning (one per replica; the licence lacks the feature or has expired) nothing else changes: no SCIM route, `/scim` is the web UI's as before, the directory mode stays off.
3. Create a token for the provider: `mcp-registry create-scim-token --name entra` (in Docker Compose: `docker compose exec app mcp-registry create-scim-token --name entra`) prints `scim_...` as the only line. It is shown once; only its SHA-256 is stored. The token commands work whatever `SCIM` says, so the token can also be created first. `list-scim-tokens` lists the tokens, `revoke-scim-token --name entra` revokes one at once (see [CLI](#cli)); to rotate, create a token under a new name, give it to the provider, then revoke the old one.
4. In the provider's provisioning settings, the SCIM base URL (Entra's "Tenant URL", Okta's "SCIM connector base URL") is `<PUBLIC_URL>/scim/v2` (for example `https://mcp.example.com/scim/v2`) and the secret is the token, sent as `Authorization: Bearer scim_...` (the bare `scim_...` is accepted too). Test the connection, map the attributes and choose who is provisioned (the recipes below).
5. Start provisioning, then check that it worked: a provisioned person appears on **Admin → Users** marked "Managed by IdP", and **Admin → Audit** (Action `user.create`, or `user.directory_linked` for a person who had already signed in) lists them with Via "SCIM". A `401` in the provider's log is a wrong token; a `403` `the licence does not include scim` is the licence.

**What it serves.** Users (create, read, list with `filter=userName eq "..."` or `externalId eq "..."`, replace, PATCH, delete) and Groups (the same, with `filter=displayName eq "..."` and `excludedAttributes=members`), plus `ServiceProviderConfig`, `ResourceTypes` and `Schemas`, all behind the token; pages of at most 200 (`count`, default 100). There is no bulk, sorting, ETag or `/Me`; a group's members are people only (no nested groups), and a password the provider sends is ignored. Bodies are `application/scim+json` or `application/json`; errors are SCIM errors with a `scimType`. A User's `userName`, `externalId`, `displayName`, name parts and each email are at most 256 characters, a Group's `displayName` and `externalId` at most 200 (longer: 400 `invalidValue`); a body over 1 MiB is a 413 (the server-wide limit answers one with a declared or streamed length over it before SCIM reads it, in the gateway's own error format; a body the limit cuts while SCIM reads it is a SCIM error, `request body too large`).

- **People.** A user's subject (the person's `sub`, matched at OIDC sign-in) is its `externalId`, or its `userName` when the provider sends no `externalId`. A `POST` whose subject is a person who already exists links that person instead of creating another (adoption is by the exact subject only, never by email); a service account's subject is refused (409), and so is the break-glass `local-admin` (400). The subject cannot change afterwards (a `PUT` or `PATCH` that changes it is a 400 `mutability`): if the provider renames it, re-key the person with `rekey-user`. The name comes from `displayName` (else `name.formatted`, else the given and family names, else `userName`), the email from the primary (else the first) of `emails`; a `PATCH` `remove` of `emails[type eq "work"].value` removes that whole email. `active: false` (Entra sends `"False"`) or `DELETE` disables the person (people are never deleted; a later `POST` or `active: true` enables them again).
- **Groups.** A group's name is what its members get as a group, exactly like a group from the sign-in's claim: it decides server access, `OIDC_LOGIN_GROUP` and `OIDC_ADMIN_GROUP` (the role follows the groups at every change). The simplest setup: in the provider, create groups named like `OIDC_LOGIN_GROUP` and `OIDC_ADMIN_GROUP` (`mcp-users`, `mcp-admins`, or the names the servers' access lists), provision them, and keep `SCIM_GROUP_NAME=displayName` (the default: the group's display name is its name). A linked person's sign-in ignores the groups claim once the provider has set their groups (the SCIM groups decide; a person the provider created has none until a group names them, a person who had signed in before keeps the claim's groups until then), and a person the provider does not provision still signs in with the claim's groups, so keep the names the claim carries and the provisioned groups' names the same. `SCIM_GROUP_NAME=externalId` names a group by its `externalId` instead (Entra sends a group's object ID there): use it only when your configuration already holds object IDs (an Entra `groups` claim of object IDs in `OIDC_LOGIN_GROUP`, `OIDC_ADMIN_GROUP` and the servers' access) or when a rename in the provider must change nothing. Every group the provider writes then needs an `externalId` (else 400 `externalId is required: group names come from externalId`), and a group stored before the switch keeps naming its members by its display name until the provider writes it again, so choose the attribute before the first provisioning. Renaming a group under the configured attribute renames it for every member; deleting a group removes it from its members. Group names starting with `local:` are refused (local groups are the gateway's alone), and two groups cannot share a `displayName` or an `externalId` (409 `uniqueness`, compared without case).
- **Access follows the groups.** A person whose groups no longer include the login or admin group is suspended at once, as a refused sign-in suspends (`auth.access_suspended` with `reason: scim`; their tokens and sessions are refused), and a later group change that gives access back lifts it (`auth.access_restored`, `via: scim`). A person provisioned without access is simply not let in.
- **Never the last admin.** A SCIM change that would leave no enabled, unblocked, unsuspended admin is refused whole: 409 `the change would leave no active administrator; fix it in the identity provider` and an audit record `scim.change_refused` (`reason: last_admin`). `local-admin`, `login-link` and the CLI keep working whatever the provider sends.
- **What the provider owns, and the block.** While the directory mode is on, the provider owns a provisioned person's name, email, groups, role and whether they are enabled: the Users page shows them read-only with "Managed by IdP", `create-user --admin`/`--member` on their sub is refused (`directory_managed`, exit 1) and, instead of Disable, an admin can **Block** them, which the provider cannot lift (see [OIDC setup](#oidc-setup)). Tokens, sign-outs and sign-in links stay the administrator's; local groups and a server's grant by id give a provisioned person no access while the provider manages them (see [Local groups](#local-groups) and the server's access). **Unlink** (Users page, `POST /api/users/:id/unlink`, `mcp-registry unlink-user <sub>`) hands a person back to the gateway; a later provisioning of the same subject links them again.
- **Audit.** Every SCIM write is audited in the transaction of the change, with no actor and `via: scim`: `user.create` (`sub`, `via: scim`, `active`), `user.directory_linked`, `user.profile_changed` (`fields`), `user.groups_changed`, `user.role_changed`, `user.disable` / `user.enable` (`via: scim`). The token commands write `scim.token_create` / `scim.token_revoke` (`name`; `via` `cli`).

**Tokens and limits.** A `scim_` token opens `/scim/v2` only: on `/mcp` and `/api/**` it is refused like any unknown token (at `/mcp` it counts as a failed token attempt), and a session, `sk_` or `oat_` token never opens `/scim/v2` (401). Failed bearer checks on `/scim/v2` are limited per client address like `sk_` tokens: after 30 within a minute the address gets 429 with `Retry-After` for 60 seconds (counted in Postgres and shared by the replicas; metric label `scim_auth`; a valid token is still accepted). The lock writes one `scim.token_ip_locked` audit record (no actor, the address as `ip`, `retryAfterSec` in `meta`; at most 60 a minute per replica, the lockouts past that still apply). The SCIM module keeps its own database pool of up to 4 connections per process (see `DB_POOL_MAX`).

**When the licence lapses.** The feature is judged at start and then on every request: once the licence no longer allows `scim` (expired past its grace; the key itself is read only at start), every authenticated `/scim/v2` request answers 403 `the licence does not include scim` (an anonymous one 401), people and groups stay as SCIM last left them, and the directory mode stays on until a restart. Renew the licence, or set `SCIM=off` and restart: the mode is then off and linked people are treated as anyone else (groups from the sign-in again, Disable and Enable), until SCIM comes back. A CLI run judges the licence itself when it starts: after the lapse the CLI runs without the directory mode (so, for example, `create-user --admin` on a linked person's sub is accepted) while a server started before the lapse keeps the mode until its restart.

##### SCIM with Microsoft Entra ID

Entra's `sub` differs per application, so people are keyed by their object ID (`oid`) on both sides: SCIM sends it as `externalId`, the sign-in reads the `oid` claim. In order:

1. **Subject.** Set `OIDC_SUBJECT_CLAIM=oid`. On an install where people have already signed in through Entra, re-key each of them in the same maintenance window, right after the restart that applies it: `mcp-registry rekey-user --from <old sub> --to <object id>` (the old sub is shown under each person's name on Admin → Users; the object ID is on the person's Entra profile; see [OIDC setup](#oidc-setup)). A person who signs in between the restart and their re-key becomes a second person under the object ID (and `rekey-user` then refuses with `conflict`); so does anyone the first provisioning finds not yet re-keyed. On a new install, setting the variable is all.
2. **SCIM.** Set `SCIM=on`, keep `SCIM_GROUP_NAME=displayName`, restart, and check the start log has no `scim: the licence does not include scim` warning (steps 1 and 2 can share one restart).
3. **Token.** `mcp-registry create-scim-token --name entra`.
4. **Groups.** In Entra, create the groups `mcp-users` and `mcp-admins` (named like `OIDC_LOGIN_GROUP` and `OIDC_ADMIN_GROUP`) and add the people. Entra's app roles are not provisioned as SCIM groups: if your configuration names app roles (`OIDC_GROUPS_CLAIM=roles`), create groups with the same names as the roles.
5. **Provider.** Provisioning runs in an enterprise application of its own, separate from the app registration you sign in with: **Enterprise applications → New application → Create your own application**, name it (for example `mcp-registry SCIM`), choose "Integrate any other application you don't find in the gallery (Non-gallery)" and create it. In it: **Users and groups** → assign `mcp-users` and `mcp-admins`, the same users and groups as the sign-in application (assigning groups needs Entra ID P1 or P2). **Provisioning** → Provisioning Mode `Automatic`; Admin Credentials: Tenant URL `<PUBLIC_URL>/scim/v2`, Secret Token the `scim_...` token; **Test Connection**, then Save. **Mappings** → "Provision Microsoft Entra ID Users": edit the target attribute `externalId` to take its value from `objectId` (instead of `mailNickname`), keep `userName` from `userPrincipalName`; "Provision Microsoft Entra ID Groups": enabled, with its defaults (`displayName` from `displayName`, `externalId` from `objectId`, `members`). **Settings** → Scope `Sync only assigned users and groups`.
6. **Start.** Set Provisioning Status `On` and Save. Entra provisions in cycles (about every 40 minutes); **Provision on demand** pushes one person at once to try it.
7. **Check.** The person appears on Admin → Users marked "Managed by IdP", the sub under their name is their object ID, Admin → Audit lists their `user.create` or `user.directory_linked` with Via "SCIM", and when they sign in they land as the same person.

##### SCIM with Okta

Okta's `sub` is the user's Okta ID, which Okta's SCIM client sends as `externalId`, and its groups claim carries group names, so the defaults fit:

1. **Subject.** Keep `OIDC_SUBJECT_CLAIM=sub`.
2. **SCIM.** Set `SCIM=on`, keep `SCIM_GROUP_NAME=displayName`, restart, and check the start log has no `scim: the licence does not include scim` warning.
3. **Token.** `mcp-registry create-scim-token --name okta`.
4. **Groups.** In Okta, create the groups `mcp-users` and `mcp-admins` (named like `OIDC_LOGIN_GROUP` and `OIDC_ADMIN_GROUP`) and add the people.
5. **Provider.** In the app integration: General → App Settings → Provisioning `SCIM`. **Provisioning → Integration**: SCIM connector base URL `<PUBLIC_URL>/scim/v2`, Unique identifier field for users `userName`, Supported provisioning actions Push New Users, Push Profile Updates and Push Groups, Authentication Mode `HTTP Header`, with the `scim_...` token pasted into the Authorization field (with or without `Bearer `); **Test Connector Configuration**, then Save. **Provisioning → To App**: enable Create Users, Update User Attributes and Deactivate Users.
6. **Start.** **Assignments** → assign `mcp-users` and `mcp-admins`; **Push Groups** → push the same two groups.
7. **Check.** As for Entra: the person on Admin → Users marked "Managed by IdP", with their Okta user ID as the sub under their name (`00u...`). A subject that is their `userName` instead means the SCIM client sent no `externalId`: a sign-in would then not find them, so stop provisioning and compare with the `sub` of Okta's ID token.

These recipes follow the providers' documented settings, but the portals change: before you rely on sign-ins, compare the sub of a provisioned person (under their name on Admin → Users) with the claim `OIDC_SUBJECT_CLAIM` names in the provider's ID token for them.

#### Audit export (enterprise edition)

The enterprise edition seals every audit record in a keyed hash chain, ships the records to your own collector as they happen, keeps them per event type and checks the chain from the CLI. It needs the enterprise image and a licence whose features include `audit_export` (`mcp-registry license` lists them); configuration is a few environment variables, with no UI and nothing else to run. Without the feature, and with any variable of this section set (`AUDIT_CHAIN_KEY`, `AUDIT_RETENTION`, a sink's...; the core's `AUDIT_RETENTION_DAYS` is not one of them), each replica logs one `warn` `audit export: the licence does not include audit_export; export and sealing are off`; nothing is sealed or exported (see "When the licence lapses" for retention).

**What it proves, and what it does not.** `verify-audit` detects an audit record changed or deleted in the database (other than by a recorded retention run), a record slipped into the chain with a forged chain entry, and inconsistent edits of the chain's own tables (schema `ee_auditexport`: each chain row, segment, the head and the anchor carry a MAC under the chain key). Someone who can write the database can still reset those tables or rewrite them consistently: empty them so the sealer starts a new chain, or put back an earlier state and delete the chain rows after it (cutting off the tail of both the audit log and the chain). That is visible only against a copy kept elsewhere: every exported record carries its `seq` and `hash`, so the collector's copy is the real evidence; keep it where the gateway's database administrators cannot write, and compare it with the chain when you investigate. An attacker who holds `AUDIT_CHAIN_KEY` together with the database, or who controls the gateway process, is out of scope.

**Turn it on.**

1. Check the licence: `mcp-registry license` must list `audit_export` under `features:`.
2. Generate the chain key, `openssl rand -base64 32`, and give it as `AUDIT_CHAIN_KEY` or `AUDIT_CHAIN_KEY_FILE` (base64 of at least 32 bytes; otherwise the start stops with `AUDIT_CHAIN_KEY: must be base64 of at least 32 bytes (openssl rand -base64 32)`). Keep it out of the database and its backups, as `SECRETS_KEY`. Only a fingerprint of it is stored.
3. Configure one or more sinks (below) and, if you want, `AUDIT_RETENTION`. Restart.
4. Check: `mcp-registry audit-export-status` shows the chain growing and each sink's position following it; `mcp-registry verify-audit` exits 0.

Every existing record is sealed first, in id order, 1000 per pass (minutes on a large log), then each new record within about 5 seconds; a record whose transaction committed late is sealed on a later pass, and a daily catch-up seals any record still unsealed. Without a key the records are numbered without a hash (one `warn` `audit export: AUDIT_CHAIN_KEY is not set; records are numbered and exported without a hash`): export and retention work the same, but nothing is provable, `verify-audit` reports that segment `not verified: no hash` and exits 1, and its chain rows are never pruned. Set the key from the start; setting it later starts a keyed segment from the next record. Several replicas: only the leader seals and exports; the chain and the sinks' positions live in the database, so a new leader continues where the last one stopped.

**Sinks.** Any combination; each keeps its own position and delivers every sealed record **at least once, in chain order** (after a failure or a change of leader a record may be sent again: deduplicate by `seq`). A sink configured for the first time starts with the next sealed record, or, with `AUDIT_EXPORT_FROM=start` at that start, from the oldest chain entry left. Removing a sink's variables keeps its position for when it comes back; records whose chain entries `audit-chain-prune` removed meanwhile are then skipped, not sent as `pruned`. A failing sink retries after 2 seconds, doubling up to 1 minute, logs one `warn` `audit export: <sink> failing` (`reason`, a label such as `timeout`, `status_500`, `tls`, `transport`) per failing streak and writes `audit.sink_failing`; its recovery logs `audit export: <sink> recovered` and writes `audit.sink_recovered`. A slow or broken sink never slows a request or another sink. Each record is one JSON object:

```json
{
  "v": 1,
  "seq": 42,
  "id": 1234,
  "at": "2026-12-08T10:15:00.123456Z",
  "action": "auth.login",
  "actorId": "5f0c...",
  "target": null,
  "ip": "192.0.2.10",
  "requestId": "7d1e...",
  "via": null,
  "meta": { "via": "oidc" },
  "hash": "9f2c..."
}
```

`meta` is the stored JSON as Postgres prints it and `hash` lower-case hex, null without a key; a record retention had already removed when the sink reached it is `{"v":1,"seq":42,"id":1234,"pruned":true}`.

- **Webhook** (`AUDIT_WEBHOOK_URL`, `AUDIT_WEBHOOK_SECRET` or `_FILE`, optional `AUDIT_WEBHOOK_AUTHORIZATION` or `_FILE`): each batch of at most 100 records is `POST`ed as JSON lines (`application/x-ndjson`, each record byte for byte followed by a newline) with `X-Audit-Timestamp` (Unix seconds) and `X-Audit-Signature: sha256=<hex HMAC-SHA256(secret, timestamp + "." + body)>`, and `Authorization` verbatim when set (`Splunk <token>`, `Bearer <token>`). Any 2xx is delivered; anything else, a redirect included, is retried (10-second timeout, no proxy from the environment). The URL is `https` to any address, or plain `http` only to a loopback, private, link-local or `100.64/10` address (a host name's resolved addresses are checked on every connection; a public one fails with `http_public_address`), since records and the authorization value would travel in clear. The secret is at least 16 characters; a secret or authorization value without the URL stops the start. The receiver should check the signature and the timestamp's age; a minimal collector that does so and appends the records to a file:

  ```python
  import hashlib, hmac, os, time
  from http.server import BaseHTTPRequestHandler, HTTPServer

  SECRET = os.environ["AUDIT_WEBHOOK_SECRET"].encode()

  class Audit(BaseHTTPRequestHandler):
      def do_POST(self):
          body = self.rfile.read(int(self.headers["Content-Length"]))
          ts = self.headers.get("X-Audit-Timestamp", "")
          want = "sha256=" + hmac.new(SECRET, ts.encode() + b"." + body, hashlib.sha256).hexdigest()
          fresh = ts.isdigit() and abs(time.time() - int(ts)) < 300
          ok = fresh and hmac.compare_digest(want, self.headers.get("X-Audit-Signature", ""))
          if ok:
              with open("audit.ndjson", "ab") as f:
                  f.write(body)
          self.send_response(204 if ok else 401)
          self.end_headers()

  HTTPServer(("", 8080), Audit).serve_forever()
  ```

  Behind your own TLS proxy, or on the same private network as `AUDIT_WEBHOOK_URL=http://collector:8080/`. Splunk HEC (raw endpoint), Elastic, Datadog HTTP inputs, Vector's or Fluent Bit's HTTP sources take the same body; most cannot check the signature, so put them behind something that does, or rely on `https` and the `Authorization` value.

- **Syslog** (`AUDIT_SYSLOG_URL=tls://host:port` or `tcp://host:port`, optional `AUDIT_SYSLOG_CA_FILE`): one RFC 5424 message per record, `<37>1 <at> <hostname> mcp-registry - <action> - <record>` (facility `auth`, severity `notice`), framed by RFC 6587 octet counting over one kept connection. `tls://` (RFC 5425) goes to any address and verifies the receiver against the system roots plus the PEM bundle of `AUDIT_SYSLOG_CA_FILE`; `tcp://` sends in clear, so it goes only to a loopback, private, link-local or `100.64/10` address (a public resolved address fails with `tcp_public_address`). No UDP. TCP has no acknowledgement of its own, so the gateway keeps what it wrote for 5 seconds and writes it again first on the next connection when the receiver drops the old one (one `warn` `audit export: syslog receiver closed the connection; unconfirmed records sent again` with the number of records): a receiver restart repeats records instead of losing them. Still lost can be records a receiver had not read 5 seconds after they were written when it drops the connection, those of the last 5 seconds when the gateway's process ends, and those written up to about 30 seconds before a silent network failure. Use the webhook when every record must be acknowledged. rsyslog's `imtcp` reads this framing as it is: `module(load="imtcp")` and `input(type="imtcp" port="6514")`, with `imtcp`'s TLS settings for `tls://`.
- **Stdout** (`AUDIT_STDOUT=on`): each record as one `info` log record `audit` with the record under `audit`, for a log collector that already reads the container's output. It needs `LOG_LEVEL` `info` or `debug` (otherwise the start stops with `AUDIT_STDOUT: needs LOG_LEVEL info or debug`). The logger re-encodes the record (keys sorted, `meta` compacted, `meta` keys that look like secrets shown as `[Redacted]`), so check hashes against the webhook or syslog copy, not this one.

**Retention per event type.** `AUDIT_RETENTION` is a comma list `<action prefix>=<days>`, for example `auth.=90,token.=365,scim.=730`: a prefix matches an action from its start, the longest matching prefix wins, days are 1 to 36500, and a malformed list stops the start naming the item. Records no prefix matches follow `AUDIT_RETENTION_DAYS` (unset: kept). Retention waits for the seal and for every configured sink: a record is deleted only once it is sealed and every configured sink has delivered it, so **a broken sink holds deletion back** until it delivers again (`audit-export-status` and its `failing` warning show it). Each run that deletes writes `audit.pruned` `{prefix, cutoff, deleted, beforeId}`, sealed like any record, so `verify-audit` judges a gone record by the runs recorded when it was deleted, not by today's `AUDIT_RETENTION`. A record whose transaction stayed open more than an hour and that lies more than 10 000 records behind can be deleted before the daily catch-up seals it (it was never sealed, so it is not reported). The chain rows of deleted records are removed 30 days after the longest retention in force, by the daily `audit-chain-prune`, but never past the position of a configured sink, and only over segments whose key is configured (`AUDIT_CHAIN_KEY` or `AUDIT_CHAIN_KEY_PREVIOUS`): it stops at an older segment with one `warn` `audit export: chain pruning stopped at segment <from_seq>: its key is not configured`, or `...: it was sealed without a key`. The latter repeats with every daily run: nothing can vouch for a segment sealed without a key, so its chain entries and every one after it stay (some 100 bytes per record); no action is needed, and setting `AUDIT_CHAIN_KEY` from the first start avoids it. If recording a run fails after its deletes (a database failover at that moment; logged as `audit retention: run failed`), its deletions stay unrecorded: `verify-audit` reports those records `deleted` from then on and `audit-chain-prune` stops. Without `audit_export`, `AUDIT_RETENTION` is ignored with one `warn` `audit export: AUDIT_RETENTION needs the audit_export feature; ignored`.

**Key rotation.**

1. Generate a new key. Set it as `AUDIT_CHAIN_KEY` and the old one as `AUDIT_CHAIN_KEY_PREVIOUS` (or `AUDIT_CHAIN_KEY_PREVIOUS_FILE`), and restart every replica. The sealer verifies the chain's head with the old key and opens a new segment from the next record (`audit.chain_segment` `{fromSeq}`).
2. Keep the old key. `verify-audit` needs it for the old segment (through `AUDIT_CHAIN_KEY_PREVIOUS` or `--key-file <file>`), and `audit-chain-prune` needs it until the old segment's chain rows are pruned. After a second rotation the oldest key is no longer configured: the prune stops at its segment (the `warn` above); set that key as `AUDIT_CHAIN_KEY_PREVIOUS` until a daily prune has passed it, then put the newer previous key back.
3. Right after the change `verify-audit` may report `changed segment from_seq=<n>` until the next seal pass (at most about 5 seconds) has sealed the segment's announcement; run it again.

The sealer never vouches for what it cannot verify. Without `AUDIT_CHAIN_KEY_PREVIOUS` it seals nothing after a key change and logs one `error` `audit export: the chain head was sealed with a key that is not configured; set AUDIT_CHAIN_KEY_PREVIOUS`. Removing `AUDIT_CHAIN_KEY` once a chain was sealed with it does the same (`...; restore AUDIT_CHAIN_KEY`): a key cannot be dropped silently. While sealing stops, the sinks stop at the last sealed record and retention deletes nothing; restore the key and both resume. A head that does not verify at all logs `audit export: the chain head does not verify; sealing stopped`: run `verify-audit`.

**Check it.** `mcp-registry verify-audit [--key-file <path> ...]` works with or without a licence (an auditor can check an install whose licence lapsed) and uses `AUDIT_CHAIN_KEY`, `AUDIT_CHAIN_KEY_PREVIOUS` and each `--key-file` (an older key in base64). It prints the counts, each segment's state and the problems (at most 100 lines), and writes `audit.verified`:

```
sealed: 18234
verified: 18190
pruned: 44
unsealed: 1
segment 1: verified
segment 15022: verified
unsealed id=18301
```

It exits 0 only when every segment verified and nothing was changed, deleted or broken (records not sealed yet alone are fine), otherwise 1 with `error: the audit chain does not verify`. Problem lines: `changed seq=<s> id=<id>`, `deleted seq=<s> id=<id>`, `chain broken at seq=<s>`, `changed segment from_seq=<s>`, `changed pruning id=<id>`, `changed anchor`, `unsealed id=<id>`; a segment whose key was not given is `not verified: key not given`.

`mcp-registry audit-export-status` (exit 0, no licence needed) shows the chain and every sink (`-` where nothing is known yet; "configured" reads the command's own environment, so run it in the server's, and says nothing of the licence: without `audit_export` a configured sink does not run):

```
chain: last seq 18234, unsealed 1, segment 15022 (key)
webhook: configured, position 18234, behind 0, last success 2026-12-08T10:15:02Z, failing since -, last error -
syslog: configured, position 18110, behind 124, last success 2026-12-08T10:09:41Z, failing since 2026-12-08T10:09:43Z, last error timeout
stdout: not configured, position -, behind -, last success -, failing since -, last error -
```

`unsealed` counts the records the sealer has not reached yet within its window; `behind` is the number of sealed records a sink has not delivered.

**Quick start and Helm.** `quickstart.compose.yml` passes every `AUDIT_*` variable through from your shell or `--env-file` (the `_FILE` forms and `AUDIT_SYSLOG_CA_FILE` name files inside the container, so they need a read-only mount of your own). The Helm chart takes the secrets only as keys of the existing Secret: add `audit-chain-key` (and `audit-chain-key-previous`, `audit-webhook-secret`, `audit-webhook-authorization`, `audit-syslog-ca` as needed) and set the matching `auditExport.chainKey`, `.chainKeyPrevious`, `.webhookSecret`, `.webhookAuthorization`, `.syslogCA` to `true`; put `AUDIT_WEBHOOK_URL`, `AUDIT_SYSLOG_URL`, `AUDIT_STDOUT`, `AUDIT_RETENTION` and `AUDIT_EXPORT_FROM` under `env` (the chart refuses the secret variables there).

**When the licence lapses.** Sealing and the sinks stop at their next run, with one `warn` `audit export: the licence no longer includes audit_export; export and sealing stopped`; retention stops holding records back while the `AUDIT_RETENTION` rules stay until a restart. Sealed rows and positions are kept; renew the licence and restart to resume. A restart while the licence is lapsed keeps sealing and the sinks off and ignores `AUDIT_RETENTION`, but once a chain exists each `AUDIT_RETENTION_DAYS` run is still recorded (under `AUDIT_CHAIN_KEY` when set), so `verify-audit` excuses the sealed records it deletes. Keep `AUDIT_CHAIN_KEY` set while the licence is lapsed: a run recorded without it carries no MAC, which a keyed chain does not accept, so the records it deleted are reported `deleted`. The core image records nothing, so records `AUDIT_RETENTION_DAYS` deletes while running it (`ALLOW_EE_DOWNGRADE=true`) are reported `deleted` afterwards.

## OIDC setup

Optional: skip this section to run without a provider (see "First admin").

Any OIDC provider works if it can put the person's groups (or roles) into one claim of the ID token or the UserInfo response: a flat list of names, or an object whose keys are the names. The claim name is `OIDC_GROUPS_CLAIM` (default `groups`), the requested scopes are `OIDC_SCOPES` (default `openid profile email groups`).

1. Create two groups: the login group (`mcp-users`) and the admin group (`mcp-admins`). Membership in either lets a person in; the admin group also makes them an admin.
2. Create a confidential OIDC client:
   - redirect URI: `https://<host>/api/auth/callback`;
   - PKCE: allowed (the gateway always sends S256);
   - make sure the groups claim is emitted (see the table below).
3. Put the issuer, client ID and client secret into `OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, and set `OIDC_SCOPES` / `OIDC_GROUPS_CLAIM` if your provider needs it.

| Provider                               | Settings                                                                                                                                                                 |
| -------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Pocket ID, Authentik, Authelia, Kanidm | defaults                                                                                                                                                                 |
| Keycloak                               | defaults; add a client scope `groups` with a Group Membership mapper (token claim name `groups`, "Full group path" off) and assign it to the client                      |
| Zitadel                                | `OIDC_SCOPES=openid profile email urn:zitadel:iam:org:projects:roles`, `OIDC_GROUPS_CLAIM=urn:zitadel:iam:org:project:roles`; use project roles named like the groups    |
| Microsoft Entra ID                     | `OIDC_SCOPES=openid profile email`, `OIDC_GROUPS_CLAIM=roles`; define app roles named like the groups and assign them (the `groups` claim carries object IDs, not names) |
| Auth0                                  | `OIDC_SCOPES=openid profile email`, `OIDC_GROUPS_CLAIM=https://<your-namespace>/groups`; add the claim to the ID token with a post-login Action                          |

These are starting points, not tested recipes; check the claims your provider actually issues (for example on its token preview page) if login answers `/?loginError=not_allowed`.

Check the issuer with `curl -s https://id.example.com/.well-known/openid-configuration`. If login redirects to `/?loginError=idp_unavailable`, the gateway cannot reach `OIDC_ISSUER`; `/mcp` and existing tokens keep working.

Disabling a person in the UI revokes all their sessions and tokens and deletes their connections to services (an OAuth grant is also revoked at its provider); after being enabled again they connect again.

A person whose provider now sends another subject (the claim `OIDC_SUBJECT_CLAIM` names) would be a new person, losing their tokens, connections and groups. Re-key them first: `mcp-registry rekey-user --from <old sub> --to <new sub>` changes the sub of the existing person (same row: sessions, tokens, connections and local groups stay; audit `user.rekey` with `from` and `to`). It refuses an unknown `--from`, a service account, `--from` equal to `--to` (exit 2) and a `--to` that any person or service account already holds (exit 1, `conflict`). To move a Microsoft Entra ID install to the object ID as the subject (needed for the enterprise edition's [SCIM provisioning](#scim-provisioning-enterprise-edition)), set `OIDC_SUBJECT_CLAIM=oid` (the `oid` claim of the ID token) and re-key every existing person from their old sub to their object ID.

With the enterprise edition's [SCIM provisioning](#scim-provisioning-enterprise-edition), a person the identity provider provisions is _linked_ to it. The provider owns a linked person only while the gateway runs in the **directory mode**, which the enterprise edition turns on at start when `SCIM=on` and the licence includes `scim`; with the mode off (the core edition, `SCIM=off`, or a licence without `scim` at start) a linked person is treated exactly as anyone else (groups and role from the sign-in's claim, Disable and Enable, where enabling also clears the provider's deactivation, `create-user` role flags, sign-ins and links lift suspensions) and the link only waits for the mode to come back. With the mode on, a linked person is marked "Managed by IdP" on the Users page. Their name, email and whether they are enabled come only from the provider, and so do their groups and role from the provider's first group push that sets them on: from then on a sign-in ignores the groups claim and is judged on the groups the provider sent through SCIM (the role is the one `OIDC_ADMIN_GROUP` gives those groups now), and neither suspends nor lifts a suspension (the provider's group changes suspend and restore them; a suspended person's sign-in is refused, through a sign-in link too: 403 `forbidden`). A person the provider created starts there (with no groups until a group names them); a person who had signed in before the provider linked them keeps following the sign-in's claim for their groups and role, as anyone, until the provider's first group change names them (a provider that assigns people one by one, such as Entra ID Free, may never send one), so an admin who leaves the admin group is demoted at their next sign-in. A sign-in always keeps the stored name and email, and `create-user --admin` or `--member` on their sub is refused with `error: directory_managed: managed by the identity provider: change it there` (exit 1; without a role flag it only stamps the sign-in time and adds local groups). Instead of Disable and Enable the Users page offers **Block** and **Unblock**: a block ends their access as disabling does (audit `user.block`), and the provider cannot lift it; unblocking (`user.unblock`) lifts only the block, so a person the provider deactivated stays disabled until it activates them again. Tokens, sign-out and sign-in links stay the administrator's. Local groups and a server's grant by id grant a linked person nothing while the mode is on: their access comes from the provider's groups alone (a membership or a grant is kept and counts again once they are unlinked or the mode is off). An administrator can **unlink** a person, in either mode: **Unlink from identity provider** on the Users page, `POST /api/users/:id/unlink` (204; 404 `not_found` for an unknown or unlinked person) or `mcp-registry unlink-user <sub>`. Unlinking drops the link and folds the provider's state into the ordinary one (a block and the provider's deactivation are dropped; an enabled person stays enabled, a disabled one disabled; audit `user.directory_unlinked`): from then on the gateway manages the person. The provider's SCIM record of an unlinked person is dropped the next time SCIM meets it (a `GET` of its id answers 404, it leaves the lists, and its `userName` is free again), so a provider that still has the person in scope creates them again with a `POST`: the same subject links the same person again.

A sign-in the provider refuses suspends a person who already exists: when their groups no longer include the login or admin group (`/?loginError=not_allowed`), their API tokens are answered 401 with `WWW-Authenticate: Bearer error="invalid_token", error_description="access suspended: sign in to the web UI to restore it"`, their web sessions are refused while the suspension lasts (they are not ended or deleted: a session still within its idle and absolute limits works again once the suspension is lifted), and the Users page marks them "Suspended". Nothing is revoked: their next successful sign-in (through the provider, or with a `login-link` from an operator) lifts the suspension and the same tokens work again. A provider that drops the groups claim for a moment therefore stops agents only until the person signs in again; to shut someone out for good, disable them. The audit log records `auth.access_suspended` (once per suspension) and `auth.access_restored`. Each refused request of a suspended person's token counts as a failed token attempt for the client address (30 per minute, then 429 with `Retry-After`), as does a token refused by `OIDC_MAX_LOGIN_AGE_DAYS`, so an agent that keeps retrying can lock out its own address for a minute.

## Adding upstream servers

Upstreams must speak **Streamable HTTP**. Each server has a `slug` (kebab-case, the prefix of its tool refs, cannot be changed later), a URL, an auth mode, access (everyone, or a list of groups and of people), a call timeout and an optional daily limit per person.

**Access.** `{"kind": "all"}` opens a server to everyone who may sign in. `{"kind": "groups", "groups": ["dev", "local:ops"], "users": ["<user id>", ...]}` opens it to the members of those groups (from the identity provider, or [local groups](#local-groups)) and to the people named by their user id (people and service accounts, at most 100; the ids are those of `GET /api/users`). `users` is optional and `groups` may be empty when someone is named, so a server can be granted to one person without a group for them. An id nobody has is refused (`invalid_access` `unknown user <id>`). With the enterprise edition's [SCIM provisioning](#scim-provisioning-enterprise-edition) serving, a person the identity provider manages gets access from the provider's groups alone: neither a grant by id nor a local group opens a server to them (both count again once they are unlinked or SCIM is off). Admins may use every active server, and nobody a disabled one.

| Auth mode       | Credentials                                                                                                       |
| --------------- | ----------------------------------------------------------------------------------------------------------------- |
| `none`          | No header is sent.                                                                                                |
| `shared_secret` | One secret for the server, set by an admin, sent by the gateway for everyone.                                     |
| `pat_user`      | Each person stores their own personal access token in **Connections**.                                            |
| `oauth_user`    | Each person connects their account via OAuth 2.0 (Authorization Code + PKCE); tokens are refreshed automatically. |

For all modes except `none` you set a header name and a template containing `{secret}`, e.g. `Authorization` / `Bearer {secret}`. Names the HTTP layer or a proxy owns are refused (`Host`, `Cookie`, `Content-Length`, `Transfer-Encoding`, `Connection`, `Upgrade`, `TE`, `Trailer`, `Keep-Alive`, `X-Request-Id`, `Proxy-*`, `X-Forwarded-*`); a server saved with one before 2.1.0 keeps it. Secrets in the form are write-only. Changing the address a secret is sent to clears the stored secret, so it is never sent anywhere new: the URL of a `shared_secret` server, or the token URL, revoke URL or client ID of an OAuth server (changing the mode does too). The form warns before saving; enter the secret again.

**Order matters:** add the server, then connect your own account in **Connections**, then press **Sync**. For `oauth_user` and `pat_user` servers the first sync right after creation reports that an admin connection is needed; that is expected. Scheduled syncs use the connection of the last admin who synced the server successfully; if that person loses the admin role, another admin with a connection must press Sync once.

### Gitea (`oauth_user`)

1. Run `gitea-mcp` in HTTP mode, with no global token (each request carries the person's token), reachable from the gateway and not published:

   ```yaml
   gitea-mcp:
     image: docker.gitea.com/gitea-mcp-server
     command: ['/app/gitea-mcp', '-t', 'http', '--port', '8080', '-H', 'https://gitea.example.com']
   ```

2. In Gitea: Site Administration -> Applications -> OAuth2 Applications -> create an app, **Confidential Client** on, redirect URI `https://<host>/api/connections/callback`. Save the client ID and secret.
3. Add the server in the gateway:

   | Field             | Value                                                |
   | ----------------- | ---------------------------------------------------- |
   | URL               | `http://gitea-mcp:8080/mcp`                          |
   | Auth mode         | `oauth_user`                                         |
   | Authorize URL     | `https://gitea.example.com/login/oauth/authorize`    |
   | Token URL         | `https://gitea.example.com/login/oauth/access_token` |
   | Revoke URL        | empty (Gitea has no RFC 7009 endpoint)               |
   | Client ID, secret | from step 2                                          |
   | Scopes            | empty (Gitea then grants the user's full access)     |
   | Header / template | `Authorization` / `Bearer {secret}`                  |

A request with an invalid token to `gitea-mcp` returns HTTP 401; a connection error instead means the containers are not on the same network.

### YouTrack (`oauth_user`)

YouTrack has a built-in MCP endpoint at `/mcp`. OAuth goes through Hub (built into YouTrack at `<youtrack>/hub`, or standalone).

1. Hub -> Services -> New service: redirect URI `https://<host>/api/connections/callback`, set a secret. The service ID is the client ID.
2. Note the ID of the **YouTrack** service in Hub: it is the scope.
3. Add the server:

   | Field                      | Value                                                                                                                 |
   | -------------------------- | --------------------------------------------------------------------------------------------------------------------- |
   | URL                        | `https://youtrack.example.com/mcp`                                                                                    |
   | Auth mode                  | `oauth_user`                                                                                                          |
   | Authorize URL              | `<hub>/api/rest/oauth2/auth`                                                                                          |
   | Token URL                  | `<hub>/api/rest/oauth2/token`                                                                                         |
   | Client ID, secret          | from step 1                                                                                                           |
   | Scopes                     | the YouTrack service ID from step 2                                                                                   |
   | Extra authorize parameters | `access_type=offline` (**required**: without it Hub issues no refresh token and the connection expires after an hour) |
   | Header / template          | `Authorization` / `Bearer {secret}`                                                                                   |

### A server with a shared key (`shared_secret`)

For an MCP server protected by one API key: auth mode `shared_secret`, header e.g. `Authorization` with template `Bearer {secret}` (or `X-API-Key` / `{secret}`), and the key as the server secret. Every permitted person calls it with the same key; the call log still records who called what.

Servers can also be created from a JSON file (`ServerInput` in `packages/contracts/src/servers.ts`); the secret is read from stdin or an environment variable, never from the command line:

```sh
docker compose exec -T -e UPSTREAM_KEY app mcp-registry create-server --json /dev/stdin \
  --as <admin-sub> --secret-env UPSTREAM_KEY < server.json
```

The app's filesystem is read-only, so the file arrives on stdin; `-e UPSTREAM_KEY` hands your shell's value of the variable to the command (and only to it).

## MCP protocol versions

The gateway speaks MCP revision `2026-07-28` to upstream servers, and the classic revisions `2025-11-25`, `2025-06-18`, `2025-03-26`, `2024-11-05` and `2024-10-07` as before; agents may use either era against the gateway's own `/mcp`. Nothing is configured: the gateway asks the upstream with a `server/discover` request at every synchronisation and uses the newest era it answers in (a server that does not know the request is spoken to the classic way). The era found is remembered per upstream URL for calls, and when a call meets a refusal that shows the server changed, the gateway probes again once and carries on in the era it then finds. Gitea, YouTrack, Grafana and Coolify, for example, answer in the new era; Gitea and Grafana keep serving the classic one too.

An admin sees the version in use on the server's page, in the row **MCP protocol**, once a synchronisation has found it. A server that lists no revision the gateway knows fails its synchronisation with `the server supports no MCP version the gateway knows (server: <versions>)` (audit `server.sync` `error: unsupported_protocol`); its tools stay as they were.

In the new era the gateway sets the headers `MCP-Protocol-Version`, `Mcp-Method`, `Mcp-Name` and `Mcp-Param-*` itself, and its values win over an auth header of the same name. A server whose auth header is named `Mcp-Method`, `Mcp-Name` or `Mcp-Param-*` therefore loses that credential header towards a new-era upstream: edit the server and give the header another name (the names are refused for new servers and for edits that change the header). A tool whose schema carries an invalid `x-mcp-header` annotation is left out of the catalog in the new era, and the synchronisation lists it as skipped.

**Tool-list changes.** When an upstream announces `tools.listChanged` at a synchronisation, the replica that leads keeps one change stream open to it (`subscriptions/listen` in the new era, the session's event stream in the classic one) and synchronises the server about 10 seconds after the upstream reports a change, so new or changed tools appear without waiting for `SYNC_INTERVAL_HOURS` or pressing Sync. The synchronisation is the scheduler's (audit `server.sync` with `via: scheduler`, written only when something changed); its `catalog sync` log record carries `via: list_changed`. An upstream that refuses the credential, answers 401 or offers no stream is not watched until its next successful synchronisation; a broken stream is reopened after 5 seconds, doubling to 5 minutes, and once a reopened stream is up the server is synchronised once, since the upstream does not announce what changed while no stream was open (a redeploy). Every edit reopens the stream once, and so does a synchronisation that changes the administrator whose credential the stream uses; a synchronisation that changes nothing the stream depends on keeps it open. `UPSTREAM_WATCH=off` turns it off.

**Trace context.** An agent that sends a W3C trace context (`traceparent` and `tracestate`, in the `_meta` of a `2026-07-28` request or as HTTP headers) has it forwarded to the upstream of its `call_tool`: as headers in both eras and in `_meta` in the new one. `baggage` is never forwarded, an invalid `traceparent` is dropped, and a synchronisation sends none. The access log record of the request and the records of a failed call name its `traceId`. `traceparent`, `tracestate` and `baggage` cannot be chosen as a server's auth header name.

## Operations

### CLI

Inside the container: `mcp-registry <command>` (on the `PATH`, same environment as the server; `docker compose exec app mcp-registry <command>`). Exit codes: 0 success, 1 operation failed, 2 bad invocation.

| Command                                                                                  | Purpose                                                                                                                                                                                                                                                                                                                         |
| ---------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `create-user --sub <sub> --name <name> [--admin \| --member] [--group <local:name> ...]` | Create or update a person as a first login would. Idempotent by `sub`; an existing person keeps their role unless `--admin` (promote) or `--member` (demote) is given. Each `--group` adds the person to that local group, created when missing (see "Local groups"); a name that is not `local:<words-with-dashes>` is exit 2. |
| `rekey-user --from <sub> --to <sub>`                                                     | Change a person's sub, keeping their sessions, tokens, connections and groups (see "Moving people to another subject"). Exit 1 for an unknown `--from`, a service account or a `--to` already in use.                                                                                                                           |
| `unlink-user <sub>`                                                                      | Take a person back from the identity provider (see "OIDC setup"): exit 0 prints `unlinked <sub>`; exit 1 for an unknown sub (`not_found: user not found`) or a person not linked (`not_found: user is not linked to the identity provider`).                                                                                    |
| `create-token <sub> --name <name> [--days <days>]`                                       | Issue an `sk_` token and print the `claude mcp add` command. It expires after `<days>` days (default and maximum: `API_TOKEN_MAX_DAYS`).                                                                                                                                                                                        |
| `rotate-token <sub> --name <name> [--days <d>] [--grace-hours <h>]`                      | Replace the live tokens named `<name>` by a new one, printed alone; the earlier ones stop after `<h>` hours (default 24, 0 to 720). See "Rotating an agent's token".                                                                                                                                                            |
| `login-link <sub>`                                                                       | Print a one-time sign-in link (15 minutes) for an existing, enabled person. For servers without OIDC, or emergency access.                                                                                                                                                                                                      |
| `create-service-account --name <name> [--group <group> ...]`                             | Create a service account (see "Service accounts") and print its sub `svc-<name>`, the only stdout line. A name already taken is exit 1.                                                                                                                                                                                         |
| `create-server --json <file> --as <admin-sub> [--secret-env <VAR>]`                      | Create a server and sync it. The secret comes from `<VAR>` or stdin. Exit code 1 when the first sync fails (the server stays created; run `sync` later).                                                                                                                                                                        |
| `sync <slug> [--as <admin-sub>]`                                                         | Sync a server's tools (without `--as`: as the scheduler).                                                                                                                                                                                                                                                                       |
| `reindex`                                                                                | Rebuild the search index (if `search_tools` misses a tool that is in the catalog); prints `reindexed <N> tool(s)`.                                                                                                                                                                                                              |
| `rotate-secrets-key`                                                                     | Re-encrypt every stored secret from `SECRETS_KEY_OLD` to `SECRETS_KEY`. Safe to repeat.                                                                                                                                                                                                                                         |
| `reset-key-check --yes`                                                                  | Remove the stored key check so the next start records the configured `SECRETS_KEY` (see "Recovering from a key mismatch").                                                                                                                                                                                                      |
| `license`                                                                                | Enterprise edition only: print the licence status, customer, seats in use, expiry and features (see "Licence key"); exit 0 whatever the status.                                                                                                                                                                                 |
| `create-scim-token --name <name>`                                                        | Enterprise edition, whatever `SCIM` says: create a bearer token for an identity provider's SCIM client and print it as the only stdout line (shown once; only its SHA-256 is kept; audit `scim.token_create`). A live token of that name: exit 1 `scim_token_exists`.                                                           |
| `list-scim-tokens`                                                                       | Enterprise edition, whatever `SCIM` says: one line per SCIM token, live and revoked, by name (oldest first within a name): name, `created <time>`, `last used <time>` or `last used never`, `live` or `revoked <time>`, separated by tabs (times in UTC, RFC 3339).                                                             |
| `revoke-scim-token --name <name>`                                                        | Enterprise edition, whatever `SCIM` says: revoke the live SCIM token of that name at once (audit `scim.token_revoke`) and print `revoked the SCIM token "<name>"`; the name can then be used again. No live token of that name: exit 1 `not_found`.                                                                             |
| `verify-audit [--key-file <path> ...]`                                                   | Enterprise edition, whatever the licence says: check the audit chain (see "Audit export"); prints the counts, each segment's state and the problems; exit 1 with `error: the audit chain does not verify` when a record was changed or deleted, the chain is broken or a segment could not be verified.                         |
| `audit-export-status`                                                                    | Enterprise edition, whatever the licence says: the audit chain's last seq, unsealed records and segment, then each sink's position, backlog, last success and failure (see "Audit export"); exit 0.                                                                                                                             |
| `--version`                                                                              | Print the gateway version (needs no configuration and no database).                                                                                                                                                                                                                                                             |
| `healthcheck`                                                                            | The image's `HEALTHCHECK`: exit 0 when `GET /healthz` on `127.0.0.1:$PORT` answers 200, else 1 (needs no configuration).                                                                                                                                                                                                        |

### Rotating `SECRETS_KEY`

1. Generate a new key and keep the old one until rotation is done.
2. Set `SECRETS_KEY_OLD=<current key>`, `SECRETS_KEY=<new key>`, restart. Both keys open secrets meanwhile, so calls keep working; a warning is logged on each start.
3. Run `mcp-registry rotate-secrets-key`. It reports how many server secrets and connections were re-sealed and a `key check:` line (`re-sealed`, `already current`, `none stored` or `cannot be read with either key`). Exit code 1 lists records that neither key opens (wrong old key?).
4. Run it again: it should report `0 re-sealed` and `key check: already current`. Remove `SECRETS_KEY_OLD` and restart.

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

### Key check and secrets from files

At every start the server compares `SECRETS_KEY` with a check value kept in the database. The check proves that the key is the one that was recorded on the first start with the check; it does not test the stored secrets themselves. On the first start, and the first start after upgrading from 0.1.0, the value is created from whatever key is configured at that moment. If the key opens it, the server continues. If only `SECRETS_KEY_OLD` opens it, the server continues and logs a warning to run `rotate-secrets-key`. If neither opens it, the server logs one fatal record and exits with code 1. The server never generates or replaces the key itself.

`SECRETS_KEY_FILE`, `PGPASSWORD_FILE` and `OIDC_CLIENT_SECRET_FILE` (and, in the enterprise image, `LICENSE_KEY_FILE`) read the key, the database password and the OIDC client secret (and the licence key) from files (for example Docker secrets, `OIDC_CLIENT_SECRET_FILE=/run/secrets/oidc_client_secret`); surrounding whitespace is trimmed. Set either the variable or its `_FILE` twin, not both: that is a startup error, as is an unreadable or empty file. Errors name the variable (`SECRETS_KEY_FILE` for a bad key read from a file) and the path, never the content.

CLI commands warn on stderr when the stored check does not match the configured key; `create-server`, which would seal a new secret with the wrong key, is refused (exit 1). `rotate-secrets-key` and `reset-key-check` run regardless.

### Recovering from a key mismatch

The app logs `SECRETS_KEY does not match the data in this database; ...` and restarts in a loop. First find out which case you are in.

**1. The server pinned a wrong key on the first start after an upgrade.** The check value is created from whatever key is configured on the first start with the check; it does not test existing secrets. If that key was wrong, the right key now looks like a mismatch. Put the right key back (`SECRETS_KEY` in `.env`, or the `secrets_key` file), remove the check, start:

```sh
docker compose run --rm app mcp-registry reset-key-check --yes   # docker-compose.yml + .env
docker compose up -d
```

For the quick start, the key is the `secrets_key` file in the `secrets` volume. Stop the stack, write the right key into the file (the same command as in the rotation section, with `$KEY` holding the right key), remove the check and start:

```sh
docker compose -p mcp-registry down                                           # not "down -v"
printf '%s\n' "$KEY" | docker run --rm -i -v mcp-registry_secrets:/secrets \
  --entrypoint sh pgvector/pgvector:pg17 -c 'cat > /secrets/secrets_key'
docker compose -p mcp-registry -f quickstart.compose.yml run --rm app mcp-registry reset-key-check --yes
docker compose -p mcp-registry -f quickstart.compose.yml up -d
```

Run the `-f quickstart.compose.yml` commands (here and in case 3) with the same `--env-file` and environment (including `MCP_REGISTRY_IMAGE`, if you set it) as when you started the stack; otherwise Compose recreates the stack with default settings.

When the app is in a restart loop `docker compose exec` fails ("container is restarting"); `run --rm` starts a separate one-off container with the same configuration and does not need the app to be up (the database starts if it is not running). The command prints `key check removed: the next start records the configured SECRETS_KEY`; the running app picks the new check up on its next restart attempt.

**2. The key is lost for good.** Server secrets and personal connections cannot be recovered. Put a new key in place (`openssl rand -base64 32`) and run the same `reset-key-check --yes`. People, tokens, the catalog and the call log remain; every server secret (UI: server, secret) and every person's connection must be entered again. Servers sealed under the lost key fail with an internal error until then.

**3. Quick start: the `secrets` volume was lost, `pgdata` kept.** `init` generates a new key and a new database password; Postgres still has the old password, so the app cannot connect. Set the database password to the new one, then continue as in case 2:

```sh
docker compose -p mcp-registry exec -T db sh -c \
  'printf "alter user mcp password '\''%s'\'';\n" "$(cat /secrets/pg_password)" | psql -U mcp -d mcp'
docker compose -p mcp-registry -f quickstart.compose.yml run --rm app mcp-registry reset-key-check --yes
```

`alter user` prints `ALTER ROLE`; the app then connects, and the second command ends the key mismatch loop. Do not use `down -v`: it deletes the data too.

### Audit log

Admins read the audit log on the Audit page or through `GET /api/audit` (session only, newest first). It records what people and the gateway did: server, tool, token, connection and user changes, sign-ins and refused sign-ins, scheduled syncs that failed or changed tools, CLI operations such as key rotation. Each record has `id`, `at`, `actorId` (null for the gateway itself), `action`, `target` and `meta` (never a secret value), and since 2.3.0 the request context it was written in:

- `ip`: the client address of the HTTP request (behind `TRUST_PROXY`, the `X-Forwarded-For` hop by the same rule as the rate limiters); null outside a request (CLI, scheduler, outbox handlers).
- `requestId`: the request's `X-Request-Id`, the same value as `reqId` in the access log, so a record leads to its log lines.
- `via`: how the request came in: `session` (the web UI), `token` (an `sk_` token on `/mcp`), `oauth` (an MCP client's `oat_` token on `/mcp`), `scim` (an identity provider's SCIM client, enterprise edition), `cli`, `scheduler` or `system` (the gateway on its own: outbox handlers, start hooks); null for an anonymous request such as a sign-in or an OAuth callback.

Since 2.3.0 an OIDC sign-in also records what it changed about the person, by the person about themselves and together with the sign-in: `user.create` on the first one (`meta`: `sub`, `via: oidc`), `user.role_changed` (`from`, `to`) and `user.groups_changed` (`added`, `removed`: sorted, at most 50 names each, with `truncated: true` when cut) when the identity provider's groups changed them. When failed `sk_` token checks lock an address out (the 31st within a minute), `auth.token_ip_locked` is written once for that lock, with no actor, the address as `ip` and `retryAfterSec` in `meta`; at most 60 such records a minute are written, the lockouts past that still apply.

Records written before 2.3.0 have all three null. The query takes `actor` (a person's id), `action` (exact), `from` and `to` (inclusive, ISO date-times with an offset, e.g. `2026-12-05T00:00:00Z`), `before` (an id, to page back) and `limit` (1-500, default 100); the filters combine, and a bad value is a 422 naming the parameter. Records are kept for good unless `AUDIT_RETENTION_DAYS` is set; it removes the client addresses with the records.

### Things to know

- **OAuth providers must be on HTTPS and on the same registrable domain as the gateway** (e.g. `git.example.com` and `mcp.example.com`). The session cookie is `SameSite=Strict`, so the browser does not send it on the redirect back from a provider on another site, and the connection fails with `error=unauthenticated`.
- **Cookie names.** With `COOKIE_SECURE=true` (the default) the session cookie is `__Host-mcp_session` (`Secure`, `Path=/`, no `Domain`, so another host of the same site cannot set or replace it) and the sign-in binding cookie `__Secure-mcp_login`; with `COOKIE_SECURE=false` they are `mcp_session` and `mcp_login`, since browsers refuse the prefixes on a cookie without `Secure`. Changing `COOKIE_SECURE` (or upgrading from 2.1.x with it on) signs everyone out once: the old name is not read.
- **A wrong OAuth client secret** does not break people's connections, but once their access tokens expire every call to that server fails as "unavailable" (`transport_error` in the call log) until the secret is fixed. Nobody has to reconnect. When rotating a client secret, update it in the gateway first, then revoke the old one at the provider.
- **Search threshold.** `SEARCH_MIN_SIMILARITY` (default `0.83`, calibrated for the bundled model) is the floor for vector matches. Lower it (e.g. `0.80`) if the agent misses obvious tools, raise it if it finds unrelated ones. A restart is enough; no reindex. Recalibrate if you switch to another embedding model.
- **Large tool outputs.** Claude Code truncates MCP tool output at about 25k tokens (`MAX_MCP_OUTPUT_TOKENS`); raise it on the client (`MAX_MCP_OUTPUT_TOKENS=100000 claude`) for large results. The gateway's 20 MiB `UPSTREAM_MAX_RESPONSE_BYTES` only protects server memory.
- **Scope.** Streamable HTTP upstreams only (no stdio, no legacy SSE). Tools only: MCP resources and prompts are not proxied.
- Call arguments and results are never logged. Daily limits reset at midnight UTC.

## Versioning and upgrades

Releases follow [semantic versioning](https://semver.org); changes are listed in [CHANGELOG.md](./CHANGELOG.md). The version is shown by `mcp-registry --version`, under your name in the web UI sidebar, in the `serverInfo` that `/mcp` reports to MCP clients, and in the `version` field of the `starting` and `listening` log records.

### What stays stable within 2.x

- **Environment variables:** names and meaning. New ones may be added. The defaults of tuning values (`SEARCH_MIN_SIMILARITY`, `SYNC_INTERVAL_HOURS`, `CALL_LOG_RETENTION_DAYS`, `UPSTREAM_MAX_RESPONSE_BYTES`, `MCP_MAX_BODY_BYTES`) may change in a minor release, with a changelog entry. Embeddings stay 384-dimensional for all of 2.x.
- **CLI:** command names, arguments and exit codes (0 success, 1 operation failed, 2 bad invocation). Output text is for people and may change, except that `create-token` prints the token on the first line of stdout (the second line is the `claude mcp add` command, the reminder goes to stderr) and `login-link` prints the link as the only line on stdout.
- **`/mcp`:** Streamable HTTP at `/mcp` with `Authorization: Bearer sk_...`; the four tools `list_servers`, `search_tools`, `describe_tool`, `call_tool`; their input and output fields are not removed or changed in meaning (new optional fields may appear); the `<server>.<tool>` ref format.
- **OAuth for MCP clients (from 2.4.0):** the metadata paths `/.well-known/oauth-protected-resource` (with `/mcp`, and with the path of `PUBLIC_URL` inserted) and `/.well-known/oauth-authorization-server`, which RFC 9728 and RFC 8414 fix; the `resource_metadata` and `scope="mcp"` parameters of the 401 challenge from `/mcp`; the variables `MCP_OAUTH` and `OAUTH_MAX_SESSION_DAYS` (and from 2.6.0 `MCP_OAUTH_CIMD` and the metadata's `client_id_metadata_document_supported`). The endpoints under `/oauth/` (`register`, `authorize`, `token`, `revoke`) are not a promise: clients read them from the metadata, so they may move within that prefix. Route the whole `/oauth/` prefix to the gateway, not the four paths one by one.
- **URLs registered outside the gateway:** `<PUBLIC_URL>/api/auth/callback` and `<PUBLIC_URL>/api/connections/callback`; `/healthz` answers 200 with the body `ok`.
- **Probes (from 2.3.0):** `GET /readyz` and `GET /livez` on the main port, with the meaning described under [Probes](#probes).
- **Audit export (enterprise edition, from 2.6.0):** the `AUDIT_*` variables, the export record (`"v":1` and its keys), the webhook's headers and signature, the syslog message layout and framing, and the commands `verify-audit` and `audit-export-status` with their exit codes.
- **Metrics (from 2.3.0):** the `METRICS_PORT` variable and the names and labels of the `mcp_registry_*` metrics listed under [Metrics](#metrics). New metrics and label values may be added; none is renamed or removed within 2.x.
- **Data:** a database from an earlier 2.x is upgraded automatically at startup; existing `sk_` tokens, sessions and connections keep working across upgrades. The tables themselves are internal: do not read or write them.
- **Deployment names that the documented commands rely on:** in `quickstart.compose.yml` the project name `mcp-registry`, the services `app`, `db`, `init` and the volumes `secrets` and `pgdata`; in the image, port 3000 and the `mcp-registry` command.

Not covered: the individual endpoints under `/oauth/` (see above), the rest of `/api/**` (the web client's internal interface), and the shape and text of log records. Agents use `/mcp`, scripts use the CLI; for automation use `login-link`, not log parsing (the `grep "one-time link"` above is a convenience for a person).

### Image tags

`ghcr.io/ai-pipes/mcp-registry` is published for tagged releases only, and only after the release workflow has tested the image. `2.0.1` is exactly that release; `2.0` and `2` point to the latest release of their line and `latest` to the latest release overall. The workflow sets them from the tag that was pushed last, not from the highest version. 1.x is unsupported, and neither an upgrade from it nor a return to it is supported; `1`, `1.0` and `1.0.1` stay on 1.0.1 and receive no further releases (see [SECURITY.md](SECURITY.md)). To control when you upgrade, pin an exact tag, for example `MCP_REGISTRY_IMAGE=ghcr.io/ai-pipes/mcp-registry:2.0.1`.

### Supply chain

- The images and the Helm chart are signed with cosign (keyless) by the release workflow of a `v*` tag; each image carries a build provenance and an SPDX SBOM attestation. Check them as shown in [Verifying the image](#verifying-the-image).
- Every image is scanned with Grype before it is pushed; base images are pinned by digest, GitHub Actions by commit SHA, and downloaded files (ONNX Runtime, the embedding model) by SHA-256.
- The parsers of untrusted input (the `/mcp` JSON-RPC handler, MCP OAuth's redirect addresses, the licence key) are fuzzed every night.
- The [OpenSSF Scorecard](https://scorecard.dev/viewer/?uri=github.com/ai-pipes/mcp-registry) is published weekly.
- Each release's GitHub page carries its changelog and the verification commands, but no binaries: what is signed is the images and the chart, not files attached to the release.
- How vulnerabilities are reported and handled: [SECURITY.md](SECURITY.md).

### Verifying the image

From 2.3.0 on, the release workflow signs every published image and attaches two attestations to it, all for the digest of the multi-architecture manifest list that the tags point to:

- a **cosign signature**, keyless: [Sigstore](https://www.sigstore.dev) certifies the GitHub Actions identity of the release workflow run for the tag, and the signature is recorded in the public transparency log. No signing key exists that could leak. Policy controllers (Kyverno, the Sigstore policy-controller) can require it.
- **build provenance** (SLSA, from `actions/attest-build-provenance`): which workflow, commit and run built the image.
- an **SBOM** in SPDX (generated by Syft from the published image, the linux/amd64 platform; the arm64 image is built from the same inputs).

Before the image is pushed, both architectures are scanned with [Grype](https://github.com/anchore/grype): a critical vulnerability with a fix available stops the release. Releases up to 2.2.1 carry neither the signature nor the attestations.

Check a tag (or a digest) with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) 3.x and the [GitHub CLI](https://cli.github.com). The release workflow signs with cosign 3, which stores the signature as a Sigstore bundle attached to the image (an OCI referrer), not under the `sha256-<digest>.sig` tag older versions look for: cosign 2.x answers `no signatures found` unless it is given `--new-bundle-format` (checked with 2.6). The same holds for the chart's signature.

```bash
cosign verify ghcr.io/ai-pipes/mcp-registry:2.3.0 \
  --certificate-identity-regexp '^https://github.com/ai-pipes/mcp-registry/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

gh attestation verify oci://ghcr.io/ai-pipes/mcp-registry:2.3.0 -R ai-pipes/mcp-registry
gh attestation verify oci://ghcr.io/ai-pipes/mcp-registry:2.3.0 -R ai-pipes/mcp-registry \
  --predicate-type https://spdx.dev/Document/v2.3
```

The first command proves the image was signed by this repository's release workflow for a `v*` tag; the second checks the build provenance, the third the SBOM attestation (`--format json` prints the SBOM itself). The release workflow runs the same checks on the image it has just published.

The enterprise image (from 2.6.0) is signed and attested by the same workflow run, so it is checked with the same identity and repository; only the image name differs:

```bash
cosign verify ghcr.io/ai-pipes/mcp-registry-ee:2.6.0 \
  --certificate-identity-regexp '^https://github.com/ai-pipes/mcp-registry/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

gh attestation verify oci://ghcr.io/ai-pipes/mcp-registry-ee:2.6.0 -R ai-pipes/mcp-registry
gh attestation verify oci://ghcr.io/ai-pipes/mcp-registry-ee:2.6.0 -R ai-pipes/mcp-registry \
  --predicate-type https://spdx.dev/Document/v2.3
```

### Upgrading

There are no down migrations, so a backup is the way back. In the commands below, `docker compose` is the one you already use for the stack (the quick start needs `-p mcp-registry`, plus the same `--env-file` or environment as before).

1. **Back up the database and the key.** Source layout (`docker-compose.yml` + `.env`):

   ```sh
   docker compose exec -T db pg_dump -Fc -U mcp -d mcp > mcp-$(date +%F).dump
   cp .env .env.backup                       # holds SECRETS_KEY
   ```

   Quick start (the key is the `secrets_key` file in the `secrets` volume):

   ```sh
   docker compose -p mcp-registry exec -T db pg_dump -Fc -U mcp -d mcp > mcp-$(date +%F).dump
   (umask 077; docker compose -p mcp-registry exec -T app cat /secrets/secrets_key > secrets_key.backup)
   ```

   Keep the dump and the key together: a database restored without its key has no usable secrets.

2. **Upgrade.** Source layout: check out the release tag and rebuild.

   ```sh
   git fetch --tags && git checkout v<version>
   docker compose up -d --build
   ```

   Quick start: replace your saved `quickstart.compose.yml` with the one from the release tag, then pull and start with the same `--env-file` or environment as before. The `--env-file my.env` flag in the commands below is needed only if you started the stack with a settings file; without one, run the same commands without it. `up -d` alone does not pull a tag that is already cached; `pull` fetches the new image and `up -d` then recreates the app.

   ```sh
   docker compose -p mcp-registry --env-file my.env -f quickstart.compose.yml pull
   docker compose -p mcp-registry --env-file my.env -f quickstart.compose.yml up -d
   ```

**Upgrading to 2.2.0 revokes every API token.** Its migration `0011_token_expiry.sql` revokes every `sk_` token that still worked (tokens now expire, see `API_TOKEN_MAX_DAYS`). After the upgrade an agent's token is refused with `error_description="token revoked by the upgrade to 2.2: create a new one at <PUBLIC_URL>/tokens"`: create a new token on the Tokens page or with `create-token` and give it to the agent. 2.2.0 is also the first 2.x release with a migration, so going back to 2.1.x means restoring the dump of step 1 (see "Going back").

3. **Start with the key you have been using.** The first start with a version that has the key check records it; a different key later stops the server (see "Recovering from a key mismatch"). Migrations run at startup under a lock; check `docker compose logs app` for the `starting` record with the new version and for `listening`.

### Going back

**From an enterprise edition (`-ee`) to the core.** The core skips the migrations of another edition's set (`ee_NNNN_...`), but only from 2.6.0 on: 2.4.0 and earlier refuse such a database as migrated by a newer version. Go back to the core at 2.6.0 or later, or restore a dump taken before the edition was started.

**From 2.6.0.** 2.6.0 adds the migrations `0020_replicas.sql` to `0025_upstream_list_changed.sql` (the leader lease and the shared failure limits of several replicas, the directory columns, the upstream's protocol version, the new call outcomes, client metadata documents, tool-list change notifications): once it has started on a database, 2.4.0 refuses it with the newer-database fatal below. Going back means restoring the dump taken before the upgrade, as below.

**From 2.4.0.** 2.4.0 adds the migration `0019_oauth.sql` (OAuth for MCP clients): once it has started on a database, 2.3.0 refuses it. Going back to 2.3.0 means restoring the dump taken before the upgrade, as below.

**From 2.3.0.** 2.3.0 adds the migrations `0016_audit_context.sql` (the request context of audit records), `0017_call_request_id.sql` (the request id of call log rows) and `0018_local_groups.sql` (local groups): once it has started on a database, 2.2.x refuses it. Going back to 2.2.x means restoring the dump taken before the upgrade, as below.

**Within 2.0.x and 2.1.x.** No 2.0.x or 2.1.x release adds a migration, so an earlier one starts on a database a later one has used, with the same key, and keeps its people, tokens, sessions, connections and catalog. It holds as long as no release with a migration has run on the database; take the backup anyway. Start the older image as in "Upgrading", step 2, with its tag.

**From 2.2.0.** 2.2.0 adds the first migrations of 2.x: once it has started on a database, 2.1.x and 2.0.x refuse it. There is no rollback to 2.1.x without the dump taken before the upgrade: going back means restoring it, as below.

**After a migration.** A database that a newer version has migrated is refused by an older one: the server logs `the database was migrated by a newer version of mcp-registry (unknown migration: ...)` and exits with code 1 (Compose keeps restarting it; the CLI fails the same way). Going back means restoring the dump taken before the upgrade, which discards everything written since. Stop the app, recreate the database, restore, start the old version (use the `docker compose` of your layout as above):

```sh
docker compose stop app
docker compose exec -T db psql -U mcp -d postgres -c 'drop database mcp with (force)' -c 'create database mcp owner mcp'
docker compose exec -T db pg_restore -U mcp -d mcp --exit-on-error < mcp-2026-11-17.dump
```

Then start the old version: source layout, check out the old tag and `docker compose up -d --build`; quick start, `MCP_REGISTRY_IMAGE=ghcr.io/ai-pipes/mcp-registry:<old version> docker compose -p mcp-registry --env-file my.env -f quickstart.compose.yml up -d` with the old release's compose file (drop `--env-file my.env` if you do not use a settings file). Put the key from the backup back if you rotated it after the dump was taken.

## Development

The server is Go (the version in `go.mod`) with cgo for the local embedder; the web UI is TypeScript (Node 22, pnpm as pinned in `package.json`). Docker runs the integration tests (Testcontainers), the image and the compatibility suite.

```sh
pnpm install                 # web tooling and git hooks (lefthook)
make go-verify               # Go lint, architecture rules, coverage gate, vet, unit and integration tests
pnpm verify                  # web: lint, format, types, architecture rules, knip, tests, UI build
docker compose up -d --build # the full image from source (cp .env.example .env first)
bash scripts/smoke.sh        # end-to-end check of the built image: CLI -> MCP search -> describe -> call
bash scripts/e2e-image.sh    # Playwright against the built image (pnpm exec playwright install chromium)
pnpm dev:web                 # UI dev server, proxies /api and /mcp to localhost:3000
```

`make go-build` builds `bin/mcp-registry` without the local embedder (search is text-only, the server logs why): run it against a Postgres with pgvector, with `DATABASE_URL`, `PUBLIC_URL` and `SECRETS_KEY` set, and use `pnpm dev:web` for the UI. The embedder needs ONNX Runtime and the model: `make native-libs native-model` fetches the pinned files (SHA-256 checked) into `.cache/native`, `make go-verify-onnx` tests that code, and the image builds it with `-tags onnx`.

Architecture, layer rules, the compatibility suite and conventions: [CONTRIBUTING.md](./CONTRIBUTING.md) and [CLAUDE.md](./CLAUDE.md). Security reports: [SECURITY.md](./SECURITY.md).

## License

mcp-registry is licensed under the [MIT License](./LICENSE), Copyright (c) 2026 Aleksandr Melnik. The MIT licence covers everything in this repository except `ee/` and `apps/web/src/ee/`, which are under their own licence, [`ee/LICENSE`](./ee/LICENSE). Contributions are accepted under the [Contributor License Agreement](./CLA.md) (see [CONTRIBUTING.md](./CONTRIBUTING.md)). The licence does not cover the name "mcp-registry" or its logo.
