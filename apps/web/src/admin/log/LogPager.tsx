import { ChevronLeftIcon, ChevronRightIcon } from 'lucide-react';
import { Button } from '@/components/ui/button';
import { strings } from '@/strings.ts';

const t = strings.log;

interface LogPagerProps {
  /** From 1, the newest. */
  page: number;
  /** The rows on this page; undefined while it is not known, and then nothing is said. */
  count: number | undefined;
  hasOlder: boolean;
  onNewer: () => void;
  onOlder: () => void;
}

/**
 * Under a log, which has no total: how many records there are when they fit on one page, else its
 * number. Keep it mounted while the log loads and when nothing is found, as `ListPager`.
 */
export function LogPager({ page, count, hasOlder, onNewer, onOlder }: LogPagerProps) {
  const single = page === 1 && !hasOlder;
  return (
    <div className={single && !count ? 'sr-only' : 'flex min-h-8.5 flex-wrap items-center gap-2.5'}>
      <span role="status" className="flex-1 text-[0.8125rem] text-muted-foreground">
        {!single ? t.page(page) : count !== undefined && t.records(count)}
      </span>
      {!single && (
        // On the first and the last page a button goes off under the finger: it keeps the focus.
        <nav aria-label={strings.list.pages} className="flex gap-2.5">
          <Button
            variant="outline"
            size="sm"
            disabled={page === 1}
            focusableWhenDisabled
            onClick={onNewer}
          >
            <ChevronLeftIcon aria-hidden />
            {t.newer}
          </Button>
          <Button
            variant="outline"
            size="sm"
            disabled={!hasOlder}
            focusableWhenDisabled
            onClick={onOlder}
          >
            {t.older}
            <ChevronRightIcon aria-hidden />
          </Button>
        </nav>
      )}
    </div>
  );
}
