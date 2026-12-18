import type { FileDiff } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { filesFromPendingDiff } from './pendingFiles.ts';

const header = (path: string) => `Index: ${path}\n${'='.repeat(67)}\n--- ${path}\n+++ ${path}\n`;
const added = (path: string, patch: string | null, tooLarge?: true): FileDiff => ({
  path,
  status: 'added',
  patch,
  ...(tooLarge ? { tooLarge } : {}),
});

describe('filesFromPendingDiff', () => {
  it('rebuilds text files from an added patch with and without a final newline', () => {
    const { files, reupload } = filesFromPendingDiff([
      added('SKILL.md', `${header('SKILL.md')}@@ -0,0 +1,2 @@\n+# Title\n+body\n`),
      added(
        'notes.txt',
        `${header('notes.txt')}@@ -0,0 +1,2 @@\n+one\n+two\n\\ No newline at end of file\n`,
      ),
      added('crlf.txt', `${header('crlf.txt')}@@ -0,0 +1,1 @@\n+windows\r\n`),
      added('+plus.md', `${header('+plus.md')}@@ -0,0 +1,2 @@\n++starts with plus\n+\n`),
    ]);
    expect(reupload).toEqual([]);
    expect(files).toEqual([
      { path: 'SKILL.md', kind: 'text', text: '# Title\nbody\n', size: 13 },
      { path: 'notes.txt', kind: 'text', text: 'one\ntwo', size: 7 },
      { path: 'crlf.txt', kind: 'text', text: 'windows\r\n', size: 9 },
      { path: '+plus.md', kind: 'text', text: '+starts with plus\n\n', size: 19 },
    ]);
  });

  it('an added file whose patch has no hunk is empty text', () => {
    const { files } = filesFromPendingDiff([added('empty.md', header('empty.md'))]);
    expect(files).toEqual([{ path: 'empty.md', kind: 'text', text: '', size: 0 }]);
  });

  it('sizes are UTF-8 bytes', () => {
    const { files } = filesFromPendingDiff([
      added('ru.md', `${header('ru.md')}@@ -0,0 +1,1 @@\n+ё\n`),
    ]);
    expect(files[0]?.size).toBe(3);
  });

  it('lists binary and too-large files for re-upload', () => {
    const { files, reupload } = filesFromPendingDiff([
      added('logo.png', null),
      added('huge.md', null, true),
      added('SKILL.md', `${header('SKILL.md')}@@ -0,0 +1,1 @@\n+x\n`),
    ]);
    expect(reupload).toEqual(['logo.png', 'huge.md']);
    expect(files.map((f) => f.path)).toEqual(['SKILL.md']);
  });

  it('reads lines only after a real hunk header (@@ -a,b +c,d @@)', () => {
    const patch = `@@ not a hunk\n${header('x.md')}@@ -0,0 +1,1 @@\n+x\n`;
    const { files } = filesFromPendingDiff([added('x.md', patch)]);
    expect(files).toEqual([{ path: 'x.md', kind: 'text', text: 'x\n', size: 2 }]);
  });
});
