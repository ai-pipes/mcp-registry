import type { ArtifactView, VersionView } from '@mcp/contracts';
import { useQueryClient } from '@tanstack/react-query';
import { useRestoreVersion } from '@/api/artifactMutations.ts';
import { artifactKeys } from '@/api/artifacts.ts';
import { isApiError } from '@/api/errors.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { Button } from '@/components/ui/button';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { artifactErrorText } from './errors.ts';

const t = strings.history;

const errorText = (error: unknown): string =>
  isApiError(error) && error.code === 'version_conflict' ? t.conflict : artifactErrorText(error);

/**
 * Publishes an old version's content again. The caller guarantees `artifact.version` is set (the
 * history is empty otherwise). A folder that requires review answers a pending version.
 */
export function RestoreDialog({
  artifact,
  version,
}: {
  artifact: ArtifactView & { version: number };
  version: VersionView & { number: number };
}) {
  const { kind, slug } = artifact;
  const client = useQueryClient();
  const restore = useRestoreVersion(kind, slug);
  return (
    <ConfirmDialog
      trigger={
        <Button variant="outline" size="sm">
          {t.restore}
        </Button>
      }
      title={t.restoreTitle(version.number)}
      description={t.restoreHint}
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
