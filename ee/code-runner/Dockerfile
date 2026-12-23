# syntax=docker/dockerfile:1

# The code runner's image (mcp-registry-code-runner), an Enterprise Edition component (ee/LICENSE):
# a service and an image of its own, scaled apart from the gateway (design section 8). Build it from
# the repository root: `make code-runner-image`, or
#   docker build -f ee/code-runner/Dockerfile -t mcp-registry-code-runner:dev .
# for linux/amd64 and linux/arm64 (each built natively, or under emulation with --platform).
# Targets: runtime (the last stage, so the default: the published image) and test (the same image
# built with the test pair's licence keys, cargo feature test-keys, for integration tests only).
# Neither has the cargo feature probes (the sandbox's test switches and `code-runner bench-run`).
#
# Build arguments:
#   CARGO_PROFILE      release (the default: fat LTO, for the published image) or ci (thin LTO, a
#                      few times faster to build, the same behaviour: for integration tests)
#   CARGO_BUILD_JOBS   parallel compiler jobs, 2 by default: optimized builds of Monty and its type
#                      checker run out of memory in a Docker VM of 8 GiB with one job per CPU; give
#                      more on a larger builder (CI passes 4)
#
# Run it hardened (design section 8). The root file system can be read-only: the runner and its run
# processes write nothing to disk. For example:
#   docker run --read-only --cap-drop ALL --security-opt no-new-privileges \
#     --memory 1152m --pids-limit 56 --stop-timeout 140 -e CODE_RUNNER_WORKERS=8 \
#     -e CODE_RUNNER_TOKEN_FILE=/run/secrets/token ... mcp-registry-code-runner
# (sizing: README.md). The user may be any uid (the files are root's and readable by all); the
# image's is 1000:1000.

# --- build: the two binaries, code-runner (the service) and code-runner-run (a run process), from
#     the workspace's Cargo.lock (--locked; Monty comes from its git repository at the commit the
#     lockfile records). The toolchain is the base image's, the version of rust-toolchain.toml
#     (checked below; the file itself stays out of the workspace, so rustup installs nothing).
#     cargo's registry, git checkouts and target directory are cache mounts: they never reach a
#     layer. ---------------------------------------------------------------------------------------
FROM rust:1.100.1-slim-bookworm@sha256:47145dcd375f5f2a29b245a79009b5a341c6001cf42e9bff5f5e5ab9f4abf16a AS build
ARG CARGO_PROFILE=release
ARG CARGO_BUILD_JOBS=2
ENV CARGO_BUILD_JOBS=${CARGO_BUILD_JOBS}
WORKDIR /src/ee/code-runner
COPY ee/LICENSE /src/ee/LICENSE
COPY ee/code-runner/rust-toolchain.toml /toolchain.toml
RUN want="$(sed -n 's/^channel = "\(.*\)"$/\1/p' /toolchain.toml)" \
    && rustc --version | grep -q "^rustc $want " \
    || { echo "the base image's $(rustc --version) is not rust-toolchain.toml's $want"; exit 1; }
COPY ee/code-runner/Cargo.toml ee/code-runner/Cargo.lock ee/code-runner/protocol.schema.json \
     ee/code-runner/licence-keys.json ee/code-runner/licence-keys.test.json ./
COPY ee/code-runner/crates crates
RUN --mount=type=cache,id=code-runner-cargo-registry,target=/usr/local/cargo/registry,sharing=locked \
    --mount=type=cache,id=code-runner-cargo-git,target=/usr/local/cargo/git,sharing=locked \
    --mount=type=cache,id=code-runner-target,target=/src/ee/code-runner/target,sharing=locked \
    cargo build --locked --profile "$CARGO_PROFILE" -p code-runner -p code-runner-run \
    && mkdir /out \
    && cp "target/$CARGO_PROFILE/code-runner" "target/$CARGO_PROFILE/code-runner-run" /out/

# --- build-test: the service again with the test pair's keys (feature test-keys). Both packages are
#     named again, so that their dependencies keep the features of the build above and only the
#     service is compiled anew; the run process is the same binary. Only the test target takes it. -
FROM build AS build-test
ARG CARGO_PROFILE=release
RUN --mount=type=cache,id=code-runner-cargo-registry,target=/usr/local/cargo/registry,sharing=locked \
    --mount=type=cache,id=code-runner-cargo-git,target=/usr/local/cargo/git,sharing=locked \
    --mount=type=cache,id=code-runner-target,target=/src/ee/code-runner/target,sharing=locked \
    cargo build --locked --profile "$CARGO_PROFILE" -p code-runner -p code-runner-run \
        --features code-runner/test-keys \
    && cp "target/$CARGO_PROFILE/code-runner" "target/$CARGO_PROFILE/code-runner-run" /out/

# --- runtime-base: distroless (glibc and libgcc, which Rust's standard library needs; no shell, no
#     package manager, no setuid program), the runner's licence and the generated notices of the
#     crates compiled into it (go run ./tools/notices code-runner). --------------------------------
FROM gcr.io/distroless/cc-debian12@sha256:e5d81ddde149641e2a9ba55be4545bc125c67de07508b03ba4c22e6eb0ded5aa AS runtime-base
COPY ee/LICENSE /usr/share/licenses/mcp-registry-code-runner/LICENSE
COPY ee/code-runner/third_party/cargo /usr/share/licenses/mcp-registry-code-runner/third_party/cargo
LABEL org.opencontainers.image.title="mcp-registry-code-runner" \
      org.opencontainers.image.description="Code mode's Python sandbox runner for the mcp-registry gateway (Enterprise Edition)" \
      org.opencontainers.image.source="https://github.com/ai-pipes/mcp-registry" \
      org.opencontainers.image.licenses="LicenseRef-mcp-registry-ee"
WORKDIR /app
USER 1000:1000
EXPOSE 8080
# SIGTERM drains: new runs get 429, the process exits when its runs have ended, at most after 130 s
# (give the container a longer stop grace period, e.g. 140 s); a second SIGTERM stops it at once.
STOPSIGNAL SIGTERM
# The image has no curl: the runner's own binary asks its /healthz.
HEALTHCHECK --interval=10s --timeout=5s --start-period=5s --retries=3 CMD ["/app/code-runner", "health"]
# The runner is PID 1: it waits for every run process it starts, and a run process starts none.
ENTRYPOINT ["/app/code-runner"]

# --- test: built with the test pair's licence keys, so that tests can sign licences it accepts.
#     Never published; integration tests build it by name. -----------------------------------------
FROM runtime-base AS test
COPY --from=build-test /out/code-runner /out/code-runner-run /app/

# --- runtime: the published image, with the issuer's keys (licence-keys.json; make
#     code-runner-image checks them). The last stage, so the default target. ------------------------
FROM runtime-base AS runtime
COPY --from=build /out/code-runner /out/code-runner-run /app/
