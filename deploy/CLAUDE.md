# Helm chart (`deploy/helm/mcp-registry`)

- Core image, external database only, exactly one replica (several are planned for the enterprise edition). Chart version = `appVersion` = the root `VERSION`.
- Secrets reach the server only as mounted files (`*_FILE`), never through the environment: the schema refuses them in `env`, and no template uses `secretKeyRef` or `envFrom`. A new secret setting needs a Secret key, a mount, a values flag and a refusal in `values.schema.json`.
- The `preStop` sleep is needed: the server closes its listener at once on SIGTERM while Kubernetes is still removing the pod from the endpoints, and without the pause a rollout refuses requests.
- The startup probe allows 180 s, since the port opens only after the migrations and the model load. Liveness is `/livez`, which does not depend on the database.
- `compat/helm_chart_test.go` reads the templates without helm and drops every template action: keep actions that shape a checked value on lines of their own.
- The metrics port is refused on a Service that is not `ClusterIP`: `/metrics` has no authentication.
- Rotation of `SECRETS_KEY` is not covered: `SECRETS_KEY_OLD` has no `_FILE` form.
- `scripts/helm-smoke.sh` pins kind, helm, kubectl and the node image by checksum and creates a cluster of its own.
