#!/usr/bin/env bash
# Smoke test of scripts/install.sh, run the documented way (the script piped into `sh`):
#   install on an empty project → the printed token lists the seven tools on /mcp (the four
#   meta-tools and the three skill tools) → a sign-in link was printed → running it again keeps the
#   stack and its token works too → down -v.
# The stack comes from this tree's quickstart.compose.yml and an image built from this tree
# (mcp-registry:install-smoke, removed afterwards), so it never needs a published image of a
# release that is not out yet; with INSTALL_SMOKE_IMAGE=<image> it runs that prebuilt image
# instead (nothing is built, the image is left in place). Its own compose project and port;
# Claude Code is never touched (--no-claude). Tokens and links are masked in the output.
#   bash scripts/install-smoke.sh
#   INSTALL_SMOKE_IMAGE=mcp-registry:compat bash scripts/install-smoke.sh
set -euo pipefail
cd "$(dirname "$0")/.."

# A prebuilt image is used as it is and left in place.
if [ -n "${INSTALL_SMOKE_IMAGE:-}" ]; then
  IMAGE="$INSTALL_SMOKE_IMAGE"
  BUILD_IMAGE=""
else
  IMAGE="mcp-registry:install-smoke"
  BUILD_IMAGE=1
fi
PROJECT=mcp-install-smoke
PORT=${INSTALL_SMOKE_PORT:-38084}
BASE_URL="http://localhost:${PORT}"

fail() { echo "FAIL: $*" >&2; exit 1; }
mask() { sed -E 's/sk_[A-Za-z0-9_-]+/sk_***/g; s/ll_[A-Za-z0-9_-]+/ll_***/g'; }
cleanup() {
  docker compose --env-file /dev/null -p "$PROJECT" -f quickstart.compose.yml down -v --remove-orphans >/dev/null 2>&1 || true
}
trap 'cleanup; [ -z "$BUILD_IMAGE" ] || docker image rm -f "$IMAGE" >/dev/null 2>&1 || true' EXIT
cleanup

if [ -n "$BUILD_IMAGE" ]; then
  echo "==> docker build (${IMAGE})"
  docker build -q -t "$IMAGE" . >/dev/null
else
  docker image inspect "$IMAGE" >/dev/null 2>&1 || fail "prebuilt image ${IMAGE} not found"
fi

install() {
  # Unset what the compose file passes through, so the runner's environment cannot change the run.
  env -u PUBLIC_URL -u BIND_ADDRESS -u OIDC_ISSUER -u OIDC_CLIENT_ID -u OIDC_CLIENT_SECRET \
    MCP_REGISTRY_IMAGE="$IMAGE" MCP_REGISTRY_COMPOSE="$PWD/quickstart.compose.yml" \
    MCP_REGISTRY_PROJECT="$PROJECT" sh -s -- --port "$PORT" --no-claude "$@" <scripts/install.sh
}

tools_of() {
  curl -fsS "${BASE_URL}/mcp" -H "Authorization: Bearer $1" -H 'Content-Type: application/json' \
    -H 'Accept: application/json, text/event-stream' -H 'MCP-Protocol-Version: 2025-06-18' \
    -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
}

check_token() {
  local out=$1 token tools
  token=$(sed -n 's/^Header:   Authorization: Bearer \(sk_[A-Za-z0-9_-]*\)$/\1/p' <<<"$out")
  [ -n "$token" ] || fail "the installer printed no token"
  tools=$(tools_of "$token") || fail "/mcp refused the printed token"
  for t in list_servers search_tools describe_tool call_tool search_skills list_folders get_skill; do
    grep -q "\"name\":\"$t\"" <<<"$tools" || fail "tools/list lacks $t"
  done
  grep -q "^Open within 15 minutes (works once): ${BASE_URL}/login#link=ll_" <<<"$out" ||
    fail "the installer printed no sign-in link"
}

echo "==> first run (image ${IMAGE}, port ${PORT})"
out=$(install --token-name smoke 2>&1) || { mask <<<"$out"; fail "the installer failed"; }
mask <<<"$out"
check_token "$out"
echo "first run: token works, sign-in link printed"

echo "==> second run (same data, a new token)"
out=$(install --token-name smoke-again 2>&1) || { mask <<<"$out"; fail "the second run failed"; }
check_token "$out"
echo "second run: token works"

echo "==> refusals"
install --port nope >/dev/null 2>&1 && fail "--port nope was accepted"
install --example unknown >/dev/null 2>&1 && fail "--example unknown was accepted"
echo "bad options refused"

echo "install smoke: ok"
