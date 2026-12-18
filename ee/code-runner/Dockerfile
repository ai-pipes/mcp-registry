# syntax=docker/dockerfile:1

# The code runner's image (mcp-registry-code-runner), an Enterprise Edition component (ee/LICENSE):
# a service and an image of its own, scaled apart from the gateway (design section 8). Build it from
# the repository root: `make code-runner-image`, or
#   docker build -f ee/code-runner/Dockerfile -t mcp-registry-code-runner:dev .
# Targets: runtime (the last stage, so the default: the published image) and test (the same image
# with the licence issuer's keys replaced by the test pair, for integration tests only).
#
# Run it hardened (design section 8). The root file system can be read-only: the runner, its run
# hosts and Monty's worker binary write nothing to disk. For example:
#   docker run --read-only --cap-drop ALL --security-opt no-new-privileges \
#     --memory 1536m --pids-limit 190 -e CODE_RUNNER_WORKERS=8 \
#     -e CODE_RUNNER_TOKEN_FILE=/run/secrets/token ... mcp-registry-code-runner
# (8 workers: memory at least workers x 176 MiB + 128 MiB, pids at least workers x 20 + 30; see
# README.md.)
# The user may be any uid (the files are root's and readable by all); the image's is 1000:1000.

# --- deps: the runner's production dependencies for the target platform (pnpm installs the Monty
#     platform package of the build's architecture, @pydantic/monty-linux-{x64,arm64}-gnu, with the
#     worker binary `monty`) and its sources, deployed to /out. Node 22 with the digest of the root
#     Dockerfile's base stage (22.23.5, at least the 22.18 the runner needs for type stripping) and
#     the pnpm version of package.json, in this stage only. -----------------------------------------
FROM node:22-slim@sha256:be979e5523c76fa4d5ca4ebd3099078f220aa47ec39c48ad5b5df9314debd6eb AS deps
RUN npm install --global --no-fund --no-audit pnpm@11.16.0
WORKDIR /src
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY ee/code-runner/package.json ee/code-runner/
COPY ee/code-runner/src ee/code-runner/src
# pnpm 10+ deploys only with injected workspace packages (the runner depends on none of them); it
# installs from the frozen lockfile and runs no install scripts. The unit tests
# (src/*.test.ts) and pnpm's own files stay out of the image, and the build fails unless the worker
# binary of the target's architecture is there and executable.
RUN pnpm deploy --config.inject-workspace-packages=true --frozen-lockfile --prod --ignore-scripts \
        --filter @mcp/code-runner /out \
    && rm /out/pnpm-lock.yaml /out/pnpm-workspace.yaml \
    && find /out/src -name '*.test.ts' -delete \
    && cd /out && node -e "const m = require('module').createRequire(require('fs').realpathSync('node_modules/@pydantic/monty/package.json')); \
        require('fs').accessSync(m.resolve('@pydantic/monty-linux-' + process.arch + '-gnu/monty'), require('fs').constants.X_OK)"

# --- test-keys: src/licence-keys.ts for the test pair of ee/platform/license (the committed test
#     seed that ee/platform/license and ee/code-runner/test/licences.ts sign test licences with), made
#     by the generator's own renderer with the production grace period. Only the test target takes
#     it. ----------------------------------------------------------------------------------------------
FROM node:22-slim@sha256:be979e5523c76fa4d5ca4ebd3099078f220aa47ec39c48ad5b5df9314debd6eb AS test-keys
WORKDIR /src/ee/code-runner
COPY ee/platform/license/testdata/test-seed.b64 /src/ee/platform/license/testdata/
COPY ee/code-runner/scripts/protocol-gen.ts scripts/
COPY ee/code-runner/test/licences.ts test/
COPY ee/code-runner/src/licence-keys.ts src/
RUN node --input-type=module -e "\
import { writeFileSync } from 'node:fs'; \
import { renderLicenceKeys } from './scripts/protocol-gen.ts'; \
import { testKeys } from './test/licences.ts'; \
import { gracePeriodMs } from './src/licence-keys.ts'; \
writeFileSync('/out-licence-keys.ts', renderLicenceKeys({ keys: { ...testKeys }, gracePeriodMs }));" \
    && grep -q "^  test: '" /out-licence-keys.ts

# --- runtime-base: the image: the same Node with tini as PID 1, without npm, corepack, yarn, apt and dpkg (the package
#     database stays, for image scanners), the runner in /app (owned by root, read-only for its
#     user), its licence and third-party notices. The last step of the RUN removes the setuid and
#     setgid bits Debian ships: nothing in the image changes user. The upgrade takes the fixes
#     Debian published after the pinned base image was built. ---------------------------------------
FROM node:22-slim@sha256:be979e5523c76fa4d5ca4ebd3099078f220aa47ec39c48ad5b5df9314debd6eb AS runtime-base
RUN apt-get update \
    && apt-get upgrade -y --no-install-recommends \
    && apt-get install -y --no-install-recommends tini \
    && rm -rf /var/lib/apt/lists/* \
    && rm -rf /usr/local/lib/node_modules /opt/yarn-* \
              /usr/local/bin/npm /usr/local/bin/npx /usr/local/bin/corepack \
              /usr/local/bin/yarn /usr/local/bin/yarnpkg \
    && rm -rf /usr/bin/apt /usr/bin/apt-* /usr/bin/dpkg /usr/bin/dpkg-* /usr/sbin/dpkg-* \
              /usr/lib/apt /usr/lib/dpkg /etc/apt /var/lib/apt /var/cache/apt /var/log/apt \
    && find / -xdev -perm /6000 -type f -exec chmod a-s {} +
COPY --from=deps /out /app
# The runner's licence and the generated notices (go run ./tools/notices code-runner): the npm
# packages in /app/node_modules and the Rust crates compiled into Monty's binaries.
COPY ee/LICENSE /usr/share/licenses/mcp-registry-code-runner/LICENSE
COPY ee/code-runner/third_party /usr/share/licenses/mcp-registry-code-runner/third_party
LABEL org.opencontainers.image.title="mcp-registry-code-runner" \
      org.opencontainers.image.description="Code mode's Python sandbox runner for the mcp-registry gateway (Enterprise Edition)" \
      org.opencontainers.image.source="https://github.com/ai-pipes/mcp-registry" \
      org.opencontainers.image.licenses="LicenseRef-mcp-registry-ee"
# One Tokio worker thread for the runner's own process: Monty's Node addon, which it loads, starts a
# thread per CPU otherwise (run hosts get the same from the runner, src/processes.ts).
ENV TOKIO_WORKER_THREADS=1
WORKDIR /app
USER 1000:1000
EXPOSE 8080
# SIGTERM drains: new runs get 429, the process exits when its runs have ended, at most after 130 s
# (give the container a longer stop grace period, e.g. 140 s).
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=10s --timeout=5s --start-period=10s --retries=3 \
  CMD ["node", "-e", "fetch('http://127.0.0.1:'+(process.env.PORT||8080)+'/healthz').then(r=>process.exit(r.ok?0:1),()=>process.exit(1))"]
# tini is PID 1 and reaps orphans: a Monty worker whose run host exited first is reparented to
# PID 1, and Node as PID 1 never waits for it, so each such worker stayed a zombie holding a task
# of the pids limit (about one run in twenty under load, until no run could start). It forwards
# SIGTERM to the runner, which drains.
ENTRYPOINT ["/usr/bin/tini", "--"]
CMD ["node", "/app/src/main.ts"]

# --- test: the runtime image with the issuer's keys replaced by the test pair, so that tests can
#     sign licences it accepts. Never published; integration tests build it by name. ---------------
FROM runtime-base AS test
COPY --from=test-keys /out-licence-keys.ts /app/src/licence-keys.ts

# --- runtime: the published image, with the production keys (src/licence-keys.ts as committed;
#     make code-runner-image checks it byte for byte). The last stage, so the default target. -------
FROM runtime-base AS runtime
