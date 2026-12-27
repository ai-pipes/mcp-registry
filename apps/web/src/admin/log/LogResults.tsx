import type { ReactNode, RefObject } from 'react';
import { EmptyState } from '@/components/EmptyState.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { strings } from '@/strings.ts';
import { LogPager } from './LogPager.tsx';
import type { LogPages } from './useLogPages.ts';

const t = strings.log;

interface LogResultsProps<T> {
  log: LogPages<T>;
  /** The region itself: it takes the focus of what goes from the page. */
  results: RefObject<HTMLDivElement | null>;
  /** Whether something is chosen in the filters, and how to undo it. */
  active: boolean;
  onClear: () => void;
  texts: {
    failed: string;
    stale: string;
    empty: string;
    emptyHint: string;
    nothingFoundHint: string;
  };
  /** The table. There is none without rows. */
  children: (rows: T[]) => ReactNode;
}

/** All of a log's page under its filters: the rows or why there are none, and the pages. */
export function LogResults<T>({
  log: { loaded, rows, stuck, ...pages },
  results,
  active,
  onClear,
  texts,
  children,
}: LogResultsProps<T>) {
  // An earlier answer without records says nothing of now.
  const empty = loaded.known?.length === 0;
  return (
    <div
      ref={results}
      role="region"
      aria-label={strings.list.results}
      tabIndex={-1}
      // Not a control: it only holds the place, and the next Tab goes to the list.
      className="flex flex-col gap-7 outline-none"
    >
      {!stuck && (
        <PartAlert part={loaded} failed={texts.failed} stale={texts.stale} heir={results} />
      )}
      {loaded.loading && (
        <div role="status">
          <span className="sr-only">{strings.common.loading}</span>
          <Skeleton className="h-64 w-full rounded-xl" />
        </div>
      )}
      {rows && rows.length > 0 && children(rows)}
      {empty &&
        (active ? (
          <EmptyState
            title={t.nothingFound}
            description={texts.nothingFoundHint}
            action={
              <Button
                variant="outline"
                onClick={() => {
                  onClear();
                  // This button disappears: the focus stays with the list.
                  results.current?.focus();
                }}
              >
                {t.clearFilters}
              </Button>
            }
          />
        ) : (
          <EmptyState title={texts.empty} description={texts.emptyHint} />
        ))}
      {/* By the buttons that turn the page: above the list nobody would see it. */}
      {stuck && (
        <PartAlert part={loaded} failed={texts.failed} stale={t.pageFailed} heir={results} />
      )}
      <LogPager
        page={pages.page}
        count={empty ? 0 : rows?.length || undefined}
        hasOlder={pages.hasOlder}
        onNewer={pages.newer}
        onOlder={pages.older}
      />
    </div>
  );
}
