import type { ArtifactKind, ArtifactView, VersionView } from '@mcp/contracts';
import { useRef, type ReactNode } from 'react';
import { Link, useParams, useSearchParams } from 'react-router';
import { useDiff, useVersion } from '@/api/artifacts.ts';
import { BackLink } from '@/components/BackLink.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { Skeleton } from '@/components/ui/skeleton';
import { buttonVariants } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatDateTime, formatShortDate } from '@/lib/format.ts';
import { together, useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { ArtifactGate, isMissing, RightsAlert } from './ArtifactFrame.tsx';
import { ChecksPanel } from './ChecksPanel.tsx';
import { artifactErrorText } from './errors.ts';
import { FileDiffList } from './FileDiffList.tsx';
import { artifactUrl, kindText, reviewUrl } from './kinds.ts';
import { usePendingRights } from './rights.ts';
import { versionMessage } from './versionMessage.ts';
import { parseDecimal } from './versionParam.ts';

const t = strings.comparison;

interface Range {
  from: number;
  to: number | 'pending';
}

/** `from` an integer >= 0, `to` an integer > from or `pending`; anything else is no range. */
function parseRange(params: URLSearchParams): Range | null {
  const from = parseDecimal(params.get('from'));
  if (from === undefined) return null;
  const rawTo = params.get('to');
  if (rawTo === 'pending') return { from, to: 'pending' };
  const to = parseDecimal(rawTo);
  return to !== undefined && to > from ? { from, to } : null;
}

function titleOf({ version }: ArtifactView, { from, to }: Range): string {
  if (to !== 'pending') return from === 0 && to === 1 ? t.first : t.published(from, to);
  if (from !== (version ?? 0)) return t.toWaiting(from);
  return version === null ? t.firstWaiting : t.waiting;
}

/** Whose version it is, since when, and what the author says of it. */
function Written({ version }: { version: VersionView }) {
  const { authorName, publishedAt, createdAt, restoredFrom } = version;
  const at = publishedAt ?? createdAt;
  const message = versionMessage(version);
  return (
    <span className="wrap-anywhere">
      <VisibleText text={authorName ?? strings.artifacts.pending.unknownAuthor} />,{' '}
      <time dateTime={at} title={formatDateTime(at)}>
        {formatShortDate(at)}
      </time>
      {message !== undefined && (
        <>
          : “<VisibleText text={message} />”
        </>
      )}
      {restoredFrom !== null && `. ${strings.artifacts.pending.restoredFrom(restoredFrom)}`}
    </span>
  );
}

function HistoryLink({ kind, slug }: { kind: ArtifactKind; slug: string }) {
  return (
    <Link
      to={artifactUrl(kind, slug, 'history')}
      className={buttonVariants({ variant: 'outline' })}
    >
      {t.openHistory}
    </Link>
  );
}

/** The changes, under whose they are; `pending` is the version that waits when it is the newer one. */
function Comparison({
  view,
  range,
  pending,
  back,
}: {
  view: ArtifactView;
  range: Range;
  pending: VersionView | null;
  back: ReactNode;
}) {
  const { kind, slug } = view;
  const { from, to } = range;
  // Another version may take the place of the waiting one at any time.
  const waiting = { pendingId: pending?.id, confirm: true };
  const subject = [from, to, pending?.id].join('/');
  const diff = useLoaded(useDiff(kind, slug, from, to, waiting), subject);
  const number = to === 'pending' ? undefined : to;
  const asked = useLoaded(
    useVersion(kind, slug, number ?? 0, { enabled: number !== undefined }),
    subject,
  );
  const { mayReview } = usePendingRights(view);
  const page = useRef<HTMLDivElement>(null);

  if (isMissing(diff.failure)) {
    return (
      <>
        {back}
        <EmptyState
          title={strings.artifacts.page.versionNotFound}
          {...(view.version !== null && {
            description: strings.artifacts.page.versions(slug, view.version),
          })}
          action={<HistoryLink kind={kind} slug={slug} />}
        />
      </>
    );
  }
  const newer = pending ?? asked.data;
  // A published version stays as it is: only one that never came is missed.
  const { failure, retry } = together(newer ? [diff] : [diff, asked]);
  let alert: string = t.authorFailed;
  if (diff.failure) alert = diff.data ? t.stale : t.failed;
  const pin = number === view.version ? [] : [`version=${number}`];
  return (
    <div ref={page} tabIndex={-1} className="flex flex-col gap-7 outline-none">
      {back}
      <PageHeader
        title={titleOf(view, range)}
        description={newer && <Written version={newer} />}
        actions={
          pending &&
          mayReview && (
            <Link to={reviewUrl(kind, slug)} className={buttonVariants()}>
              {strings.artifacts.pending.review}
            </Link>
          )
        }
      />
      {pending && <RightsAlert view={view} heir={page} />}
      {failure && (
        <ListAlert title={alert} message={artifactErrorText(failure)} {...retry} results={page} />
      )}
      {diff.loading && (
        <div role="status">
          <span className="sr-only">{strings.common.loading}</span>
          <Skeleton className="h-64 w-full rounded-xl" />
        </div>
      )}
      {diff.data && (
        <>
          <ChecksPanel
            kind={kind}
            slug={slug}
            version={to}
            {...waiting}
            {...(number !== undefined && {
              fileHref: (path: string) => {
                // A subagent has one file, which is on its page.
                const file = kind === 'skill' ? [`file=${encodeURIComponent(path)}`] : [];
                const query = [...file, ...pin].join('&');
                return artifactUrl(kind, slug) + (query && `?${query}`);
              },
            })}
          />
          <FileDiffList diffs={diff.data} />
        </>
      )}
    </div>
  );
}

function Compared({ view, range }: { view: ArtifactView; range: Range }) {
  const { kind, slug, pending } = view;
  const name = view.name || slug;
  if (range.to !== 'pending') {
    return (
      <Comparison
        view={view}
        range={range}
        pending={null}
        back={
          <BackLink to={artifactUrl(kind, slug, 'history')}>
            <VisibleText text={t.historyOf(name)} />
          </BackLink>
        }
      />
    );
  }
  // Its history may be empty.
  const back = (
    <BackLink to={artifactUrl(kind, slug)}>
      <VisibleText text={name} />
    </BackLink>
  );
  if (pending) return <Comparison view={view} range={range} pending={pending} back={back} />;
  return (
    <>
      {back}
      <EmptyState
        title={t.nothingWaits}
        // Another one may wait: only its author and the reviewers are told.
        description={strings.artifacts.page.nothingWaits}
        action={
          <Link to={artifactUrl(kind, slug)} className={buttonVariants({ variant: 'outline' })}>
            {kindText(kind).openOne}
          </Link>
        }
      />
    </>
  );
}

/** `/skills/:slug/diff?from=&to=` (and subagents); `to` may be `pending`. */
export function DiffPage({ kind }: { kind: ArtifactKind }) {
  const { slug = '' } = useParams();
  const [params] = useSearchParams();
  const range = parseRange(params);
  // Refused before anything is requested.
  if (range === null) {
    return <EmptyState title={t.badRange} action={<HistoryLink kind={kind} slug={slug} />} />;
  }
  return (
    <ArtifactGate key={`${kind}/${slug}`} kind={kind} slug={slug}>
      {(view) => <Compared view={view} range={range} />}
    </ArtifactGate>
  );
}
