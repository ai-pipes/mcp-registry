import type { ArtifactKind } from '@mcp/contracts';
import { PlusIcon } from 'lucide-react';
import { useRef, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import {
  useArtifactPages,
  useChoices,
  useFolders,
  useSkillSet,
  type ArtifactListQuery,
  type ListStatus,
} from '@/api/artifacts.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { ListFilters } from '@/components/ListFilters.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { CARD } from '@/components/Panel.tsx';
import { Button, buttonVariants } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { useListState } from '@/lib/listState.ts';
import { together, useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { ArtifactRow, type MySet } from './ArtifactRow.tsx';
import { artifactErrorText } from './errors.ts';
import { InstallCommand } from './InstallCommand.tsx';
import { artifactUrl, kindText } from './kinds.ts';
import { usePublishableFolders } from './rights.ts';

const t = strings.artifacts.list;

/** Besides the active ones, which an address without a state means. */
const STATES = ['archived', 'all'] as const;
const statusOf = (state: string): ListStatus => STATES.find((s) => s === state) ?? 'active';

/** The folders to choose from. The one in the address is among them, whatever the server says of it. */
function useFolderOptions(chosen: string) {
  const options = (useFolders('all').data ?? []).map(({ slug, name, status }) => ({
    value: slug,
    label: status === 'archived' ? t.archivedFolder(name) : name,
  }));
  return chosen === '' || options.some(({ value }) => value === chosen)
    ? options
    : [...options, { value: chosen, label: chosen }];
}

/** The skills that the person's agents get. Nothing is asked for in the list of subagents. */
function useMySet(kind: ArtifactKind) {
  const enabled = kind === 'skill';
  const set = useLoaded(useSkillSet({ enabled }));
  const choices = useLoaded(useChoices({ enabled }));
  const mine: MySet | undefined =
    enabled && set.data && choices.data
      ? {
          set: set.data,
          choices: choices.data,
          known: set.known !== undefined && choices.known !== undefined,
        }
      : undefined;
  return { mine, ...together(enabled ? [set, choices] : []) };
}

function List({ kind }: { kind: ArtifactKind }) {
  const [params] = useSearchParams();
  const folders = useFolderOptions(params.get('folder') ?? '');
  const list = useListState({ folder: folders.map(({ value }) => value), status: STATES });
  const q = list.q.trim();
  const { folder, status } = list.filters;
  // A search finds only what is active and published, so the state does not apply to it.
  const query: ArtifactListQuery = q ? { q, folder } : { folder, status: statusOf(status) };
  const pages = useArtifactPages(kind, query);
  const loaded = useLoaded(pages, JSON.stringify(query));
  const items = loaded.data?.pages.flatMap((page) => page.artifacts);
  const count = items?.length ?? 0;
  const none = loaded.known !== undefined && count === 0;
  // The next page failed, not the ones on the screen.
  const stuck = items !== undefined && pages.isFetchNextPageError;

  const { mine, failure: mineFailure, retry: retryMine } = useMySet(kind);
  const publishable = usePublishableFolders();
  const results = useRef<HTMLDivElement>(null);

  // What can be installed, in one text, which is equal for equal lists.
  const found = items
    ?.filter((item) => item.status === 'active' && item.version !== null)
    .map((item) => item.slug)
    .join(' ');
  const [installable, setInstallable] = useState(found);
  // Kept while another list loads: the page would jump.
  if (!loaded.loading && installable !== found) setInstallable(found);

  // The field keeps what is typed and not searched: "Clear filters" is outside it, so it begins anew.
  const [cleared, setCleared] = useState(0);

  const text = kindText(kind);
  const noun = t.noun(count, kind);
  // The state is not on the page while something is searched, so Clear leaves it.
  const clear = () => list.clear(q ? 'status' : undefined);
  const stateFilter = {
    name: 'status',
    label: t.state,
    any: t.active,
    value: status,
    options: STATES.map((value) => ({ value, label: t.states[value] })),
    onChange: (v: string) => list.setFilter('status', v),
  };

  let total = '';
  if (!q && (count > 0 || none)) {
    total = pages.hasNextPage ? t.shown(count, noun) : strings.list.count(count, noun);
  }

  return (
    <div className="flex w-full flex-col gap-7">
      <PageHeader
        title={text.title}
        description={text.description}
        actions={
          publishable.length > 0 && (
            <Link to={artifactUrl(kind, undefined, 'new')} className={buttonVariants()}>
              <PlusIcon aria-hidden />
              {text.create}
            </Link>
          )
        }
      />
      {kind === 'subagent' && installable && <InstallCommand slugs={installable.split(' ')} />}
      {mineFailure && (
        <ListAlert
          title={mine ? t.mine.stale : t.mine.failed}
          error={mineFailure}
          {...retryMine}
          results={results}
        />
      )}
      <ListFilters
        key={cleared}
        search={{
          label: t.search,
          value: list.q,
          onChange: (v) => list.submitQ(v.trim()),
          submit: t.submit,
          maxLength: 500,
        }}
        filters={[
          {
            name: 'folder',
            label: t.folder,
            any: t.allFolders,
            value: folder,
            options: folders,
            onChange: (v) => list.setFilter('folder', v),
          },
          ...(q ? [] : [stateFilter]),
        ]}
        active={list.active}
        onClear={clear}
      />
      <div
        ref={results}
        role="region"
        aria-label={strings.list.results}
        tabIndex={-1}
        // Not a control: it only holds the place, and the next Tab goes to the list.
        className="flex flex-col gap-7 outline-none"
      >
        {/* There before its text, or a screen reader may not tell it. Empty, it takes no room. */}
        <p role="status" className="text-[0.8125rem] text-muted-foreground empty:absolute">
          {q && (count > 0 || none) && t.found(count, noun)}
        </p>
        {loaded.failure && !stuck && (
          <ListAlert
            title={items ? t.stale : t.failed(text.many)}
            message={artifactErrorText(loaded.failure)}
            {...loaded.retry}
            results={results}
          />
        )}
        {loaded.loading && (
          <div role="status">
            <span className="sr-only">{strings.common.loading}</span>
            <Skeleton className="h-64 w-full rounded-xl" />
          </div>
        )}
        {items && count > 0 && (
          <ul role="list" className={CARD}>
            {items.map((item) => (
              <ArtifactRow key={item.slug} item={item} mine={mine} heir={results} />
            ))}
          </ul>
        )}
        {none &&
          (list.active ? (
            <EmptyState
              title={t.nothingFound}
              description={t.nothingFoundHint}
              action={
                <Button
                  variant="outline"
                  onClick={() => {
                    clear();
                    setCleared((n) => n + 1);
                    // This button disappears: the focus stays with the list.
                    results.current?.focus();
                  }}
                >
                  {t.clearFilters}
                </Button>
              }
            />
          ) : (
            <EmptyState title={text.empty} description={text.emptyHint} />
          ))}
        {/* By the button that asks for the page, which is also the way to try again. */}
        {stuck && (
          <ErrorAlert
            title={t.moreFailed(text.many)}
            message={artifactErrorText(loaded.failure)}
            failures={loaded.retry.failures}
          />
        )}
        <div
          className={count > 0 && !q ? 'flex min-h-8.5 flex-wrap items-center gap-2.5' : 'sr-only'}
        >
          <span role="status" className="flex-1 text-[0.8125rem] text-muted-foreground">
            {total}
          </span>
          {/* Without rows this is out of sight, and a button would take the focus there. */}
          {count > 0 && pages.hasNextPage && (
            <HandOverButton
              heir={results}
              variant="outline"
              disabled={pages.isFetchingNextPage}
              focusableWhenDisabled
              onClick={() => void pages.fetchNextPage()}
            >
              {t.more}
            </HandOverButton>
          )}
        </div>
      </div>
    </div>
  );
}

/**
 * `/skills` and `/subagents`: `?q=&status=&folder=` drive the request. The list comes a page at a
 * time, "Show more" adds the next one; a search is one page.
 */
export function ArtifactListPage({ kind }: { kind: ArtifactKind }) {
  // The router keeps the page between the two addresses: each list begins anew.
  return <List key={kind} kind={kind} />;
}
