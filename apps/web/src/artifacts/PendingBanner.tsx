import type { ArtifactView, FolderView, VersionView } from '@mcp/contracts';
import { useState, type RefObject } from 'react';
import { Link } from 'react-router';
import { useReview } from '@/api/artifactMutations.ts';
import { Bar } from '@/components/Bar.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { buttonVariants } from '@/components/ui/button';
import { useReturnFocus } from '@/lib/focus.ts';
import { formatDateTime, formatShortDate } from '@/lib/format.ts';
import { isStale } from '@/reviews/reviewState.ts';
import { strings } from '@/strings.ts';
import { authorFirst } from './author.ts';
import { compareUrl, reviewUrl } from './kinds.ts';
import { useFolderRights, useFolderRules, usePendingRights } from './rights.ts';
import { versionMessage } from './versionMessage.ts';
import { WithdrawDialog } from './WithdrawDialog.tsx';

const t = strings.artifacts.pending;

type Heir = RefObject<HTMLElement | null>;

/** Until when it stays as it is, and who can change that, as far as the rules are known. */
function untilApproved({ kind, version }: ArtifactView, rules: FolderView | undefined): string {
  if (rules?.review === 'none') return strings.reviews.page.unreviewedHint;
  const { nobodyYet, currentStays } = rules ? t : t.unknown;
  return version === null ? nobodyYet : currentStays[kind];
}

function Text({ artifact, pending }: { artifact: ArtifactView; pending: VersionView }) {
  const { folderActive } = useFolderRights(artifact.folder.slug);
  const rules = useFolderRules(artifact.folder.slug);
  const message = versionMessage(pending);
  // In an archive agents get none, and until the folder is known that is not said either.
  const served = artifact.status === 'active' && folderActive;
  const stale = isStale(artifact);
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
      {stale ? (
        <>
          {' '}
          <b className="font-semibold">{t.stale}</b>{' '}
          {t.staleWhy(pending.baseVersion, artifact.version ?? 0)}
        </>
      ) : (
        served && ` ${untilApproved(artifact, rules)}`
      )}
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
                to={compareUrl(kind, slug, version ?? 0, 'pending')}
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
      <WithdrawDialog
        versionId={asked}
        first={version === null}
        open={open}
        onOpenChange={setOpen}
        finalFocus={finalFocus}
        review={review}
      />
    </>
  );
}
