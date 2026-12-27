import type { UsageResponse } from '@mcp/contracts';
import { formatBrief } from '@/lib/count.ts';
import { formatWeekday } from '@/lib/format.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { bar } from './bar.ts';

const t = strings.week;

/** A week in a card, in a `@container`: the numbers, the days beside or under them, a list. */
export const GRID =
  'grid @min-[760px]:grid-cols-2 @min-[1020px]:grid-cols-[minmax(210px,.8fr)_minmax(300px,1.35fr)_minmax(250px,1.1fr)]';
export const CELL = 'min-w-0 px-4 py-4 md:p-6';

/** The picture of a day is for the eye; the same is there as a sentence. */
export function Days({ days }: { days: UsageResponse['days'] }) {
  const most = Math.max(...days.map(({ calls }) => calls));
  return (
    <ul
      role="list"
      aria-label={t.days}
      className={cn(
        CELL,
        // "Today" is the widest: a very narrow screen has just the room for it.
        'max-[380px]:gap-0.5 max-[380px]:text-xs',
        'grid grid-cols-7 items-end self-end gap-1.75 text-center text-[0.8125rem] md:gap-2.5',
        '@min-[760px]:col-start-2 @min-[760px]:row-span-2 @min-[760px]:row-start-1 @min-[1020px]:row-span-1',
      )}
    >
      {days.map(({ day, calls, failed }, i) => {
        const today = i === days.length - 1;
        const { good, bad, height } = bar({ calls, failed }, most);
        return (
          <li key={day} className="relative flex min-w-0 flex-col items-center gap-1.5">
            <span className="sr-only">
              {t.day(today ? t.today : formatWeekday(day, 'long'), calls, failed)}
            </span>
            <span aria-hidden className="tabular-nums">
              {formatBrief(calls)}
            </span>
            {height > 0 && (
              <svg
                aria-hidden
                width="100%"
                height={height}
                className="max-w-9.5 overflow-hidden rounded-t-[6px] rounded-b-[3px]"
              >
                <rect width="100%" height={good} className="fill-brand-text" />
                <rect width="100%" height={bad} y={height - bad} className="fill-destructive" />
              </svg>
            )}
            <span aria-hidden className="text-muted-foreground">
              {today ? t.today : formatWeekday(day, 'short')}
            </span>
          </li>
        );
      })}
    </ul>
  );
}
