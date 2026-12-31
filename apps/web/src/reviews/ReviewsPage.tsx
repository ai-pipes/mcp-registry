import { ArtifactKind } from '@mcp/contracts';
import { useRef } from 'react';
import { useReviews } from '@/api/artifacts.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { ListFilters } from '@/components/ListFilters.tsx';
import { ListPager } from '@/components/ListPager.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { CARD } from '@/components/Panel.tsx';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { paginate, useListState } from '@/lib/listState.ts';
import { LOCALE } from '@/lib/locale.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { ReviewRow } from './ReviewRow.tsx';
import { CHANGES, filterReviews } from './reviewState.ts';

const t = strings.reviews;
const TYPES = ArtifactKind.options;

/** `/reviews`: the versions that wait for the person's decision (the server says which). */
export function ReviewsPage() {
  const results = useRef<HTMLDivElement>(null);
  const { data, known, failure, retry, loading } = useLoaded(useReviews());
  const all = data ?? [];
  const folders = [...new Map(all.map(({ artifact: { folder } }) => [folder.slug, folder.name]))]
    .map(([value, label]) => ({ value, label }))
    .toSorted((a, b) => a.label.localeCompare(b.label, LOCALE));
  const list = useListState({
    folder: folders.map(({ value }) => value),
    change: CHANGES,
    type: TYPES,
  });
  const { folder } = list.filters;
  const change = CHANGES.find((value) => value === list.filters.change) ?? '';
  const type = TYPES.find((value) => value === list.filters.type) ?? '';
  const { rows, ...paged } = paginate(
    filterReviews(all, { q: list.q, folder, change, type }),
    list.page,
  );
  const filled = all.length > 0;
  const { nothingFound, nothingFoundHint } = strings.artifacts.list;
  const { earlierEmpty, earlierNothingFound, earlierHint } = strings.users;
  /** What is said in place of "0 versions". */
  const nothing = known ? undefined : earlierNothingFound;

  let body;
  if (loading) {
    body = (
      <div role="status">
        <span className="sr-only">{strings.common.loading}</span>
        <Skeleton className="h-64 w-full rounded-xl" />
      </div>
    );
  } else if (rows.length > 0) {
    body = (
      <ul className={CARD}>
        {rows.map((item) => (
          <ReviewRow key={item.pending.id} item={item} />
        ))}
      </ul>
    );
  } else if (filled) {
    body = (
      <EmptyState
        title={nothing ?? nothingFound}
        description={known ? nothingFoundHint : earlierHint}
        action={
          <Button
            variant="outline"
            onClick={() => {
              list.clear();
              // This button disappears: the focus stays with the list.
              results.current?.focus();
            }}
          >
            {strings.artifacts.list.clearFilters}
          </Button>
        }
      />
    );
  } else if (known) {
    body = <EmptyState title={t.empty} description={t.emptyHint} />;
  } else if (data) {
    body = <EmptyState title={earlierEmpty} description={earlierHint} />;
  }

  return (
    <div className="flex w-full flex-col gap-7">
      <PageHeader title={t.title} description={t.description} />
      {failure && (
        <ListAlert
          title={data ? strings.artifacts.list.stale : t.failed}
          message={artifactErrorText(failure)}
          {...retry}
          results={results}
        />
      )}
      {filled && (
        <ListFilters
          search={{ label: t.search, value: list.q, onChange: list.setQ }}
          filters={[
            {
              name: 'folder',
              label: t.folder,
              any: t.allFolders,
              value: folder,
              options: folders,
              onChange: (v) => list.setFilter('folder', v),
            },
            {
              name: 'change',
              label: t.change,
              any: t.allChanges,
              value: change,
              options: CHANGES.map((value) => ({ value, label: t.changes[value] })),
              onChange: (v) => list.setFilter('change', v),
            },
            {
              name: 'type',
              label: t.type,
              any: t.allTypes,
              value: type,
              options: TYPES.map((value) => ({ value, label: t.types[value] })),
              onChange: (v) => list.setFilter('type', v),
            },
          ]}
          active={list.active}
          onClear={list.clear}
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
        {filled && <ListPager {...paged} noun={t.noun} onPage={list.setPage} nothing={nothing} />}
      </div>
    </div>
  );
}
