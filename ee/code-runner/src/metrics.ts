// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// What the runner tells an autoscaler and an operator (design 8): Prometheus text for the
// workers and the runs, and one-line JSON logs that hold run ids, durations, kinds and statuses,
// never code, arguments or values.

// How a run ended: as its last step, cancelled by the gateway or a shutdown, or left idle.
export type EndKind =
  | 'done'
  | 'syntax'
  | 'type'
  | 'runtime'
  | 'tool'
  | 'limit'
  | 'cancelled'
  | 'expired';

// Why a start was refused: a licence the runner does not accept, or no worker for it (429).
export type RefusedReason = 'licence' | 'busy';

const kinds: readonly EndKind[] = [
  'done',
  'syntax',
  'type',
  'runtime',
  'tool',
  'limit',
  'cancelled',
  'expired',
];
const reasons: readonly RefusedReason[] = ['licence', 'busy'];
const buckets = [0.01, 0.05, 0.1, 0.5, 1, 5, 10, 30, 60, 130];

interface Histogram {
  counts: number[];
  sum: number;
  count: number;
}

export class Metrics {
  readonly #load: () => { busy: number; workers: number };
  #started = 0;
  readonly #refused = new Map<RefusedReason, number>(reasons.map((r) => [r, 0]));
  readonly #durations = new Map<EndKind, Histogram>(
    kinds.map((k) => [k, { counts: buckets.map(() => 0), sum: 0, count: 0 }]),
  );

  // load reports the workers in use and in all when the metrics are read.
  constructor(load: () => { busy: number; workers: number }) {
    this.#load = load;
  }

  started(): void {
    this.#started++;
  }

  refused(reason: RefusedReason): void {
    this.#refused.set(reason, (this.#refused.get(reason) ?? 0) + 1);
  }

  ended(kind: EndKind, seconds: number): void {
    const h = this.#durations.get(kind);
    if (h === undefined) {
      return;
    }
    for (const [i, le] of buckets.entries()) {
      if (seconds <= le) {
        h.counts[i] = (h.counts[i] ?? 0) + 1;
      }
    }
    h.sum += seconds;
    h.count++;
  }

  // render is the Prometheus text exposition format, version 0.0.4.
  render(): string {
    const { busy, workers } = this.#load();
    const out = [
      '# HELP code_runner_workers_busy Workers held by a run, paused runs included.',
      '# TYPE code_runner_workers_busy gauge',
      `code_runner_workers_busy ${busy}`,
      '# HELP code_runner_workers_total Runs this runner takes at once.',
      '# TYPE code_runner_workers_total gauge',
      `code_runner_workers_total ${workers}`,
      '# HELP code_runner_runs_started_total Runs started.',
      '# TYPE code_runner_runs_started_total counter',
      `code_runner_runs_started_total ${this.#started}`,
      '# HELP code_runner_runs_refused_total Starts refused, by reason.',
      '# TYPE code_runner_runs_refused_total counter',
      ...reasons.map(
        (r) => `code_runner_runs_refused_total{reason="${r}"} ${this.#refused.get(r) ?? 0}`,
      ),
      '# HELP code_runner_run_duration_seconds Run time from start to end, by how the run ended.',
      '# TYPE code_runner_run_duration_seconds histogram',
    ];
    for (const [kind, h] of this.#durations) {
      for (const [i, le] of buckets.entries()) {
        out.push(
          `code_runner_run_duration_seconds_bucket{kind="${kind}",le="${le}"} ${h.counts[i]}`,
        );
      }
      out.push(
        `code_runner_run_duration_seconds_bucket{kind="${kind}",le="+Inf"} ${h.count}`,
        `code_runner_run_duration_seconds_sum{kind="${kind}"} ${h.sum}`,
        `code_runner_run_duration_seconds_count{kind="${kind}"} ${h.count}`,
      );
    }
    return `${out.join('\n')}\n`;
  }
}

// A log entry: run ids, durations, kinds, statuses and error classes only.
export type Log = (entry: Readonly<Record<string, string | number>>) => void;

// logToStdout writes each entry as one JSON line with its time.
export const logToStdout: Log = (entry) => {
  process.stdout.write(`${JSON.stringify({ time: new Date().toISOString(), ...entry })}\n`);
};
