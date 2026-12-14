import { strings } from '@/strings.ts';

const MAX_PATH = 255;
const MAX_SEGMENT = 100;

/** Code points, as the server counts (`utf8.RuneCountInString`). */
const length = (s: string) => Array.from(s).length;

/**
 * A typed or uploaded file path normalised as the server's `ParsePath` does: `\` becomes `/`,
 * empty segments and leading `.` segments are dropped; `.` elsewhere, `..`, over-long segments
 * and paths are refused. Also refused: `"`, CR and LF, which a browser percent-encodes in a
 * multipart part name (the server would store `%22…`), and NUL.
 */
export function parsePath(raw: string): { path: string } | { error: string } {
  const t = strings.editor.paths;
  if (/["\r\n\0]/.test(raw)) return { error: t.badCharacter };
  const segments: string[] = [];
  for (const segment of raw.replaceAll('\\', '/').split('/')) {
    if (segment === '') continue;
    if (segment === '.' && segments.length === 0) continue;
    if (segment === '.' || segment === '..') return { error: t.dotSegment };
    if (length(segment) > MAX_SEGMENT) return { error: t.segmentTooLong };
    segments.push(segment);
  }
  if (segments.length === 0) return { error: t.empty };
  const path = segments.join('/');
  if (length(path) > MAX_PATH) return { error: t.tooLong };
  return { path };
}
