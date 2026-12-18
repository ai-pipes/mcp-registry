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
| `POST /v1/runs/{runId}/resume` | Answers the waiting call (body at most 3 MiB) and returns the next step.                                                                 |
| `DELETE /v1/runs/{runId}`      | Ends a run; always 204.                                                                                                                  |
| `GET /healthz`                 | `{"protocol":1,"engine":"monty","engineVersion":"…"}`                                                                                    |
| `GET /readyz`                  | 200 with `{"busy":n,"workers":m}`; 503 while the runner stops. A full runner stays ready.                                                |
| `GET /metrics`                 | Prometheus text.                                                                                                                         |

`/healthz`, `/readyz` and `/metrics` need no token: keep the runner on a network that only the
gateway and your monitoring reach. Errors are `{"error":"…"}` with 400 (invalid message), 401
(token), 403 (licence), 404 (unknown run), 409 (another `seq`, a resume already going on, or a
run id in use), 413 (body too large) and 429 (no free worker, or stopping). Every answer carries
`X-Code-Runner-Load: <busy>/<workers>`, which the gateway uses to spread new runs.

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

## Tests

From the repository root: `pnpm test` (project `code-runner`).
