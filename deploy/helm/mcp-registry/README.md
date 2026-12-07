# mcp-registry Helm chart

The self-hosted MCP gateway on Kubernetes: one Deployment (one replica), its Service, and optionally an Ingress and a ServiceMonitor. The database is external: Postgres with the pgvector extension. Installation, the Secret and the signature check are in the project README, section "Kubernetes (Helm)".

```sh
helm install mcp-registry oci://ghcr.io/ai-pipes/charts/mcp-registry --version <version> -n mcp \
  --set publicUrl=https://mcp.example.com \
  --set database.url='postgres://mcp@postgres.db.svc:5432/mcp?sslmode=require' \
  --set existingSecret=mcp-registry-secrets
```

The chart's version is the gateway's, and the image tag defaults to it.

## The Secret

`existingSecret` names a Secret you create in the release's namespace. Its keys:

| Key                  | Content                                                      |
| -------------------- | ------------------------------------------------------------ |
| `secrets-key`        | base64 of 32 bytes (`openssl rand -base64 32`); back it up   |
| `pg-password`        | the database password                                        |
| `oidc-client-secret` | the OIDC client secret; read only with `oidc.enabled`        |
| `license-key`        | the enterprise licence key; read only with `license.enabled` |

It is mounted read-only at `/run/secrets/mcp-registry` (mode 0440, group 1000) and read through `SECRETS_KEY_FILE`, `PGPASSWORD_FILE`, `OIDC_CLIENT_SECRET_FILE` and `LICENSE_KEY_FILE`. No secret is put into the environment.

## Values

| Value                                     | Default                                             | Meaning                                                                                                                                                                         |
| ----------------------------------------- | --------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `publicUrl`                               | (required)                                          | `PUBLIC_URL`: the address people and agents use, `http(s)://host[:port]`                                                                                                        |
| `database.url`                            | (required)                                          | `DATABASE_URL` without a password (`postgres://user@host:5432/db?sslmode=...`); a password in it is refused                                                                     |
| `existingSecret`                          | (required)                                          | the Secret above                                                                                                                                                                |
| `image.repository`                        | `ghcr.io/ai-pipes/mcp-registry`                     | the image                                                                                                                                                                       |
| `image.tag`                               | the chart's `appVersion`                            | its tag                                                                                                                                                                         |
| `image.digest`                            | `''`                                                | `sha256:<64 hex>`; used instead of the tag when set                                                                                                                             |
| `image.pullPolicy`                        | `IfNotPresent`                                      |                                                                                                                                                                                 |
| `imagePullSecrets`                        | `[]`                                                |                                                                                                                                                                                 |
| `oidc.enabled`                            | `false`                                             | sign-in through OIDC: sets `OIDC_ISSUER`, `OIDC_CLIENT_ID` and `OIDC_CLIENT_SECRET_FILE`                                                                                        |
| `oidc.issuer`, `oidc.clientId`            | `''`                                                | required with `oidc.enabled`                                                                                                                                                    |
| `license.enabled`                         | `false`                                             | the enterprise image's licence key (`image.repository: ghcr.io/ai-pipes/mcp-registry-ee`): sets `LICENSE_KEY_FILE` to the Secret's key `license-key`; the core image ignores it |
| `env`                                     | `{}`                                                | every other setting by its variable name (README, "Configuration"), e.g. `TRUST_PROXY: 'true'`; the secrets and the variables the chart sets are refused                        |
| `service.type`                            | `ClusterIP`                                         | `ClusterIP`, `NodePort` or `LoadBalancer`                                                                                                                                       |
| `service.port`                            | `3000`                                              | the Service's `http` port (the container listens on 3000)                                                                                                                       |
| `metrics.enabled`                         | `false`                                             | `METRICS_PORT=9464`, the Service's port `metrics`; only with `service.type` `ClusterIP` (`/metrics` has no authentication)                                                      |
| `metrics.serviceMonitor.enabled`          | `false`                                             | a ServiceMonitor (Prometheus Operator CRD) for that port                                                                                                                        |
| `metrics.serviceMonitor.interval`         | `30s`                                               |                                                                                                                                                                                 |
| `metrics.serviceMonitor.labels`           | `{}`                                                | extra labels, e.g. the one your Prometheus selects                                                                                                                              |
| `ingress.enabled`                         | `false`                                             | an Ingress routing `/` (Prefix) of each host to the `http` port                                                                                                                 |
| `ingress.className`                       | `''`                                                |                                                                                                                                                                                 |
| `ingress.annotations`                     | `{}`                                                |                                                                                                                                                                                 |
| `ingress.hosts`                           | `[]`                                                | host names                                                                                                                                                                      |
| `ingress.tls`                             | `[]`                                                | Ingress `tls` entries                                                                                                                                                           |
| `serviceAccount.create`                   | `true`                                              | its token is never mounted                                                                                                                                                      |
| `serviceAccount.name`                     | `''`                                                | default: the release's full name (created) or `default`                                                                                                                         |
| `serviceAccount.annotations`              | `{}`                                                |                                                                                                                                                                                 |
| `strategy`                                | `RollingUpdate`, `maxSurge: 1`, `maxUnavailable: 0` | the Deployment's strategy (`Recreate` stops the old pod first)                                                                                                                  |
| `podAnnotations`                          | `{}`                                                |                                                                                                                                                                                 |
| `resources`                               | `{}`                                                |                                                                                                                                                                                 |
| `nodeSelector`, `tolerations`, `affinity` | `{}`, `[]`, `{}`                                    |                                                                                                                                                                                 |

## OAuth for MCP clients

The gateway signs MCP clients in through OAuth by default (`MCP_OAUTH: auto`, project README, "Sign in from an MCP client"). Its metadata and endpoints are `/.well-known/oauth-*` and `/oauth/*` of the `publicUrl` host: the chart's Ingress routes `/` of each host, so they reach the pod; routing of your own (another Ingress, a gateway in front) must pass them too. To keep agents on `sk_` tokens only:

```yaml
env:
  MCP_OAUTH: 'off'
  # or keep it on and shorten how long a client stays signed in (days, 1-365, default 30):
  # OAUTH_MAX_SESSION_DAYS: '7'
```

Not configurable on purpose: one replica (several replicas: the project README; the chart for them is planned for the enterprise edition), the probes (`startupProbe` on `/livez` for up to 180 s, `livenessProbe` on `/livez`, `readinessProbe` on `/readyz`), the 5 s `preStop` pause and the 20 s grace period, and the security context (uid and gid 1000, non-root, seccomp `RuntimeDefault`, read-only root filesystem, no privilege escalation, no capabilities).

## Development

`make helm-lint` (helm lint and the schema's refusals), `bash scripts/helm-smoke.sh` (the chart in a kind cluster against `HELM_SMOKE_IMAGE`, default `mcp-registry:compat`), and the Docker-free checks of `compat/helm_chart_test.go` in `make go-verify`. `version` and `appVersion` in `Chart.yaml` must equal the root `VERSION` file.
