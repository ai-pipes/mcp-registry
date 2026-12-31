import { ArtifactKind, type ArtifactView, type FolderView, type VersionView } from '@mcp/contracts';
import { RefreshCwIcon } from 'lucide-react';
import { useEffect, useRef, useState, type RefObject } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { useReview } from '@/api/artifactMutations.ts';
import { useDiff } from '@/api/artifacts.ts';
import { ArtifactGate, RightsAlert } from '@/artifacts/ArtifactFrame.tsx';
import { authorFirst, authorOf } from '@/artifacts/author.ts';
import { ChecksPanel } from '@/artifacts/ChecksPanel.tsx';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { FileDiffList } from '@/artifacts/FileDiffList.tsx';
import { artifactUrl, kindText } from '@/artifacts/kinds.ts';
import { useFolderRights } from '@/artifacts/rights.ts';
import { versionMessage } from '@/artifacts/versionMessage.ts';
import { WithdrawDialog } from '@/artifacts/WithdrawDialog.tsx';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { BackLink } from '@/components/BackLink.tsx';
import { Bar } from '@/components/Bar.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { CARD, PANEL_TITLE } from '@/components/Panel.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { buttonVariants } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { useReturnFocus } from '@/lib/focus.ts';
import { formatDateTime, formatShortDate } from '@/lib/format.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { notify } from '@/lib/notify.ts';
import { useLoaded, type Loaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { DecisionPanel } from './DecisionPanel.tsx';
import { decisionFor, isStale, type Decision } from './reviewState.ts';

const t = strings.reviews;
const p = t.page;

const QUEUE = { to: '/reviews', title: t.title, browse: t.all };

type Heir = RefObject<HTMLElement | null>;

interface Waiting {
  view: ArtifactView;
  pending: VersionView;
}

/** What the version is, for which folder, whose, and since when. */
function Sent({ view: { kind, version, folder }, pending }: Waiting) {
  const { baseVersion, createdAt } = pending;
  let what = p.sent.update(baseVersion);
  if (baseVersion === 0) what = (version === null ? p.sent.new : p.sent.first)(kind);
  return (
    <>
      {what} {p.sent.to} <VisibleText text={folder.name} />, {p.sent.by}{' '}
      <VisibleText text={authorOf(pending)} /> {p.sent.on}{' '}
      <time dateTime={createdAt} title={formatDateTime(createdAt)}>
        {formatShortDate(createdAt)}
      </time>
    </>
  );
}

function AuthorSays({ pending }: Pick<Waiting, 'pending'>) {
  const message = versionMessage(pending);
  const { restoredFrom } = pending;
  return (
    <section className={cn(CARD, 'flex flex-col gap-1.5 px-4 py-5 wrap-anywhere md:px-6')}>
      <h2 className={PANEL_TITLE}>{p.says}</h2>
      {restoredFrom !== null && <p>{strings.artifacts.pending.restoredFrom(restoredFrom)}</p>}
      {message !== undefined && (
        <p className="whitespace-pre-line">
          <VisibleText text={message} />
        </p>
      )}
      {message === undefined && restoredFrom === null && (
        <p className="text-muted-foreground">{p.noMessage}</p>
      )}
    </section>
  );
}

/** What is left to do with a version that cannot be approved; nothing for who cannot do it. */
function wayOut(decision: Decision, { authorName }: VersionView): string {
  if (decision.may === 'withdraw') return p.sendOwnAgain('withdraw');
  if (decision.may !== 'decide') return '';
  if (decision.own) return p.sendOwnAgain('reject');
  return authorName === null ? p.justReject : p.sendAgain(authorName);
}

/** What to know before deciding: that the version cannot be approved, or not by everybody. */
function Obstacles({
  view,
  pending,
  decision,
  folder,
}: Waiting & { decision: Decision; folder: FolderView | undefined }) {
  const stale = isStale(view);
  return (
    <>
      {decision.may === 'nothing' && (
        <Bar>
          {decision.why === 'folder' ? p.folderArchived : p.archived(kindText(view.kind).one)}
        </Bar>
      )}
      {stale && (
        <Bar title={p.stale}>
          <VisibleText
            text={[p.staleWhy(pending.baseVersion, view.version ?? 0), wayOut(decision, pending)]
              .join(' ')
              .trim()}
          />
        </Bar>
      )}
      {!stale && decision.may !== 'nothing' && folder?.review === 'none' && (
        <Bar title={visibleText(p.unreviewed(folder.name))}>{p.unreviewedHint}</Bar>
      )}
    </>
  );
}

function Changes({
  first,
  diff,
  heir,
}: {
  first: boolean;
  diff: Loaded<Parameters<typeof FileDiffList>[0]['diffs']>;
  heir: Heir;
}) {
  const { data, failure, retry, loading } = diff;
  return (
    <>
      <h2 className={PANEL_TITLE}>{first ? p.whatIsIn : p.whatChanges}</h2>
      {failure && (
        <ListAlert
          title={data ? strings.comparison.stale : strings.comparison.failed}
          message={artifactErrorText(failure)}
          {...retry}
          results={heir}
        />
      )}
      {loading && (
        <div role="status">
          <span className="sr-only">{strings.common.loading}</span>
          <Skeleton className="h-64 w-full rounded-xl" />
        </div>
      )}
      {data && <FileDiffList diffs={data} />}
    </>
  );
}

/**
 * Whether the version on the screen took the place of one that was read here. One is read once its
 * changes came, or did not, or a note was begun; one left from a visit before only by a note.
 */
function useReplaced(pendingId: string | undefined, read: boolean): boolean {
  const [last, setLast] = useState<{ id: string | null; replaced: boolean }>({
    id: null,
    replaced: false,
  });
  const another = pendingId !== undefined && last.id !== null && last.id !== pendingId;
  const replaced = last.replaced || another;
  if (pendingId !== undefined && (another || (read && last.id === null))) {
    setLast({ id: pendingId, replaced });
  }
  return replaced;
}

/** The page of one version. What was typed and refused is kept when another takes its place. */
function Review({
  view,
  known,
  confirmed,
  heir,
}: {
  view: ArtifactView;
  known: boolean;
  confirmed: boolean;
  heir: Heir;
}) {
  const { kind, slug, version, pending } = view;
  const { me } = useAuth();
  const navigate = useNavigate();
  const rights = useFolderRights(view.folder.slug);
  // Rules that may be out of date take no decision away: that the server shows the version counts.
  const folder = rights.known ? rights.folder : undefined;
  const review = useReview(kind, slug);
  const [note, setNote] = useState('');
  const [refusal, setRefusal] = useState<{ text: string; id: string } | null>(null);
  const [withdrawing, setWithdrawing] = useState<{ id: string | null; open: boolean }>({
    id: null,
    open: false,
  });
  const finalFocus = useReturnFocus(withdrawing.open, heir);
  // An answer that comes after the page was left takes nobody away from where they are.
  const left = useRef(false);
  useEffect(() => {
    left.current = false;
    return () => {
      left.current = true;
    };
  }, []);
  const leave = (to: string) => {
    if (!left.current) void navigate(to);
  };

  const from = version ?? 0;
  const waiting = { pendingId: pending?.id, confirm: true };
  const diff = useLoaded(
    useDiff(kind, slug, from, 'pending', { ...waiting, enabled: pending !== null }),
    [from, pending?.id].join('/'),
  );
  const replaced = useReplaced(pending?.id, note !== '' || (confirmed && !diff.loading));
  // Another version may be on the screen by now: the refusal is not about that one.
  const refused = refusal && (
    <ErrorAlert
      title={pending && pending.id !== refusal.id ? p.aboutEarlier : undefined}
      message={<VisibleText text={refusal.text} />}
    />
  );
  const title = pending?.name || view.name || slug;
  const back = <BackLink to={QUEUE.to}>{QUEUE.title}</BackLink>;

  async function decide(action: 'approve' | 'reject', versionId: string) {
    setRefusal(null);
    try {
      // The version on the screen: one that was replaced meanwhile is refused, never approved unseen.
      const done = await review.mutateAsync({ action, versionId, note });
      notify.success(action === 'approve' ? t.approved(done.version.number) : t.rejected);
      leave(QUEUE.to);
    } catch (e) {
      setRefusal({ text: artifactErrorText(e), id: versionId });
    }
  }

  let body;
  if (pending) {
    const decision = decisionFor(view, folder, {
      userId: me?.userId ?? '',
      isAdmin: rights.isAdmin,
    });
    let changes: 'shown' | 'coming' | 'failed' = diff.failure ? 'failed' : 'coming';
    if (diff.data) changes = 'shown';
    body = (
      <>
        {back}
        <PageHeader
          title={<VisibleText text={title} />}
          description={<Sent view={view} pending={pending} />}
          actions={
            <Link to={artifactUrl(kind, slug)} className={buttonVariants({ variant: 'outline' })}>
              {version === null ? kindText(kind).openOne : p.openCurrent}
            </Link>
          }
        />
        <RightsAlert view={view} heir={heir} />
        {/* There before its text, or a screen reader may not tell it. Empty, it takes no room. */}
        <div role="status" className="empty:absolute">
          {replaced && (
            <Bar icon={RefreshCwIcon} title={visibleText(p.replaced(authorFirst(pending)))}>
              {p.replacedHint}
              {note !== '' && ` ${p.noteStays}`}
            </Bar>
          )}
        </div>
        <Obstacles view={view} pending={pending} decision={decision} folder={folder} />
        <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_19.5rem]">
          <div className="flex min-w-0 flex-col gap-4">
            <AuthorSays pending={pending} />
            <ChecksPanel kind={kind} slug={slug} version="pending" {...waiting} showClean />
            <Changes first={version === null} diff={diff} heir={heir} />
          </div>
          <DecisionPanel
            view={view}
            pending={pending}
            decision={decision}
            folder={folder}
            coming={rights.coming}
            note={note}
            onNote={setNote}
            changes={changes}
            refusal={refused}
            review={review}
            onDecide={(action) => void decide(action, pending.id)}
            onWithdraw={() => setWithdrawing({ id: pending.id, open: true })}
            heir={heir}
          />
        </div>
      </>
    );
  } else if (review.isPending || review.isSuccess) {
    // Decided here a moment ago: the way to the next page is not the place to say that nothing waits.
    body = back;
  } else {
    body = (
      <>
        {back}
        <PageHeader title={<VisibleText text={title} />} />
        {refused}
        {known && (
          <EmptyState
            title={p.nothing}
            description={p.nothingHint}
            action={
              <div className="flex flex-wrap justify-center gap-2.5">
                <Link
                  to={artifactUrl(kind, slug)}
                  className={buttonVariants({ variant: 'outline' })}
                >
                  {kindText(kind).openOne}
                </Link>
                <Link to={QUEUE.to} className={buttonVariants({ variant: 'outline' })}>
                  {QUEUE.browse}
                </Link>
              </div>
            }
          />
        )}
      </>
    );
  }
  return (
    <>
      {body}
      <WithdrawDialog
        versionId={withdrawing.id}
        first={version === null}
        open={withdrawing.open}
        onOpenChange={(open) => setWithdrawing((last) => ({ ...last, open }))}
        finalFocus={finalFocus}
        review={review}
        // The queue is not the author's.
        onWithdrawn={() => leave(artifactUrl(kind, slug))}
      />
    </>
  );
}

/** `/reviews/:kind/:slug`: the version that waits, what it changes, and the decision on it. */
export function ReviewPage() {
  const { kind: rawKind = '', slug = '' } = useParams();
  const kind = ArtifactKind.safeParse(rawKind);
  if (!kind.success) return <EmptyState title={strings.access.notFound} />;
  return (
    <ArtifactGate
      key={`${kind.data}/${slug}`}
      kind={kind.data}
      slug={slug}
      list={QUEUE}
      failed={p.failed}
    >
      {(view, gate) => <Review view={view} {...gate} />}
    </ArtifactGate>
  );
}
