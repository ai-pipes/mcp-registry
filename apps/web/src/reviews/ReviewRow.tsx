import type { ReviewItem } from '@mcp/contracts';
import { Link } from 'react-router';
import { authorOf } from '@/artifacts/author.ts';
import { reviewUrl } from '@/artifacts/kinds.ts';
import { versionMessage } from '@/artifacts/versionMessage.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { ItemRow } from '@/components/ItemRow.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Badge } from '@/components/ui/badge';
import { buttonVariants } from '@/components/ui/button';
import { formatDateTime, formatShortDate } from '@/lib/format.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';
import { isStale } from './reviewState.ts';

const t = strings.reviews;

function whatWaits({ artifact: { kind, version }, pending: { baseVersion } }: ReviewItem): string {
  const words = t.row[kind];
  if (baseVersion > 0) return words.update(baseVersion);
  return version === null ? words.new : words.first;
}

/** What the author says of the version, in the colour of a text; that they say nothing is not one. */
function Says({ pending }: Pick<ReviewItem, 'pending'>) {
  const message = versionMessage(pending);
  const { restoredFrom } = pending;
  if (message === undefined && restoredFrom === null) return t.noMessage;
  return (
    <span className="text-foreground">
      {restoredFrom !== null && strings.artifacts.pending.restoredFrom(restoredFrom)}{' '}
      {message !== undefined && <VisibleText text={message} />}
    </span>
  );
}

/** One version of the queue. */
export function ReviewRow({ item }: { item: ReviewItem }) {
  const { artifact, pending } = item;
  const { me } = useAuth();
  const to = reviewUrl(artifact.kind, artifact.slug);
  const name = artifact.name || artifact.slug;
  return (
    <ItemRow
      to={to}
      name={name}
      beside={
        <>
          <Badge variant="outline">{whatWaits(item)}</Badge>
          {isStale({ version: artifact.version, pending }) && (
            <Badge variant="warning">{t.onlyReject}</Badge>
          )}
        </>
      }
      description={<Says pending={pending} />}
      facts={
        <>
          <span>
            <VisibleText text={authorOf(pending)} />
            {pending.authorId === me?.userId && ` ${t.you}`}
          </span>
          <time dateTime={pending.createdAt} title={formatDateTime(pending.createdAt)}>
            {formatShortDate(pending.createdAt)}
          </time>
          <span>
            <VisibleText text={artifact.folder.name} />
          </span>
        </>
      }
    >
      <Link
        to={to}
        aria-label={strings.home.needs.reviewOf(visibleText(name))}
        className={buttonVariants({ variant: 'outline', size: 'sm' })}
      >
        {t.review}
      </Link>
    </ItemRow>
  );
}
