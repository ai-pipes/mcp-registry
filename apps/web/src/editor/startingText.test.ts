import type { FileDiff, ManifestFile } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { artifactView, rejectedVersion, versionView } from '../../test/fixtures.ts';
import { utf8Size } from '@/lib/text.ts';
import { buildUpload } from './buildUpload.ts';
import { filesOfVersion, startFrom } from './startingText.ts';

const pending = versionView({
  id: '00000000-0000-4000-8000-000000000002',
  number: null,
  state: 'pending',
  baseVersion: 1,
});
const { current } = artifactView();
const rejected = rejectedVersion();
const unpublished = { version: null, current: null, entry: null };

describe('startFrom', () => {
  it.each([
    ['published', null, artifactView()],
    ['published', null, artifactView({ pending })],
    ['waiting', 'waiting', artifactView({ pending })],
    // What is not there is passed over.
    ['published', 'waiting', artifactView()],
    ['published', 'rejected', artifactView({ pending })],
    ['published', null, artifactView({ rejected })],
    ['rejected', 'rejected', artifactView({ rejected })],
    ['rejected', 'rejected', artifactView({ pending, rejected })],
    ['published', 'waiting', artifactView({ rejected })],
    ['published', 'anything', artifactView({ pending })],
    ['waiting', null, artifactView({ ...unpublished, pending })],
    ['waiting', 'rejected', artifactView({ ...unpublished, pending })],
    ['waiting', null, artifactView({ ...unpublished, pending, rejected })],
    ['rejected', 'rejected', artifactView({ ...unpublished, pending, rejected })],
    ['rejected', null, artifactView({ ...unpublished, rejected })],
    ['rejected', 'waiting', artifactView({ ...unpublished, rejected })],
    ['template', 'template', artifactView({ ...unpublished, rejected })],
    ['template', 'template', artifactView({ ...unpublished, pending })],
    ['published', 'template', artifactView({ pending })],
    ['template', null, artifactView(unpublished)],
    ['template', 'waiting', artifactView(unpublished)],
  ] as const)('begins from %s when the address asks for %s', (from, asked, view) => {
    expect(startFrom(view, asked)).toBe(from);
  });
});

const PATH = 'f.md';
const HEAD = `Index: ${PATH}\n${'='.repeat(67)}\n--- ${PATH}\n+++ ${PATH}\n`;

const file = (path: string, sha: string, over: Partial<ManifestFile> = {}): ManifestFile => ({
  path,
  size: 9,
  binary: false,
  sha256: sha.repeat(64),
  ...over,
});
const added = (path: string, patch: string | null, tooLarge?: true): FileDiff => ({
  path,
  status: 'added',
  patch,
  ...(tooLarge && { tooLarge }),
});
const one = (line: string) => `${HEAD}@@ -0,0 +1,1 @@\n+${line}\n`;

/** A text, and the hunk the server writes for it (`domain.UnifiedPatch` from an empty file). */
const TEXTS: [what: string, text: string, hunk: string][] = [
  ['plain', '# Title\nbody\n', '@@ -0,0 +1,2 @@\n+# Title\n+body\n'],
  ['no last newline', 'one\ntwo', '@@ -0,0 +1,2 @@\n+one\n+two\n\\ No newline at end of file\n'],
  ['crlf', 'a\r\nb\r\n', '@@ -0,0 +1,2 @@\n+a\r\n+b\r\n'],
  ['crlf, no last newline', 'a\r\nb', '@@ -0,0 +1,2 @@\n+a\r\n+b\n\\ No newline at end of file\n'],
  ['mixed', 'a\r\nb\nc\rd\n', '@@ -0,0 +1,3 @@\n+a\r\n+b\n+c\rd\n'],
  [
    'a lone carriage return at the end',
    'a\r',
    '@@ -0,0 +1,1 @@\n+a\r\n\\ No newline at end of file\n',
  ],
  ['byte order mark', '\ufeff---\r\nname: x\r\n', '@@ -0,0 +1,2 @@\n+\ufeff---\r\n+name: x\r\n'],
  ['empty', '', ''],
  ['one empty line', '\n', '@@ -0,0 +1,1 @@\n+\n'],
  ['blank lines at the end', 'a\n\n\n', '@@ -0,0 +1,3 @@\n+a\n+\n+\n'],
  [
    'lines like a patch',
    '+a\n-b\n@@ -0,0 +1,1 @@\n\\ No newline at end of file\n--- x\n',
    '@@ -0,0 +1,5 @@\n++a\n+-b\n+@@ -0,0 +1,1 @@\n+\\ No newline at end of file\n+--- x\n',
  ],
  ['separators', 'a\u2028b\u0085c\u000bd\n', '@@ -0,0 +1,1 @@\n+a\u2028b\u0085c\u000bd\n'],
  ['emoji', '\u0451 \ud83d\ude00\n', '@@ -0,0 +1,1 @@\n+\u0451 \ud83d\ude00\n'],
];

describe('filesOfVersion', () => {
  it.each(TEXTS)('brings a text back byte for byte: %s', async (_, text, hunk) => {
    const version = versionView({ files: [file(PATH, 'b')] });
    const { files, reupload } = filesOfVersion([added(PATH, HEAD + hunk)], version, null);
    expect(reupload).toEqual([]);
    expect(files).toEqual([{ path: PATH, kind: 'text', text, size: utf8Size(text) }]);
    const sent = buildUpload({ baseVersion: 0, message: '', files }).get(PATH);
    if (!(sent instanceof File)) throw new Error('no file part');
    // Numbers: the arrays are of two realms.
    expect([...new Uint8Array(await sent.arrayBuffer())]).toEqual([
      ...new TextEncoder().encode(text),
    ]);
  });

  it('keeps what the current version has with the same path and the same content', () => {
    const version = versionView({
      files: [
        file('SKILL.md', 'b'),
        file('assets/same.png', 'c', { binary: true, size: 70 }),
        file('assets/changed.png', 'd', { binary: true }),
        file('moved.md', 'e'),
        file('huge.md', 'f'),
      ],
    });
    const now = versionView({
      files: [
        file('SKILL.md', 'a'),
        file('assets/same.png', 'c', { binary: true, size: 70 }),
        file('assets/changed.png', '0', { binary: true }),
        file('was-here.md', 'e'),
        file('gone.md', '1'),
      ],
    });
    const diffs = [
      added('SKILL.md', one('# New')),
      added('assets/changed.png', null),
      added('assets/same.png', null),
      added('huge.md', null, true),
      added('moved.md', one('moved')),
    ];
    expect(filesOfVersion(diffs, version, now)).toEqual({
      files: [
        { path: 'SKILL.md', kind: 'text', text: '# New\n', size: 6 },
        { path: 'assets/same.png', kind: 'kept', size: 70 },
        { path: 'moved.md', kind: 'text', text: 'moved\n', size: 6 },
      ],
      // `gone.md` is not in the version: it is not added.
      reupload: ['assets/changed.png', 'huge.md'],
    });
  });

  it('asks again for a file whose changes did not come', () => {
    const version = versionView({ files: [file('a.md', 'b')] });
    expect(filesOfVersion([], version, current)).toEqual({ files: [], reupload: ['a.md'] });
  });
});
