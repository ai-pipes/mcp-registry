import type { ArtifactView } from '@mcp/contracts';
import { Link } from 'react-router';
import { useReview } from '@/api/artifactMutations.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { Button } from '@/components/ui/button';
import { formatDateTime } from '@/lib/format.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { artifactErrorText } from './errors.ts';
import { artifactUrl } from './kinds.ts';
import { useFolderRights } from './rights.ts';

const t = strings.artifacts.pending;

/**
 * Shown while a version waits for review. The author may withdraw it (a reject of their own
 * version, with the on-screen versionId); a reviewer other than the author (any admin) may review.
 * Neither is offered while the artifact or its folder is archived (the server refuses both); the
 * page's archived badge or folder hint tells why.
 */
export function PendingBanner({ artifact }: { artifact: ArtifactView }) {
  const { me } = useAuth();
  const { canReview, isAdmin, folderActive } = useFolderRights(artifact.folder.slug);
  const review = useReview(artifact.kind, artifact.slug);
  const pending = artifact.pending;
  if (pending === null) return null;

  const isAuthor = pending.authorId === me?.userId;
  const active = artifact.status === 'active' && folderActive;
  const diff = `${artifactUrl(artifact.kind, artifact.slug, 'diff')}?from=${artifact.version ?? 0}&to=pending`;
  return (
    <div className="flex flex-wrap items-center gap-3 rounded-md border bg-muted px-3 py-2 text-sm">
      <span>
        {t.waiting(pending.authorName ?? t.unknownAuthor, formatDateTime(pending.createdAt))}
      </span>
      <Link to={diff} className="text-primary underline underline-offset-4">
        {t.viewChanges}
      </Link>
      {active && canReview && (isAdmin || !isAuthor) && (
        <Link
          to={`/reviews/${artifact.kind}/${encodeURIComponent(artifact.slug)}`}
          className="text-primary underline underline-offset-4"
        >
          {t.review}
        </Link>
      )}
      {active && isAuthor && (
        <ConfirmDialog
          trigger={
            <Button variant="outline" size="sm">
              {t.withdraw}
            </Button>
          }
          title={t.withdrawTitle}
          description={t.withdrawHint}
          confirmLabel={t.withdraw}
          destructive
          errorText={artifactErrorText}
          onConfirm={async () => {
            await review.mutateAsync({ action: 'reject', versionId: pending.id });
            notify.success(t.withdrawn);
          }}
        />
      )}
    </div>
  );
}
