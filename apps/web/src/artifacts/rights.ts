import type { FolderView } from '@mcp/contracts';
import { useFolders } from '@/api/artifacts.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';

interface FolderRights {
  folder: FolderView | undefined;
  /** The server's publish right in this folder; it holds for an archived folder too (Unarchive needs only this). */
  canPublish: boolean;
  /** The folder is active: Edit, Move, Restore and New also need it. */
  folderActive: boolean;
  canReview: boolean;
  isAdmin: boolean;
}

/** What the caller may do in a folder, from the server's flags (`useFolders('all')`) and the role. */
export function useFolderRights(folderSlug: string | undefined): FolderRights {
  const folders = useFolders('all');
  const { me } = useAuth();
  const folder =
    folderSlug === undefined ? undefined : folders.data?.find((f) => f.slug === folderSlug);
  return {
    folder,
    canPublish: folder?.canPublish ?? false,
    folderActive: folder?.status === 'active',
    canReview: folder?.canReview ?? false,
    isAdmin: me?.role === 'admin',
  };
}

/** Active folders the caller can publish into, ordered by name. */
export function usePublishableFolders(): FolderView[] {
  const folders = useFolders('all');
  return (folders.data ?? [])
    .filter((f) => f.status === 'active' && f.canPublish)
    .toSorted((a, b) => a.name.localeCompare(b.name));
}
