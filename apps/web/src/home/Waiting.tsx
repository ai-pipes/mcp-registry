import type { ReviewItem, TokenSummary } from '@mcp/contracts';
import { ChevronRightIcon, ClipboardCheckIcon, TriangleAlertIcon } from 'lucide-react';
import { useRef, type RefObject } from 'react';
import { Link } from 'react-router';
import { useReviews } from '@/api/artifacts.ts';
import { reviewUrl } from '@/artifacts/kinds.ts';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { buttonVariants } from '@/components/ui/button';
import { formatDay, formatShortDateTime } from '@/lib/format.ts';
import { useLoaded, type Loaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { useReviewRight } from '@/reviews/useReviewRight.ts';
import { strings } from '@/strings.ts';
import { daysLeft, expiringSoon } from '@/tokens/lifetime.ts';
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

function Review({ item: { artifact, pending } }: { item: ReviewItem }) {
  const author = pending.authorName ?? strings.reviews.unknownAuthor;
  return (
    <li className="border-t">
      <Link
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
      </Link>
    </li>
  );
}

/** The reviews that wait for the person, for as long as it is known that they review. */
function useWaitingReviews() {
  const { admin, folders, mayReview } = useReviewRight();
  const right = useLoaded(folders);
  const reviewer = mayReview && (admin || right.data !== undefined);
  const reviews = useLoaded(useReviews({ enabled: reviewer }));
  const parts = [...(admin ? [] : [right]), ...(reviewer ? [reviews] : [])];
  return { items: (reviewer && reviews.data) || [], parts };
}

/** What only the person can do: renew a token that expires soon, review a change. */
export function Waiting({
  tokens,
  now,
  onRenew,
}: {
  tokens: Loaded<TokenSummary[]>;
  now: Date;
  /** Opens a dialog outside of this part, which may go while the dialog shows the new token. */
  onRenew: (token: TokenSummary) => void;
}) {
  const panel = useRef<HTMLElement>(null);
  const reviews = useWaitingReviews();
  const soon = expiringSoon(tokens.data ?? [], now).toSorted(
    (a, b) => Date.parse(a.expiresAt) - Date.parse(b.expiresAt),
  );

  const parts = [tokens, ...reviews.parts];
  const some = soon.length + reviews.items.length > 0;
  // What one request brought does not wait for another one to end its attempts.
  const loading = parts.some((part) => part.loading && !(part.retrying && some));
  const failed = reviews.parts.find((part) => part.failure);
  let coming = null;
  if (!loading && tokens.retrying) coming = t.tokensComing;
  if (!loading && reviews.parts.some((part) => part.retrying)) coming = t.reviewsComing;

  const alert = { heir: panel, className: 'mx-4 mb-5 w-auto md:mx-6' };
  return (
    <Panel
      ref={panel}
      title={t.title}
      action={
        reviews.items.length > SHOWN && (
          <Link to="/reviews" className={buttonVariants({ variant: 'outline', size: 'sm' })}>
            {t.allReviews}
          </Link>
        )
      }
    >
      <PartAlert
        part={tokens}
        failed={strings.home.tokensFailed}
        stale={strings.home.tokensStale}
        {...alert}
      />
      {failed && (
        <PartAlert part={failed} failed={t.reviewsFailed} stale={t.reviewsStale} {...alert} />
      )}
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
          {reviews.items.slice(0, SHOWN).map((item) => (
            <Review key={item.pending.id} item={item} />
          ))}
        </ul>
      )}
      {!loading && !some && parts.every((part) => part.failure === null) && (
        <PanelEmpty title={t.empty} hint={t.emptyHint} />
      )}
    </Panel>
  );
}
