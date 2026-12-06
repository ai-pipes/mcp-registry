// Usage: node scripts/check-edition-dist.mjs core|ee <dist dir>
// The core web build must contain nothing of apps/web/src/ee, the enterprise build must contain it.
// The marker is the text only the enterprise licence badge shows (apps/web/src/ee/strings.ts).
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

const MARKER = 'Core features only';
const [edition, dir] = process.argv.slice(2);
if ((edition !== 'core' && edition !== 'ee') || !dir) {
  console.error('usage: check-edition-dist.mjs core|ee <dist dir>');
  process.exit(2);
}

function files(d) {
  return readdirSync(d, { withFileTypes: true }).flatMap((e) =>
    e.isDirectory() ? files(join(d, e.name)) : [join(d, e.name)],
  );
}

const hits = files(dir).filter((f) => readFileSync(f, 'utf8').includes(MARKER));
if (edition === 'core' && hits.length > 0) {
  console.error(`the core build contains enterprise code (${MARKER}): ${hits.join(', ')}`);
  process.exit(1);
}
if (edition === 'ee' && hits.length === 0) {
  console.error(`the enterprise build does not contain the enterprise UI (${MARKER})`);
  process.exit(1);
}
console.log(`${dir}: ${edition} build as expected`);
