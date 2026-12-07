#!/usr/bin/env bash
# End-to-end smoke test of the docker compose deployment:
#   build and start (app + Postgres + a fake upstream MCP server, scripts/smoke.compose.yml)
#   → /healthz = ok → the image's HEALTHCHECK reports healthy → the UI at / with its CSP → container
#     checks (non-root, read-only root filesystem, no capabilities, no-new-privileges, db unpublished)
#   → CLI: create-user (admin), create-token, create-server (shared_secret; JSON on stdin, the
#     secret through --secret-env)
#     and sync → MCP over HTTP with the token: search_tools → describe_tool → call_tool
#   → the upstream got the secret header on every request, the client and the app logs never
#     saw the secret → GET /metrics on METRICS_PORT counts the call → the embedder loaded on the
#     read-only filesystem → docker compose down -v.
# Runs as its own compose project with its own env file and port, so it never touches a
# deployment started from .env in the same checkout. With SMOKE_IMAGE=<image> the app runs from
# that prebuilt image (scripts/smoke.prebuilt.compose.yml) instead of being built here; the image
# is never removed. SMOKE_CLI is how the operator CLI is invoked inside the app container (default
# `mcp-registry`; the release workflow passes its IMAGE_CLI):
#   SMOKE_IMAGE=mcp-registry:compat bash scripts/smoke.sh
# SMOKE_EDITION (core or ee, default core) is the edition the image must be: the core answers
# `mcp-registry license` as an unknown command (exit 2) and carries neither ee/LICENSE nor the
# enterprise licence label; the enterprise image (needs SMOKE_IMAGE, nothing here builds it) answers
# exit 0 with `edition: ee` and carries both (the release workflow passes each leg's image):
#   SMOKE_IMAGE=mcp-registry-ee:compat SMOKE_EDITION=ee bash scripts/smoke.sh
# The test upstream and the MCP client are Go programs (compat/cmd/smoke-upstream, smoke-client),
# always built from the Dockerfile (target smoke-go); the client runs in the upstream's container
# and reaches the app as http://app:3000 (ALLOWED_HOSTS=app). Needs docker, curl and openssl. OIDC
# is a placeholder: discovery is lazy. The smoke exercises the CLI and the /mcp path only; it never
# signs in to the UI.
# SMOKE_REPLICAS=2 adds a second replica `app2` on the same database (published on
# [IPV4_REDACTED]:38079, scripts/smoke.replicas.compose.yml) and the checks at the end: a token made in
# `app` works through `app2`, failed-token attempts are counted across both replicas (31 -> 429),
# one leader lease, one run of each at-start job, and the lease passes to the other replica when
# the leader stops. Without it nothing changes.
set -euo pipefail

cd "$(dirname "$0")/.."

PROJECT="${SMOKE_PROJECT:-mcp-smoke}"
PORT="${SMOKE_PORT:-38080}"
BASE_URL="http://localhost:${PORT}"
HEALTH_TIMEOUT=120
CONTAINER_HEALTH_TIMEOUT=90
SEARCH_TIMEOUT=120
TOOL_REF="smoke.echo"
EDITION="${SMOKE_EDITION:-core}"
case "$EDITION" in
  core) want_license=2 want_label="MIT" want_ee_licence=no ;;
  ee) want_license=0 want_label="LicenseRef-mcp-registry-ee AND MIT" want_ee_licence=yes ;;
  *) echo "SMOKE_EDITION must be core or ee, got '${EDITION}'" >&2; exit 2 ;;
esac
if [ "$EDITION" != core ] && [ -z "${SMOKE_IMAGE:-}" ]; then
  echo "SMOKE_EDITION=${EDITION} needs SMOKE_IMAGE: this script builds only the core image" >&2
  exit 2
fi
# The CLI command, split into words (no shell in between).
read -r -a CLI <<<"${SMOKE_CLI:-mcp-registry}"
[ "${#CLI[@]}" -gt 0 ] || { echo "SMOKE_CLI is empty" >&2; exit 2; }

# The upstream's shared key: it reaches the app only through the environment of the one CLI command.
SMOKE_UPSTREAM_SECRET="$(openssl rand -hex 24)"
export SMOKE_UPSTREAM_SECRET

ENV_FILE="$(mktemp "${TMPDIR:-/tmp}/mcp-smoke-env.XXXXXX")"
export ENV_FILE
cat >"$ENV_FILE" <<EOF2
PORT=${PORT}
PUBLIC_URL=${BASE_URL}
COOKIE_SECURE=false
POSTGRES_PASSWORD=$(openssl rand -hex 24)
SECRETS_KEY=$(openssl rand -base64 32)
OIDC_ISSUER=https://id.example.invalid
OIDC_CLIENT_ID=smoke
OIDC_CLIENT_SECRET=smoke
LOG_LEVEL=info
ALLOWED_HOSTS=app
METRICS_PORT=9464
EOF2

FILES=(-f docker-compose.yml -f scripts/smoke.compose.yml)
BUILD_FLAG=--build
if [ -n "${SMOKE_IMAGE:-}" ]; then
  export SMOKE_IMAGE
  FILES+=(-f scripts/smoke.prebuilt.compose.yml)
  BUILD_FLAG=
fi

REPLICAS="${SMOKE_REPLICAS:-1}"
case "$REPLICAS" in
  1) ;;
  2)
    PORT2=38079
    # The host reaches the two published ports from different source addresses on some Docker
    # setups (Docker Desktop), so both replicas trust one X-Forwarded-For hop and the script names
    # the client itself.
    echo "TRUST_PROXY=true" >>"$ENV_FILE"
    FILES+=(-f scripts/smoke.replicas.compose.yml)
    [ -z "${SMOKE_IMAGE:-}" ] || FILES+=(-f scripts/smoke.replicas.prebuilt.compose.yml)
    ;;
  *) echo "SMOKE_REPLICAS must be 1 or 2, got '${REPLICAS}'" >&2; exit 2 ;;
esac

compose() {
  docker compose -p "$PROJECT" --env-file "$ENV_FILE" "${FILES[@]}" "$@"
}

cleanup() {
  local code=$?
  if [ "$code" -ne 0 ]; then
    echo "--- app logs (last 80 lines) ---"
    compose logs --no-color --tail 80 app || true
    [ "$REPLICAS" = 2 ] && { echo "--- app2 logs (last 80 lines) ---"; compose logs --no-color --tail 80 app2 || true; }
    echo "--- upstream logs (last 40 lines) ---"
    compose logs --no-color --tail 40 upstream || true
  fi
  compose down -v --remove-orphans >/dev/null 2>&1 || true
  rm -f "$ENV_FILE"
  if [ "$code" -eq 0 ]; then echo "SMOKE OK"; else echo "SMOKE FAILED"; fi
  exit "$code"
}
trap cleanup EXIT

step() { echo "==> $*"; }
fail() {
  echo "FAIL: $*" >&2
  exit 1
}

# The image's own HEALTHCHECK must turn the container healthy (bounded). On a timeout the status
# and the last health log entries are printed (the probe, `mcp-registry healthcheck`, prints one
# short line and never a secret).
wait_container_healthy() {
  local svc="${1:-app}" id status deadline=$((SECONDS + CONTAINER_HEALTH_TIMEOUT))
  id="$(compose ps -q "$svc")"
  [ -n "$id" ] || fail "no ${svc} container"
  while :; do
    status="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}no healthcheck{{end}}' "$id" 2>/dev/null || echo unknown)"
    [ "$status" = "healthy" ] && break
    if [ "$SECONDS" -ge "$deadline" ] || [ "$status" = "no healthcheck" ]; then
      echo "container health: ${status}; last checks (exit code, output):" >&2
      docker inspect -f '{{if .State.Health}}{{range .State.Health.Log}}{{.ExitCode}} {{printf "%q" .Output}}{{println}}{{end}}{{end}}' "$id" 2>/dev/null | tail -n 5 >&2 || true
      fail "the ${svc} container did not report healthy in ${CONTAINER_HEALTH_TIMEOUT}s (HEALTHCHECK of the image)"
    fi
    sleep 2
  done
  echo "container health: healthy"
}


if [ -n "${SMOKE_IMAGE:-}" ]; then
  step "docker compose up -d (prebuilt image ${SMOKE_IMAGE})"
else
  step "docker compose up -d --build"
fi
# The test tools are always built from this tree, also with a prebuilt app image (a stale image of
# an earlier checkout under the same name would otherwise be reused).
compose build -q upstream
compose up -d $BUILD_FLAG

step "waiting for ${BASE_URL}/healthz (up to ${HEALTH_TIMEOUT}s)"
deadline=$((SECONDS + HEALTH_TIMEOUT))
until [ "$(curl -fsS "${BASE_URL}/healthz" 2>/dev/null || true)" = "ok" ]; do
  [ "$SECONDS" -lt "$deadline" ] || fail "/healthz did not return ok in ${HEALTH_TIMEOUT}s"
  sleep 2
done
echo "healthz: ok"

step "the image's HEALTHCHECK reports the container healthy (up to ${CONTAINER_HEALTH_TIMEOUT}s)"
wait_container_healthy

step "web UI: GET / serves index.html with the CSP header"
# -D - puts the response headers in front of the body.
ui_response="$(curl -fsS -H 'Accept: text/html' -D - "${BASE_URL}/")" || fail "GET / failed"
grep -q '<div id="root"></div>' <<<"$ui_response" || fail "GET / did not return index.html with #root"
ui_csp="$(grep -i '^content-security-policy:' <<<"$ui_response" | tr -d '\r' || true)"
grep -q "default-src 'self'" <<<"$ui_csp" || fail "GET / has no CSP header with default-src 'self'"
echo "ui: index.html; ${ui_csp}"

step "container checks"
uid="$(compose exec -T app id -u)"
[ "$uid" != "0" ] || fail "app runs as root"
echo "app uid: ${uid}"
app_id="$(compose ps -q app)"
[ "$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}}' "$app_id")" = "true" ] || fail "the app's root filesystem is writable"
# /tmp is the one place uid 1000 could write on a writable root filesystem.
compose exec -T app sh -c ': > /tmp/probe' 2>/dev/null && fail "the app could write to /tmp"
[ "$(docker inspect -f '{{json .HostConfig.CapDrop}}' "$app_id")" = '["ALL"]' ] || fail "the app keeps Linux capabilities"
[ "$(compose exec -T app sh -c 'grep ^CapEff /proc/1/status' | tr -d '\r' | awk '{print $2}')" = "0000000000000000" ] ||
  fail "the app process has effective capabilities"
docker inspect -f '{{json .HostConfig.SecurityOpt}}' "$app_id" | grep -q 'no-new-privileges:true' ||
  fail "the app does not set no-new-privileges"
echo "app: read-only root filesystem, no capabilities, no-new-privileges"
# `compose port` prints nothing, ":0" or (newer Compose) "invalid IP:0" for an unpublished port;
# `docker port` lists every published port of the container, so it must be empty.
db_port="$(compose port db 5432 2>/dev/null || true)"
[ -z "$db_port" ] || [ "${db_port%:0}" != "$db_port" ] || fail "db port 5432 is published: ${db_port}"
db_published="$(docker port "$(compose ps -q db)")"
[ -z "$db_published" ] || fail "db publishes ports: ${db_published}"
echo "db: no published ports"

cli() { compose exec -T app "${CLI[@]}" "$@"; }

step "edition: ${EDITION} (the license command, the licence files and the label)"
license_code=0
license_out="$(cli license 2>&1)" || license_code=$?
[ "$license_code" = "$want_license" ] ||
  fail "mcp-registry license exited ${license_code}, want ${want_license} for the ${EDITION} edition: ${license_out}"
if [ "$EDITION" = ee ]; then
  grep -qx 'edition: ee' <<<"$license_out" || fail "mcp-registry license does not print 'edition: ee': ${license_out}"
else
  grep -q 'unknown command' <<<"$license_out" || fail "mcp-registry license is not an unknown command in the core: ${license_out}"
fi
ee_licence="$(compose exec -T app sh -c 'test -e /usr/share/licenses/mcp-registry/ee-LICENSE && echo yes || echo no' | tr -d '\r')"
[ "$ee_licence" = "$want_ee_licence" ] || fail "/usr/share/licenses/mcp-registry/ee-LICENSE present: ${ee_licence}, want ${want_ee_licence}"
label="$(docker inspect -f '{{index .Config.Labels "org.opencontainers.image.licenses"}}' "$app_id")"
[ "$label" = "$want_label" ] || fail "the image's licence label is '${label}', want '${want_label}'"
echo "edition ${EDITION}: license exit ${license_code}, ee-LICENSE ${ee_licence}, label ${label}"

step "CLI: create-user (admin, as a first SSO login would)"
cli create-user --sub smoke-admin --name "Smoke Admin" --admin
# Idempotent by sub: a second run updates the same person.
cli create-user --sub smoke-admin --name "Smoke Admin" --admin | grep -q '^updated admin ' ||
  fail "create-user is not idempotent by sub"

step "CLI: create-token"
token_output="$(cli create-token smoke-admin --name smoke)"
SMOKE_TOKEN="$(printf '%s\n' "$token_output" | head -n 1)"
[[ "$SMOKE_TOKEN" =~ ^sk_ ]] || fail "create-token did not print an sk_ token"
printf '%s\n' "$token_output" | sed -n '2p' |
  grep -q '^claude mcp add --transport http mcp-registry ' ||
  fail "create-token did not print the claude mcp add command"
echo "token: ${SMOKE_TOKEN:0:10}… (connect command printed)"
export SMOKE_TOKEN

step "CLI: create-server (shared_secret, JSON on stdin, secret through --secret-env) and sync"
server_json='{"slug":"smoke","name":"Smoke upstream","description":"Fake upstream of the smoke test",
  "url":"http://upstream:8080/mcp","access":{"kind":"all"},
  "auth":{"kind":"shared_secret","header":"X-Smoke-Key","template":"Key {secret}"}}'
# The app's filesystem is read-only, so the JSON arrives on stdin and the secret through
# --secret-env (-e NAME passes this shell's value to the command only, never an argument).
created="$(printf '%s' "$server_json" | compose exec -T -e SMOKE_UPSTREAM_SECRET app "${CLI[@]}" \
  create-server --json /dev/stdin --as smoke-admin --secret-env SMOKE_UPSTREAM_SECRET 2>&1)" ||
  fail "create-server failed: ${created}"
echo "$created"
grep -qF "$SMOKE_UPSTREAM_SECRET" <<<"$created" && fail "create-server printed the secret"
grep -q '^created server "smoke" (shared_secret, secret set); 1 tool(s)$' <<<"$created" ||
  fail "create-server did not create and sync the server"
cli sync smoke --as smoke-admin | grep -q '^synced "smoke": ' || fail "sync failed"
echo "synced"

step "MCP: search_tools → describe_tool → call_tool (up to ${SEARCH_TIMEOUT}s while the outbox indexes)"
deadline=$((SECONDS + SEARCH_TIMEOUT))
# The token reaches the client through the environment (-e NAME takes this shell's value), never
# through an argument; the upstream secret is already in that container's environment.
until compose exec -T -e SMOKE_TOKEN upstream smoke-client http://app:3000 "$TOOL_REF"; do
  [ "$SECONDS" -lt "$deadline" ] || fail "the MCP path did not succeed in ${SEARCH_TIMEOUT}s"
  sleep 3
done

step "upstream got the secret header; nobody else saw the secret"
sleep 1 # let the log reach docker
upstream_log="$(compose logs --no-color upstream)"
grep -q 'request tools/list authorized=true' <<<"$upstream_log" ||
  fail "upstream saw no authorized tools/list"
grep -q 'request tools/call authorized=true' <<<"$upstream_log" ||
  fail "upstream saw no authorized tools/call"
! grep -q 'authorized=false' <<<"$upstream_log" ||
  fail "upstream got a request without the secret header"
compose logs --no-color app | grep -qF "$SMOKE_UPSTREAM_SECRET" &&
  fail "the app logs contain the upstream secret"
echo "upstream: every request carried the key; app logs: no secret"

step "metrics: GET http://app:9464/metrics from the upstream's container (the port is not published)"
# The upstream image has no curl: bash's /dev/tcp sends the one HTTP/1.0 request.
metrics="$(compose exec -T upstream bash -c 'exec 3<>/dev/tcp/app/9464 &&
  printf "GET /metrics HTTP/1.0\r\nHost: app\r\n\r\n" >&3 && cat <&3')" ||
  fail "nothing answers on METRICS_PORT"
grep -q '^HTTP/1\.[01] 200' <<<"$metrics" || fail "GET /metrics did not answer 200"
grep -q '^mcp_registry_build_info{version="[^"]*"} 1' <<<"$metrics" || fail "no mcp_registry_build_info"
grep -q '^mcp_registry_calls_total{outcome="ok",server="smoke"} [1-9]' <<<"$metrics" ||
  fail "the call_tool of the smoke is not counted in mcp_registry_calls_total"
echo "metrics: build info and the smoke's call counted"

step "the read-only app loaded its embedding model (nothing it needs writes to its filesystem)"
app_log="$(compose logs --no-color app)"
grep -q 'local embedder unavailable' <<<"$app_log" && fail "the local embedder did not load on the read-only filesystem"
grep -qiE 'read-only file system|EROFS' <<<"$app_log" && fail "the app log reports a write to its read-only filesystem"
echo "embedder: loaded; no write refused in the app log"

[ "$REPLICAS" = 2 ] || exit 0

# ---- two replicas on one database -------------------------------------------------------------
BASE2="http://localhost:${PORT2}"
psql_leases() { compose exec -T db psql -U mcp -d mcp -At -c "$1" | tr -d '\r'; }
# The HTTP status (and, for 429, whether Retry-After is there) of one /mcp request with a bearer
# token read from the environment of this shell (curl reads the header from stdin: not an argument).
mcp_status() { # base token [dump-headers-file]
  printf 'header = "Authorization: Bearer %s"\n' "$2" |
    curl -sS -o /dev/null -w '%{http_code}' -K - -D "${3:-/dev/null}" -X POST \
      -H 'X-Forwarded-For: 203.0.113.9' -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
      --data '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' "$1/mcp"
}

step "replicas: app2 answers /healthz and its HEALTHCHECK reports healthy (up to ${HEALTH_TIMEOUT}s)"
deadline=$((SECONDS + HEALTH_TIMEOUT))
until [ "$(curl -fsS "${BASE2}/healthz" 2>/dev/null || true)" = "ok" ]; do
  [ "$SECONDS" -lt "$deadline" ] || fail "app2: /healthz did not return ok in ${HEALTH_TIMEOUT}s"
  sleep 2
done
wait_container_healthy app2
app2_id="$(compose ps -q app2)"
[ "$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}}' "$app2_id")" = "true" ] || fail "app2's root filesystem is writable"
[ "$(docker inspect -f '{{json .HostConfig.CapDrop}}' "$app2_id")" = '["ALL"]' ] || fail "app2 keeps Linux capabilities"

step "replicas: the token made through app lists tools through app2"
status="$(mcp_status "$BASE2" "$SMOKE_TOKEN")"
[ "$status" = "200" ] || fail "tools/list with the token through app2 answered ${status}, want 200"
echo "app2: tools/list with app's token: 200"

step "replicas: 31 failed tokens, 15 on app and 15 on app2, the 31st on app2 is 429 with Retry-After"
# A well-formed token nobody holds. Every request names the same client (X-Forwarded-For), so the
# shared limiter counts them as one; the budget is 30 failures.
bad="sk_$(openssl rand -hex 24)"
for i in $(seq 1 15); do
  status="$(mcp_status "$BASE_URL" "$bad")"
  [ "$status" = "401" ] || fail "failure ${i} on app answered ${status}, want 401"
  status="$(mcp_status "$BASE2" "$bad")"
  [ "$status" = "401" ] || fail "failure ${i} on app2 answered ${status}, want 401"
done
hdrs="$(mktemp "${TMPDIR:-/tmp}/mcp-smoke-hdr.XXXXXX")"
status="$(mcp_status "$BASE2" "$bad" "$hdrs")"
retry_after="$(grep -i '^retry-after:' "$hdrs" | tr -d '\r' || true)"
rm -f "$hdrs"
[ "$status" = "429" ] || { psql_leases "select name, key, count from identity.rate_limits" >&2 || true; false; } ||
  fail "the 31st failure on app2 answered ${status}, want 429 (the limiter is not shared across the replicas)"
[ -n "$retry_after" ] || fail "the 429 carries no Retry-After"
echo "app2: 429 (${retry_after})"

step "replicas: exactly one leader lease"
[ "$(psql_leases "select count(*) from platform.leases where name = 'leader'")" = "1" ] ||
  fail "platform.leases does not hold exactly one row named leader"
holder="$(psql_leases "select holder from platform.leases where name = 'leader' and expires_at > now()")"
[ -n "$holder" ] || fail "the leader lease is not held"

step "replicas: one 'outbox retention: done' for the start across both logs (up to 30s for the at-start jobs)"
count_retention() {
  { compose logs --no-color app; compose logs --no-color app2; } | grep -c 'outbox retention: done' || true
}
deadline=$((SECONDS + 30))
until [ "$(count_retention)" -ge 1 ]; do
  [ "$SECONDS" -lt "$deadline" ] || fail "no replica ran the at-start 'outbox retention' job in 30s"
  sleep 1
done
sleep 3 # a second run (a bug) would show by now
[ "$(count_retention)" = "1" ] || fail "'outbox retention: done' was logged $(count_retention) times for one start, want 1"
echo "outbox retention: done once"

step "replicas: stopping the leader hands the lease to the other replica (within 10s)"
instance_of() { # service -> the `instance` of its `starting` record
  compose logs --no-color "$1" | grep '"msg":"starting"' | head -n 1 | grep -o '"instance":"[^"]*"' | cut -d'"' -f4
}
inst1="$(instance_of app)"
inst2="$(instance_of app2)"
[ -n "$inst1" ] && [ -n "$inst2" ] && [ "$inst1" != "$inst2" ] || fail "the replicas' instances are not two distinct values"
if [ "$holder" = "$inst1" ]; then leader_svc=app; other=$inst2
elif [ "$holder" = "$inst2" ]; then leader_svc=app2; other=$inst1
else fail "the lease holder is neither replica's instance"; fi
echo "leader: ${leader_svc}"
compose stop "$leader_svc" >/dev/null
deadline=$((SECONDS + 10))
until [ "$(psql_leases "select holder from platform.leases where name = 'leader' and expires_at > now()")" = "$other" ]; do
  [ "$SECONDS" -lt "$deadline" ] || fail "the other replica did not take the lease within 10s of the leader's stop"
  sleep 0.5
done
echo "leader: the other replica holds the lease"
