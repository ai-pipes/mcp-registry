import type { ArtifactKind, FolderView } from '@mcp/contracts';
import { serverAudience } from '@/admin/servers/serverList.ts';
import { artifactUrl } from '@/artifacts/kinds.ts';
import { strings } from '@/strings.ts';

const t = strings.folders.list;

/**
 * Who sees a folder, as far as the server tells: an administrator the groups by name, those who may
 * publish into it whether everyone does, the others nothing.
 */
export function folderAudience({ policy, audience }: FolderView): string | undefined {
  if (policy) {
    const { visibility } = policy;
    return visibility.kind === 'all'
      ? t.seenByEveryone
      : t.seenBy(serverAudience(visibility).join(' '));
  }
  if (audience === undefined) return undefined;
  return audience === 'everyone' ? t.seenByEveryone : t.seenBySome;
}

/** The folder every artifact can fall back to; the server refuses to archive it. */
const GENERAL = 'general';

/** Whether there is an Archive or a Restore for the folder. */
export const canSetArchived = ({ slug, status }: Pick<FolderView, 'slug' | 'status'>): boolean =>
  status === 'archived' || slug !== GENERAL;

/** The folders that match the search and the filter, in their order; an empty filter is any. */
export function filterFolders(
  folders: FolderView[],
  { q, follow }: { q: string; follow: '' | 'yes' | 'no' },
  followed: string[],
): FolderView[] {
  const text = q.trim().toLowerCase();
  return folders.filter(
    ({ name, slug, description }) =>
      [name, slug, description].some((s) => s.toLowerCase().includes(text)) &&
      (follow === '' || followed.includes(slug) === (follow === 'yes')),
  );
}

/** The skills of a folder, or its subagents. In an archived one everything is archived; without `status` it may be. */
export function folderUrl({
  slug,
  status = 'all',
  kind = 'skill',
}: {
  slug: string;
  status?: FolderView['status'] | 'all';
  kind?: ArtifactKind;
}): string {
  const params = new URLSearchParams({
    folder: slug,
    ...(status !== 'active' && { status }),
  });
  return `${artifactUrl(kind)}?${params}`;
}
