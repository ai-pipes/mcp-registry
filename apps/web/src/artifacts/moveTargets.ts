import type { ArtifactView, FolderView } from '@mcp/contracts';

export type NotOffered = { folder: FolderView; why: 'notReviewer' | 'ownVersion' };

/**
 * Where the artifact can be moved, and the folders the person may publish into and not move to, by
 * name. A folder with a review takes it, as the server does, from its reviewer who did not write the
 * current version, or from an administrator: nobody approves their own version by a move.
 */
export function moveTargets(
  artifact: ArtifactView,
  folders: FolderView[],
  me: { userId: string; isAdmin: boolean },
): { offered: FolderView[]; notOffered: NotOffered[] } {
  const offered: FolderView[] = [];
  const notOffered: NotOffered[] = [];
  const others = folders
    .filter((f) => f.slug !== artifact.folder.slug && f.status === 'active' && f.canPublish)
    .toSorted((a, b) => a.name.localeCompare(b.name));
  for (const folder of others) {
    if (folder.review !== 'required' || me.isAdmin) offered.push(folder);
    else if (!folder.canReview) notOffered.push({ folder, why: 'notReviewer' });
    else if (artifact.current?.authorId === me.userId)
      notOffered.push({ folder, why: 'ownVersion' });
    else offered.push(folder);
  }
  return { offered, notOffered };
}
