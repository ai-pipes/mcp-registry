import type { ArtifactKind, ArtifactView, FolderView } from '@mcp/contracts';
import { useState, type ReactNode } from 'react';
import { useArtifact, useDiff, useFolders } from '@/api/artifacts.ts';
import { closesPage } from '@/api/queryClient.ts';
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
 * The artifact an edit page works on, and what stands in for the editor until it can open, or once
 * it may no longer be open: not found (hidden and missing alike), a failed read, loading, archived
 * (the artifact or its folder; told before "cannot publish"), no publish right.
 *
 * An editor that `blocked` replaces stores its draft as it goes. So the component that reads the
 * draft is mounted only while nothing is blocked: opened again, it starts from what was typed.
 */
export function useEditableArtifact(kind: ArtifactKind, slug: string, archivedText: string) {
  const artifact = useArtifact(kind, slug);
  const folders = useFolders('all');
  const view = artifact.data;
  const rights = useFolderRights(view?.folder.slug);
  const archived =
    view?.status === 'archived' || (rights.folder !== undefined && !rights.folderActive);

  let blocked: ReactNode = null;
  if (closesPage(artifact)) {
    blocked =
      isApiError(artifact.error) && artifact.error.status === 404 ? (
        <EmptyState title={kindText(kind).notFound} />
      ) : (
        <ErrorAlert message={artifactErrorText(artifact.error)} />
      );
  } else if (closesPage(folders)) {
    blocked = <ErrorAlert message={artifactErrorText(folders.error)} />;
  } else if (view === undefined || folders.data === undefined) {
    blocked = <Skeleton className="h-64 w-full" />;
  } else if (archived) {
    blocked = <EmptyState title={archivedText} />;
  } else if (!rights.canPublish) {
    blocked = <EmptyState title={strings.editor.cannotPublish} />;
  }

  async function reload(): Promise<ArtifactView> {
    const result = await artifact.refetch();
    // A failed refetch still carries the cached version, which is not the latest.
    if (result.isError || result.data === undefined) throw result.error;
    return result.data;
  }

  return {
    view,
    /** Cached data may be stale (e.g. from the artifact page): wait for the refetch before starting. */
    fetching: artifact.isFetching,
    blocked,
    reload,
  };
}

/** What `useEditableArtifact` gives to the component that opens the editor. */
export interface OpenArtifactProps {
  slug: string;
  user: string;
  view: ArtifactView;
  fetching: boolean;
  reload: () => Promise<ArtifactView>;
}

/** The stored draft of an edit page; one without a base version belongs to the "new" page. */
export function loadEditDraft(kind: ArtifactKind, slug: string, user: string) {
  const draft = loadDraft(draftKey(kind, slug), user);
  return draft?.baseVersion === undefined ? null : { ...draft, baseVersion: draft.baseVersion };
}

/**
 * With nothing published and a pending version (Review Focus 1), that version's diff from 0: the
 * editor rebuilds its files from it. Read only to start an editor (`enabled`).
 */
export const useStartingDiff = (view: ArtifactView, { enabled }: { enabled: boolean }) =>
  // Keyed by the pending version: the diff of one it replaced never stands in from the cache.
  useDiff(view.kind, view.slug, 0, 'pending', {
    enabled: enabled && view.version === null && view.pending !== null,
    pendingId: view.pending?.id,
  });

interface NewArtifactProps {
  kind: ArtifactKind;
  user: string;
  /** The files of a page without a draft. */
  files: () => DraftFile[];
  children: (start: NewArtifactStart) => ReactNode;
}

interface NewArtifactStart {
  initial: Draft;
  restored: boolean;
  /** The folders the caller can publish into. */
  folders: FolderView[];
}

/**
 * A "new" page: the editor (`children`), starting from the stored draft (in a folder the caller
 * may still publish into), else from `files` in `general` (else the first folder the caller can
 * publish into). While folders load, were refused, or none can be published into, that is shown.
 */
export function NewArtifact(props: NewArtifactProps) {
  const folders = useFolders('all');
  const publishable = usePublishableFolders();
  const fallback = publishable.find((f) => f.slug === 'general') ?? publishable[0];

  if (closesPage(folders)) return <ErrorAlert message={artifactErrorText(folders.error)} />;
  if (folders.data === undefined) return <Skeleton className="h-64 w-full" />;
  if (fallback === undefined) {
    return (
      <EmptyState title={strings.editor.noFolders} description={strings.editor.noFoldersHint} />
    );
  }
  return <OpenNewArtifact {...props} folders={publishable} fallback={fallback.slug} />;
}

/** Mounted with the editor, so the draft is read each time the editor opens. */
function OpenNewArtifact({
  kind,
  user,
  files,
  children,
  folders,
  fallback,
}: NewArtifactProps & { folders: FolderView[]; fallback: string }) {
  const [start] = useState(() => {
    const draft = loadDraft(draftKey(kind), user);
    if (draft === null || draft.baseVersion !== undefined) {
      const initial = { user, slug: '', folder: fallback, message: '', files: files() };
      return { initial: { ...initial, reupload: [] }, restored: false };
    }
    const known = folders.some((f) => f.slug === draft.folder);
    return { initial: known ? draft : { ...draft, folder: fallback }, restored: true };
  });
  return children({ ...start, folders });
}
