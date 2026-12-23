#!/usr/bin/env bash
# End-to-end test of the gateway on a database that fails over: two replicas of the enterprise image,
# installed with the chart, on the CloudNativePG example of the chart's README, taken from that file
# word for word. A throwaway kind cluster: the three database instances have a worker each; the
# gateway, the operator, the fake upstream and the load run on the control plane, so only the database
# fails. Under load (compat/cmd/cluster-load), one after another:
#   1. a planned switchover;
#   2. the primary's pod is killed;
#   3. the primary's node is cut off the network: nothing closes the connections to it.
# After each: another primary; no confirmed write is lost; requests succeed again and events are
# delivered within the limit; the replicas are ready, were never restarted, and one leads.
#
#   bash scripts/helm-failover-smoke.sh   (needs docker, curl, openssl, git; about 15 minutes, 8 GB of memory and of disk)
#
# HELM_FAILOVER_CLUSTER is the kind cluster's name (default mcp-helm-failover: it must not exist, the
# script deletes the one it creates). Secrets and the token are never printed.
set -euo pipefail

cd "$(dirname "$0")/.."

CNPG_VERSION=1.31.0
CNPG_SHA256=8c21ba315125dc9b32f7c7e91dd25afd417b13865d5d4b1fd924b3387a404520
CLUSTER="${HELM_FAILOVER_CLUSTER:-mcp-helm-failover}"
IMAGE=mcp-registry-ee:failover-smoke
TOOLS_IMAGE=mcp-registry-smoke-go:failover-smoke
KIND_NODE_IMAGE="$(sed -n 's/^KIND_NODE_IMAGE=//p' scripts/helm-smoke.sh)"
CHART=deploy/helm/mcp-registry
NS=mcp
SELECTOR="app.kubernetes.io/name=mcp-registry,app.kubernetes.io/instance=mcp-registry"

WORK="$(mktemp -d "${TMPDIR:-/tmp}/mcp-helm-failover.XXXXXX")"
mkdir -p "$WORK/bin"
export KUBECONFIG="$WORK/kubeconfig"
CREATED_CLUSTER=""

kubectl() { "$WORK/bin/kubectl" "$@"; }
k() { kubectl -n "$NS" "$@"; }
step() { echo "==> [${SECONDS}s] $*"; }
fail() {
  echo "FAIL: $*" >&2
  exit 1
}
redact() { sed -E 's/(ll|sk)_[A-Za-z0-9_-]+/\1_<redacted>/g'; }

cleanup() {
  local code=$?
  if [ -n "$CREATED_CLUSTER" ]; then
    if [ "$code" -ne 0 ]; then
      k get cluster,database,pods -o wide 2>&1 || true
      k get events --sort-by=.metadata.creationTimestamp 2>&1 | tail -n 40 || true
      tail -n 20 "$WORK/load.log" "$WORK/helm.log" 2>/dev/null || true
      kubectl -n cnpg-system logs deploy/cnpg-controller-manager --tail 25 2>&1 | cut -c1-400 || true
      k logs -l "$SELECTOR" --tail 40 --prefix 2>&1 | redact || true
    fi
    "$WORK/bin/kind" delete cluster --name "$CLUSTER" >/dev/null 2>&1 || echo "could not delete the kind cluster ${CLUSTER}" >&2
  fi
  rm -rf "$WORK"
  if [ "$code" -eq 0 ]; then echo "HELM FAILOVER SMOKE OK (${SECONDS}s)"; else echo "HELM FAILOVER SMOKE FAILED"; fi
  exit "$code"
}
trap cleanup EXIT

# until_ok <seconds> <what> <command...>
until_ok() {
  local deadline=$((SECONDS + $1)) what="$2"
  shift 2
  until "$@"; do
    [ "$SECONDS" -lt "$deadline" ] || fail "$what"
    sleep 1
  done
}
# sql <statement>: on the present primary, from outside the gateway.
sql() { k exec writer -- psql -v ON_ERROR_STOP=1 -qAtc "$1" 2>/dev/null | tr -d '\r'; }
primary() { k get cluster mcp-pg -o jsonpath='{.status.currentPrimary}'; }
database_ready() { [ "$(k get cluster mcp-pg -o jsonpath='{.status.readyInstances}/{.status.phase}')" = "3/Cluster in healthy state" ]; }
gateway_state() { k get pods -l "$SELECTOR" -o jsonpath='{range .items[*]}{.metadata.uid} {.status.containerStatuses[0].restartCount}{"\n"}{end}' | sort; }
gateway_ready() { [ "$(k get deploy mcp-registry -o jsonpath='{.status.readyReplicas}')" = 2 ]; }
one_leader() { [ "$(sql "select count(*) from platform.leases where name = 'leader' and expires_at > now()")" = 1 ]; }
seconds_of() {
  local h m s
  IFS=: read -r h m s <<<"$1"
  echo $((10#$h * 3600 + 10#$m * 60 + 10#$s))
}

step "the images and the pinned tools"
docker build -q --target runtime-ee -t "$IMAGE" . >/dev/null
docker build -q --target smoke-go -t "$TOOLS_IMAGE" . >/dev/null
bash scripts/helm-smoke.sh --tools "$WORK/bin" >"$WORK/tools.log" 2>&1 || { cat "$WORK/tools.log" >&2; fail "the pinned tools"; }
curl -fsSL --retry 3 -o "$WORK/cnpg.yaml" "https://github.com/cloudnative-pg/cloudnative-pg/releases/download/v${CNPG_VERSION}/cnpg-${CNPG_VERSION}.yaml"
[ "$(openssl dgst -sha256 -r "$WORK/cnpg.yaml" | cut -d' ' -f1)" = "$CNPG_SHA256" ] || fail "the operator's manifest is not the pinned one"
awk '/^### A highly available database/ {here = 1} here && /^```yaml/ {copy = 1; next} copy && /^```/ {exit} copy' "$CHART/README.md" >"$WORK/database.yaml"
grep -q '^kind: Database' "$WORK/database.yaml" || fail "the README has no CloudNativePG example"
# shellcheck disable=SC2016 # the backquotes are Markdown
DATABASE_URL="$(sed -nE 's/^`database\.url` is then `([^`]+)`.*/\1/p' "$CHART/README.md" | sed "s/<namespace>/${NS}/")"
[ -n "$DATABASE_URL" ] || fail "the README gives no database.url for the example"

step "kind cluster ${CLUSTER}: a control plane and three workers"
"$WORK/bin/kind" get clusters 2>/dev/null | grep -qx "$CLUSTER" && fail "a kind cluster named ${CLUSTER} exists already; delete it or set HELM_FAILOVER_CLUSTER"
CREATED_CLUSTER=1
"$WORK/bin/kind" create cluster --name "$CLUSTER" --image "$KIND_NODE_IMAGE" --wait 180s --config - <<'YAML' >/dev/null 2>&1 || fail "kind create cluster"
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
  - role: control-plane
  - role: worker
  - role: worker
  - role: worker
YAML
"$WORK/bin/kind" load docker-image "$IMAGE" "$TOOLS_IMAGE" --name "$CLUSTER" --nodes "${CLUSTER}-control-plane" >/dev/null 2>&1 || fail "kind load"

step "CloudNativePG ${CNPG_VERSION} and the README's example"
on_control_plane='"nodeSelector":{"node-role.kubernetes.io/control-plane":""},"tolerations":[{"key":"node-role.kubernetes.io/control-plane","operator":"Exists"}]'
kubectl apply --server-side -f "$WORK/cnpg.yaml" >/dev/null
kubectl -n cnpg-system patch deploy cnpg-controller-manager --type merge -p "{\"spec\":{\"template\":{\"spec\":{${on_control_plane}}}}}" >/dev/null
kubectl create namespace "$NS" >/dev/null
(
  umask 077
  openssl rand -base64 32 | tr -d '\n' >"$WORK/secrets-key"
  openssl rand -hex 24 | tr -d '\n' >"$WORK/pg-password"
  openssl rand -hex 24 | tr -d '\n' >"$WORK/upstream-key"
  printf 'mrl1.not-a-licence' >"$WORK/license-key"
)
k create secret generic mcp-registry-secrets --from-file=secrets-key="$WORK/secrets-key" \
  --from-file=pg-password="$WORK/pg-password" --from-file=license-key="$WORK/license-key" >/dev/null
k create secret generic mcp-pg-owner --type kubernetes.io/basic-auth --from-literal=username=mcp --from-file=password="$WORK/pg-password" >/dev/null
k create secret generic upstream --from-file=key="$WORK/upstream-key" >/dev/null
rm -f "$WORK/secrets-key" "$WORK/pg-password"
kubectl -n cnpg-system rollout status deploy/cnpg-controller-manager --timeout 300s >/dev/null
# The operator's webhook may need a moment after its pod is ready.
apply_database() { k apply -f "$WORK/database.yaml" >"$WORK/database.log" 2>&1; }
until_ok 60 "the README's example was refused" apply_database
cat "$WORK/database.log"
grep -qi warning "$WORK/database.log" && fail "the operator warns about the README's example"
until_ok 480 "the database did not become ready" database_ready
extension_ready() { [ "$(k get database mcp -o jsonpath='{.status.applied}')" = true ]; }
until_ok 60 "the Database object was not applied" extension_ready
[ "$(k get pods -l cnpg.io/cluster=mcp-pg -o jsonpath='{range .items[*]}{.spec.nodeName}{"\n"}{end}' | sort -u | wc -l | tr -d ' ')" = 3 ] || fail "the database instances share a node"

step "the gateway with the README's database.url"
cat >"$WORK/values.yaml" <<YAML
image: {repository: ${IMAGE%:*}, tag: '${IMAGE##*:}', pullPolicy: IfNotPresent}
database: {url: '${DATABASE_URL}'}
nodeSelector: {node-role.kubernetes.io/control-plane: ''}
tolerations: [{key: node-role.kubernetes.io/control-plane, operator: Exists}]
networkPolicy: {enabled: true, egress: [{ports: [{port: 8080}]}]}
YAML
"$WORK/bin/helm" install mcp-registry "$CHART" -n "$NS" -f deploy/helm/ci/values-smoke.yaml -f deploy/helm/ci/values-cluster.yaml \
  -f "$WORK/values.yaml" --wait --timeout 6m >"$WORK/helm.log" 2>&1 || fail "helm install"
writer_image="$(sed -nE 's/^ *imageName: ([^ ]+).*/\1/p' "$WORK/database.yaml")"
k apply -f - >/dev/null <<YAML
apiVersion: apps/v1
kind: Deployment
metadata: {name: upstream}
spec:
  selector: {matchLabels: {app: upstream}}
  template:
    metadata: {labels: {app: upstream}}
    spec:
      nodeSelector: {node-role.kubernetes.io/control-plane: ''}
      tolerations: [{key: node-role.kubernetes.io/control-plane, operator: Exists}]
      containers:
        - name: upstream
          image: ${TOOLS_IMAGE}
          env:
            - {name: SMOKE_WAIT_TOOL, value: 'on'}
            - {name: SMOKE_UPSTREAM_SECRET, valueFrom: {secretKeyRef: {name: upstream, key: key}}}
          ports: [{containerPort: 8080}]
---
apiVersion: v1
kind: Service
metadata: {name: upstream}
spec:
  selector: {app: upstream}
  ports: [{port: 8080}]
---
apiVersion: v1
kind: Pod
metadata: {name: writer}
spec:
  nodeSelector: {node-role.kubernetes.io/control-plane: ''}
  tolerations: [{key: node-role.kubernetes.io/control-plane, operator: Exists}]
  terminationGracePeriodSeconds: 0
  containers:
    - name: writer
      image: ${writer_image}
      command: [sleep, infinity]
      env:
        - {name: PGHOST, value: mcp-pg-rw}
        - {name: PGUSER, value: mcp}
        - {name: PGDATABASE, value: mcp}
        - {name: PGCONNECT_TIMEOUT, value: '2'}
        - {name: PGPASSWORD, valueFrom: {secretKeyRef: {name: mcp-registry-secrets, key: pg-password}}}
YAML
k rollout status deploy/upstream --timeout 120s >/dev/null
k wait pod/writer --for=condition=Ready --timeout 240s >/dev/null
pod="$(k get pods -l "$SELECTOR" -o jsonpath='{.items[0].metadata.name}')"
k exec "$pod" -- mcp-registry create-user --sub smoke --name Smoke --admin >/dev/null
k exec "$pod" -- mcp-registry create-token smoke --name failover 2>/dev/null | head -n 1 | tr -d '\r\n' | k exec -i deploy/upstream -- sh -c 'umask 077; cat >/tmp/token'
{ cat "$WORK/upstream-key"; echo; printf '%s' '{"slug":"smoke","name":"Smoke","description":"Fake upstream","url":"http://upstream:8080/mcp","timeoutMs":60000,
  "access":{"kind":"all"},"auth":{"kind":"shared_secret","header":"X-Smoke-Key","template":"Key {secret}"}}'; } |
  k exec -i "$pod" -- sh -c 'read -r KEY; export KEY; exec mcp-registry create-server --json /dev/stdin --as smoke --secret-env KEY' >"$WORK/server.log" 2>&1 ||
  { redact <"$WORK/server.log" >&2; fail "create-server"; }
rm -f "$WORK/upstream-key"

switchover() {
  local to now
  to="$(k get pods -l cnpg.io/cluster=mcp-pg,cnpg.io/instanceRole=replica -o jsonpath='{.items[0].metadata.name}')"
  now="$(date -u +%Y-%m-%dT%H:%M:%S.000000Z)"
  # What `kubectl cnpg promote` does.
  k patch cluster mcp-pg --subresource status --type merge \
    -p "{\"status\":{\"targetPrimary\":\"${to}\",\"targetPrimaryTimestamp\":\"${now}\",\"phase\":\"Switchover in progress\",\"phaseReason\":\"Switching over to ${to}\"}}" >/dev/null
}
kill_primary() { k delete pod "$(primary)" --force --grace-period 0 >/dev/null 2>&1; }
cut_node() { docker network disconnect kind "$(k get pod "$(primary)" -o jsonpath='{.spec.nodeName}')"; }

# failover <limit> <what> <command>: the command under load, and what must hold afterwards. The writer
# appends an event a few times a second and prints the id of each confirmed one with the time.
failover() {
  local limit="$1" what="$2" before after start first last outage=0 total lost late
  step "$what"
  gateway_state >"$WORK/before"
  before="$(primary)"
  k exec deploy/upstream -- rm -f /tmp/stop
  k exec writer -- rm -f /tmp/stop
  # shellcheck disable=SC2016 # expanded by the pod's sh
  k exec deploy/upstream -- sh -c 'SMOKE_TOKEN="$(cat /tmp/token)" exec cluster-load -wait 5 http://mcp-registry:3000 smoke' >"$WORK/load.log" 2>&1 &
  local load=$!
  # shellcheck disable=SC2016 # expanded by the pod's bash
  k exec writer -- bash -c 'while [ ! -e /tmp/stop ]; do id=$(timeout 5 psql -v ON_ERROR_STOP=1 -qAtc "insert into platform.outbox (type, payload) values (\$\$smoke.failover\$\$, \$\${}\$\$) returning id" 2>/dev/null) && [ -n "$id" ] && echo "$id $(date -u +%T)"; sleep 0.2; done' >"$WORK/writes" &
  local writes=$!
  sleep 8
  start="$(date -u +%T)"
  "$3"
  new_primary() { after="$(primary)"; [ -n "$after" ] && [ "$after" != "$before" ] && [ "$(sql 'select pg_is_in_recovery()')" = f ]; }
  until_ok "$limit" "no other primary within ${limit} s" new_primary
  echo "a new primary after $(($(seconds_of "$(date -u +%T)") - $(seconds_of "$start"))) s: ${before} -> ${after}"
  sleep 45 # longer than the gateway may need to give up its old connections, and quiet time to judge
  k exec deploy/upstream -- touch /tmp/stop
  k exec writer -- touch /tmp/stop
  wait "$load" || fail "the load ended early"
  wait "$writes" || fail "the writer ended early"
  total="$(grep '^total ' "$WORK/load.log")"
  echo "load: ${total#total }"
  grep '^failure ' "$WORK/load.log" | awk '{print $4}' | sort | uniq -c || true
  last="$(sed -nE 's/^failure [^ ]*T([0-9:]+)Z .*/\1/p' "$WORK/load.log" | sort | tail -n 1)"
  if [ -n "$last" ]; then outage=$(($(seconds_of "$last") - $(seconds_of "$start"))); fi
  first="$(awk -v s="$start" '$2 > s && p && gap($2) - gap(p) > 2 {print $2; exit} {p = $2} function gap(t, a) {split(t, a, ":"); return a[1] * 3600 + a[2] * 60 + a[3]}' "$WORK/writes")"
  echo "the last failed request ${outage} s after the fault; direct writes work again at ${first:-(no gap)}, fault at ${start}"
  [ "$outage" -le "$limit" ] || fail "requests failed until ${outage} s after the fault, the limit is ${limit}"
  # Every confirmed write is on the new primary, and the gateway has delivered it.
  cut -d' ' -f1 "$WORK/writes" | grep -E '^[0-9]+$' | sort >"$WORK/confirmed"
  sql "select id from platform.outbox where type = 'smoke.failover'" | sort >"$WORK/stored"
  lost="$(comm -23 "$WORK/confirmed" "$WORK/stored" | wc -l | tr -d ' ')"
  echo "confirmed writes: $(wc -l <"$WORK/confirmed" | tr -d ' '), lost: ${lost}"
  [ "$lost" = 0 ] || fail "${lost} confirmed writes are lost"
  delivered() { [ "$(sql "select count(*) from platform.outbox where type = 'smoke.failover' and processed_at is null")" = 0 ]; }
  until_ok 30 "events are not delivered after the failover" delivered
  late="$(sql "select coalesce(ceil(max(extract(epoch from processed_at - created_at))), 0) from platform.outbox where type = 'smoke.failover'")"
  echo "events: all delivered, the slowest after ${late} s"
  until_ok 30 "the replicas are not ready" gateway_ready
  until_ok 30 "there is no leader" one_leader
  gateway_state | diff "$WORK/before" - || fail "a replica was replaced or restarted"
}

failover 90 "1. a planned switchover" switchover
until_ok 240 "the database did not recover" database_ready
failover 90 "2. the primary's pod is killed" kill_primary
until_ok 240 "the database did not recover" database_ready
failover 240 "3. the primary's node is cut off" cut_node
