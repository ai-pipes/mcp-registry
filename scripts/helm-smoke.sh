#!/usr/bin/env bash
# End-to-end test of the Helm chart (deploy/helm/mcp-registry) in a throwaway kind cluster:
#   helm lint and the schema's refusals → kind cluster → the image under test loaded into it →
#   Postgres with pgvector (deploy/helm/ci/postgres.yaml, pinned by digest) and the Secret
#   (secrets-key, pg-password) → helm install --wait → the pod runs as uid 1000 with a read-only
#   root filesystem → /livez, /readyz and /metrics through kubectl port-forward → the OAuth
#   protected-resource metadata (/.well-known/oauth-protected-resource/mcp) through the Service → the operator
#   CLI through kubectl exec (create-user, create-token) → tools/list on /mcp with the token →
#   helm upgrade with a new env value (MODEL_DIR on an empty directory: text-only search) while
#   /readyz is asked through the Service from inside the cluster every quarter second: every
#   answer must be 200 (the new pod is ready before the old one goes) → the token still works on
#   the new pod → the cluster is deleted (trap).
#
#   bash scripts/helm-smoke.sh           the whole smoke (needs docker, curl, openssl)
#   bash scripts/helm-smoke.sh --lint    only helm lint and the schema checks (make helm-lint; curl)
#   bash scripts/helm-smoke.sh --tools <dir>   only put the pinned kind, helm and kubectl into <dir>
#                                        (scripts/helm-cluster-smoke.sh)
#
# HELM_SMOKE_IMAGE (default mcp-registry:compat, make compat-image) is the image under test, a
# local `name:tag`; HELM_SMOKE_CLI how the operator CLI is invoked inside it (default
# mcp-registry); HELM_SMOKE_CLUSTER the kind cluster's name (default mcp-helm-smoke: a cluster of
# that name must not exist, the script deletes the one it creates); HELM_SMOKE_PORT the local port
# of the port-forward (default 38082; the next one serves the metrics).
#
# kind, helm and kubectl are pinned below by version and by the SHA-256 of every download, per
# platform (darwin and linux, amd64 and arm64): each is downloaded into a temporary directory and
# executed only after its checksum matched. Nothing is installed; the kubeconfig is a temporary
# file, so the caller's ~/.kube/config is never touched. The secrets key, the database password,
# the token and sign-in link codes are never printed.
set -euo pipefail

cd "$(dirname "$0")/.."

# --- Pinned tools -----------------------------------------------------------------------------
KIND_VERSION=v0.33.0
# The node image of that kind release, by digest (its release notes list it).
KIND_NODE_IMAGE=kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
HELM_VERSION=v3.22.1
KUBECTL_VERSION=v1.37.0

# The SHA-256 of each download (from the projects' published checksum files).
pinned_sha256() {
  case "$1" in
    kind-darwin-amd64) echo 5a99f26f57246dc9319dd294803313197a0f34d33c525b3ea8b655db5916ece0 ;;
    kind-darwin-arm64) echo 0c8c7dbe5e23594a198b786c4bc13dacc101fa6196b0cb0b23a1ca44e61f4b4f ;;
    kind-linux-amd64) echo aee6151561422756b764a4ae28e7f44cda5af5a9eead3cc9985112b1de8d8e0d ;;
    kind-linux-arm64) echo 20022bee6cfcd5086cb7234d218e3454e6090022f2a8f55d1fa7fcf42c3867a2 ;;
    helm-darwin-amd64) echo cf850a81b908f8eef0331e6b18776da2767bcac639ca84472311dad20008495c ;;
    helm-darwin-arm64) echo e73da8a0b0d5193774fdff17ce6319c7436bb22ee229b45fd64f3c40368c753a ;;
    helm-linux-amd64) echo 896cf63684a42a723d61c980369d6e588330927deb13676ca0d85006dd6da0ea ;;
    helm-linux-arm64) echo 4c29e286b279d170fa048ddfc3e4e83dcd069ca9c52102766ba672d7149e694d ;;
    kubectl-darwin-amd64) echo d5276c0f4fde77fc446070290f345944a7f1fda153df6b960e5fde93b7a9bccd ;;
    kubectl-darwin-arm64) echo 583beedaebe422e71d3f1a96acef8b1fef86ea2f09a45ad01aa6c9ce287c1380 ;;
    kubectl-linux-amd64) echo 6129359f4e1f3848a5572ccb0b26cf28b8ca08cef38c95a765b2f64a2c961a2f ;;
    kubectl-linux-arm64) echo 922df28df248cc00a9e025f947704f1d1482de64ece54cfe57e61f19eaf1eef3 ;;
    *) return 1 ;;
  esac
}

MODE=smoke
case "${1:-}" in
  '') ;;
  --lint) MODE=lint ;;
  --tools)
    MODE=tools
    [ -d "${2:-}" ] || { echo "usage: bash scripts/helm-smoke.sh --tools <existing directory>" >&2; exit 2; }
    TOOLS_DIR="$(cd "$2" && pwd)"
    ;;
  *)
    echo "usage: bash scripts/helm-smoke.sh [--lint | --tools <dir>]" >&2
    exit 2
    ;;
esac

CHART=deploy/helm/mcp-registry
SMOKE_VALUES=deploy/helm/ci/values-smoke.yaml
IMAGE="${HELM_SMOKE_IMAGE:-mcp-registry:compat}"
read -r -a CLI <<<"${HELM_SMOKE_CLI:-mcp-registry}"
[ "${#CLI[@]}" -gt 0 ] || { echo "HELM_SMOKE_CLI is empty" >&2; exit 2; }
CLUSTER="${HELM_SMOKE_CLUSTER:-mcp-helm-smoke}"
PORT="${HELM_SMOKE_PORT:-38082}"
METRICS_LOCAL_PORT=$((PORT + 1))
BASE_URL="http://localhost:${PORT}"
NS=mcp-helm-smoke
RELEASE=mcp-registry
DEPLOY="deploy/${RELEASE}"
INSTALL_TIMEOUT=5m
# Everything set on the command line for both install and upgrade (the image and the address).
image_repo="${IMAGE%:*}"
image_tag="${IMAGE##*:}"
if [ "$MODE" = smoke ] && { [ "$image_repo" = "$IMAGE" ] || [[ "$image_tag" == */* ]]; }; then
  echo "HELM_SMOKE_IMAGE must be a local name:tag, got ${IMAGE}" >&2
  exit 2
fi

WORK="$(mktemp -d "${TMPDIR:-/tmp}/mcp-helm-smoke.XXXXXX")"
TOOLS="${TOOLS_DIR:-$WORK/bin}"
mkdir -p "$TOOLS"
export KUBECONFIG="$WORK/kubeconfig"
CREATED_CLUSTER=""
PF_PID=""
POLL_PID=""

redact() { sed -E 's/ll_[A-Za-z0-9_-]+/ll_<redacted>/g; s/sk_[A-Za-z0-9_-]+/sk_<redacted>/g'; }

stop_port_forward() {
  if [ -n "$PF_PID" ]; then
    kill "$PF_PID" >/dev/null 2>&1 || true
    wait "$PF_PID" 2>/dev/null || true
    PF_PID=""
  fi
}

cleanup() {
  local code=$?
  stop_port_forward
  [ -z "$POLL_PID" ] || kill "$POLL_PID" >/dev/null 2>&1 || true
  if [ "$code" -ne 0 ] && [ -n "$CREATED_CLUSTER" ]; then
    echo "--- pods ---"
    "$TOOLS/kubectl" -n "$NS" get pods -o wide 2>&1 || true
    echo "--- events (last 30) ---"
    "$TOOLS/kubectl" -n "$NS" get events --sort-by=.lastTimestamp 2>&1 | tail -n 30 || true
    echo "--- app logs (last 80 lines; codes redacted) ---"
    "$TOOLS/kubectl" -n "$NS" logs "$DEPLOY" --all-containers --tail 80 2>&1 | redact || true
  fi
  if [ -n "$CREATED_CLUSTER" ]; then
    "$TOOLS/kind" delete cluster --name "$CLUSTER" >/dev/null 2>&1 || echo "could not delete the kind cluster ${CLUSTER}" >&2
  fi
  rm -rf "$WORK"
  if [ "$code" -eq 0 ]; then echo "HELM SMOKE OK"; else echo "HELM SMOKE FAILED"; fi
  exit "$code"
}
trap cleanup EXIT

step() { echo "==> $*"; }
fail() {
  echo "FAIL: $*" >&2
  exit 1
}

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  else
    shasum -a 256 "$1" | cut -d' ' -f1
  fi
}

case "$(uname -s)" in
  Darwin) OS=darwin ;;
  Linux) OS=linux ;;
  *) fail "unsupported OS $(uname -s)" ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) ARCH=amd64 ;;
  arm64 | aarch64) ARCH=arm64 ;;
  *) fail "unsupported architecture $(uname -m)" ;;
esac

# fetch <tool> <url> <file>: downloads into the work directory and refuses a file whose SHA-256 is
# not the pinned one (it is then removed, never executed or unpacked).
fetch() {
  local want got
  want="$(pinned_sha256 "$1-$OS-$ARCH")" || fail "no pinned checksum for $1 on $OS-$ARCH"
  curl -fsSL --retry 3 -o "$3" "$2" || fail "could not download $2"
  got="$(sha256_of "$3")"
  if [ "$got" != "$want" ]; then
    rm -f "$3"
    fail "$1 $OS-$ARCH: SHA-256 $got, pinned $want"
  fi
}

install_helm() {
  step "helm ${HELM_VERSION} (${OS}-${ARCH}, SHA-256 checked)"
  fetch helm "https://get.helm.sh/helm-${HELM_VERSION}-${OS}-${ARCH}.tar.gz" "$WORK/helm.tar.gz"
  mkdir -p "$WORK/helm"
  tar -xzf "$WORK/helm.tar.gz" -C "$WORK/helm"
  mv "$WORK/helm/${OS}-${ARCH}/helm" "$TOOLS/helm"
  chmod +x "$TOOLS/helm"
}

install_kind_kubectl() {
  step "kind ${KIND_VERSION} and kubectl ${KUBECTL_VERSION} (${OS}-${ARCH}, SHA-256 checked)"
  fetch kind "https://github.com/kubernetes-sigs/kind/releases/download/${KIND_VERSION}/kind-${OS}-${ARCH}" "$TOOLS/kind"
  fetch kubectl "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/${OS}/${ARCH}/kubectl" "$TOOLS/kubectl"
  chmod +x "$TOOLS/kind" "$TOOLS/kubectl"
}

helm() { "$TOOLS/helm" "$@"; }
kubectl() { "$TOOLS/kubectl" "$@"; }

# refused <expected text (extended regex)> <helm template arguments...>: rendering must fail naming the problem.
refused() {
  local want="$1" out
  shift
  if out="$(helm template "$RELEASE" "$CHART" "$@" 2>&1)"; then
    fail "helm template $* rendered; want a refusal naming '${want}'"
  fi
  grep -qE -- "$want" <<<"$out" || fail "helm template $* was refused without naming '${want}': ${out}"
}

# The cluster mode: what it refuses, by the schema and (--skip-schema-validation) by the templates in
# words, and what it renders.
lint_cluster() {
  step "the cluster mode: lint, refusals and the rendered objects"
  local on=(-f "$SMOKE_VALUES" --set edition=ee --set license.enabled=true --set cluster.enabled=true)
  local all=("${on[@]}" --set cluster.replicas=3 --set networkPolicy.enabled=true --set secretsKeyOld=true
    --set database.migrationUrl=postgres://mcp@direct:6432/mcp)
  local hpa=("${on[@]}" --set cluster.autoscaling.enabled=true --set resources.requests.cpu=500m)
  helm lint --strict "$CHART" "${all[@]}"
  helm lint --strict "$CHART" "${hpa[@]}"

  # refused_both <schema's reason> <the template's reason> <arguments...>
  refused_both() {
    local schema="$1" words="$2"
    shift 2
    refused "$schema" "$@"
    refused "$words" --skip-schema-validation "$@"
  }
  refused_both edition 'cluster.enabled needs edition: ee' "${on[@]}" --set edition=core
  refused_both 'license[./]enabled' 'cluster.enabled needs license.enabled' "${on[@]}" --set license.enabled=false
  refused_both 'strategy[./]type' 'needs strategy.type RollingUpdate' "${on[@]}" --set strategy.type=Recreate --set strategy.rollingUpdate=null
  refused_both maxUnavailable 'needs strategy.rollingUpdate.maxUnavailable 0' "${on[@]}" --set strategy.rollingUpdate.maxUnavailable=1
  refused_both 'cluster[./]replicas' 'cluster.replicas must be at least 2' "${on[@]}" --set cluster.replicas=1
  refused_both requests 'needs resources.requests.cpu' "${on[@]}" --set cluster.autoscaling.enabled=true
  refused_both minReplicas 'minReplicas must be at least 2' "${hpa[@]}" --set cluster.autoscaling.minReplicas=1
  refused_both minReplicas 'minReplicas must not exceed maxReplicas' "${hpa[@]}" --set cluster.autoscaling.minReplicas=5
  refused_both 'cluster[./]enabled' 'autoscaling.enabled needs cluster.enabled' "${hpa[@]}" --set cluster.enabled=false

  local out
  # has <text>... : each is a line of $out (leading blanks aside).
  has() { for line in "$@"; do grep -qE -- "^[ -]*${line}\$" <<<"$out" || fail "the rendered cluster has no line '${line}'"; done; }
  out="$(helm template "$RELEASE" "$CHART" "${all[@]}" --is-upgrade)"
  has 'replicas: 3' 'terminationGracePeriodSeconds: 45' "command: \\[sleep, '30'\\]" 'name: CLUSTER_MODE' 'name: EXPECT_EDITION' \
    'name: DATABASE_MIGRATION_URL' 'key: secrets-key-old' 'kind: PodDisruptionBudget' 'unhealthyPodEvictionPolicy: AlwaysAllow' \
    'kind: Job' 'helm.sh/hook: pre-upgrade' 'command: \[mcp-registry, migrate\]' 'kind: NetworkPolicy' 'port: 6432' \
    'topologyKey: kubernetes.io/hostname' 'image: "?ghcr.io/ai-pipes/mcp-registry-ee:[0-9.]+"?'
  grep -q 'kind: HorizontalPodAutoscaler' <<<"$out" && fail "an autoscaler without cluster.autoscaling.enabled"
  out="$(helm template "$RELEASE" "$CHART" "${hpa[@]}")"
  has 'kind: HorizontalPodAutoscaler' 'minReplicas: 2' 'maxReplicas: 4'
  grep -qE '^  replicas:' <<<"$out" && fail "the Deployment sets replicas next to an autoscaler"

  # The spread over nodes must not name the zone: the scheduler ignores every such constraint on a node without
  # one of their labels, and both replicas landed on one node. The zone is a preference of its own.
  spread_of() { sed -n '/^      topologySpreadConstraints:/,/^      [a-z]/p' <<<"$out"; }
  out="$(helm template "$RELEASE" "$CHART" "${on[@]}" --show-only templates/deployment.yaml)"
  [ "$(spread_of | grep -c 'topologyKey: ')" = 1 ] && spread_of | grep -q 'topologyKey: kubernetes.io/hostname' || fail "the replicas' spread is not over nodes alone"
  has 'preferredDuringSchedulingIgnoredDuringExecution:' 'topologyKey: topology.kubernetes.io/zone'
  # The operator's own rules replace the chart's.
  out="$(helm template "$RELEASE" "$CHART" "${on[@]}" --show-only templates/deployment.yaml --set affinity.podAffinity.marker=x)"
  grep -q 'topology.kubernetes.io/zone' <<<"$out" && fail "the chart adds the zone to the operator's affinity"
  out="$(helm template "$RELEASE" "$CHART" "${on[@]}" --show-only templates/deployment.yaml --set 'topologySpreadConstraints[0].topologyKey=rack')"
  has 'topologyKey: rack'
  grep -qE 'topology.kubernetes.io/zone|kubernetes.io/hostname' <<<"$out" && fail "the chart adds its spread to the operator's"

  # The migration Job runs where the replicas may run and pulls as they do; every database host has its port open.
  out="$(helm template "$RELEASE" "$CHART" "${on[@]}" --is-upgrade --show-only templates/migration-job.yaml \
    --set serviceAccount.create=false --set serviceAccount.name=puller --set affinity.podAffinity.marker=x)"
  has 'serviceAccountName: puller' 'marker: x'
  # The account that the chart creates may not exist yet when the hook runs.
  out="$(helm template "$RELEASE" "$CHART" "${on[@]}" --is-upgrade --show-only templates/migration-job.yaml --set serviceAccount.create=true)"
  grep -q 'serviceAccountName' <<<"$out" && fail "the migration Job names an account of the same release"
  out="$(helm template "$RELEASE" "$CHART" -f "$SMOKE_VALUES" --show-only templates/networkpolicy.yaml --set networkPolicy.enabled=true \
    --set 'database.url=postgres://mcp@one:6001\,two:6002\,three/mcp')"
  has 'port: 6001' 'port: 6002' 'port: 5432'

  # Without the switch: one replica of the core image and none of the cluster's objects.
  out="$(helm template "$RELEASE" "$CHART" -f "$SMOKE_VALUES" --set license.enabled=true --is-upgrade)"
  has 'replicas: 1' 'terminationGracePeriodSeconds: 20' 'image: "?ghcr.io/ai-pipes/mcp-registry:[0-9.]+"?'
  grep -qE 'CLUSTER_MODE|EXPECT_EDITION|topologySpread|kind: (Job|PodDisruptionBudget|HorizontalPodAutoscaler|NetworkPolicy)' <<<"$out" &&
    fail "an install without cluster.enabled renders a part of the cluster mode"
  echo "cluster mode: refusals by the schema and by the templates; objects as documented"
}

lint() {
  step "helm lint --strict (smoke values; with OIDC, licence key, ingress and ServiceMonitor)"
  helm lint --strict "$CHART" -f "$SMOKE_VALUES"
  helm lint --strict "$CHART" -f "$SMOKE_VALUES" --set oidc.enabled=true --set oidc.issuer=https://id.example.com \
    --set oidc.clientId=mcp --set ingress.enabled=true --set 'ingress.hosts[0]=mcp.example.com' \
    --set metrics.serviceMonitor.enabled=true --set license.enabled=true --set image.digest="sha256:$(printf '0%.0s' {1..64})" \
    --set auditExport.chainKey=true --set auditExport.chainKeyPrevious=true --set auditExport.webhookSecret=true --set auditExport.webhookAuthorization=true --set auditExport.syslogCA=true

  step "the values schema and the templates refuse what they must"
  refused publicUrl
  refused publicUrl -f "$SMOKE_VALUES" --set publicUrl=
  refused existingSecret -f "$SMOKE_VALUES" --set existingSecret=
  refused "database[./]url" -f "$SMOKE_VALUES" --set database.url=
  refused "database[./]url" -f "$SMOKE_VALUES" --set database.url=postgres://mcp:password@postgres/mcp
  refused "['\"]SECRETS_KEY['\"]" -f "$SMOKE_VALUES" --set env.SECRETS_KEY=x
  refused "['\"]SECRETS_KEY_OLD['\"]" -f "$SMOKE_VALUES" --set env.SECRETS_KEY_OLD=x
  refused "['\"]PGPASSWORD['\"]" -f "$SMOKE_VALUES" --set env.PGPASSWORD=x
  refused "['\"]OIDC_CLIENT_SECRET['\"]" -f "$SMOKE_VALUES" --set env.OIDC_CLIENT_SECRET=x
  refused "['\"]LICENSE_KEY['\"]" -f "$SMOKE_VALUES" --set env.LICENSE_KEY=x
  refused "['\"]LICENSE_KEY_FILE['\"]" -f "$SMOKE_VALUES" --set env.LICENSE_KEY_FILE=/x
  for v in AUDIT_CHAIN_KEY AUDIT_CHAIN_KEY_PREVIOUS AUDIT_WEBHOOK_SECRET AUDIT_WEBHOOK_AUTHORIZATION; do
    refused "['\"]${v}['\"]" -f "$SMOKE_VALUES" --set "env.${v}=x"
    refused "['\"]${v}_FILE['\"]" -f "$SMOKE_VALUES" --set "env.${v}_FILE=/x"
  done
  refused "['\"]AUDIT_SYSLOG_CA_FILE['\"]" -f "$SMOKE_VALUES" --set env.AUDIT_SYSLOG_CA_FILE=/x
  refused "['\"]PUBLIC_URL['\"]" -f "$SMOKE_VALUES" --set env.PUBLIC_URL=http://other
  refused oidc -f "$SMOKE_VALUES" --set oidc.enabled=true
  refused google -f "$SMOKE_VALUES" --set google.enabled=true
  refused "['\"]GOOGLE_CLIENT_SECRET['\"]" -f "$SMOKE_VALUES" --set env.GOOGLE_CLIENT_SECRET=x
  refused 'google.enabled and oidc.enabled' -f "$SMOKE_VALUES" --set google.enabled=true --set google.clientId=c \
    --set 'google.adminEmails[0]=a@example.com' --set oidc.enabled=true --set oidc.issuer=https://id.example.com --set oidc.clientId=mcp
  refused "['\"]SECRETS_KEY_OLD_FILE['\"]" -f "$SMOKE_VALUES" --set env.SECRETS_KEY_OLD_FILE=/x
  refused "['\"]CLUSTER_MODE['\"]" -f "$SMOKE_VALUES" --set env.CLUSTER_MODE=on
  refused "['\"]EXPECT_EDITION['\"]" -f "$SMOKE_VALUES" --set env.EXPECT_EDITION=core
  refused "database[./]migrationUrl" -f "$SMOKE_VALUES" --set database.migrationUrl=postgres://mcp:password@postgres/mcp
  refused replicaCount -f "$SMOKE_VALUES" --set replicaCount=2
  refused 'metrics.enabled needs service.type ClusterIP' -f "$SMOKE_VALUES" --set service.type=LoadBalancer

  lint_cluster

  step "the rendered chart passes no secret through the environment"
  local rendered
  rendered="$(helm template "$RELEASE" "$CHART" -f "$SMOKE_VALUES" --set oidc.enabled=true \
    --set oidc.issuer=https://id.example.com --set oidc.clientId=mcp --set license.enabled=true \
    --set auditExport.chainKey=true --set auditExport.chainKeyPrevious=true --set auditExport.webhookSecret=true --set auditExport.webhookAuthorization=true --set auditExport.syslogCA=true)"
  grep -q 'secretKeyRef' <<<"$rendered" && fail "the rendered chart takes a value from a Secret into the environment"
  for v in SECRETS_KEY_FILE PGPASSWORD_FILE OIDC_CLIENT_SECRET_FILE LICENSE_KEY_FILE AUDIT_CHAIN_KEY_FILE \
    AUDIT_CHAIN_KEY_PREVIOUS_FILE AUDIT_WEBHOOK_SECRET_FILE AUDIT_WEBHOOK_AUTHORIZATION_FILE AUDIT_SYSLOG_CA_FILE; do
    grep -qE "^ +- name: ${v}$" <<<"$rendered" || fail "the rendered chart does not set ${v}"
  done
  grep -qE '^ +- key: license-key$' <<<"$rendered" || fail "license.enabled does not mount the Secret's key license-key"
  for k in audit-chain-key audit-chain-key-previous audit-webhook-secret audit-webhook-authorization audit-syslog-ca; do
    grep -qE "^ +- key: ${k}$" <<<"$rendered" || fail "the auditExport switches do not mount the Secret's key ${k}"
  done
  rendered="$(helm template "$RELEASE" "$CHART" -f "$SMOKE_VALUES" --set google.enabled=true --set google.clientId=c \
    --set 'google.adminEmails={a@example.com,b@example.com}' --set 'google.allowedDomains[0]=example.com')"
  grep -qE '^ +- name: GOOGLE_CLIENT_SECRET_FILE$' <<<"$rendered" || fail "the rendered chart does not set GOOGLE_CLIENT_SECRET_FILE"
  grep -qE '^ +- key: google-client-secret$' <<<"$rendered" || fail "google.enabled does not mount the Secret's key google-client-secret"
  grep -q '"a@example.com,b@example.com"' <<<"$rendered" || fail "the rendered chart does not join google.adminEmails"
  rendered="$(helm template "$RELEASE" "$CHART" -f "$SMOKE_VALUES")"
  grep -q 'GOOGLE_\|google-' <<<"$rendered" && fail "the chart sets a Google variable without google.enabled"
  grep -q 'LICENSE_KEY_FILE\|license-key' <<<"$rendered" && fail "the chart sets LICENSE_KEY_FILE without license.enabled"
  grep -q 'AUDIT_\|audit-' <<<"$rendered" && fail "the chart sets an audit export variable without its auditExport switch"
  echo "lint: ok; schema refusals: ok; secrets only as files"
}

install_helm
if [ "$MODE" = tools ]; then
  install_kind_kubectl
  exit 0
fi
lint
[ "$MODE" = smoke ] || exit 0

docker image inspect "$IMAGE" >/dev/null 2>&1 || fail "the image ${IMAGE} is missing (make compat-image)"
install_kind_kubectl

step "kind cluster ${CLUSTER}"
if "$TOOLS/kind" get clusters 2>/dev/null | grep -qx "$CLUSTER"; then
  fail "a kind cluster named ${CLUSTER} exists already; delete it or set HELM_SMOKE_CLUSTER"
fi
CREATED_CLUSTER=1
"$TOOLS/kind" create cluster --name "$CLUSTER" --image "$KIND_NODE_IMAGE" --wait 180s
"$TOOLS/kind" load docker-image "$IMAGE" --name "$CLUSTER"

step "Postgres (pgvector) and the Secret"
kubectl create namespace "$NS" >/dev/null
(
  umask 077
  openssl rand -base64 32 | tr -d '\n' >"$WORK/secrets-key"
  openssl rand -hex 24 | tr -d '\n' >"$WORK/pg-password"
)
kubectl -n "$NS" create secret generic mcp-registry-secrets \
  --from-file=secrets-key="$WORK/secrets-key" --from-file=pg-password="$WORK/pg-password" >/dev/null
rm -f "$WORK/secrets-key" "$WORK/pg-password"
kubectl -n "$NS" apply -f deploy/helm/ci/postgres.yaml >/dev/null
kubectl -n "$NS" rollout status deploy/postgres --timeout 180s

chart_args=(-n "$NS" -f "$SMOKE_VALUES" --set "image.repository=${image_repo}" --set "image.tag=${image_tag}"
  --set "publicUrl=${BASE_URL}")

step "helm install --wait (up to ${INSTALL_TIMEOUT})"
helm install "$RELEASE" "$CHART" "${chart_args[@]}" --wait --timeout "$INSTALL_TIMEOUT" >/dev/null
kubectl -n "$NS" rollout status "$DEPLOY" --timeout 60s

step "the pod runs as uid 1000 with a read-only root filesystem"
uid="$(kubectl -n "$NS" exec "$DEPLOY" -- id -u)"
[ "$uid" = "1000" ] || fail "the app runs as uid ${uid}, want 1000"
kubectl -n "$NS" exec "$DEPLOY" -- touch /app/probe 2>/dev/null && fail "the app's root filesystem is writable"
env_names="$(kubectl -n "$NS" get "$DEPLOY" -o jsonpath='{range .spec.template.spec.containers[0].env[*]}{.name}{"\n"}{end}')"
for v in SECRETS_KEY PGPASSWORD; do
  grep -qx "$v" <<<"$env_names" && fail "the pod's environment has ${v}"
done
echo "uid 1000, read-only root filesystem, secrets only as files"

start_port_forward() {
  stop_port_forward
  kubectl -n "$NS" port-forward "$DEPLOY" "${PORT}:3000" "${METRICS_LOCAL_PORT}:9464" >"$WORK/port-forward.log" 2>&1 &
  PF_PID=$!
  local deadline=$((SECONDS + 30))
  until [ "$(curl -fsS "${BASE_URL}/livez" 2>/dev/null || true)" = "ok" ]; do
    [ "$SECONDS" -lt "$deadline" ] || { cat "$WORK/port-forward.log" >&2; fail "the port-forward did not answer in 30s"; }
    sleep 1
  done
}

# tools/list on /mcp with $1 as the Bearer token; prints nothing, succeeds only with the 4 meta-tools.
mcp_tools_ok() {
  local out
  (umask 077 && printf 'Authorization: Bearer %s\n' "$1" >"$WORK/auth.hdr")
  out="$(curl -sS -X POST "${BASE_URL}/mcp" -H @"$WORK/auth.hdr" -H 'Content-Type: application/json' \
    -H 'Accept: application/json, text/event-stream' \
    -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}')" || return 1
  for t in list_servers search_tools describe_tool call_tool; do
    grep -q "\"name\":\"${t}\"" <<<"$out" || return 1
  done
}

step "probes and metrics through kubectl port-forward"
start_port_forward
[ "$(curl -fsS "${BASE_URL}/livez")" = "ok" ] || fail "/livez did not answer ok"
[ "$(curl -fsS "${BASE_URL}/readyz")" = "ok" ] || fail "/readyz did not answer ok"
metrics="$(curl -fsS "http://localhost:${METRICS_LOCAL_PORT}/metrics")" || fail "GET /metrics on the metrics port failed"
grep -q '^mcp_registry_build_info{' <<<"$metrics" || fail "/metrics has no mcp_registry_build_info"
echo "livez: ok; readyz: ok; metrics: mcp_registry_build_info"

step "the OAuth protected-resource metadata through the Service"
# From the Postgres pod, as the rollout poll below: one HTTP/1.0 request to the Service, the whole
# answer. MCP_OAUTH is auto by default, so the document names <publicUrl>/mcp.
# shellcheck disable=SC2016 # expanded by the pod's bash
prm_req='exec 3<>/dev/tcp/mcp-registry/3000 && printf "GET /.well-known/oauth-protected-resource/mcp HTTP/1.0\r\nHost: mcp-registry\r\n\r\n" >&3 && cat <&3'
prm="$(kubectl -n "$NS" exec deploy/postgres -- timeout 5 bash -c "$prm_req" | tr -d '\r')" ||
  fail "GET /.well-known/oauth-protected-resource/mcp through the Service failed"
head -n 1 <<<"$prm" | grep -q ' 200 ' || fail "the protected-resource metadata did not answer 200: $(head -n 1 <<<"$prm")"
grep -qi '^content-type: application/json' <<<"$prm" || fail "the protected-resource metadata is not JSON"
grep -qF "\"resource\":\"${BASE_URL}/mcp\"" <<<"$prm" || fail "the protected-resource metadata does not name ${BASE_URL}/mcp"
echo "/.well-known/oauth-protected-resource/mcp: 200 JSON, resource ${BASE_URL}/mcp"

step "the operator CLI through kubectl exec: create-user, create-token"
kubectl -n "$NS" exec "$DEPLOY" -- "${CLI[@]}" create-user --sub smoke --name Smoke --admin >/dev/null
token="$(kubectl -n "$NS" exec "$DEPLOY" -- "${CLI[@]}" create-token smoke --name helm-smoke 2>/dev/null | head -n 1)"
[[ "$token" =~ ^sk_ ]] || fail "create-token printed no sk_ token on its first line"
echo "create-user: ok; create-token: sk_ token (redacted)"

step "tools/list on /mcp with the token"
mcp_tools_ok "$token" || fail "tools/list on /mcp with the new token failed"
echo "/mcp tools/list: 4 meta-tools"

step "helm upgrade (MODEL_DIR on an empty directory) while /readyz is asked through the Service"
old_pod="$(kubectl -n "$NS" get pods -l app.kubernetes.io/instance="$RELEASE" -o jsonpath='{.items[0].metadata.name}')"
# From the Postgres pod (bash with /dev/tcp; the app image has no shell tools to spare): one
# HTTP/1.0 request to the Service every quarter second until the stop file appears.
# shellcheck disable=SC2016 # expanded by the pod's bash
poll='rm -f /tmp/stop-poll; end=$((SECONDS + 600))
while [ ! -e /tmp/stop-poll ] && [ "$SECONDS" -lt "$end" ]; do
  line="$(timeout 3 bash -c '\''exec 3<>/dev/tcp/mcp-registry/3000 && printf "GET /readyz HTTP/1.0\r\nHost: mcp-registry\r\n\r\n" >&3 && head -n 1 <&3'\'' 2>/dev/null | tr -d "\r")" || true
  echo "${line:-no answer}"
  sleep 0.25
done'
kubectl -n "$NS" exec deploy/postgres -- bash -c "$poll" >"$WORK/poll.log" 2>&1 &
POLL_PID=$!
sleep 3
helm upgrade "$RELEASE" "$CHART" "${chart_args[@]}" --set env.MODEL_DIR=/tmp --wait --timeout "$INSTALL_TIMEOUT" >/dev/null
kubectl -n "$NS" rollout status "$DEPLOY" --timeout 120s
# Until the old pod is gone (it stops within its grace period), then a few more answers.
kubectl -n "$NS" wait --for=delete "pod/${old_pod}" --timeout 60s >/dev/null 2>&1 || true
sleep 3
kubectl -n "$NS" exec deploy/postgres -- touch /tmp/stop-poll
wait "$POLL_PID" || true
POLL_PID=""
answers="$(grep -c . "$WORK/poll.log" || true)"
bad="$(grep -vc ' 200 ' "$WORK/poll.log" || true)"
[ "$answers" -ge 20 ] || { cat "$WORK/poll.log" >&2; fail "only ${answers} answers were collected during the rollout"; }
if [ "$bad" != "0" ]; then
  sort "$WORK/poll.log" | uniq -c >&2
  fail "${bad} of ${answers} requests to /readyz through the Service did not answer 200 during the rollout"
fi
new_pod="$(kubectl -n "$NS" get pods -l app.kubernetes.io/instance="$RELEASE" -o jsonpath='{.items[0].metadata.name}')"
[ "$new_pod" != "$old_pod" ] || fail "the upgrade did not replace the pod"
# Captured first: `grep -q` can end the producer early, which pipefail would count as a failure.
new_log="$(kubectl -n "$NS" logs "$DEPLOY")"
grep -q 'search: local embedder unavailable' <<<"$new_log" ||
  fail "the new pod (MODEL_DIR=/tmp) did not log that search is text-only"
echo "rollout: ${answers} answers from /readyz, all 200; new pod text-only (MODEL_DIR=/tmp)"

step "the token works on the new pod"
start_port_forward
mcp_tools_ok "$token" || fail "the token does not work after the upgrade"
[ "$(curl -fsS "${BASE_URL}/readyz")" = "ok" ] || fail "/readyz on the new pod did not answer ok"
echo "token: still valid; readyz: ok"
