import type { DraftFile } from './draft.ts';

function basename(path: string): string {
  return path.slice(path.lastIndexOf('/') + 1);
}

/**
 * Multipart body of a create (`POST /api/artifacts/{kind}` with `slug` and `folder`) or a publish
 * (`PUT /api/artifacts/{kind}/{slug}` with `baseVersion`, 0 when nothing is published yet, and
 * `keep`, the JSON array of kept paths). `message` only when it is not blank. Every file part's
 * field name is its path and it always carries a file name (a bare string part is read as an
 * unknown text field): `text` files as UTF-8 `Blob`s, `upload`s as their `File`.
 */
export function buildUpload(p: {
  slug?: string;
  folder?: string;
  baseVersion?: number;
  message: string;
  files: DraftFile[];
}): FormData {
  const form = new FormData();
  if (p.slug !== undefined) form.append('slug', p.slug);
  if (p.folder !== undefined) form.append('folder', p.folder);
  if (p.baseVersion !== undefined) {
    form.append('baseVersion', String(p.baseVersion));
    const keep = p.files.filter((f) => f.kind === 'kept').map((f) => f.path);
    form.append('keep', JSON.stringify(keep));
  }
  if (p.message.trim() !== '') form.append('message', p.message);
  for (const f of p.files) {
    if (f.kind === 'text') {
      const blob = new Blob([f.text ?? ''], { type: 'text/plain;charset=utf-8' });
      form.append(f.path, blob, basename(f.path));
    } else if (f.kind === 'upload' && f.file) {
      form.append(f.path, f.file, basename(f.path));
    }
  }
  return form;
}
