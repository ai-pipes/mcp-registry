import type { SkillSetChoices, SkillSetEntry } from '@mcp/contracts';
import { FolderIcon, LibraryIcon, LockIcon } from 'lucide-react';
import { useRef, type RefObject } from 'react';
import { Link } from 'react-router';
import { useChoices, useSkillSet } from '@/api/artifacts.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { artifactUrl } from '@/artifacts/kinds.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { Held, ItemRow } from '@/components/ItemRow.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { ListFilters } from '@/components/ListFilters.tsx';
import { ListPager } from '@/components/ListPager.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { CARD } from '@/components/Panel.tsx';
import { Button, buttonVariants } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { VisibleText } from '@/components/VisibleText.tsx';
import { visibleText } from '@/lib/hiddenText.ts';
import { paginate, useListState } from '@/lib/listState.ts';
import { together, useLoaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { FollowedFolders, RemovedSkills } from './MySkillsPanels.tsx';
import { reasonsOf, removable, type Reason } from './reasons.ts';
import { useMySkill } from './useMySkill.ts';

const t = strings.skillSet.page;
const list = strings.artifacts.list;

const FROM: readonly Reason[] = ['required', 'given', 'added', 'folder'];

function BrowseSkills({ variant }: { variant: 'default' | 'outline' }) {
  return (
    <Link to={artifactUrl('skill')} className={buttonVariants({ variant })}>
      <LibraryIcon aria-hidden />
      {t.browse}
    </Link>
  );
}

/** Why the agents get the skill, every reason, and what the person can do about it. */
function Why({
  entry: { slug, name, folder },
  reasons,
  heir,
}: {
  entry: SkillSetEntry;
  reasons: Reason[];
  heir: RefObject<HTMLElement | null>;
}) {
  const { remove, undoAdding, busy } = useMySkill();
  const shown = visibleText(name);
  const button = { heir, variant: 'ghost', disabled: busy, focusableWhenDisabled: true } as const;
  const own = 'flex flex-wrap items-center gap-x-3.5 gap-y-1 md:justify-end';
  const small = 'text-[0.8125rem] text-muted-foreground';
  return (
    <div className="flex flex-col gap-1 md:items-end">
      {reasons.includes('required') && <Held icon={LockIcon}>{t.reasons.required}</Held>}
      {reasons.includes('folder') && (
        <Held icon={FolderIcon}>
          <VisibleText text={list.mine.from(folder.name)} />
        </Held>
      )}
      {removable(reasons) ? (
        <div className={own}>
          <span className={small}>
            {reasons.includes('added') ? t.reasons.added : t.reasons.given}
          </span>
          <HandOverButton
            {...button}
            aria-label={list.mine.removeAria(shown)}
            onClick={() => void remove(slug)}
          >
            {list.mine.remove}
          </HandOverButton>
        </div>
      ) : (
        reasons.includes('added') && (
          <div className={own}>
            <span className={small}>{t.alsoAdded}</span>
            <HandOverButton
              {...button}
              aria-label={t.undoAddingAria(shown)}
              onClick={() => void undoAdding(slug)}
            >
              {t.undoAdding}
            </HandOverButton>
          </div>
        )
      )}
    </div>
  );
}

/** The skills of the set that match the search and the reason; without the choices no reason is known. */
function filterSet(
  set: SkillSetEntry[],
  choices: SkillSetChoices | undefined,
  known: boolean,
  f: { q: string; from: string },
) {
  const q = f.q.trim().toLowerCase();
  return set
    .map((entry) => ({ entry, reasons: choices && reasonsOf(entry, choices, known) }))
    .filter(
      ({ entry, reasons }) =>
        [entry.name, entry.description].some((text) => text.toLowerCase().includes(q)) &&
        (f.from === '' || reasons?.some((reason) => reason === f.from)),
    );
}

/** `/my-skills`: what the person's agents get by themselves and why, and the person's own choices. */
export function MySkillsPage() {
  const page = useRef<HTMLDivElement>(null);
  const results = useRef<HTMLDivElement>(null);
  const set = useLoaded(useSkillSet());
  const choices = useLoaded(useChoices());
  const { failure, retry } = together([set, choices]);
  const state = useListState({ from: choices.data ? FROM : [] });
  const { from } = state.filters;

  // The choices come with the set. Once an attempt has failed, the set does not wait for the next.
  const waiting = set.loading || (set.data !== undefined && choices.loading && !choices.retrying);
  const data = waiting ? undefined : set.data;
  const bothKnown = set.known !== undefined && choices.known !== undefined;
  const { rows, ...paged } = paginate(
    filterSet(data ?? [], choices.data, bothKnown, { q: state.q, from }),
    state.page,
  );
  const known = set.known !== undefined && (from === '' || choices.known !== undefined);
  const filled = data !== undefined && data.length > 0;
  const empty = data?.length === 0 && set.known !== undefined;

  let title: string = t.stale;
  if (!set.data) title = t.failed;
  else if (!choices.data) title = t.choicesFailed;

  /** What the status under the list says in place of "0 skills". */
  const nothing = known ? undefined : strings.users.earlierNothingFound;
  let body;
  if (waiting) {
    body = (
      <div role="status">
        <span className="sr-only">{strings.common.loading}</span>
        <Skeleton className="h-64 w-full rounded-xl" />
      </div>
    );
  } else if (empty) {
    body = (
      <EmptyState
        title={t.empty}
        description={t.emptyHint}
        action={<BrowseSkills variant="default" />}
      />
    );
  } else if (rows.length > 0) {
    body = (
      <ul role="list" className={CARD}>
        {rows.map(({ entry, reasons }) => (
          <ItemRow
            key={entry.slug}
            to={artifactUrl('skill', entry.slug)}
            name={entry.name}
            description={entry.description}
            facts={
              <>
                <span>
                  <VisibleText text={entry.folder.name} />
                </span>
                <span>{list.version(entry.version)}</span>
              </>
            }
          >
            {reasons && reasons.length > 0 && (
              <Why entry={entry} reasons={reasons} heir={results} />
            )}
          </ItemRow>
        ))}
      </ul>
    );
  } else if (filled) {
    body = (
      <EmptyState
        title={nothing ?? list.nothingFound}
        description={known ? list.nothingFoundHint : strings.users.earlierHint}
        action={
          <Button
            variant="outline"
            onClick={() => {
              state.clear();
              // This button disappears: the focus stays with the list.
              results.current?.focus();
            }}
          >
            {list.clearFilters}
          </Button>
        }
      />
    );
  } else if (data) {
    const { earlierEmpty, earlierHint } = strings.users;
    body = <EmptyState title={earlierEmpty} description={earlierHint} />;
  }

  const fromFilter = {
    name: 'from',
    label: t.from,
    any: t.fromAnywhere,
    value: from,
    options: FROM.map((value) => ({ value, label: t.fromOptions[value] })),
    onChange: (v: string) => state.setFilter('from', v),
  };
  return (
    <div ref={page} tabIndex={-1} className="flex w-full flex-col gap-7 outline-none">
      <PageHeader
        title={t.title}
        description={t.description}
        // The empty state has the same link.
        actions={!empty && <BrowseSkills variant="outline" />}
      />
      {failure && (
        <ListAlert title={title} message={artifactErrorText(failure)} {...retry} results={page} />
      )}
      <div
        className={cn(
          'grid items-start gap-6',
          choices.data && set.data && 'lg:grid-cols-[minmax(0,1fr)_19.5rem]',
        )}
      >
        {(waiting || set.data) && (
          <div className="flex min-w-0 flex-col gap-4">
            {filled && (
              <ListFilters
                search={{ label: t.search, value: state.q, onChange: state.setQ }}
                filters={choices.data ? [fromFilter] : []}
                active={state.active}
                onClear={state.clear}
              />
            )}
            <div
              ref={results}
              role="region"
              aria-label={strings.list.results}
              tabIndex={-1}
              // Not a control: it only holds the place, and the next Tab goes to the list.
              className="flex flex-col gap-7 outline-none"
            >
              {body}
              {filled && (
                <ListPager
                  {...paged}
                  noun={(n) => list.noun(n, 'skill')}
                  onPage={state.setPage}
                  nothing={nothing}
                />
              )}
            </div>
          </div>
        )}
        {choices.data && !waiting && (
          <div className="flex min-w-0 flex-col gap-4">
            <FollowedFolders
              followed={choices.data.folders}
              set={set.data}
              known={choices.known !== undefined}
              heir={page}
            />
            {set.data && (
              <RemovedSkills set={set.data} choices={choices.data} known={bothKnown} heir={page} />
            )}
          </div>
        )}
      </div>
    </div>
  );
}
