import type { ArtifactKind, ArtifactView, VersionView } from '@mcp/contracts';
import type { RefObject } from 'react';
import { Link, useParams, useSearchParams } from 'react-router';
import { useDiff, useVersion } from '@/api/artifacts.ts';
import { BackLink, BesideBackLink } from '@/components/BackLink.tsx';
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
import { authorFirst } from './author.ts';
import { ChecksPanel } from './ChecksPanel.tsx';
import { artifactErrorText } from './errors.ts';
import { FileDiffList } from './FileDiffList.tsx';
import { artifactUrl, kindText, reviewUrl } from './kinds.ts';
import { usePendingRights } from './rights.ts';
import { versionMessage } from './versionMessage.ts';
import { parseDecimal } from './versionParam.ts';

const t = strings.comparison;

type Heir = RefObject<HTMLElement | null>;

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
  const { publishedAt, createdAt, restoredFrom } = version;
  const at = publishedAt ?? createdAt;
  const message = versionMessage(version);
  return (
    <span className="wrap-anywhere">
      <VisibleText text={authorFirst(version)} />,{' '}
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

/**
 * To the history and to the page of the artifact, the one that the comparison is opened from first.
 * Until something is published there is no history.
 */
function Ways({ view, waiting = false }: { view: ArtifactView; waiting?: boolean }) {
  const { kind, slug, version } = view;
  const name = view.name || slug;
  const page = { to: artifactUrl(kind, slug), children: <VisibleText text={name} /> };
  const history = {
    to: artifactUrl(kind, slug, 'history'),
    children: <VisibleText text={t.historyOf(name)} />,
  };
  if (version === null) return <BackLink {...page} />;
  return (
    <div className="flex flex-wrap gap-x-5 gap-y-3">
      <BackLink {...(waiting ? page : history)} />
      <BesideBackLink {...(waiting ? history : page)} />
    </div>
  );
}

/** Where there is nothing to compare: to the versions there are, if any. */
function OtherVersions({ view: { kind, slug, version } }: { view: ArtifactView }) {
  return (
    <Link
      to={artifactUrl(kind, slug, version === null ? undefined : 'history')}
      className={buttonVariants({ variant: 'outline' })}
    >
      {version === null ? kindText(kind).openOne : t.openHistory}
    </Link>
  );
}

/** The changes, under whose they are; `pending` is the version that waits when it is the newer one. */
function Comparison({
  view,
  range,
  pending,
  heir,
}: {
  view: ArtifactView;
  range: Range;
  pending: VersionView | null;
  heir: Heir;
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
  const back = <Ways view={view} waiting={to === 'pending'} />;

  if (isMissing(diff.failure)) {
    return (
      <>
        {back}
        <EmptyState
          title={strings.artifacts.page.versionNotFound}
          {...(view.version !== null && {
            description: strings.artifacts.page.versions(slug, view.version),
          })}
          action={<OtherVersions view={view} />}
        />
      </>
    );
  }
  const newer = pending ?? asked.data;
  // A published version stays as it is: only one that never came is missed, and not before it is
  // clear that there is such a version.
  const missed = !newer && !diff.loading && !isMissing(asked.failure);
  const { failure, retry } = together(missed ? [diff, asked] : [diff]);
  let alert: string = t.authorFailed;
  if (diff.failure) alert = diff.data ? t.stale : t.failed;
  const pin = number === view.version ? [] : [`version=${number}`];
  return (
    <>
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
      {pending && <RightsAlert view={view} heir={heir} />}
      {failure && (
        <ListAlert title={alert} message={artifactErrorText(failure)} {...retry} results={heir} />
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
    </>
  );
}

function Compared({
  view,
  known,
  range,
  heir,
}: {
  view: ArtifactView;
  /** It is not out of date. */
  known: boolean;
  /** null when the address names none. */
  range: Range | null;
  heir: Heir;
}) {
  const { kind, slug, pending } = view;
  if (range === null) {
    return (
      <>
        <Ways view={view} />
        <EmptyState title={t.badRange} action={<OtherVersions view={view} />} />
      </>
    );
  }
  if (range.to !== 'pending') {
    return <Comparison view={view} range={range} pending={null} heir={heir} />;
  }
  if (pending) return <Comparison view={view} range={range} pending={pending} heir={heir} />;
  const back = <Ways view={view} waiting />;
  if (!known) return back;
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
  return (
    <ArtifactGate key={`${kind}/${slug}`} kind={kind} slug={slug}>
      {(view, gate) => <Compared view={view} range={range} {...gate} />}
    </ArtifactGate>
  );
}
