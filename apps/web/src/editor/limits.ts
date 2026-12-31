import type { ArtifactKind } from '@mcp/contracts';
import { utf8Size } from '@/lib/text.ts';
import { strings } from '@/strings.ts';
import type { DraftFile } from './draft.ts';

// The domain's limits (the server is the authority; this only spares a doomed upload).
const MAX_FILE = 1_048_576;
const MAX_TOTAL = 10_485_760;
const MAX_FILES = 500;
export const MAX_SUBAGENT_MD_BYTES = 65_536;

/** Whether the server refuses a file of this size. */
export const isTooLarge = (bytes: number): boolean => bytes > MAX_FILE;

/** Bytes the file will take on the server: UTF-8 bytes of an edited text, else its size. */
function bytesOf(f: DraftFile): number {
  if (f.kind === 'text') return utf8Size(f.text ?? '');
  if (f.kind === 'upload' && f.file) return f.file.size;
  return f.size;
}

/** The first limit the file set breaks, as a message for the form; null when it fits. */
export function checkLimits(files: DraftFile[], kind: ArtifactKind): string | null {
  const t = strings.editor.limits;
  let total = 0;
  for (const f of files) {
    const bytes = bytesOf(f);
    if (isTooLarge(bytes)) return t.file(f.path);
    if (kind === 'subagent' && f.path === 'SUBAGENT.md' && bytes > MAX_SUBAGENT_MD_BYTES) {
      return t.subagent;
    }
    total += bytes;
  }
  if (files.length > MAX_FILES) return t.count;
  if (total > MAX_TOTAL) return t.total;
  return null;
}
