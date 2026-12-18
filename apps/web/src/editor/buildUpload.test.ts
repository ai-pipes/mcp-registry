import { describe, expect, it } from 'vite-plus/test';
import { buildUpload } from './buildUpload.ts';
import type { DraftFile } from './draft.ts';

function part(form: FormData, name: string): Blob {
  const value = form.get(name);
  if (!(value instanceof Blob)) throw new Error(`${name} is not a file part`);
  return value;
}

function field(form: FormData, name: string): string {
  const value = form.get(name);
  if (typeof value !== 'string') throw new Error(`${name} is not a text field`);
  return value;
}

const kept = (path: string, size = 1): DraftFile => ({ path, kind: 'kept', size });
const text = (path: string, body: string): DraftFile => ({
  path,
  kind: 'text',
  text: body,
  size: new TextEncoder().encode(body).length,
});

describe('buildUpload', () => {
  it('names each part by its path, reserved characters included', async () => {
    const form = buildUpload({
      baseVersion: 2,
      message: '',
      files: [kept('SKILL.md'), text('a b#?%&+ü.md', 'x')],
    });
    expect(form.get('keep')).toBe('["SKILL.md"]');
    expect(form.has('message')).toBe(false);
    expect(await part(form, 'a b#?%&+ü.md').text()).toBe('x');
  });

  it('puts kept paths into keep, text files as UTF-8 parts, uploads as their File', async () => {
    const upload = new File([new Uint8Array([0, 1, 2])], 'logo.png', { type: 'image/png' });
    const files: DraftFile[] = [
      text('SKILL.md', '---\nname: demo\n---\nПривет'),
      kept('references/a.md'),
      { path: 'references/b.md', kind: 'kept', text: 'cached base text', size: 16 },
      { path: 'assets/logo.png', kind: 'upload', file: upload, size: 3 },
    ];
    const form = buildUpload({ baseVersion: 4, message: 'fix typo', files });
    expect(form.get('baseVersion')).toBe('4');
    expect(form.get('message')).toBe('fix typo');
    expect(JSON.parse(field(form, 'keep'))).toEqual(['references/a.md', 'references/b.md']);
    expect(await part(form, 'SKILL.md').text()).toBe('---\nname: demo\n---\nПривет');
    const sent = part(form, 'assets/logo.png');
    expect(new Uint8Array(await sent.arrayBuffer())).toEqual(new Uint8Array([0, 1, 2]));
    // Kept files are never sent as parts, even with a cached text.
    expect([...form.keys()].toSorted()).toEqual([
      'SKILL.md',
      'assets/logo.png',
      'baseVersion',
      'keep',
      'message',
    ]);
  });

  it('sends a text file as UTF-8 bytes', async () => {
    const form = buildUpload({ baseVersion: 1, message: '', files: [text('SKILL.md', 'ё')] });
    const bytes = await part(form, 'SKILL.md').arrayBuffer();
    expect(new Uint8Array(bytes)).toEqual(new Uint8Array([0xd1, 0x91]));
  });

  it('a whitespace-only message is not sent', () => {
    const form = buildUpload({ baseVersion: 1, message: '  \n', files: [] });
    expect(form.has('message')).toBe(false);
  });

  it('create sends slug and folder, no baseVersion or keep', async () => {
    const form = buildUpload({
      slug: 'new-skill',
      folder: 'devops',
      message: 'first',
      files: [text('SKILL.md', 'x')],
    });
    expect(form.get('slug')).toBe('new-skill');
    expect(form.get('folder')).toBe('devops');
    expect(form.get('message')).toBe('first');
    expect(form.has('baseVersion')).toBe(false);
    expect(form.has('keep')).toBe(false);
    expect(await part(form, 'SKILL.md').text()).toBe('x');
  });

  it('baseVersion 0 is sent as "0" with an empty keep', () => {
    const form = buildUpload({ baseVersion: 0, message: '', files: [text('SKILL.md', 'x')] });
    expect(form.get('baseVersion')).toBe('0');
    expect(form.get('keep')).toBe('[]');
    expect(form.has('slug')).toBe(false);
    expect(form.has('folder')).toBe(false);
  });

  it('every file part carries a file name, so the server reads it as a file', () => {
    const form = buildUpload({ baseVersion: 1, message: '', files: [text('dir/notes.md', 'x')] });
    // A bare string part would be read as an unknown text field.
    expect(form.get('dir/notes.md')).toBeInstanceOf(Blob);
  });
});
