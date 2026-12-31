import type { ArtifactView, FolderView } from '@mcp/contracts';
import { useFolders } from '@/api/artifacts.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { useLoaded, type Loaded } from '@/lib/useLoaded.ts';

interface FolderRights extends Pick<Loaded<unknown>, 'failure' | 'retry'> {
  /** undefined also while the folders are not there: `failure` says why. */
  folder: FolderView | undefined;
  /** The server's publish right in this folder; it holds for an archived folder too. */
  canPublish: boolean;
  /** The folder is not out of date: only then may a page say what its rules are. */
  known: boolean;
  /** The folders are asked for the first time, and nothing has failed yet. */
  coming: boolean;
  /** The folder is active: every change of what is in it needs that too. */
  folderActive: boolean;
  canReview: boolean;
  isAdmin: boolean;
}

/** What the caller may do in a folder, from the server's flags (`useFolders('all')`) and the role. */
export function useFolderRights(folderSlug: string | undefined): FolderRights {
  const { data, known, loading, retrying, failure, retry } = useLoaded(useFolders('all'));
  const { me } = useAuth();
  const folder = folderSlug === undefined ? undefined : data?.find((f) => f.slug === folderSlug);
  return {
    folder,
    known: folder !== undefined && known !== undefined,
    coming: loading && !retrying,
    canPublish: folder?.canPublish ?? false,
    folderActive: folder?.status === 'active',
    canReview: folder?.canReview ?? false,
    isAdmin: me?.role === 'admin',
    failure,
    retry,
  };
}

/** The folder while its rules are surely the latest: only then may a page say what follows from them. */
export function useFolderRules(folderSlug: string | undefined): FolderView | undefined {
  const { folder, known } = useFolderRights(folderSlug);
  return known ? folder : undefined;
}

/**
 * What the caller may do with the waiting version: its author withdraws it, a reviewer who is not
 * the author (any administrator) decides on it. The server refuses both in an archive.
 */
export function usePendingRights({ folder, status, pending }: ArtifactView): {
  mayReview: boolean;
  mayWithdraw: boolean;
} {
  const { me } = useAuth();
  const { canReview, isAdmin, folderActive } = useFolderRights(folder.slug);
  const open = pending !== null && status === 'active' && folderActive;
  const isAuthor = pending?.authorId === me?.userId;
  return {
    mayReview: open && canReview && (isAdmin || !isAuthor),
    mayWithdraw: open && isAuthor,
  };
}

/** Those of the folders that are active and that the caller can publish into, ordered by name. */
export const publishable = (folders: FolderView[]): FolderView[] =>
  folders
    .filter((f) => f.status === 'active' && f.canPublish)
    .toSorted((a, b) => a.name.localeCompare(b.name));

export const usePublishableFolders = (): FolderView[] => publishable(useFolders('all').data ?? []);
