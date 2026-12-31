import type { ArtifactKind, ArtifactView, FolderView, ReviewItem } from '@mcp/contracts';
import { authorOf } from '@/artifacts/author.ts';
import { versionMessage } from '@/artifacts/versionMessage.ts';

/** The version that waits was not made from the current one: nobody can approve it. */
export const isStale = ({ version, pending }: Pick<ArtifactView, 'version' | 'pending'>): boolean =>
  pending !== null && pending.baseVersion !== (version ?? 0);

export type Decision =
  | { may: 'decide'; own: boolean; approve: 'yes' | 'stale' }
  | { may: 'withdraw' }
  | { may: 'read' }
  | { may: 'nothing'; why: 'folder' | 'artifact' };

/**
 * What the person may do with the version that waits, by the rules of the server. While the folder is
 * not known the server's own choice counts: it shows such a version only to its author and to those who
 * review.
 */
export function decisionFor(
  view: ArtifactView,
  folder: FolderView | undefined,
  me: { userId: string; isAdmin: boolean },
): Decision {
  if (folder?.status === 'archived') return { may: 'nothing', why: 'folder' };
  if (view.status === 'archived') return { may: 'nothing', why: 'artifact' };
  const own = view.pending?.authorId === me.userId;
  if (own && !me.isAdmin) return { may: 'withdraw' };
  if (!me.isAdmin && folder?.canReview === false) return { may: 'read' };
  return { may: 'decide', own, approve: isStale(view) ? 'stale' : 'yes' };
}

export const CHANGES = ['new', 'update'] as const;

interface ReviewFilter {
  q: string;
  folder: string;
  change: '' | (typeof CHANGES)[number];
  type: '' | ArtifactKind;
}

/** The versions that match the search and every filter, in their order; an empty filter is any. */
export function filterReviews(rows: ReviewItem[], f: ReviewFilter): ReviewItem[] {
  const q = f.q.trim().toLowerCase();
  return rows.filter(({ artifact, pending }) => {
    const texts = [artifact.name, artifact.slug, authorOf(pending), versionMessage(pending) ?? ''];
    return (
      texts.some((text) => text.toLowerCase().includes(q)) &&
      (f.folder === '' || artifact.folder.slug === f.folder) &&
      (f.change === '' || (pending.baseVersion === 0) === (f.change === 'new')) &&
      (f.type === '' || artifact.kind === f.type)
    );
  });
}
