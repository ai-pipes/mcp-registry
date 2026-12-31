import type { ArtifactView } from '@mcp/contracts';
import { useQueryClient } from '@tanstack/react-query';
import { useLayoutEffect, useRef } from 'react';
import { useRestoreVersion } from '@/api/artifactMutations.ts';
import { artifactKeys } from '@/api/artifacts.ts';
import { isApiError } from '@/api/errors.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { ConfirmDialog, type ConfirmDialogProps } from '@/components/ConfirmDialog.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { authorOf } from './author.ts';
import { artifactErrorText } from './errors.ts';
import type { Numbered, Published } from './published.ts';
import { useFolderRights } from './rights.ts';

const t = strings.history;

const errorText = (error: unknown): string =>
  isApiError(error) && error.code === 'version_conflict' ? t.conflict : artifactErrorText(error);

/** What becomes of the restored content, and of a version that waits. */
function What({ artifact: { kind, folder: at, pending } }: { artifact: ArtifactView }) {
  const { me } = useAuth();
  const { folder, canReview, isAdmin } = useFolderRights(at.slug);
  const says: string[] = [t.becomesNew];
  if (folder?.review === 'required') {
    says.push(t.isReviewed(folder.name));
    // The server keeps one waiting version, and tells only those who may review, and its author, of it.
    if (pending) {
      says.push(pending.authorId === me?.userId ? t.replacesYours : t.replaces(authorOf(pending)));
    } else if (!canReview && !isAdmin) {
      says.push(t.mayReplace);
    }
  } else if (folder) {
    says.push(kind === 'skill' ? t.servedAtOnce : t.publishedAtOnce);
  }
  return <VisibleText text={[...says, t.olderStay].join(' ')} />;
}

interface RestoreDialogProps extends Pick<
  ConfirmDialogProps,
  'open' | 'onOpenChange' | 'finalFocus'
> {
  artifact: Published;
  version: Numbered;
  /** Published, or sent for review; not called once the question has been left. */
  onRestored?: () => void;
}

/**
 * Makes a new version of the content of an old one, after a question that says what follows. Code
 * opens it: the button it is asked from may go with the answer. One that was left while the request
 * ran, as with the browser's Back, tells the outcome in a toast and does nothing else. Where it can be
 * left and asked again meanwhile, every asking needs a dialog of its own (`key`).
 */
export function RestoreDialog({ artifact, version, onRestored, ...dialog }: RestoreDialogProps) {
  const { kind, slug } = artifact;
  const client = useQueryClient();
  const restore = useRestoreVersion(kind, slug);
  const { open } = dialog;
  const isOpen = useRef(false);
  useLayoutEffect(() => {
    isOpen.current = open === true;
    return () => {
      isOpen.current = false;
    };
  }, [open]);
  return (
    <ConfirmDialog
      {...dialog}
      title={t.restoreTitle(version.number)}
      description={<What artifact={artifact} />}
      confirmLabel={t.restore}
      errorText={errorText}
      onConfirm={async () => {
        try {
          const done = await restore.mutateAsync({
            version: version.number,
            baseVersion: artifact.version,
          });
          const created = done.version;
          notify.success(
            created.state === 'pending' || created.number === null
              ? strings.artifacts.submittedForReview
              : t.restored(created.number, version.number),
          );
          if (isOpen.current) onRestored?.();
        } catch (e) {
          // Someone published meanwhile: the shown history and base version are stale.
          if (isApiError(e) && e.code === 'version_conflict') {
            await Promise.all([
              client.invalidateQueries({ queryKey: artifactKeys.history(kind, slug) }),
              client.invalidateQueries({ queryKey: artifactKeys.view(kind, slug), exact: true }),
            ]);
          }
          if (isOpen.current) throw e;
          notify.error(t.notRestored(version.number, slug, errorText(e)));
        }
      }}
    />
  );
}
