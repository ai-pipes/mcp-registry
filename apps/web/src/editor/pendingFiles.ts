import type { FileDiff } from '@mcp/contracts';
import type { DraftFile } from './draft.ts';

const encoder = new TextEncoder();
/** A hunk header as the server writes it (counts always present). */
const HUNK_START = /^@@ -\d+,\d+ \+\d+,\d+ @@$/;

/**
 * The new text of an added file from its patch: the `+` lines of the hunk joined with `\n`, ending
 * in `\n` unless a `\ No newline at end of file` marker follows the last line. Read here rather
 * than through `parsePatch`, which drops a line's `\r`: the text must come back byte for byte.
 */
function addedText(patch: string): string {
  const rows = patch.split('\n');
  if (rows.at(-1) === '') rows.pop();
  const hunk = rows.findIndex((row) => HUNK_START.test(row));
  if (hunk < 0) return ''; // the header alone: an empty file
  const lines: string[] = [];
  let finalNewline = true;
  for (const row of rows.slice(hunk + 1)) {
    if (row.startsWith('+')) {
      lines.push(row.slice(1));
      finalNewline = true;
    } else if (row.startsWith('\\')) {
      finalNewline = false;
    }
  }
  if (lines.length === 0) return '';
  return lines.join('\n') + (finalNewline ? '\n' : '');
}

/**
 * The files of a pending version that nothing published precedes, from `diff?from=0&to=pending`
 * (REST serves no pending file content): text files rebuilt exactly from their patches; binary
 * (`patch: null`) and too-large files are listed in `reupload`.
 */
export function filesFromPendingDiff(diffs: FileDiff[]): {
  files: DraftFile[];
  reupload: string[];
} {
  const files: DraftFile[] = [];
  const reupload: string[] = [];
  for (const d of diffs) {
    if (d.status !== 'added') continue;
    if (d.patch === null || d.tooLarge) {
      reupload.push(d.path);
      continue;
    }
    const text = addedText(d.patch);
    files.push({ path: d.path, kind: 'text', text, size: encoder.encode(text).length });
  }
  return { files, reupload };
}
