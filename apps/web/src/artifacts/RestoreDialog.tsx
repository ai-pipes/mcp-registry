import type { ArtifactView, VersionView } from '@mcp/contracts';
import { useQueryClient } from '@tanstack/react-query';
import type { ReactElement } from 'react';
import { useRestoreVersion } from '@/api/artifactMutations.ts';
import { artifactKeys } from '@/api/artifacts.ts';
import { isApiError } from '@/api/errors.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { ConfirmDialog, type ConfirmDialogProps } from '@/components/ConfirmDialog.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { artifactErrorText } from './errors.ts';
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
      says.push(
        pending.authorId === me?.userId
          ? t.replacesYours
          : t.replaces(pending.authorName ?? strings.artifacts.pending.unknownAuthor),
      );
    } else if (!canReview && !isAdmin) {
      says.push(t.mayReplace);
    }
  } else if (folder) {
    says.push(kind === 'skill' ? t.servedAtOnce : t.publishedAtOnce);
  }
  return <VisibleText text={[...says, t.olderStay].join(' ')} />;
}

interface RestoreProps {
  artifact: ArtifactView & { version: number };
  version: VersionView & { number: number };
  /** Published, or sent for review. */
  onRestored?: () => void;
}

/** Makes a new version of the content of an old one, after a question that says what follows. */
export function RestoreDialog(
  props: RestoreProps & { /** Opens the question. */ trigger: ReactElement },
) {
  return <RestoreQuestion {...props} />;
}

/** The question alone, for a page whose button goes with the answer: code opens it. */
export function RestoreQuestion({
  artifact,
  version,
  onRestored,
  ...dialog
}: RestoreProps & Pick<ConfirmDialogProps, 'trigger' | 'open' | 'onOpenChange' | 'finalFocus'>) {
  const { kind, slug } = artifact;
  const client = useQueryClient();
  const restore = useRestoreVersion(kind, slug);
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
          onRestored?.();
        } catch (e) {
          // Someone published meanwhile: the shown history and base version are stale.
          if (isApiError(e) && e.code === 'version_conflict') {
            await Promise.all([
              client.invalidateQueries({ queryKey: artifactKeys.history(kind, slug) }),
              client.invalidateQueries({ queryKey: artifactKeys.view(kind, slug), exact: true }),
            ]);
          }
          throw e;
        }
      }}
    />
  );
}
