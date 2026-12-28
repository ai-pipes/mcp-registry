import { ChevronLeftIcon, ChevronRightIcon } from 'lucide-react';
import { Button } from '@/components/ui/button';
import type { Paged } from '@/lib/listState.ts';
import { strings } from '@/strings.ts';

export interface ListPagerProps extends Omit<Paged<unknown>, 'rows'> {
  /** The word for `n` rows: 1 server, 6 servers. */
  noun: (n: number) => string;
  onPage: (n: number) => void;
  /** The status without rows, when the page cannot say that there are 0. */
  nothing?: string | undefined;
  /** The name of the buttons, when a page has several lists. */
  label?: string;
}

/**
 * Under a list: how many rows there are, and the pages when they do not fit on one. Keep it
 * mounted, in the same place, when nothing is found: a screen reader announces a change of its
 * status, not a status that comes or goes. Without rows only a screen reader gets it.
 */
export function ListPager({
  page,
  pages,
  from,
  to,
  total,
  noun,
  onPage,
  nothing,
  label = strings.list.pages,
}: ListPagerProps) {
  const count = (total === 0 && nothing) || strings.list.count(total, noun(total));
  return (
    <div className={total === 0 ? 'sr-only' : 'flex min-h-8.5 flex-wrap items-center gap-2.5'}>
      <span role="status" className="flex-1 text-[0.8125rem] text-muted-foreground">
        {pages > 1 ? strings.list.range(from, to, total) : count}
      </span>
      {pages > 1 && (
        // On the first and the last page a button goes off under the finger: it keeps the focus.
        <nav aria-label={label} className="flex gap-2.5">
          <Button
            variant="outline"
            size="sm"
            disabled={page <= 1}
            focusableWhenDisabled
            onClick={() => onPage(page - 1)}
          >
            <ChevronLeftIcon aria-hidden />
            {strings.list.previous}
          </Button>
          <Button
            variant="outline"
            size="sm"
            disabled={page >= pages}
            focusableWhenDisabled
            onClick={() => onPage(page + 1)}
          >
            {strings.list.next}
            <ChevronRightIcon aria-hidden />
          </Button>
        </nav>
      )}
    </div>
  );
}
