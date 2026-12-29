import type { ArtifactKind, ArtifactView } from '@mcp/contracts';
import { useRef, useState, type RefObject } from 'react';
import { Link, useParams } from 'react-router';
import { useHistory } from '@/api/artifacts.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { ListFilters } from '@/components/ListFilters.tsx';
import { ListPager } from '@/components/ListPager.tsx';
import { CARD, PANEL_ROW } from '@/components/Panel.tsx';
import { Badge } from '@/components/ui/badge';
import { Button, buttonVariants } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Skeleton } from '@/components/ui/skeleton';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useReturnFocus } from '@/lib/focus.ts';
import { formatDateTime, formatShortDate } from '@/lib/format.ts';
import { paginate, useListState } from '@/lib/listState.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { ArtifactFrame, ArtifactGate } from './ArtifactFrame.tsx';
import { authorOf } from './author.ts';
import { artifactErrorText } from './errors.ts';
import { filterVersions } from './historyList.ts';
import { artifactUrl, kindText } from './kinds.ts';
import { hasNumber, isPublished, type Numbered, type Published } from './published.ts';
import { RestoreDialog } from './RestoreDialog.tsx';
import { useFolderRights } from './rights.ts';
import { versionMessage } from './versionMessage.ts';

const t = strings.history;

type Heir = RefObject<HTMLElement | null>;

const diffUrl = ({ kind, slug }: ArtifactView, from: number, to: number) =>
  `${artifactUrl(kind, slug, 'diff')}?from=${from}&to=${to}`;

/** What is ticked, also when its rows are not on the screen, and the way to compare it. */
function CompareBar({
  view,
  picked,
  onClear,
}: {
  view: ArtifactView;
  picked: number[];
  onClear: () => void;
}) {
  const bar = useRef<HTMLDivElement>(null);
  const [low, high] = picked.toSorted((a, b) => a - b);
  let says: string = t.tickTwo;
  if (high !== undefined && low !== undefined) says = t.tickedTwo(low, high);
  else if (low !== undefined) says = t.tickedOne(low);
  return (
    <div
      ref={bar}
      role="group"
      aria-label={t.compareVersions}
      // Not a control: it only holds the place of "Clear".
      tabIndex={-1}
      className="flex flex-wrap items-center gap-2.5 rounded-xl bg-muted py-2.5 pr-3 pl-5 outline-none"
    >
      <span
        role="status"
        className={cn('min-w-0 flex-1', high === undefined && 'text-muted-foreground')}
      >
        {says}
      </span>
      {low !== undefined && (
        <HandOverButton heir={bar} variant="ghost" aria-label={t.clearTicks} onClick={onClear}>
          {strings.list.clear}
        </HandOverButton>
      )}
      {low !== undefined && high !== undefined ? (
        <Link to={diffUrl(view, low, high)} className={buttonVariants({ size: 'sm' })}>
          {t.compare}
        </Link>
      ) : (
        <Button variant="outline" size="sm" disabled>
          {t.compare}
        </Button>
      )}
    </div>
  );
}

function VersionRow({
  view,
  version,
  picked,
  pickDisabled,
  onPick,
  onRestore,
  heir,
}: {
  view: Published;
  version: Numbered;
  picked: boolean;
  pickDisabled: boolean;
  onPick: (checked: boolean) => void;
  /** Absent when it cannot be restored. */
  onRestore: (() => void) | undefined;
  heir: Heir;
}) {
  const { number, publishedAt, restoredFrom, sourceCommit } = version;
  const message = versionMessage(version);
  const link = buttonVariants({ variant: 'ghost', size: 'sm' });
  return (
    <li className={cn(PANEL_ROW, 'not-first:border-t max-md:flex-wrap')}>
      <Checkbox
        aria-label={t.pickLabel(number)}
        checked={picked}
        disabled={pickDisabled}
        onCheckedChange={onPick}
      />
      <div className="min-w-0 flex-1 wrap-anywhere">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className="font-semibold">{strings.artifacts.list.version(number)}</span>
          {number === view.version && <Badge variant="success">{t.current}</Badge>}
        </div>
        {message !== undefined && (
          <p>
            <VisibleText text={message} />
          </p>
        )}
        <div className="flex flex-wrap gap-x-2.5 text-[0.8125rem] text-muted-foreground">
          <span>
            <VisibleText text={authorOf(version)} />
          </span>
          {publishedAt !== null && (
            <time dateTime={publishedAt} title={formatDateTime(publishedAt)}>
              {formatShortDate(publishedAt)}
            </time>
          )}
          {restoredFrom !== null && <span>{t.restoredFrom(restoredFrom)}</span>}
          {sourceCommit !== null && (
            <span>
              {t.fromCommit} <code>{sourceCommit.slice(0, 7)}</code>
            </span>
          )}
        </div>
      </div>
      {/* On a phone under the text. */}
      <div className="flex flex-wrap items-center gap-2.5 max-md:basis-full">
        <Link
          to={diffUrl(view, number - 1, number)}
          aria-label={t.whatChangedIn(number)}
          className={link}
        >
          {t.whatChanged}
        </Link>
        <Link
          to={`${artifactUrl(view.kind, view.slug)}?version=${number}`}
          aria-label={t.openVersion(number)}
          className={link}
        >
          {t.open}
        </Link>
        {onRestore && (
          <HandOverButton
            heir={heir}
            variant="outline"
            aria-label={t.restoreVersion(number)}
            onClick={onRestore}
          >
            {t.restore}
          </HandOverButton>
        )}
      </div>
    </li>
  );
}

function Versions({ view }: { view: Published }) {
  const { kind, slug } = view;
  const history = useLoaded(useHistory(kind, slug));
  const { canPublish, folderActive } = useFolderRights(view.folder.slug);
  const canRestore = canPublish && folderActive && view.status === 'active';
  const list = useListState({});
  const [picked, setPicked] = useState<number[]>([]);
  const [asked, setAsked] = useState<Numbered | null>(null);
  const [open, setOpen] = useState(false);
  const part = useRef<HTMLDivElement>(null);
  const results = useRef<HTMLDivElement>(null);
  const finalFocus = useReturnFocus(open, results);

  const versions = (history.data ?? []).filter(hasNumber).toSorted((a, b) => b.number - a.number);
  const { rows, ...paged } = paginate(filterVersions(versions, list.q), list.page);
  const known = history.known !== undefined;
  /** What the status under the list says in place of "0 versions". */
  const nothing = known ? undefined : strings.users.earlierNothingFound;
  const pick = (n: number, checked: boolean) =>
    setPicked((before) => (checked ? [...before, n] : before.filter((x) => x !== n)));

  return (
    <div ref={part} tabIndex={-1} className="flex flex-col gap-4 outline-none">
      {history.failure && (
        <ListAlert
          title={history.data ? t.stale : t.failed}
          message={artifactErrorText(history.failure)}
          {...history.retry}
          results={part}
        />
      )}
      {history.loading && (
        <div role="status">
          <span className="sr-only">{strings.common.loading}</span>
          <Skeleton className="h-64 w-full rounded-xl" />
        </div>
      )}
      {history.data && (
        <>
          <ListFilters
            search={{ label: t.search, value: list.q, onChange: list.setQ }}
            filters={[]}
            active={list.active}
            onClear={list.clear}
          />
          <CompareBar view={view} picked={picked} onClear={() => setPicked([])} />
          <div
            ref={results}
            role="region"
            aria-label={strings.list.results}
            tabIndex={-1}
            // Not a control: it only holds the place, and the next Tab goes to the list.
            className="flex flex-col gap-4 outline-none"
          >
            {rows.length > 0 ? (
              <ul role="list" className={CARD}>
                {rows.map((version) => {
                  const { id, number } = version;
                  const on = picked.includes(number);
                  return (
                    <VersionRow
                      key={id}
                      view={view}
                      version={version}
                      picked={on}
                      pickDisabled={picked.length >= 2 && !on}
                      onPick={(checked) => pick(number, checked)}
                      onRestore={
                        canRestore && number !== view.version
                          ? () => {
                              setAsked(version);
                              setOpen(true);
                            }
                          : undefined
                      }
                      heir={results}
                    />
                  );
                })}
              </ul>
            ) : (
              <EmptyState
                title={nothing ?? (list.active ? strings.artifacts.list.nothingFound : t.none)}
                {...(list.active && {
                  description: known ? t.nothingFoundHint : strings.users.earlierHint,
                  action: (
                    <Button
                      variant="outline"
                      onClick={() => {
                        list.clear();
                        // This button disappears: the focus stays with the list.
                        results.current?.focus();
                      }}
                    >
                      {t.clearSearch}
                    </Button>
                  ),
                })}
              />
            )}
            <ListPager {...paged} noun={t.noun} onPage={list.setPage} nothing={nothing} />
          </div>
        </>
      )}
      {/* Outside the rows: a refresh may take the one it was asked from to the next page. */}
      {asked && (
        <RestoreDialog
          artifact={view}
          version={asked}
          open={open}
          onOpenChange={setOpen}
          finalFocus={finalFocus}
        />
      )}
    </div>
  );
}

/** Of what was never published; when that is not `known`, only the way to its page. */
function NoHistory({ view: { kind, slug }, known }: { view: ArtifactView; known: boolean }) {
  const open = (
    <Link
      to={artifactUrl(kind, slug)}
      className={cn(buttonVariants({ variant: 'outline' }), 'self-start')}
    >
      {kindText(kind).openOne}
    </Link>
  );
  return known ? <EmptyState title={t.empty} action={open} /> : open;
}

/** `/skills/:slug/history` and `/subagents/:slug/history`: published versions, newest first. */
export function HistoryPage({ kind }: { kind: ArtifactKind }) {
  const { slug = '' } = useParams();
  return (
    // Another artifact is another page: its versions are not the ones that are ticked.
    <ArtifactGate key={`${kind}/${slug}`} kind={kind} slug={slug}>
      {(view, { known }) => (
        <ArtifactFrame view={view} shown={view.current} old={false} tab="history">
          {isPublished(view) ? <Versions view={view} /> : <NoHistory view={view} known={known} />}
        </ArtifactFrame>
      )}
    </ArtifactGate>
  );
}
