# Code runner

The code runner executes the Python scripts of code mode for the mcp-registry gateway, in
[Monty](https://github.com/pydantic/monty) sandboxes, one fresh worker process per run. Each run
also has a host process of its own, so a run that keeps its host busy holds up no other run; a
step that takes longer than the run's CPU time plus 2 s kills the host with its Monty worker and
ends the run with a `cpu_time` limit. A run holds its worker until its host has exited. Nothing a
host prints reaches the runner's output. It is an
Enterprise Edition component (see `ee/LICENSE`) and serves only gateways with a licence that
includes `code_mode`.

The runner never opens a connection: the gateway calls it over HTTP, and every tool call a script
makes goes back to the gateway as a step. Runners share no state, so any number of them can serve
any number of gateway replicas.

## Running

```sh
CODE_RUNNER_TOKEN=<at least 32 bytes> node src/main.ts
```

| Variable                 | Default                | Meaning                                                                                               |
| ------------------------ | ---------------------- | ----------------------------------------------------------------------------------------------------- |
| `PORT`                   | `8080`                 | Port to listen on.                                                                                    |
| `CODE_RUNNER_TOKEN`      |                        | Bearer token the gateway sends, at least 32 bytes.                                                    |
| `CODE_RUNNER_TOKEN_FILE` |                        | A file that holds the token instead (surrounding white space is ignored). Set exactly one of the two. |
| `CODE_RUNNER_WORKERS`    | CPU count, at most 256 | Runs at once, from 1 to 256. A paused run holds its worker until it ends.                             |

A bad value ends the process with one line on stderr and exit status 1. The gateway is pointed at
the runner with its own `CODE_RUNNER_URL` and given the same token.

## Endpoints

| Request                        | Answer                                                                                                                                   |
| ------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------- |
| `POST /v1/runs`                | Starts a run (body at most 8 MiB) and returns its first step. Needs the token and the gateway's licence key in `X-MCP-Registry-Licence`. |
| `POST /v1/runs/{runId}/resume` | Answers the waiting call (body at most 7 MiB) and returns the next step.                                                                 |
| `DELETE /v1/runs/{runId}`      | Ends a run; always 204.                                                                                                                  |
| `GET /healthz`                 | `{"protocol":1,"engine":"monty","engineVersion":"…"}`                                                                                    |
| `GET /readyz`                  | 200 with `{"busy":n,"workers":m}`; 503 while the runner stops. A full runner stays ready.                                                |
| `GET /metrics`                 | Prometheus text.                                                                                                                         |

`/healthz`, `/readyz` and `/metrics` need no token: keep the runner on a network that only the
gateway and your monitoring reach. Errors are `{"error":"…"}` with 400 (invalid message), 401
(token), 403 (licence), 404 (unknown run), 409 (another `seq`, a resume already going on, or a
run id in use), 413 (body too large) and 429 (no free worker, or stopping). A resume of an
unknown run, or of one already resuming or receiving another resume, is refused before its body is
read, so at most one resume body per paused run is held. Every answer carries
`X-Code-Runner-Load: <busy>/<workers>`, which the gateway uses to spread new runs; a stopping
runner reports `<workers>/<workers>`. An idle connection is kept 65 s, longer than the gateway keeps
its own (30 s).

A paused run that gets no resume within its `idleMs` is cancelled and forgotten.

## Licence

The runner has no licence of its own. It checks the key the gateway sends with each start offline,
with the issuer's public keys built in: the signature, the key id, the `code_mode` feature and
the expiry (14 days of grace after it, none for a trial). A good key is remembered for 60 s. The
key is never logged or returned.

## Scaling and stopping

Scale on `code_runner_workers_busy` against `code_runner_workers_total`, and on
`code_runner_runs_refused_total{reason="busy"}`. Other metrics: `code_runner_runs_started_total`,
`code_runner_runs_refused_total{reason="licence"}` and `code_runner_run_duration_seconds{kind}`.

On SIGTERM the runner refuses new runs (429, and 503 on `/readyz`), waits up to 130 s for the runs
it holds, ends the rest at once and exits 0; if that has not happened 5 s later, it kills every
run host and exits 1. A second SIGTERM kills every run host and exits at once. Give the container a stop
grace period longer than 130 s.

## Logs

One JSON object per line on stdout, with run ids, durations, kinds, statuses and error classes.
Code, arguments, values and licence keys are never logged.

## Image

`ee/code-runner/Dockerfile` builds the image `mcp-registry-code-runner`, separate from the
gateway's, with the repository root as the context: `make code-runner-image` (tag
`mcp-registry-code-runner:dev`, then checked: user, no package manager, production licence keys,
`/healthz` with a read-only root). Its default target, `runtime`, is the published image; the
`test` target is the same image with the licence issuer's keys replaced by the test pair of
`ee/platform/license`, for integration tests only.

The image holds Node 22 without npm, corepack, yarn, apt or dpkg, `tini` as PID 1 (it reaps a
Monty worker whose run host exited first, which Node as PID 1 would leave a zombie holding a task
of the pids limit; keep it when you override the entrypoint), the runner in `/app` (owned by root,
read-only for its user) with Monty's worker binary for the build's architecture, and
`/usr/share/licenses/mcp-registry-code-runner/` (`ee/LICENSE` and `third_party/`). It runs as
`1000:1000` on port 8080, with a health check on `/healthz`. Nothing writes to disk, so run it
hardened:

```sh
docker run --read-only --cap-drop ALL --security-opt no-new-privileges \
  --memory 1536m --pids-limit 190 --stop-timeout 140 \
  -e CODE_RUNNER_WORKERS=8 \
  -e CODE_RUNNER_TOKEN_FILE=/run/secrets/code-runner-token ... mcp-registry-code-runner
```

No writable tmpfs is needed. Any user id works. Run hosts get only `PATH` in their environment,
never the token; as they share the runner's user id, also give the container a seccomp profile
that denies `ptrace` and `process_vm_readv` (Docker's default profile allows both), as defence in
depth.

Size the container from `CODE_RUNNER_WORKERS` (the example above is for 8 workers):

| Limit          | At least                    | Why (measured in the hardened container)                                                                                                                                                                                                                                                                                                        |
| -------------- | --------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `--memory`     | workers × 176 MiB + 128 MiB | Each run, paused or active, has a run host of about 50 MiB plus its script's up to 64 MiB, and 48 MiB while a resume of up to 7 MiB is read and decoded (8 at once of 7 MiB of escaped U+2028 took 277–355 MiB over idle, 35–44 MiB each). The runner and its spare host take about 100 MiB.                                                    |
| `--pids-limit` | workers × 20 + 30           | A run host with its Monty worker takes 10 tasks, paused or active, whatever the CPU count (hosts run one Tokio worker thread); while runs follow each other a slot briefly holds two (one exiting, one starting). The runner and its spare take 18. Measured with 2× and 4× workers starting at once: peak 125 tasks for 8 workers, 186 for 16. |

Set `CODE_RUNNER_WORKERS` explicitly: its default, the CPU count, says nothing about memory. A
container that is still too small fails runs, not the runner: when it runs out of memory, the
kernel's OOM killer takes run hosts first, and their runs fail.

### Sizing for load

A runner takes exactly `CODE_RUNNER_WORKERS` runs at once. A run holds its worker from start to
end, tool waits included, and a start beyond that gets 429 at once: the gateway tries another
runner and, when all refuse, answers the agent `unavailable`. Nothing queues. Measured with the
gateway's client against the hardened image (Docker Desktop, 10 CPUs; a script of three tool calls,
the gateway answering each after the tool latency):

| Tool latency | 1 runner × 8 workers | 3 runners × 8 (same 10 CPUs) | Limited by        |
| ------------ | -------------------- | ---------------------------- | ----------------- |
| 0 ms         | ~33 runs/s, 8 cores  | ~30 runs/s, 9 cores          | CPU               |
| 100 ms       | ~18 runs/s, 4 cores  | ~30 runs/s, 8.5 cores        | workers, then CPU |
| 500 ms       | ~5 runs/s, 2 cores   | ~15 runs/s, 6 cores          | workers           |

Each run costs the runner about 0.25–0.35 CPU-seconds whatever its script does (a fresh run host
and Monty worker, the type check), plus the script's own CPU time. Memory peaked at 530 MiB for 8
workers, well under the rule above, which leaves room for 64 MiB scripts and 7 MiB answers. Size
a fleet from the peak rate of runs and their duration (the tool waits plus 0.1–0.3 s):

- workers in all ≥ peak runs per second × run duration, with headroom (a refusal reaches the agent);
- CPU cores in all ≥ peak runs per second × 0.3, plus the scripts' own CPU time;
- memory and tasks per runner by the rule above.

Runners add up linearly when each has its own CPUs. Each person has at most 2 runs in progress
(across gateway replicas), so N people running at once need at most 2N workers. A gateway replica
is not the limit: its client spends 0.2–0.45 ms of CPU and a few KiB per run in flight (1000 runs
in flight with 100 ms tools: about 3000 runs/s on one core, under 50 MiB of heap), and replicas
spread their runs evenly over the runners.

### Third-party notices

`third_party/npm/NOTICES` (the npm packages in `/app/node_modules`, for linux x64 and arm64),
`third_party/monty/NOTICES` (the Rust crates of Monty's worker binary and Node addon) and
`third_party/jco-node-fs/NOTICES` (the Rust crates of the `@bytecodealliance/jco-node-fs` addon)
are generated, never edited by hand. Regenerate them when a dependency or the lockfile changes,
from the repository root, with checkouts of Monty at the pinned version and of jco at the tag of
the jco-node-fs version the lockfile resolves, outside the repository:

```sh
git clone --depth 1 --branch v1.7.0 https://github.com/pydantic/monty <monty>
git clone --depth 1 --branch jco-node-fs-v0.3.2 https://github.com/bytecodealliance/jco <jco>
make code-runner-notices MONTY=<monty> JCO=<jco>
```

The tool judges every component with the code runner's licence policy (`codeRunnerPolicy` in
`tools/notices/licences.go`: the enterprise list, without MPL-2.0, and exceptions by name and
version, among them `colored` under MPL-2.0) and writes nothing when one is refused. The tests in
`tools/notices` fail when the files no longer match the Monty pin, the jco-node-fs version or the
lockfile.

## Tests

From the repository root: `pnpm test` (project `code-runner`).

## Rust workspace

`Cargo.toml`, `crates/` and `deny.toml` in this directory are the Rust code runner that is replacing
the TypeScript one (`src/`). Crates: `protocol` (wire messages and checks), `engine` (Monty, the
only crate that links it), `run` (the process of one run), `service` (the HTTP service).

Needed: [rustup](https://rustup.rs) (the toolchain is pinned in `rust-toolchain.toml`) and
`cargo install --locked cargo-deny`. `make code-runner-verify` from the repository root runs
rustfmt, clippy, the tests and `cargo deny check`; `make code-runner-test-linux` runs the tests in a
Linux container.

Bumping Monty: set the new commit as `rev` in the four `monty*` lines of `[workspace.dependencies]`
in `Cargo.toml`, run `cargo update -p monty`, set `ENGINE_VERSION` in `crates/protocol/src/lib.rs`
to the new version (the test `engine_version_matches_lock` checks it), and re-check the licence
exceptions in `deny.toml` against the new `Cargo.lock`.
