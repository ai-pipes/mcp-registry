// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// A run host: a process that holds one run's Monty session (processes.ts). Whatever Monty does on
// the thread of a session (handing a huge integer over takes seconds and no signal short of
// SIGKILL stops it) stalls this run only, and the runner can always end it with its process group.
// Its Monty pool starts one fresh worker process, for this run alone. It serves one run: a second
// start, or a message for another run, ends it.
import { Engine, NoFreeWorker, errorClass } from './engine.ts';
import type { Execution } from './engine.ts';
import type { FromHost, ToHost } from './processes.ts';

function send(m: FromHost): void {
  process.send?.(m);
}

// Ends the host once m has gone out.
function sendAndExit(m: FromHost): void {
  if (process.send === undefined) {
    process.exit(1);
  }
  process.send(m, () => {
    process.exit(1);
  });
}

// Ends the host at once: it never carries on in a state it does not expect.
function refuse(): never {
  process.exit(2);
}

process.on('uncaughtException', (e) => {
  sendAndExit({ type: 'error', runId, errorClass: errorClass(e) });
});
// The runner is gone.
process.on('disconnect', () => {
  process.exit(0);
});

let runId = '';
let exec: Execution | undefined;
const engine = await Engine.create({
  workers: 1,
  preWarm: 0,
  onUnexpected: (_runId, cls) => {
    send({ type: 'unexpected', runId, errorClass: cls });
  },
  onWorker: (pid) => {
    send({ type: 'pid', runId, pid });
  },
});

// Steps go as JSON text: JSON.stringify keeps the raw digits of integers past 2^53.
async function handle(m: ToHost): Promise<void> {
  if (m.type === 'start') {
    if (runId !== '') {
      refuse();
    }
    runId = m.runId;
    try {
      exec = await engine.start(m.run);
    } catch (e) {
      if (e instanceof NoFreeWorker) {
        send({ type: 'busy', runId });
        return;
      }
      throw e;
    }
    send({ type: 'step', runId, json: JSON.stringify(exec.first) });
    return;
  }
  if (m.runId !== runId || exec === undefined) {
    refuse();
  }
  if (m.type === 'resume') {
    send({ type: 'step', runId, json: JSON.stringify(await exec.resume(m.seq, m.outcome)) });
    return;
  }
  await exec.cancel();
  await engine.close();
  process.exit(0);
}

process.on('message', (m: ToHost) => {
  handle(m).catch((e: unknown) => {
    sendAndExit({ type: 'error', runId, errorClass: errorClass(e) });
  });
});
send({ type: 'ready' });
