import type { ArtifactView, VersionView } from '@mcp/contracts';
import { useState, type RefObject } from 'react';
import { Link } from 'react-router';
import { useReview } from '@/api/artifactMutations.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { Bar } from '@/components/Bar.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { buttonVariants } from '@/components/ui/button';
import { useReturnFocus } from '@/lib/focus.ts';
import { formatDateTime, formatShortDate } from '@/lib/format.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { authorFirst } from './author.ts';
import { artifactErrorText } from './errors.ts';
import { artifactUrl, reviewUrl } from './kinds.ts';
import { useFolderRights, usePendingRights } from './rights.ts';
import { versionMessage } from './versionMessage.ts';

const t = strings.artifacts.pending;

type Heir = RefObject<HTMLElement | null>;

function Text({ artifact, pending }: { artifact: ArtifactView; pending: VersionView }) {
  const { folderActive } = useFolderRights(artifact.folder.slug);
  const message = versionMessage(pending);
  // In an archive agents get none, and until the folder is known that is not said either.
  const served = artifact.status === 'active' && folderActive;
  return (
    <>
      <VisibleText text={authorFirst(pending)} /> {t.sentOn}{' '}
      <time dateTime={pending.createdAt} title={formatDateTime(pending.createdAt)}>
        {formatShortDate(pending.createdAt)}
      </time>
      {message !== undefined && (
        <>
          : “<VisibleText text={message} />”
        </>
      )}
      .{pending.restoredFrom !== null && ` ${t.restoredFrom(pending.restoredFrom)}`}
      {served && ` ${artifact.version === null ? t.nobodyYet : t.currentStays[artifact.kind]}`}
    </>
  );
}

/** While a version waits for review: whose it is, and what the reader may do with it. */
export function PendingBanner({ artifact, heir }: { artifact: ArtifactView; heir: Heir }) {
  const { kind, slug, version, pending } = artifact;
  const { mayReview, mayWithdraw } = usePendingRights(artifact);
  const review = useReview(kind, slug);
  // The version that was on the screen when Withdraw was pressed.
  const [asked, setAsked] = useState<string | null>(null);
  const [open, setOpen] = useState(false);
  const finalFocus = useReturnFocus(open, heir);
  const button = { size: 'sm', variant: 'outline' } as const;
  return (
    <>
      {pending && (
        <Bar
          title={version === null ? t.firstWaits : t.newWaits}
          actions={
            <>
              <Link
                to={`${artifactUrl(kind, slug, 'diff')}?from=${version ?? 0}&to=pending`}
                className={buttonVariants(button)}
              >
                {version === null ? t.read : t.changes}
              </Link>
              {mayReview && (
                <Link to={reviewUrl(kind, slug)} className={buttonVariants({ size: 'sm' })}>
                  {t.review}
                </Link>
              )}
              {mayWithdraw && (
                <HandOverButton
                  heir={heir}
                  variant="ghost"
                  className="text-destructive hover:text-destructive"
                  onClick={() => {
                    setAsked(pending.id);
                    setOpen(true);
                  }}
                >
                  {t.withdraw}
                </HandOverButton>
              )}
            </>
          }
        >
          <Text artifact={artifact} pending={pending} />
        </Bar>
      )}
      {/* Always there: the bar goes with the refresh, before the question has closed. */}
      <ConfirmDialog
        open={open}
        onOpenChange={setOpen}
        finalFocus={finalFocus}
        title={t.withdrawTitle}
        description={version === null ? t.withdrawFirstHint : t.withdrawHint}
        confirmLabel={t.withdraw}
        destructive
        errorText={artifactErrorText}
        onConfirm={async () => {
          if (asked === null) return;
          await review.mutateAsync({ action: 'reject', versionId: asked });
          notify.success(t.withdrawn);
        }}
      />
    </>
  );
}
