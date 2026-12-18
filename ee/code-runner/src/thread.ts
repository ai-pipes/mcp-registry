// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// A run thread: it holds one run's Monty session, so whatever Monty does on the thread of its
// session (handing over a huge integer takes seconds) stalls this run only (threads.ts). Its own
// Monty pool starts one fresh worker process, used for this run alone.
import { parentPort } from 'node:worker_threads';
import type { MessagePort } from 'node:worker_threads';
import { Engine, errorClass } from './engine.ts';
import type { Execution } from './engine.ts';
import type { FromThread, ToThread } from './threads.ts';

if (parentPort === null) {
  throw new Error('thread.ts runs as a worker thread');
}
const port: MessagePort = parentPort;
const post = (m: FromThread) => {
  port.postMessage(m);
};

const engine = await Engine.create({
  workers: 1,
  preWarm: 0,
  onUnexpected: (_runId, cls) => {
    post({ type: 'unexpected', errorClass: cls });
  },
  onWorker: (pid) => {
    post({ type: 'pid', pid });
  },
});
let exec: Execution | undefined;

// Steps go as JSON text: JSON.stringify keeps the raw digits of integers past 2^53.
async function handle(m: ToThread): Promise<void> {
  switch (m.type) {
    case 'start':
      exec = await engine.start(m.run);
      post({ type: 'step', json: JSON.stringify(exec.first) });
      return;
    case 'resume':
      if (exec === undefined) {
        throw new Error('no run to resume');
      }
      post({ type: 'step', json: JSON.stringify(await exec.resume(m.seq, m.outcome)) });
      return;
    case 'close':
      await exec?.cancel();
      await engine.close();
      port.close();
  }
}

port.on('message', (m: ToThread) => {
  handle(m).catch((e: unknown) => {
    post({ type: 'error', errorClass: errorClass(e) });
  });
});
post({ type: 'ready' });
