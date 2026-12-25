#!/usr/bin/env bash
# Screenshot checks (Playwright, e2e/visual) of the UI kit and single pages: builds apps/web/visual
# and serves it on the host, runs the browser in the pinned Playwright image and compares with the
# pictures in e2e/visual/__screenshots__. `pnpm visual` compares and never writes a picture,
# `pnpm visual:update` writes them. Extra arguments go to `playwright test`.
# Needs docker and `pnpm install`. The image is linux/amd64 everywhere (emulated on an ARM Mac),
# because the same page can be drawn differently on another architecture.
set -euo pipefail

cd "$(dirname "$0")/.."

IMAGE_VERSION=1.64.1
IMAGE="mcr.microsoft.com/playwright:v${IMAGE_VERSION}-noble@sha256:2f05f8a734509a7b3f26a912639488ee08f58a7b292d14d62271bcff9038768f"
# The same addresses as in e2e/visual/playwright.config.ts.
WEB_PORT=4174
BROWSER_PORT=4175
START_TIMEOUT=60
CONTAINER="mcp-visual-$$"

# pnpm keeps playwright-core out of the root node_modules: resolve it the way @playwright/test does.
read -r VERSION PW_CORE < <(node -e '
  const { createRequire } = require("node:module");
  const { dirname } = require("node:path");
  const { realpathSync } = require("node:fs");
  const manifest = realpathSync("node_modules/@playwright/test/package.json");
  const playwright = createRequire(manifest).resolve("playwright/package.json");
  const core = createRequire(playwright).resolve("playwright-core/package.json");
  console.log(require(manifest).version, dirname(core));
')
if [ "$VERSION" != "$IMAGE_VERSION" ]; then
  echo "FAIL: @playwright/test is ${VERSION}, the browser image is ${IMAGE_VERSION}." >&2
  echo "Set IMAGE_VERSION and the digest in scripts/visual.sh to v${VERSION}-noble, then run pnpm visual:update and review the pictures." >&2
  exit 1
fi

WEB_LOG="$(mktemp "${TMPDIR:-/tmp}/mcp-visual.XXXXXX")"
WEB_PID=""

cleanup() {
  local code=$?
  trap - EXIT
  if [ -n "$WEB_PID" ]; then
    kill -- "-$WEB_PID" 2>/dev/null || true
    wait "$WEB_PID" 2>/dev/null || true
  fi
  docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
  rm -f "$WEB_LOG"
  exit "$code"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

VP="$PWD/node_modules/.bin/vp"
(cd apps/web && "$VP" build -c visual/vite.config.ts)
# In a process group of its own (set -m): vp serves from a child process, and cleanup stops both.
set -m
(cd apps/web && exec "$VP" preview -c visual/vite.config.ts --host 127.0.0.1 --port "$WEB_PORT" --strictPort) \
  >"$WEB_LOG" 2>&1 &
WEB_PID=$!
set +m

docker run -d --name "$CONTAINER" --platform linux/amd64 --init --ipc=host \
  -p "127.0.0.1:${BROWSER_PORT}:${BROWSER_PORT}" -v "${PW_CORE}:/pw:ro" \
  "$IMAGE" node /pw/cli.js run-server --port "$BROWSER_PORT" --host 0.0.0.0 >/dev/null

deadline=$((SECONDS + START_TIMEOUT))
# The server's own log, not its port: another program may hold the port.
until grep -q "127.0.0.1" "$WEB_LOG" &&
  curl -fsS -o /dev/null "http://127.0.0.1:${BROWSER_PORT}/" 2>/dev/null; do
  if ! kill -0 "$WEB_PID" 2>/dev/null || [ "$SECONDS" -ge "$deadline" ]; then
    echo "FAIL: the web server or the browser container did not start" >&2
    cat "$WEB_LOG" >&2
    docker logs --tail 40 "$CONTAINER" >&2 || true
    exit 1
  fi
  sleep 1
done

pnpm exec playwright test -c e2e/visual/playwright.config.ts "$@"
