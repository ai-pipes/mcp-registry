# Helm chart (`deploy/helm/mcp-registry`)

- External database only. One replica of the core by default; `cluster.enabled` (enterprise image, feature `ha`) runs 2 to 20. Chart version = `appVersion` = the root `VERSION`.
- Secrets reach the server only as mounted files (`*_FILE`), never through the environment: the schema refuses them in `env`, and no template uses `secretKeyRef` or `envFrom`. A new secret setting needs a Secret key, a mount, a values flag and a refusal in `values.schema.json`.
- The `preStop` sleep is needed: the server closes its listener at once on SIGTERM while Kubernetes is still removing the pod from the endpoints, and without the pause a rollout refuses requests.
- The startup probe allows 180 s, since the port opens only after the migrations and the model load. Liveness is `/livez`, which does not depend on the database.
- `compat/helm_chart_test.go` reads the templates without helm and drops every template action: keep actions that shape a checked value on lines of their own.
- The metrics port is refused on a Service that is not `ClusterIP`: `/metrics` has no authentication.
- `scripts/helm-smoke.sh` pins kind, helm, kubectl and the node image by checksum and creates a cluster of its own.
- Cluster values are printed whole by one template action, or `helm_chart_test` breaks. Read new values so that `--reuse-values` from an older release works. Keep the `lookup` for the HPA: without it an upgrade resets the replica count.
- Do not add the zone to `topologySpreadConstraints` beside the node: on nodes without a zone label the scheduler ignores all constraints. The zone is in `podAntiAffinity`.
- Tests: `scripts/helm-cluster-smoke.sh` (rolling upgrade from `OLD_IMAGE`) and `scripts/helm-failover-smoke.sh` (takes the CloudNativePG example out of the chart's README). `only_known_losses` goes when `OLD_IMAGE` is a release with the graceful stop (3.1.0 or later).
