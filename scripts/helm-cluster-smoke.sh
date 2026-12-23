#!/usr/bin/env bash
# End-to-end test of the chart's cluster mode (cluster.enabled, enterprise image) in a throwaway kind
# cluster with two workers; Postgres, the fake upstream and the load run on the control plane, so a
# worker can be drained. The load (compat/cmd/cluster-load) calls /mcp through the Service all the time:
# tools/list, a short call_tool and a call_tool of 20 seconds. In order:
#   1. two replicas of the last published release: on different nodes, one leader, a token of one
#      replica works on the other;
#   2. the leader is killed (SIGKILL) under load: a new one within 30 s, and requests fail only until
#      the Service has dropped the dead replica;
#   3. what the chart refuses, and an upgrade whose migration Job fails: the replicas stay untouched;
#   4. an upgrade to this tree's image, with a migration, to three replicas under load: no failed
#      request but those the old version cuts off itself, no more database connections than the documented formula; the old version then refuses
#      the database; the licence key of the Secret is not valid, which is a warn record and nothing else;
#   5. a rollout under load on the new version: no failed request;
#   6. a drain of the worker with the most replicas under load: two replicas stay ready, no failed request;
#   7. the core image given by mistake: its pod does not start, the old replicas serve;
#   8. the autoscaler takes over without stopping a replica.
#
#   bash scripts/helm-cluster-smoke.sh   (needs docker, curl, openssl, git; about 15 minutes)
#
# HELM_CLUSTER_OLD_IMAGE is the release the upgrade starts from (the last published one: raise the
# default after a release); HELM_CLUSTER_CLUSTER the kind cluster's name (default mcp-helm-cluster: it
# must not exist, the script deletes the one it creates). The images under test are built from the
# working tree as mcp-registry*:cluster-smoke. The secrets key, the password and the token are never
# printed.
set -euo pipefail

cd "$(dirname "$0")/.."

OLD_IMAGE="${HELM_CLUSTER_OLD_IMAGE:-ghcr.io/ai-pipes/mcp-registry-ee:3.0.1}"
CLUSTER="${HELM_CLUSTER_CLUSTER:-mcp-helm-cluster}"
NEW_IMAGE=mcp-registry-ee:cluster-smoke
CORE_IMAGE=mcp-registry:cluster-smoke
TOOLS_IMAGE=mcp-registry-smoke-go:cluster-smoke
KIND_NODE_IMAGE="$(sed -n 's/^KIND_NODE_IMAGE=//p' scripts/helm-smoke.sh)"
CHART=deploy/helm/mcp-registry
NS=mcp-helm-cluster
RELEASE=mcp-registry
SELECTOR="app.kubernetes.io/name=mcp-registry,app.kubernetes.io/instance=${RELEASE}"
WAIT=20
WARNING='cluster: the licence does not include ha; the replicas keep working'

WORK="$(mktemp -d "${TMPDIR:-/tmp}/mcp-helm-cluster.XXXXXX")"
mkdir -p "$WORK/bin"
export KUBECONFIG="$WORK/kubeconfig"
CREATED_CLUSTER=""
LOAD_PID=""
LOGS_PID=""

kubectl() { "$WORK/bin/kubectl" "$@"; }
helm() { "$WORK/bin/helm" "$@"; }
k() { kubectl -n "$NS" "$@"; }
step() { echo "==> [${SECONDS}s] $*"; }
fail() {
  echo "FAIL: $*" >&2
  exit 1
}

cleanup() {
  local code=$?
  [ -z "$LOAD_PID" ] || kill "$LOAD_PID" >/dev/null 2>&1 || true
  [ -z "$LOGS_PID" ] || kill "$LOGS_PID" >/dev/null 2>&1 || true
  if [ -n "$CREATED_CLUSTER" ]; then
    if [ "$code" -ne 0 ]; then
      k get pods -o wide 2>&1 || true
      echo "--- failures of the load and pauses of the machine"
      grep -E '^(failure|pause) ' "$WORK/load.log" 2>/dev/null || true
      echo "--- events"
      k get events --sort-by=.metadata.creationTimestamp --no-headers \
        -o custom-columns=FIRST:.metadata.creationTimestamp,LAST:.lastTimestamp,COUNT:.count,OBJECT:.involvedObject.name,REASON:.reason,MESSAGE:.message 2>&1 | tail -n 80 || true
      echo "--- the replicas that served when the load started: all but quick good answers"
      grep -vE '"status":200,"ms":[0-9]{1,3},' "$WORK/serving.log" 2>/dev/null | tail -n 80 | sed -E 's/(ll|sk)_[A-Za-z0-9_-]+/\1_<redacted>/g' || true
      echo "--- Postgres"
      k logs deploy/postgres --tail 30 2>&1 || true
      k logs -l "$SELECTOR" --tail 40 --prefix 2>&1 | sed -E 's/(ll|sk)_[A-Za-z0-9_-]+/\1_<redacted>/g' || true
    fi
    "$WORK/bin/kind" delete cluster --name "$CLUSTER" >/dev/null 2>&1 || echo "could not delete the kind cluster ${CLUSTER}" >&2
  fi
  rm -rf "$WORK"
  if [ "$code" -eq 0 ]; then echo "HELM CLUSTER SMOKE OK (${SECONDS}s)"; else echo "HELM CLUSTER SMOKE FAILED"; fi
  exit "$code"
}
trap cleanup EXIT

sql() { k exec deploy/postgres -- psql -U mcp -d mcp -At -c "$1" | tr -d '\r'; }
holder() { sql "select holder from platform.leases where name = 'leader' and expires_at > now()"; }
ready() { k get deploy "$RELEASE" -o jsonpath='{.status.readyReplicas}'; }
# "<pod> <node>" of every replica that is not terminating.
pods() {
  k get pods -l "$SELECTOR" -o go-template='{{range .items}}{{if not .metadata.deletionTimestamp}}{{.metadata.name}} {{.spec.nodeName}}{{"\n"}}{{end}}{{end}}'
}
uids() { k get pods -l "$SELECTOR" -o jsonpath='{range .items[*]}{.metadata.uid}{"\n"}{end}' | sort; }
# until_ok <seconds> <what> <command...>
until_ok() {
  local deadline=$((SECONDS + $1)) what="$2"
  shift 2
  until "$@"; do
    [ "$SECONDS" -lt "$deadline" ] || fail "$what"
    sleep 1
  done
}
# The pod of the leader, by its metric (asked from the Postgres pod; the app has no HTTP client).
leader_pods() {
  local pod ip
  while read -r pod _; do
    ip="$(k get pod "$pod" -o jsonpath='{.status.podIP}')"
    # shellcheck disable=SC2016 # expanded by the pod's bash
    if k exec deploy/postgres -- timeout 5 bash -c 'exec 3<>/dev/tcp/$0/9464 && printf "GET /metrics HTTP/1.0\r\nHost: m\r\n\r\n" >&3 && cat <&3' "$ip" 2>/dev/null |
      grep '^mcp_registry_lease_held{name="leader"} 1' >/dev/null; then echo "$pod"; fi
  done < <(pods)
}
one_leader() { [ "$(leader_pods | wc -l | tr -d ' ')" = 1 ]; }

load_start() {
  k exec deploy/upstream -- rm -f /tmp/stop
  # shellcheck disable=SC2016 # expanded by the pod's sh
  k exec deploy/upstream -- sh -c 'SMOKE_TOKEN="$(cat /tmp/token)" exec cluster-load -wait "$0" http://mcp-registry:3000 smoke' "$WAIT" >"$WORK/load.log" 2>&1 &
  LOAD_PID=$!
  [ -z "$LOGS_PID" ] || kill "$LOGS_PID" >/dev/null 2>&1 || true
  k logs -l "$SELECTOR" -f --prefix --tail 0 --max-log-requests 10 >"$WORK/serving.log" 2>&1 &
  LOGS_PID=$!
  sleep 5
}
# Ends the load and sets requests, failures, slow and slow_failures.
load_stop() {
  k exec deploy/upstream -- touch /tmp/stop
  wait "$LOAD_PID" || { cat "$WORK/load.log" >&2; fail "the load ended early"; }
  LOAD_PID=""
  local total
  total="$(grep '^total ' "$WORK/load.log")" || { cat "$WORK/load.log" >&2; fail "the load reported no total"; }
  read -r requests failures slow slow_failures < <(sed -E 's/[^0-9 ]//g' <<<"$total")
  echo "load: ${requests} requests, ${failures} failed; of them ${slow} calls of ${WAIT} s, ${slow_failures} failed"
}
no_failures() {
  [ "$requests" -ge 100 ] && [ "$slow" -ge 2 ] || fail "too little load to judge: ${requests} requests, ${slow} long calls"
  show_failures
  [ "$failures" = 0 ] || fail "${failures} of ${requests} requests failed: $1"
}
show_failures() { grep '^failure ' "$WORK/load.log" || true; }
# only_known_losses <what>: 3.0.1 closes its kept connections at the moment it stops, so a request
# just sent on one is cut off; later versions let the connections retire first. At most one per
# keep-alive worker (3) and replaced replica (2). REMOVE this, and judge step 4 with no_failures, once
# OLD_IMAGE is a release with that fix ("retire" in the changelog of the release after 3.0.1).
only_known_losses() {
  local cut
  show_failures
  cut="$(grep -cE '^failure [^ ]+ (tools/list|tools/call) cut_off kept$' "$WORK/load.log" || true)"
  [ "$requests" -ge 100 ] && [ "$slow" -ge 2 ] || fail "too little load to judge: ${requests} requests, ${slow} long calls"
  [ "$failures" = "$cut" ] || fail "$((failures - cut)) of ${requests} requests failed for another reason than a kept connection of the old version: $1"
  [ "$cut" -le 6 ] || fail "${cut} requests were cut off on kept connections of the old version, at most 6 are explained: $1"
  [ "$cut" = 0 ] || echo "tolerated: ${cut} request(s) cut off on kept connections of ${OLD_IMAGE}"
}

[ -n "$KIND_NODE_IMAGE" ] || fail "scripts/helm-smoke.sh pins no KIND_NODE_IMAGE"

step "the images: this tree's enterprise edition with one more migration, its core, the test tools"
mkdir "$WORK/tree"
git ls-files -z --cached --others --exclude-standard | tar --null -T - -cf - | tar -xf - -C "$WORK/tree"
cat >"$WORK/tree/ee/migrations/ee_9999_cluster_smoke.sql" <<'SQL'
-- Only in the image of scripts/helm-cluster-smoke.sh: an upgrade with something to migrate.
create table platform.cluster_smoke (id integer);
SQL
docker build -q --target runtime-ee -t "$NEW_IMAGE" "$WORK/tree" >/dev/null
docker build -q --target runtime -t "$CORE_IMAGE" . >/dev/null
docker build -q --target smoke-go -t "$TOOLS_IMAGE" . >/dev/null
rm -rf "$WORK/tree"

step "kind cluster ${CLUSTER}: a control plane and two workers"
bash scripts/helm-smoke.sh --tools "$WORK/bin" >"$WORK/tools.log" 2>&1 || { cat "$WORK/tools.log" >&2; fail "the pinned tools"; }
"$WORK/bin/kind" get clusters 2>/dev/null | grep -qx "$CLUSTER" && fail "a kind cluster named ${CLUSTER} exists already; delete it or set HELM_CLUSTER_CLUSTER"
CREATED_CLUSTER=1
"$WORK/bin/kind" create cluster --name "$CLUSTER" --image "$KIND_NODE_IMAGE" --wait 180s --config - <<'YAML' >/dev/null 2>&1 || fail "kind create cluster"
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
  - role: control-plane
  - role: worker
  - role: worker
YAML
"$WORK/bin/kind" load docker-image "$NEW_IMAGE" "$CORE_IMAGE" --name "$CLUSTER" --nodes "${CLUSTER}-worker,${CLUSTER}-worker2" >/dev/null 2>&1 || fail "kind load (the gateway)"
"$WORK/bin/kind" load docker-image "$TOOLS_IMAGE" --name "$CLUSTER" --nodes "${CLUSTER}-control-plane" >/dev/null 2>&1 || fail "kind load (the tools)"

step "Postgres, the fake upstream and the Secrets"
kubectl create namespace "$NS" >/dev/null
(
  umask 077
  openssl rand -base64 32 | tr -d '\n' >"$WORK/secrets-key"
  openssl rand -base64 32 | tr -d '\n' >"$WORK/other-key"
  openssl rand -hex 24 | tr -d '\n' >"$WORK/pg-password"
  openssl rand -hex 24 | tr -d '\n' >"$WORK/upstream-key"
  printf 'mrl1.not-a-licence' >"$WORK/license-key"
)
k create secret generic mcp-registry-secrets --from-file=secrets-key="$WORK/secrets-key" \
  --from-file=pg-password="$WORK/pg-password" --from-file=license-key="$WORK/license-key" >/dev/null
k create secret generic mcp-registry-other-key --from-file=secrets-key="$WORK/other-key" \
  --from-file=pg-password="$WORK/pg-password" --from-file=license-key="$WORK/license-key" >/dev/null
k create secret generic upstream --from-file=key="$WORK/upstream-key" >/dev/null
rm -f "$WORK/secrets-key" "$WORK/other-key" "$WORK/pg-password"
on_control_plane='{"spec":{"template":{"spec":{"nodeSelector":{"node-role.kubernetes.io/control-plane":""},"tolerations":[{"key":"node-role.kubernetes.io/control-plane","operator":"Exists"}]}}}}'
k apply -f deploy/helm/ci/postgres.yaml >/dev/null
k patch deploy postgres --type merge -p "$on_control_plane" >/dev/null
k apply -f - >/dev/null <<YAML
apiVersion: apps/v1
kind: Deployment
metadata: {name: upstream}
spec:
  selector: {matchLabels: {app: upstream}}
  template:
    metadata: {labels: {app: upstream}}
    spec:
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
YAML
k patch deploy upstream --type merge -p "$on_control_plane" >/dev/null
k rollout status deploy/postgres --timeout 300s >/dev/null
k rollout status deploy/upstream --timeout 120s >/dev/null

# upgrade <image> <arguments...>: helm upgrade --install and the end of the rollout, the old pods included.
upgrade() {
  local image="$1"
  shift
  helm upgrade --install "$RELEASE" "$CHART" -n "$NS" -f deploy/helm/ci/values-smoke.yaml -f deploy/helm/ci/values-cluster.yaml \
    --set image.pullPolicy=IfNotPresent --set "image.repository=${image%:*}" --set "image.tag=${image##*:}" --wait --timeout 8m "$@" >"$WORK/helm.log" 2>&1
}
settled() { [ "$(k get pods -l "$SELECTOR" --no-headers | wc -l | tr -d ' ')" = "$1" ] && [ "$(ready)" = "$1" ]; }

step "1. two replicas of ${OLD_IMAGE}"
upgrade "$OLD_IMAGE" || { cat "$WORK/helm.log" >&2; fail "helm install"; }
until_ok 60 "two replicas are not ready" settled 2
[ "$(pods | cut -d' ' -f2 | sort -u | wc -l | tr -d ' ')" = 2 ] || fail "both replicas are on one node: $(pods)"
until_ok 30 "there is not exactly one leader" one_leader
first="$(pods | head -n 1 | cut -d' ' -f1)"
k exec "$first" -- mcp-registry create-user --sub smoke --name Smoke --admin >/dev/null
k exec "$first" -- mcp-registry create-token smoke --name cluster 2>/dev/null | head -n 1 | tr -d '\r\n' >"$WORK/token"
grep -q '^sk_' "$WORK/token" || fail "create-token printed no sk_ token"
k exec -i deploy/upstream -- sh -c 'umask 077; cat >/tmp/token' <"$WORK/token"
rm -f "$WORK/token"
# The CLI takes a secret from its environment: the variable is read from the shell's stdin line.
{ cat "$WORK/upstream-key"; echo; printf '%s' '{"slug":"smoke","name":"Smoke","description":"Fake upstream","url":"http://upstream:8080/mcp","timeoutMs":60000,
  "access":{"kind":"all"},"auth":{"kind":"shared_secret","header":"X-Smoke-Key","template":"Key {secret}"}}'; } |
  k exec -i "$first" -- sh -c 'read -r KEY; export KEY; exec mcp-registry create-server --json /dev/stdin --as smoke --secret-env KEY' >"$WORK/server.log" 2>&1 ||
  { cat "$WORK/server.log" >&2; fail "create-server"; }
grep -q '2 tool(s)' "$WORK/server.log" || fail "create-server did not sync the two tools: $(cat "$WORK/server.log")"
rm -f "$WORK/upstream-key"
while read -r pod _; do
  ip="$(k get pod "$pod" -o jsonpath='{.status.podIP}')"
  # shellcheck disable=SC2016 # expanded by the pod's bash
  k exec deploy/upstream -- bash -c 'exec 3<>/dev/tcp/$0/3000 && b="{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/list\",\"params\":{}}" &&
    printf "POST /mcp HTTP/1.0\r\nHost: mcp-registry:3000\r\nAuthorization: Bearer %s\r\nContent-Type: application/json\r\nAccept: application/json, text/event-stream\r\nContent-Length: %s\r\n\r\n%s" "$(cat /tmp/token)" "${#b}" "$b" >&3 && cat <&3' "$ip" |
    grep '"call_tool"' >/dev/null || fail "the token does not work on ${pod}"
done < <(pods)
echo "two nodes, one leader, one token on both replicas"

step "2. the leader is killed under load"
load_start
leader="$(leader_pods)"
node="$(k get pod "$leader" -o jsonpath='{.spec.nodeName}')"
container="$(k get pod "$leader" -o jsonpath='{.status.containerStatuses[0].containerID}')"
before="$(holder)"
pid="$(docker exec "$node" crictl inspect -o go-template --template '{{.info.pid}}' "${container#containerd://}")"
docker exec "$node" kill -9 "$pid"
killed=$SECONDS
new_leader() { local h; h="$(holder)"; [ -n "$h" ] && [ "$h" != "$before" ]; }
until_ok 30 "no new leader within 30 s" new_leader
echo "a new leader after $((SECONDS - killed)) s"
until_ok 120 "the killed replica did not come back" settled 2
sleep 5
load_stop
sed -nE 's/^failure ([^ ]+) .*/\1/p' "$WORK/load.log" | sort | sed -n '1p;$p' >"$WORK/span"
if [ "$failures" != 0 ]; then
  grep '^failure ' "$WORK/load.log" | cut -d' ' -f3- | sort | uniq -c
  echo "failed requests between $(head -n 1 "$WORK/span") and $(tail -n 1 "$WORK/span")"
fi
# The dead replica's own requests and those sent before the Service dropped it: a few seconds' worth.
seconds_of() { local h m s; IFS=: read -r h m s <<<"$(sed -E 's/.*T([0-9:]+)Z/\1/' <<<"$1")"; echo $((10#$h * 3600 + 10#$m * 60 + 10#$s)); }
if [ "$failures" != 0 ]; then
  span=$(($(seconds_of "$(tail -n 1 "$WORK/span")") - $(seconds_of "$(head -n 1 "$WORK/span")")))
  [ "$span" -le 10 ] || fail "requests kept failing for ${span} s after the kill"
fi
until_ok 30 "there is not exactly one leader" one_leader

step "3. refused values and a migration Job that fails: the replicas stay"
uids >"$WORK/uids"
upgrade "$NEW_IMAGE" --set license.enabled=false && fail "the chart accepted a cluster without license.enabled"
upgrade "$NEW_IMAGE" --set edition=core && fail "the chart accepted a cluster of the core edition"
upgrade "$NEW_IMAGE" --set existingSecret=mcp-registry-other-key && fail "an upgrade with another SECRETS_KEY succeeded"
k logs -l "app.kubernetes.io/name=mcp-registry-migrate" --tail 5 >"$WORK/job.log" 2>&1 || true
grep -q 'SECRETS_KEY' "$WORK/job.log" || fail "the failed Job does not say why: $(cat "$WORK/job.log")"
uids | diff "$WORK/uids" - >/dev/null || fail "a failed migration Job replaced a replica"
settled 2 || fail "a failed migration Job left $(ready) replicas ready"
[ "$(sql "select count(*) from platform.schema_migrations where name = 'ee_9999_cluster_smoke.sql'")" = 0 ] || fail "the refused Job migrated the database"
echo "three refused upgrades; the same two pods, ready; nothing migrated"

step "4. upgrade to this tree with a migration, to three replicas, under load"
load_start
# shellcheck disable=SC2016 # expanded by the pod's bash
k exec deploy/postgres -- bash -c 'rm -f /tmp/stop; m=0; while [ ! -e /tmp/stop ]; do n=$(psql -U mcp -d mcp -At -c "select count(*) - 1 from pg_stat_activity where datname = current_database()"); [ "$n" -gt "$m" ] && m=$n; sleep 0.2; done; echo "$m"' >"$WORK/connections" &
watch_pid=$!
upgrade "$NEW_IMAGE" --set cluster.replicas=3 || { cat "$WORK/helm.log" >&2; fail "helm upgrade"; }
grep -qF "(3 + 1) x 10 + 5 = 45 connections" "$WORK/helm.log" || fail "helm did not print the number of database connections"
until_ok 90 "three replicas are not ready" settled 3
load_stop
k exec deploy/postgres -- touch /tmp/stop
wait "$watch_pid" || true
only_known_losses "the upgrade"
peak="$(tr -d '\r' <"$WORK/connections")"
[ "$peak" -gt 0 ] && [ "$peak" -le 45 ] || fail "${peak} database connections, the formula allows (3 + 1) x 10 + 5 = 45"
echo "database connections: at most ${peak} of the formula's 45"
[ "$(sql "select count(*) from platform.schema_migrations where name = 'ee_9999_cluster_smoke.sql'")" = 1 ] || fail "the migration was not applied"
[ -z "$(k get job "${RELEASE}-migrate" --ignore-not-found -o name)" ] || fail "the finished Job is still there"
until_ok 30 "there is not exactly one leader" one_leader
warned="$(k logs -l "$SELECTOR" --tail -1 --max-log-requests 10 | grep -cF "$WARNING" || true)"
[ "$warned" -ge 1 ] && [ "$warned" -le 3 ] || fail "${warned} warn records about the licence, want one per process that led"
echo "the licence without ha: ${warned} warn record(s), three replicas ready"
# The version before cannot start on the new schema (the documented window of a restarted old replica).
helm template old "$CHART" -n "$NS" -f deploy/helm/ci/values-smoke.yaml --set image.pullPolicy=IfNotPresent --set "image.repository=${OLD_IMAGE%:*}" \
  --set "image.tag=${OLD_IMAGE##*:}" --set metrics.enabled=false --show-only templates/deployment.yaml --set serviceAccount.create=false | k apply -f - >/dev/null
old_refuses() { k logs deploy/old-mcp-registry --tail 20 2>/dev/null | grep 'newer version' >/dev/null; }
until_ok 90 "the version before did not refuse the migrated database" old_refuses
k delete deploy old-mcp-registry --wait=true >/dev/null
echo "a replica of the version before refuses the migrated database"

step "5. a rollout of the same version under load"
load_start
upgrade "$NEW_IMAGE" --set cluster.replicas=3 --set podAnnotations.smoke=again || { cat "$WORK/helm.log" >&2; fail "helm upgrade"; }
until_ok 90 "three replicas are not ready" settled 3
load_stop
no_failures "the rollout"

step "6. drain of the worker with the most replicas under load"
drained="$(pods | cut -d' ' -f2 | sort | uniq -c | sort -rn | awk 'NR==1{print $2}')"
echo "replicas per node: $(pods | cut -d' ' -f2 | sort | uniq -c | tr -s ' \n' ' ')"
load_start
(while :; do ready; echo; sleep 0.5; done) >"$WORK/ready" 2>/dev/null &
watch_pid=$!
kubectl drain "$drained" --ignore-daemonsets --delete-emptydir-data --timeout 300s >"$WORK/drain.log" 2>&1 || { cat "$WORK/drain.log" >&2; fail "kubectl drain"; }
until_ok 120 "three replicas are not ready after the drain" settled 3
kill "$watch_pid" 2>/dev/null || true
load_stop
no_failures "the drain"
least="$(grep -E '^[0-9]+$' "$WORK/ready" | sort -n | head -n 1)"
[ "$least" -ge 2 ] || fail "only ${least} replicas were ready during the drain"
kubectl uncordon "$drained" >/dev/null
echo "at least ${least} replicas ready during the drain"

step "7. the core image by mistake"
uids >"$WORK/uids"
upgrade "$CORE_IMAGE" --set cluster.replicas=3 --set cluster.migrationJob.enabled=false --timeout 45s && fail "the core image replaced the enterprise edition"
newest="$(k get pods -l "$SELECTOR" --sort-by=.metadata.creationTimestamp -o jsonpath='{.items[-1:].metadata.name}')"
core_refuses() { { k logs "$newest" --tail 5; k logs "$newest" --previous --tail 5; } 2>/dev/null | grep 'EXPECT_EDITION: ee is expected' >/dev/null; }
until_ok 60 "the core image does not say what is wrong" core_refuses
three_ready() { [ "$(ready)" = 3 ]; }
until_ok 30 "not all of the old replicas serve" three_ready
upgrade "$NEW_IMAGE" --set cluster.replicas=3 --set podAnnotations.smoke=again || { cat "$WORK/helm.log" >&2; fail "going back to the right image"; }
until_ok 90 "three replicas are not ready" settled 3
echo "the new pod did not start; three old replicas served"

step "8. the autoscaler takes over"
k get deploy "$RELEASE" -w -o jsonpath='{.spec.replicas}{"\n"}' >"$WORK/replicas" 2>/dev/null &
watch_pid=$!
upgrade "$NEW_IMAGE" --set podAnnotations.smoke=again --set cluster.autoscaling.enabled=true --set resources.requests.cpu=50m || { cat "$WORK/helm.log" >&2; fail "helm upgrade with the autoscaler"; }
until_ok 90 "three replicas are not ready" settled 3
kill "$watch_pid" 2>/dev/null || true
grep -vx 3 "$WORK/replicas" && fail "turning the autoscaler on changed the number of replicas"
[ "$(k get hpa "$RELEASE" -o jsonpath='{.spec.minReplicas}-{.spec.maxReplicas}')" = 2-4 ] || fail "the autoscaler is not 2-4"
echo "the autoscaler exists; the Deployment kept its three replicas"
