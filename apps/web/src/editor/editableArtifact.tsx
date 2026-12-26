import type { ArtifactKind, ArtifactView, FolderView } from '@mcp/contracts';
import { useState, type ReactElement, type ReactNode } from 'react';
import { useArtifact, useDiff, useFolders } from '@/api/artifacts.ts';
import { showsError } from '@/api/queryClient.ts';
import { isApiError } from '@/api/errors.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { kindText } from '@/artifacts/kinds.ts';
import { useFolderRights, usePublishableFolders } from '@/artifacts/rights.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Skeleton } from '@/components/ui/skeleton';
import { strings } from '@/strings.ts';
import { draftKey, loadDraft, type Draft, type DraftFile } from './draft.ts';

/**
 * The artifact an edit page works on, and what stands in for the editor until it can open:
 * not found (hidden and missing alike), a failed read, loading, archived (the artifact or its
 * folder; told before "cannot publish"), no publish right. With nothing published, no stored
 * draft and a pending version (Review Focus 1), the pending version's diff from 0 is read too:
 * the editor rebuilds its files from it.
 */
export function useEditableArtifact(
  kind: ArtifactKind,
  slug: string,
  { hasDraft, archivedText }: { hasDraft: boolean; archivedText: string },
) {
  const artifact = useArtifact(kind, slug);
  const folders = useFolders('all');
  const view = artifact.data;
  const rights = useFolderRights(view?.folder.slug);
  const archived =
    view?.status === 'archived' || (rights.folder !== undefined && !rights.folderActive);
  const editable = view !== undefined && !archived && rights.canPublish;
  const fromPending = !hasDraft && view?.version === null && view.pending !== null;
  // Keyed by the pending version: the diff of one it replaced never stands in from the cache.
  const pendingDiff = useDiff(kind, slug, 0, 'pending', {
    enabled: editable && fromPending,
    pendingId: view?.pending?.id,
  });

  let blocked: ReactNode = null;
  if (artifact.isError) {
    blocked =
      isApiError(artifact.error) && artifact.error.status === 404 ? (
        <EmptyState title={kindText(kind).notFound} />
      ) : (
        <ErrorAlert message={artifactErrorText(artifact.error)} />
      );
  } else if (showsError(folders)) {
    blocked = <ErrorAlert message={artifactErrorText(folders.error)} />;
  } else if (view === undefined || folders.data === undefined) {
    blocked = <Skeleton className="h-64 w-full" />;
  } else if (archived) {
    blocked = <EmptyState title={archivedText} />;
  } else if (!rights.canPublish) {
    blocked = <EmptyState title={strings.editor.cannotPublish} />;
  } else if (pendingDiff.isError) {
    blocked = <ErrorAlert message={artifactErrorText(pendingDiff.error)} />;
  }

  async function reload(): Promise<ArtifactView> {
    const result = await artifact.refetch();
    if (result.data === undefined) throw result.error;
    return result.data;
  }

  return {
    view,
    editable,
    /** Cached data may be stale (e.g. from the artifact page): wait for the refetch before starting. */
    fetching: artifact.isFetching,
    pendingDiff: pendingDiff.data,
    blocked,
    reload,
  };
}

/**
 * The start of a "new" page: the stored draft (in a folder the caller may still publish into),
 * else `files` in `general` (else the first folder the caller can publish into). `blocked` stands
 * in for the editor while folders load, fail, or none can be published into.
 */
export function useNewArtifact(
  kind: ArtifactKind,
  user: string,
  files: () => DraftFile[],
):
  | { blocked: ReactElement }
  | { blocked: null; initial: Draft; restored: boolean; folders: FolderView[] } {
  const [draft] = useState(() => {
    const d = loadDraft(draftKey(kind), user);
    return d?.baseVersion === undefined ? d : null;
  });
  const folders = useFolders('all');
  const publishable = usePublishableFolders();
  const fallback = publishable.find((f) => f.slug === 'general') ?? publishable[0];

  if (showsError(folders))
    return { blocked: <ErrorAlert message={artifactErrorText(folders.error)} /> };
  if (folders.data === undefined) return { blocked: <Skeleton className="h-64 w-full" /> };
  if (fallback === undefined) {
    return {
      blocked: (
        <EmptyState title={strings.editor.noFolders} description={strings.editor.noFoldersHint} />
      ),
    };
  }
  const folder = publishable.some((f) => f.slug === draft?.folder) ? draft?.folder : undefined;
  const initial: Draft = draft
    ? { ...draft, folder: folder ?? fallback.slug }
    : { user, slug: '', folder: fallback.slug, message: '', files: files(), reupload: [] };
  return { blocked: null, initial, restored: draft !== null, folders: publishable };
}
