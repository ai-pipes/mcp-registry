import type { ReviewItem, TokenSummary } from '@mcp/contracts';
import { ChevronRightIcon, ClipboardCheckIcon, TriangleAlertIcon } from 'lucide-react';
import { useRef, type RefObject } from 'react';
import { useReviews } from '@/api/artifacts.ts';
import { reviewUrl } from '@/artifacts/kinds.ts';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { buttonVariants } from '@/components/ui/button';
import { formatDay, formatShortDateTime } from '@/lib/format.ts';
import { useLoaded, type Loaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { useReviewRight } from '@/reviews/useReviewRight.ts';
import { strings } from '@/strings.ts';
import { daysLeft, expiringSoon, newestByName } from '@/tokens/lifetime.ts';
import { Panel, PANEL_ROW, PanelEmpty, PanelLoading } from './Panel.tsx';
import { PartAlert } from './PartAlert.tsx';

const t = strings.home.waiting;

const SHOWN = 5;

function ExpiringToken({
  token,
  now,
  heir,
  onRenew,
}: {
  token: TokenSummary;
  now: Date;
  heir: RefObject<HTMLElement | null>;
  onRenew: (token: TokenSummary) => void;
}) {
  return (
    <li className={cn(PANEL_ROW, 'border-t')}>
      <TriangleAlertIcon aria-hidden className="size-4.5 shrink-0 text-warning" />
      <div className="min-w-0 flex-1 wrap-anywhere">
        <p className="font-medium">{t.token(token.name, daysLeft(token.expiresAt, now))}</p>
        <p className="text-[0.8125rem] text-muted-foreground">
          {t.tokenHint(formatDay(token.expiresAt))}
        </p>
      </div>
      <HandOverButton
        heir={heir}
        variant="outline"
        aria-label={t.renewAria(token.name)}
        onClick={() => onRenew(token)}
      >
        {t.renew}
      </HandOverButton>
    </li>
  );
}

function Review({
  item: { artifact, pending },
  heir,
}: {
  item: ReviewItem;
  heir: RefObject<HTMLElement | null>;
}) {
  const author = pending.authorName ?? strings.reviews.unknownAuthor;
  return (
    <li className="border-t">
      <HandOverLink
        heir={heir}
        to={reviewUrl(artifact.kind, artifact.slug)}
        className={cn(PANEL_ROW, 'hover:bg-muted')}
      >
        <ClipboardCheckIcon aria-hidden className="size-4.5 shrink-0 text-muted-foreground" />
        <div className="min-w-0 flex-1 wrap-anywhere">
          <p className="font-medium">{t.review(artifact.name || artifact.slug)}</p>
          <p className="text-[0.8125rem] text-muted-foreground">
            {t.reviewHint(author, formatShortDateTime(pending.createdAt))}
          </p>
        </div>
        <ChevronRightIcon aria-hidden className="size-4.5 shrink-0 text-muted-foreground" />
      </HandOverLink>
    </li>
  );
}

/**
 * The reviews that wait for the person, for as long as it is known that they review. The two
 * requests behind them are one thing to the person: they fail and are tried again together.
 */
function useWaitingReviews(): Loaded<ReviewItem[]> {
  const { admin, folders, mayReview } = useReviewRight();
  const right = useLoaded(folders);
  const reviewer = mayReview && (admin || right.data !== undefined);
  const reviews = useLoaded(useReviews({ enabled: reviewer }));
  const parts = [...(admin ? [] : [right]), ...(reviewer ? [reviews] : [])];
  const failed = parts.filter((part) => part.failure);
  const loading = parts.some((part) => part.loading);
  return {
    // Not a reviewer: known to be none.
    data: reviewer ? reviews.data : loading || right.failure ? undefined : [],
    failure: failed[0]?.failure ?? null,
    loading,
    retrying: loading && parts.every((part) => !part.loading || part.retrying),
    retry: {
      onRetry: () => {
        for (const part of failed) part.retry.onRetry();
      },
      retrying: failed.some((part) => part.retry.retrying),
      failures: failed.reduce((sum, part) => sum + part.retry.failures, 0),
    },
  };
}

/** What only the person can do: renew a token that expires soon, review a change. */
export function Waiting({
  tokens,
  now,
  onRenew,
  quiet,
  page,
}: {
  tokens: Loaded<TokenSummary[]>;
  now: Date;
  /** Opens a dialog outside of this part, which may go while the dialog shows the new token. */
  onRenew: (token: TokenSummary) => void;
  /** Nothing is shown while nothing waits and there is no failure to tell. */
  quiet: boolean;
  /** Takes the focus when this part goes. */
  page: RefObject<HTMLElement | null>;
}) {
  const panel = useRef<HTMLElement>(null);
  const reviews = useWaitingReviews();
  const items = reviews.data ?? [];
  const soon = expiringSoon(newestByName(tokens.data ?? [], now), now).toSorted(
    (a, b) => Date.parse(a.expiresAt) - Date.parse(b.expiresAt),
  );

  const parts = [tokens, reviews];
  const some = soon.length + items.length > 0;
  // What one request brought does not wait for another one to end its attempts.
  const loading = parts.some((part) => part.loading && !(part.retrying && some));
  const failed = parts.some((part) => part.failure);
  let coming = null;
  if (!loading && tokens.retrying) coming = t.tokensComing;
  if (!loading && reviews.retrying) coming = t.reviewsComing;

  if (quiet && !failed && (loading || !some)) return null;

  const alert = { heir: panel, className: 'mx-4 mb-5 w-auto md:mx-6' };
  return (
    <Panel
      ref={panel}
      heir={page}
      title={t.title}
      action={
        items.length > SHOWN && (
          <HandOverLink
            heir={panel}
            to="/reviews"
            className={buttonVariants({ variant: 'outline', size: 'sm' })}
          >
            {t.allReviews}
          </HandOverLink>
        )
      }
    >
      <PartAlert
        part={tokens}
        failed={strings.home.tokensFailed}
        stale={strings.home.tokensStale}
        {...alert}
      />
      <PartAlert
        // An old empty answer shows nothing that could be out of date.
        part={items.length > 0 ? reviews : { ...reviews, data: undefined }}
        failed={t.reviewsFailed}
        stale={t.reviewsStale}
        {...alert}
      />
      {/* There before its text, or a screen reader may not tell it. */}
      <p
        role="status"
        className="px-4 pb-4 text-sm text-muted-foreground empty:absolute empty:p-0 md:px-6"
      >
        {coming}
      </p>
      {loading && <PanelLoading />}
      {!loading && some && (
        <ul>
          {soon.map((token) => (
            <ExpiringToken key={token.id} token={token} now={now} heir={panel} onRenew={onRenew} />
          ))}
          {items.slice(0, SHOWN).map((item) => (
            <Review key={item.pending.id} item={item} heir={panel} />
          ))}
        </ul>
      )}
      {!loading && !some && !failed && <PanelEmpty title={t.empty} hint={t.emptyHint} />}
    </Panel>
  );
}
