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
  # A second Ctrl-C must not leave the container behind. Ignoring it here is not enough: the docker
  # CLI handles SIGINT itself, so it runs in a process group the terminal does not signal.
  trap '' INT TERM
  trap - EXIT
  if [ -n "$WEB_PID" ]; then kill -- "-$WEB_PID" 2>/dev/null || true; fi
  set -m
  docker rm -f "$CONTAINER" </dev/null >/dev/null 2>&1 &
  wait "$!" || true
  if [ -n "$WEB_PID" ]; then wait "$WEB_PID" 2>/dev/null || true; fi
  rm -f "$WEB_LOG"
  exit "$code"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

VP="$PWD/node_modules/.bin/vp"
(cd apps/web && "$VP" build -c visual/vite.config.ts)
# In a process group of its own (set -m): vp serves from a child process, and cleanup stops both.
# No stdin: a background group that reads the terminal (vp's keyboard shortcuts) is stopped by it.
set -m
(cd apps/web && exec "$VP" preview -c visual/vite.config.ts --host 127.0.0.1 --port "$WEB_PORT" --strictPort) \
  </dev/null >"$WEB_LOG" 2>&1 &
WEB_PID=$!
set +m

# A part of a page drawn over the old picture has darker edges of round corners, and it depends on the
# load which part that is: the browser always draws the whole. The flag is added here, in front of the
# browser: a server that takes flags from its clients (--unsafe) would take them from any web page.
# shellcheck disable=SC2016 # expanded in the container
START_BROWSER='
set -eu
for shell in /ms-playwright/chromium_headless_shell-*/*/chrome-headless-shell; do
  mv "$shell" "$shell.real"
  printf "#!/bin/sh\nexec \"%s.real\" --disable-partial-raster \"\$@\"\n" "$shell" >"$shell"
  chmod +x "$shell"
done
exec node /pw/cli.js run-server --port "$1" --host 0.0.0.0
'
docker run -d --name "$CONTAINER" --platform linux/amd64 --init --ipc=host \
  -p "127.0.0.1:${BROWSER_PORT}:${BROWSER_PORT}" -v "${PW_CORE}:/pw:ro" \
  "$IMAGE" sh -c "$START_BROWSER" sh "$BROWSER_PORT" >/dev/null

fail_start() {
  echo "FAIL: $1" >&2
  echo "--- web server" >&2
  cat "$WEB_LOG" >&2
  echo "--- browser container" >&2
  docker logs --tail 40 "$CONTAINER" >&2 || true
  exit 1
}

web_ready() { grep -q "127.0.0.1" "$WEB_LOG"; } # its own log: another program may hold the port
browser_ready() { curl -fsS -o /dev/null "http://127.0.0.1:${BROWSER_PORT}/" 2>/dev/null; }

deadline=$((SECONDS + START_TIMEOUT))
until web_ready && browser_ready; do
  kill -0 "$WEB_PID" 2>/dev/null || fail_start "the web server exited"
  [ "$(docker inspect -f '{{.State.Running}}' "$CONTAINER")" = true ] ||
    fail_start "the browser container exited"
  if [ "$SECONDS" -ge "$deadline" ]; then
    web_ready || fail_start "the web server did not start in ${START_TIMEOUT}s"
    fail_start "the browser container did not answer in ${START_TIMEOUT}s"
  fi
  sleep 1
done

pnpm exec playwright test -c e2e/visual/playwright.config.ts "$@"
