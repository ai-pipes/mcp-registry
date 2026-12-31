import type { ArtifactView, FileDiff, VersionView } from '@mcp/contracts';
import { textFile, type DraftFile } from './draft.ts';
import { addedText } from './pendingFiles.ts';

/** Whose text an edit begins with. */
export type StartFrom = 'published' | 'waiting' | 'rejected';

/**
 * What an edit without a draft begins with. `asked` is the `from` of the address; what is not there
 * is passed over. The template can be asked for in place of a version that cannot be read.
 */
export function startFrom(view: ArtifactView, asked: string | null): StartFrom | 'template' {
  if (asked === 'waiting' && view.pending !== null) return 'waiting';
  if (asked === 'rejected' && view.rejected) return 'rejected';
  if (view.current !== null) return 'published';
  if (asked === 'template') return 'template';
  if (view.pending !== null) return 'waiting';
  return view.rejected ? 'rejected' : 'template';
}

/**
 * The files of a version that is not published, from its diff from nothing (REST serves no file of
 * it). One that `current`, which the edit is put over, has with the same path and content is kept
 * from there; other texts are rebuilt exactly. The rest, binary or too large for a diff, is listed in
 * `reupload`.
 */
export function filesOfVersion(
  diffs: FileDiff[],
  version: VersionView,
  current: VersionView | null,
): { files: DraftFile[]; reupload: string[] } {
  const published = new Map(current?.files.map((f) => [f.path, f.sha256]));
  const patches = new Map(diffs.map((d) => [d.path, d.patch]));
  const files: DraftFile[] = [];
  const reupload: string[] = [];
  for (const { path, sha256, size } of version.files) {
    const patch = patches.get(path) ?? null;
    if (published.get(path) === sha256) files.push({ path, kind: 'kept', size });
    else if (patch === null) reupload.push(path);
    else files.push(textFile(path, addedText(patch)));
  }
  return { files, reupload };
}
