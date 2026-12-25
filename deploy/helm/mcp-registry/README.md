# mcp-registry Helm chart

The self-hosted MCP gateway on Kubernetes: one Deployment (one replica, or several with the enterprise edition), its Service, and optionally an Ingress, a ServiceMonitor and a NetworkPolicy. The database is external: Postgres with the pgvector extension. Installation and the signature check are below; the configuration variables are in [CONFIGURATION.md](https://github.com/ai-pipes/mcp-registry/blob/main/CONFIGURATION.md).

## Installation

A Helm chart is published next to the image (from 2.3.0), as the OCI artifact `oci://ghcr.io/ai-pipes/charts/mcp-registry`; its version is the gateway's (`3.0.0` installs image `3.0.0`). The database is not part of it: bring Postgres with the [pgvector](https://github.com/pgvector/pgvector) extension. Give the gateway a database role that owns its database but is no superuser, and have a superuser run `create extension vector` in that database once, before the first install (the gateway's first migration then finds it).

1. A Secret with the secrets key and the database password (and, for OIDC, the client secret; for the enterprise image, the licence key). The chart mounts it read-only at `/run/secrets/mcp-registry` and the gateway reads the files (`SECRETS_KEY_FILE`, `PGPASSWORD_FILE`, `OIDC_CLIENT_SECRET_FILE`, `LICENSE_KEY_FILE`); no secret goes into the pod's environment. Back the key up together with the database.

   ```sh
   kubectl create namespace mcp
   kubectl -n mcp create secret generic mcp-registry-secrets \
     --from-literal=secrets-key="$(openssl rand -base64 32)" \
     --from-literal=pg-password='<the database password>'
   ```

2. Install, with the address people use and the database URL **without** its password:

   ```sh
   helm install mcp-registry oci://ghcr.io/ai-pipes/charts/mcp-registry --version 3.0.0 -n mcp \
     --set publicUrl=https://mcp.example.com \
     --set database.url='postgres://mcp@postgres.db.svc:5432/mcp?sslmode=require' \
     --set existingSecret=mcp-registry-secrets \
     --set env.TRUST_PROXY=true \
     --set ingress.enabled=true --set ingress.className=nginx --set 'ingress.hosts[0]=mcp.example.com' \
     --set-string 'ingress.annotations.nginx\.ingress\.kubernetes\.io/proxy-body-size=12m'
   ```

   The annotation lets ingress-nginx pass skill uploads: `/api/artifacts` takes request bodies of up to 11 MiB, and ingress-nginx refuses more than 1 MiB by default. Another ingress controller needs its own setting for a body of at least 12 MiB.

   `publicUrl`, `database.url` and `existingSecret` are required (the values schema refuses an install without them, a password in the URL, and secrets or the variables the chart sets in `env`). Every other setting of [Configuration](https://github.com/ai-pipes/mcp-registry/blob/main/CONFIGURATION.md#configuration) goes under `env` by its variable name; OIDC is `oidc.enabled`, `oidc.issuer`, `oidc.clientId` plus the Secret's key `oidc-client-secret`; the enterprise image (`edition=ee`) gets its licence key with `license.enabled=true` plus the Secret's key `license-key` (`LICENSE_KEY` and `LICENSE_KEY_FILE` are refused in `env`). All values: [deploy/helm/mcp-registry/README.md](https://github.com/ai-pipes/mcp-registry/blob/main/deploy/helm/mcp-registry/README.md).

3. Without OIDC the first start logs a sign-in link for `local-admin`: `kubectl -n mcp logs deploy/mcp-registry | grep "one-time link"`, or a new one with `kubectl -n mcp exec deploy/mcp-registry -- mcp-registry login-link local-admin`. Every [CLI](https://github.com/ai-pipes/mcp-registry/blob/main/OPERATIONS.md#cli) command runs the same way through `kubectl exec`.

What the chart sets up:

- **One replica**, unless you turn on [several](#several-replicas); there is no `replicaCount`. Updates roll out with `maxSurge: 1`, `maxUnavailable: 0`: the new pod becomes ready before the old one goes.
- **Probes:** a `startupProbe` on `/livez` that allows 180 s (the port opens only after the migrations and the model load), then a `livenessProbe` on `/livez` and a `readinessProbe` on `/readyz` (see [Probes](https://github.com/ai-pipes/mcp-registry/blob/main/OPERATIONS.md#probes)). Before the server gets `SIGTERM` the pod waits 5 s (`preStop`), so the Service has taken it out of its endpoints when the server closes its port; `terminationGracePeriodSeconds` is 20.
- **Hardening:** uid and gid 1000, `runAsNonRoot`, seccomp `RuntimeDefault`, read-only root filesystem, no privilege escalation, every capability dropped, no service account token mounted.
- **Metrics** (`metrics.enabled`): `METRICS_PORT=9464` on the Service's port `metrics`, never routed by the Ingress; `metrics.serviceMonitor.enabled` adds a ServiceMonitor for the Prometheus Operator. The chart refuses metrics on a `NodePort` or `LoadBalancer` Service, since `/metrics` has no authentication.
- **Tracing**: the `OTEL_*` variables go in `env`, the credential of the receiver in the Secret ([below](#tracing)).

Check the chart's signature before installing (keyless cosign, as for [the image](https://github.com/ai-pipes/mcp-registry/blob/main/UPGRADING.md#verifying-the-image)):

```bash
cosign verify ghcr.io/ai-pipes/charts/mcp-registry:3.0.0 \
  --certificate-identity-regexp '^https://github.com/ai-pipes/mcp-registry/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Upgrading is `helm upgrade` with the new `--version` after the backup of [Upgrading](https://github.com/ai-pipes/mcp-registry/blob/main/UPGRADING.md#upgrading) (`pg_dump` of your database and the Secret's `secrets-key`). To change `SECRETS_KEY`, see [below](#changing-secrets_key).

```sh
helm install mcp-registry oci://ghcr.io/ai-pipes/charts/mcp-registry --version <version> -n mcp \
  --set publicUrl=https://mcp.example.com \
  --set database.url='postgres://mcp@postgres.db.svc:5432/mcp?sslmode=require' \
  --set existingSecret=mcp-registry-secrets
```

The chart's version is the gateway's, and the image tag defaults to it.

## The Secret

`existingSecret` names a Secret you create in the release's namespace. Its keys:

| Key                                                                                                                     | Content                                                                                                                         |
| ----------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------- |
| `secrets-key`                                                                                                           | base64 of 32 bytes (`openssl rand -base64 32`); back it up                                                                      |
| `secrets-key-old`                                                                                                       | the other key during a key rotation; read only with `secretsKeyOld`                                                             |
| `pg-password`                                                                                                           | the database password                                                                                                           |
| `oidc-client-secret`                                                                                                    | the OIDC client secret; read only with `oidc.enabled`                                                                           |
| `license-key`                                                                                                           | the enterprise licence key; read only with `license.enabled`                                                                    |
| `audit-chain-key`, `audit-chain-key-previous`, `audit-webhook-secret`, `audit-webhook-authorization`, `audit-syslog-ca` | the enterprise image's audit export secrets and the syslog receiver's CA bundle; each read only with its `auditExport.*` switch |
| `otlp-headers`                                                                                                          | the headers of the trace export, e.g. `Authorization=Bearer%20<token>`; read only with `tracing.headers`                        |

It is mounted read-only at `/run/secrets/mcp-registry` (mode 0440, group 1000) and read through `SECRETS_KEY_FILE`, `SECRETS_KEY_OLD_FILE`, `PGPASSWORD_FILE`, `OIDC_CLIENT_SECRET_FILE`, `LICENSE_KEY_FILE`, `OTEL_EXPORTER_OTLP_HEADERS_FILE` and the `AUDIT_*_FILE` variables. No secret is put into the environment.

## Tracing

The gateway sends OpenTelemetry traces to a Collector over HTTP, port 4318 ([OPERATIONS.md](https://github.com/ai-pipes/mcp-registry/blob/main/OPERATIONS.md#tracing)). Its variables go in `env`; with the chart's NetworkPolicy the port has to be let out as well, since only DNS, 443 and the database are:

```yaml
env:
  OTEL_EXPORTER_OTLP_ENDPOINT: http://otel-collector.observability.svc:4318
  OTEL_RESOURCE_ATTRIBUTES: deployment.environment.name=production
networkPolicy:
  enabled: true
  egress:
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: observability
      ports:
        - port: 4318
          protocol: TCP
```

**A receiver that needs a credential.** Put the headers into `existingSecret` under the key `otlp-headers`, as a list `name=value` with percent-encoded values (a space is `%20`), and set `tracing.headers: true`. The gateway reads them from a file, so the credential is neither in the Deployment nor in the release's values, where `env` would show it in plain text; the schema refuses it there. Use an `https` endpoint then. The file is read at the start: after a change of the Secret run `kubectl rollout restart`.

```sh
kubectl -n mcp patch secret mcp-registry-secrets --type merge \
  -p '{"stringData":{"otlp-headers":"Authorization=Bearer%20<token>"}}'
```

## Values

| Value                                                                                               | Default                                             | Meaning                                                                                                                                                                                                                                                                                                                                                                                                  |
| --------------------------------------------------------------------------------------------------- | --------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `publicUrl`                                                                                         | (required)                                          | `PUBLIC_URL`: the address people and agents use, `http(s)://host[:port]`                                                                                                                                                                                                                                                                                                                                 |
| `database.url`                                                                                      | (required)                                          | `DATABASE_URL` without a password (`postgres://user@host:5432/db?sslmode=...`); a password in it is refused                                                                                                                                                                                                                                                                                              |
| `database.migrationUrl`                                                                             | `''`                                                | `DATABASE_MIGRATION_URL`: the direct address when `database.url` names a pooler; no password either                                                                                                                                                                                                                                                                                                      |
| `existingSecret`                                                                                    | (required)                                          | the Secret above                                                                                                                                                                                                                                                                                                                                                                                         |
| `secretsKeyOld`                                                                                     | `false`                                             | sets `SECRETS_KEY_OLD_FILE` to the Secret's key `secrets-key-old` ([Changing `SECRETS_KEY`](#changing-secrets_key))                                                                                                                                                                                                                                                                                      |
| `edition`                                                                                           | `core`                                              | `core` or `ee`: which published image runs; `ee` also sets `EXPECT_EDITION=ee`, so a core image given by mistake refuses to start                                                                                                                                                                                                                                                                        |
| `image.repository`                                                                                  | `''`                                                | default: the edition's image, `ghcr.io/ai-pipes/mcp-registry` or `ghcr.io/ai-pipes/mcp-registry-ee`; a value here wins                                                                                                                                                                                                                                                                                   |
| `image.tag`                                                                                         | the chart's `appVersion`                            | its tag                                                                                                                                                                                                                                                                                                                                                                                                  |
| `image.digest`                                                                                      | `''`                                                | `sha256:<64 hex>`; used instead of the tag when set                                                                                                                                                                                                                                                                                                                                                      |
| `image.pullPolicy`                                                                                  | `IfNotPresent`                                      |                                                                                                                                                                                                                                                                                                                                                                                                          |
| `imagePullSecrets`                                                                                  | `[]`                                                |                                                                                                                                                                                                                                                                                                                                                                                                          |
| `oidc.enabled`                                                                                      | `false`                                             | sign-in through OIDC: sets `OIDC_ISSUER`, `OIDC_CLIENT_ID` and `OIDC_CLIENT_SECRET_FILE`                                                                                                                                                                                                                                                                                                                 |
| `oidc.issuer`, `oidc.clientId`                                                                      | `''`                                                | required with `oidc.enabled`                                                                                                                                                                                                                                                                                                                                                                             |
| `license.enabled`                                                                                   | `false`                                             | the enterprise image's licence key (`edition: ee`): sets `LICENSE_KEY_FILE` to the Secret's key `license-key`; the core image ignores it                                                                                                                                                                                                                                                                 |
| `auditExport.chainKey`, `.chainKeyPrevious`, `.webhookSecret`, `.webhookAuthorization`, `.syslogCA` | `false`                                             | the enterprise image's audit export (README, "Audit export"): each sets `AUDIT_CHAIN_KEY_FILE`, `AUDIT_CHAIN_KEY_PREVIOUS_FILE`, `AUDIT_WEBHOOK_SECRET_FILE`, `AUDIT_WEBHOOK_AUTHORIZATION_FILE` or `AUDIT_SYSLOG_CA_FILE` to the Secret's key of the same name (`audit-chain-key`, ...); `AUDIT_WEBHOOK_URL`, `AUDIT_SYSLOG_URL`, `AUDIT_STDOUT`, `AUDIT_RETENTION` and `AUDIT_EXPORT_FROM` go in `env` |
| `tracing.headers`                                                                                   | `false`                                             | the credential of the trace receiver: sets `OTEL_EXPORTER_OTLP_HEADERS_FILE` to the Secret's key `otlp-headers` ([Tracing](#tracing))                                                                                                                                                                                                                                                                    |
| `env`                                                                                               | `{}`                                                | every other setting by its variable name (README, "Configuration"), e.g. `TRUST_PROXY: 'true'`; the secrets and the variables the chart sets are refused                                                                                                                                                                                                                                                 |
| `service.type`                                                                                      | `ClusterIP`                                         | `ClusterIP`, `NodePort` or `LoadBalancer`                                                                                                                                                                                                                                                                                                                                                                |
| `service.port`                                                                                      | `3000`                                              | the Service's `http` port (the container listens on 3000)                                                                                                                                                                                                                                                                                                                                                |
| `metrics.enabled`                                                                                   | `false`                                             | `METRICS_PORT=9464`, the Service's port `metrics`; only with `service.type` `ClusterIP` (`/metrics` has no authentication)                                                                                                                                                                                                                                                                               |
| `metrics.serviceMonitor.enabled`                                                                    | `false`                                             | a ServiceMonitor (Prometheus Operator CRD) for that port                                                                                                                                                                                                                                                                                                                                                 |
| `metrics.serviceMonitor.interval`                                                                   | `30s`                                               |                                                                                                                                                                                                                                                                                                                                                                                                          |
| `metrics.serviceMonitor.labels`                                                                     | `{}`                                                | extra labels, e.g. the one your Prometheus selects                                                                                                                                                                                                                                                                                                                                                       |
| `ingress.enabled`                                                                                   | `false`                                             | an Ingress routing `/` (Prefix) of each host to the `http` port                                                                                                                                                                                                                                                                                                                                          |
| `ingress.className`                                                                                 | `''`                                                |                                                                                                                                                                                                                                                                                                                                                                                                          |
| `ingress.annotations`                                                                               | `{}`                                                |                                                                                                                                                                                                                                                                                                                                                                                                          |
| `ingress.hosts`                                                                                     | `[]`                                                | host names                                                                                                                                                                                                                                                                                                                                                                                               |
| `ingress.tls`                                                                                       | `[]`                                                | Ingress `tls` entries                                                                                                                                                                                                                                                                                                                                                                                    |
| `serviceAccount.create`                                                                             | `true`                                              | its token is never mounted                                                                                                                                                                                                                                                                                                                                                                               |
| `serviceAccount.name`                                                                               | `''`                                                | default: the release's full name (created) or `default`                                                                                                                                                                                                                                                                                                                                                  |
| `serviceAccount.annotations`                                                                        | `{}`                                                |                                                                                                                                                                                                                                                                                                                                                                                                          |
| `strategy`                                                                                          | `RollingUpdate`, `maxSurge: 1`, `maxUnavailable: 0` | the Deployment's strategy (`Recreate` stops the old pod first)                                                                                                                                                                                                                                                                                                                                           |
| `podAnnotations`                                                                                    | `{}`                                                |                                                                                                                                                                                                                                                                                                                                                                                                          |
| `resources`                                                                                         | `{}`                                                |                                                                                                                                                                                                                                                                                                                                                                                                          |
| `nodeSelector`, `tolerations`, `affinity`                                                           | `{}`, `[]`, `{}`                                    |                                                                                                                                                                                                                                                                                                                                                                                                          |
| `cluster.enabled`                                                                                   | `false`                                             | [several replicas](#several-replicas); needs `edition: ee` and `license.enabled`                                                                                                                                                                                                                                                                                                                         |
| `cluster.replicas`                                                                                  | `2`                                                 | 2-20; not used with `cluster.autoscaling.enabled`                                                                                                                                                                                                                                                                                                                                                        |
| `cluster.drainSeconds`                                                                              | `30`                                                | the pause before a stopping replica gets its signal                                                                                                                                                                                                                                                                                                                                                      |
| `cluster.autoscaling.enabled`, `.minReplicas`, `.maxReplicas`, `.targetCPUUtilizationPercentage`    | `false`, `2`, `4`, `70`                             | a HorizontalPodAutoscaler; needs `resources.requests.cpu`                                                                                                                                                                                                                                                                                                                                                |
| `cluster.podDisruptionBudget.enabled`, `.maxUnavailable`                                            | `true`, `1`                                         |                                                                                                                                                                                                                                                                                                                                                                                                          |
| `cluster.migrationJob.enabled`, `.activeDeadlineSeconds`                                            | `true`, `600`                                       | the migrations as a Job before each upgrade                                                                                                                                                                                                                                                                                                                                                              |
| `topologySpreadConstraints`                                                                         | `[]`                                                | replaces the cluster mode's soft spread; without a value `affinity` replaces its zone part                                                                                                                                                                                                                                                                                                               |
| `networkPolicy.enabled`, `.ingress`, `.metricsIngress`, `.egress`                                   | `false`, `[]`, `[]`, `[]`                           | [Network policy](#network-policy)                                                                                                                                                                                                                                                                                                                                                                        |

## Several replicas

**Without a database that survives the loss of a server, several gateways are not high availability**: they protect against the loss of a gateway pod or its node, and let you update while the others serve. Start with the database ([below](#a-highly-available-database)).

The chart runs several replicas with the enterprise edition and a licence with the feature `ha`. The same server runs several replicas in the core edition too: [Running several replicas](https://github.com/ai-pipes/mcp-registry/blob/main/OPERATIONS.md#running-several-replicas) lists what your own manifests need.

```yaml
edition: ee # the image ghcr.io/ai-pipes/mcp-registry-ee
license:
  enabled: true # the Secret's key license-key
cluster:
  enabled: true
  replicas: 3
resources:
  requests:
    cpu: 500m
    memory: 1Gi
  limits:
    memory: 2Gi # no CPU limit: it slows search down
```

It adds to the ordinary install:

- `cluster.replicas` pods (2-20), spread over nodes and zones where there is room, and a PodDisruptionBudget that lets a node drain take one at a time. Three replicas keep two while one is being replaced.
- A pause of `cluster.drainSeconds` (30) before a pod gets its stop signal. The Service sends it nothing new meanwhile, and calls of up to `drainSeconds` + 5 seconds finish. Raise it if your tools take longer. In rare cases a request on a kept connection unused for 2 seconds is still cut off, and an update from 3.0.1 can cut off a few ([What can still fail](https://github.com/ai-pipes/mcp-registry/blob/main/OPERATIONS.md#rolling-updates)).
- Before every upgrade a Job runs `mcp-registry migrate` with the new image. If it fails, the upgrade stops, the running replicas stay as they are and the Job keeps its log: `kubectl -n mcp logs job/mcp-registry-migrate`. **Fix the cause and repeat the upgrade at once**: the migrations before the failed one stay applied, and from then on an old replica that restarts refuses the newer database.
- Optionally a HorizontalPodAutoscaler on CPU (`cluster.autoscaling`): it needs `resources.requests.cpu` and a metrics server, adds at most one replica a minute and takes one away after ten quiet minutes. Upgrades keep the number of replicas it has set, which the chart reads from the cluster; tools that only render the chart (`helm template`, Argo CD) cannot do that, so tell them to ignore `spec.replicas`, and turn the autoscaler on in a quiet hour.

`helm install` and `helm upgrade` print how many database connections the settings need: `(replicas + surge) × (DB_POOL_MAX + 4 with SCIM) + 5`.

**The licence never stops a replica.** Without a valid key, or without `ha` in it, each process that becomes the leader writes one warning (`cluster: the licence does not include ha; the replicas keep working`). Other features follow [their own rules](https://github.com/ai-pipes/mcp-registry/blob/main/ee/README.md#several-replicas-enterprise-edition).

**Going back.** `helm rollback` works as long as the upgrade applied no migration; after one, restore the dump ([Going back](https://github.com/ai-pipes/mcp-registry/blob/main/UPGRADING.md#going-back)). To return to one replica set `cluster.enabled: false`.

**Alerts** worth having (with `metrics.enabled`):

```yaml
- alert: McpRegistryNoLeader # scheduled jobs and the catalog's synchronisation stand still
  expr: sum(mcp_registry_lease_held{name="leader"}) != 1
  for: 1m
- alert: McpRegistryFewReplicas
  expr: kube_deployment_status_replicas_ready{deployment="mcp-registry"} < 2
  for: 5m
```

### A highly available database

Any Postgres with [pgvector](https://github.com/pgvector/pgvector) and a failover of its own will do: a managed service, or an operator. The gateway reconnects by itself after a failover; requests that need the database fail while it lasts, and for up to about 30 seconds more when the old server vanished without closing its connections. An example for [CloudNativePG](https://cloudnative-pg.io) (1.28 or later):

```yaml
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata:
  name: mcp-pg
spec:
  instances: 3
  imageName: ghcr.io/cloudnative-pg/postgresql:17-standard-trixie # "standard" has pgvector
  storage:
    size: 20Gi
  postgresql:
    parameters:
      max_connections: '100'
    synchronous: # a commit waits for one standby: a failover loses nothing that was confirmed
      method: any
      number: 1
      failoverQuorum: true # promote only a standby that is known to have every such commit
  bootstrap:
    initdb:
      database: mcp
      owner: mcp
      secret:
        name: mcp-pg-owner # type kubernetes.io/basic-auth: username mcp, password as in pg-password
---
apiVersion: postgresql.cnpg.io/v1
kind: Database
metadata:
  name: mcp
spec:
  name: mcp
  owner: mcp
  cluster:
    name: mcp-pg
  extensions:
    - name: vector
      ensure: present
```

With three instances writes go on while one standby is away and wait while both are; `dataDurability: preferred` under `synchronous` lets them go on, at the price of that guarantee.

`database.url` is then `postgres://mcp@mcp-pg-rw.<namespace>.svc:5432/mcp?sslmode=require`: the service `-rw` always leads to the primary. Behind a pooler in transaction mode also set `database.migrationUrl` to that address ([Connection poolers](https://github.com/ai-pipes/mcp-registry/blob/main/OPERATIONS.md#connection-poolers)). Back up the database **and** the Secret's `secrets-key`, apart from each other ([Backup and restore](https://github.com/ai-pipes/mcp-registry/blob/main/OPERATIONS.md#backup-and-restore)).

## Changing `SECRETS_KEY`

The steps of [Rotating `SECRETS_KEY`](https://github.com/ai-pipes/mcp-registry/blob/main/OPERATIONS.md#rotating-secrets_key), "Without downtime", with the chart. The files are read at the start, so every change of the Secret needs a rollout:

1. Add the **new** key to the Secret as `secrets-key-old`, then `helm upgrade ... --set secretsKeyOld=true`.
2. Swap the two keys in the Secret, then `kubectl -n mcp rollout restart deploy/mcp-registry` and wait for `rollout status`.
3. `kubectl -n mcp exec deploy/mcp-registry -- mcp-registry rotate-secrets-key`, twice; the second run reports `0 re-sealed`.
4. `helm upgrade ... --set secretsKeyOld=false`, then remove `secrets-key-old` from the Secret.

## Network policy

`networkPolicy.enabled` limits the pods to: incoming, the http port (from `networkPolicy.ingress`, by default anyone) and the metrics port; outgoing, DNS, HTTPS on port 443 and the ports of the database addresses. MCP servers, OIDC providers or audit receivers on other ports need a rule in `networkPolicy.egress`:

```yaml
networkPolicy:
  enabled: true
  ingress:
    - namespaceSelector: { matchLabels: { kubernetes.io/metadata.name: ingress-nginx } }
  egress:
    - to: [{ namespaceSelector: { matchLabels: { kubernetes.io/metadata.name: mcp-servers } } }]
      ports: [{ port: 8080 }]
```

## OAuth for MCP clients

The gateway signs MCP clients in through OAuth by default (`MCP_OAUTH: auto`, [MCP.md](https://github.com/ai-pipes/mcp-registry/blob/main/MCP.md#sign-in-from-an-mcp-client-oauth), "Sign in from an MCP client"). Its metadata and endpoints are `/.well-known/oauth-*` and `/oauth/*` of the `publicUrl` host: the chart's Ingress routes `/` of each host, so they reach the pod; routing of your own (another Ingress, a gateway in front) must pass them too. To keep agents on `sk_` tokens only:

```yaml
env:
  MCP_OAUTH: 'off'
  # or keep it on and shorten how long a client stays signed in (days, 1-365, default 30):
  # OAUTH_MAX_SESSION_DAYS: '7'
```

Not configurable on purpose: the probes (`startupProbe` on `/livez` for up to 180 s, `livenessProbe` on `/livez`, `readinessProbe` on `/readyz`), the 5 s `preStop` pause and the 20 s grace period of a single replica, and the security context (uid and gid 1000, non-root, seccomp `RuntimeDefault`, read-only root filesystem, no privilege escalation, no capabilities).

## Development

`make helm-lint` (helm lint and the schema's refusals), `bash scripts/helm-smoke.sh` (the chart in a kind cluster against `HELM_SMOKE_IMAGE`, default `mcp-registry:compat`), `bash scripts/helm-cluster-smoke.sh` (the cluster mode under load, in a kind cluster with two workers), `bash scripts/helm-failover-smoke.sh` (the CloudNativePG example above and three failovers of it under load), and the Docker-free checks of `compat/helm_chart_test.go` in `make go-verify`. `version` and `appVersion` in `Chart.yaml` must equal the root `VERSION` file.
