import { describe, expect, it } from 'vite-plus/test';
import { addedText } from './pendingFiles.ts';

const HEAD = `Index: x.md\n${'='.repeat(67)}\n--- x.md\n+++ x.md\n`;

// The byte-for-byte cases, with hunks of the server, are in `startingText.test.ts`.
describe('addedText', () => {
  it.each([
    ['with a final newline', '@@ -0,0 +1,2 @@\n+# Title\n+body\n', '# Title\nbody\n'],
    ['without one', '@@ -0,0 +1,2 @@\n+one\n+two\n\\ No newline at end of file\n', 'one\ntwo'],
    ['with CRLF', '@@ -0,0 +1,1 @@\n+windows\r\n', 'windows\r\n'],
    ['of lines that start with a plus', '@@ -0,0 +1,2 @@\n++plus\n+\n', '+plus\n\n'],
    ['of an empty file', '', ''],
  ])('rebuilds a text %s', (_, hunk, text) => {
    expect(addedText(HEAD + hunk)).toBe(text);
  });

  it('reads lines only after a real hunk header (@@ -a,b +c,d @@)', () => {
    expect(addedText(`@@ not a hunk\n${HEAD}@@ -0,0 +1,1 @@\n+x\n`)).toBe('x\n');
  });
});
