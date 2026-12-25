// Usage: node scripts/check-edition-dist.mjs core|ee <dist dir>
// The core web build must contain nothing of apps/web/src/ee, the enterprise build must contain it.
// The markers are what only the enterprise licence badge holds: its text (apps/web/src/ee/strings.ts)
// and the route it asks (apps/web/src/ee/LicenseBadge.tsx).
// Neither build may contain the gallery of the screenshot checks (apps/web/visual).
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

const MARKERS = ['Core features only', '/api/license'];
const GALLERY = 'data-visual-gallery';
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

const texts = files(dir).map((f) => readFileSync(f, 'utf8'));
const found = MARKERS.filter((m) => texts.some((t) => t.includes(m)));
if (texts.some((t) => t.includes(GALLERY))) {
  console.error(`the ${edition} build contains the screenshot gallery (${GALLERY})`);
  process.exit(1);
}
if (edition === 'core' && found.length > 0) {
  console.error(`the core build contains enterprise code (${found.join(', ')})`);
  process.exit(1);
}
if (edition === 'ee' && found.length < MARKERS.length) {
  const missing = MARKERS.filter((m) => !found.includes(m));
  console.error(`the enterprise build lacks the enterprise UI (${missing.join(', ')})`);
  process.exit(1);
}
console.log(`${dir}: ${edition} build as expected`);
