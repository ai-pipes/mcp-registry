import type { UsageResponse } from '@mcp/contracts';
import { useId, useRef, type RefObject } from 'react';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { Skeleton } from '@/components/ui/skeleton';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatBrief, formatCount } from '@/lib/count.ts';
import { formatWeekday } from '@/lib/format.ts';
import type { Loaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import type { Service } from '@/tools/services.ts';
import { mainReason } from './overview.ts';
import { CARD, PANEL_ALERT, PANEL_TITLE, PanelEmpty, PanelLoading, Part } from './Panel.tsx';
import { PartAlert } from './PartAlert.tsx';
import { bar, mostUsed, totals } from './usage.ts';

const t = strings.home.week;

const CELL = 'min-w-0 px-4 py-4 md:p-6';

function Figure({ value, label }: { value: number; label: string }) {
  return (
    <p>
      <strong className="block text-[2.75rem] leading-[1.05] font-light tracking-[-0.04em] tabular-nums">
        {formatCount(value)}
      </strong>{' '}
      <span className="text-muted-foreground">{label}</span>
    </p>
  );
}

function reasonText(usage: UsageResponse, services: Service[], failed: number): string | null {
  const reason = mainReason(usage, services);
  if (!reason) return null;
  if (reason.kind === 'timeout') return t.timeout(reason.count, failed);
  const { service, count } = reason;
  const text = service.state === 'expired' ? t.signInExpired : t.signInMissing;
  return text(count, failed, service.name);
}

/** The picture of a day is for the eye; the same is there as a sentence. */
function Days({ days }: { days: UsageResponse['days'] }) {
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

function Share({ calls, most }: { calls: number; most: number }) {
  return (
    <svg aria-hidden width="100%" height={8} className="rounded-sm">
      <rect width="100%" height={8} rx={4} className="fill-muted" />
      <rect
        width={`${Math.max(3, (100 * calls) / most).toFixed(1)}%`}
        height={8}
        rx={4}
        className="fill-brand-text"
      />
    </svg>
  );
}

const USED_TITLE = 'mb-2.5 font-semibold';
const USED_ROW = 'col-span-3 grid grid-cols-subgrid items-center';

function MostUsed({
  usage,
  services,
  heir,
}: {
  usage: UsageResponse;
  services: Service[];
  heir: RefObject<HTMLElement | null>;
}) {
  const id = useId();
  const { top, others } = mostUsed(usage, services);
  const most = Math.max(others, ...top.map(({ calls }) => calls));
  return (
    <div className={CELL}>
      <h3 id={id} className={USED_TITLE}>
        {t.mostUsed}
      </h3>
      <ul
        role="list"
        aria-labelledby={id}
        className="grid grid-cols-[minmax(0,6.5rem)_minmax(0,1fr)_minmax(2.5rem,auto)] gap-x-3 gap-y-1"
      >
        {top.map(({ service: { slug, name }, calls }) => (
          <li key={slug} className={USED_ROW}>
            <HandOverLink
              heir={heir}
              to={`/catalog?${new URLSearchParams({ q: slug })}`}
              aria-label={t.usedAria(name, calls)}
              className={cn(USED_ROW, 'group rounded-sm py-1.5')}
            >
              <span title={name} className="truncate group-hover:underline">
                <VisibleText text={name} />
              </span>
              <Share calls={calls} most={most} />
              <span className="text-right tabular-nums">{formatCount(calls)}</span>
            </HandOverLink>
          </li>
        ))}
        {others > 0 && (
          <li className={cn(USED_ROW, 'py-1.5')}>
            <span className="text-muted-foreground">{t.others}</span>
            <Share calls={others} most={most} />
            <span className="relative text-right tabular-nums">
              {formatCount(others)}
              <span className="sr-only"> {t.calls(others)}</span>
            </span>
          </li>
        )}
      </ul>
    </div>
  );
}

/** What the person's agents did in the last seven days. */
export function Week({
  usage,
  services,
  knownServices,
  servicesLoading,
  quiet,
  page,
}: {
  usage: Loaded<UsageResponse>;
  /** Undefined while the catalog is not there: nobody can tell then which service is used most. */
  services: Service[] | undefined;
  /** Those whose sign-in may be named as a reason: empty while that is not known. */
  knownServices: Service[];
  servicesLoading: boolean;
  /** Nothing is shown while there are no calls and no failure to tell. */
  quiet: boolean;
  /** Takes the focus when this part goes. */
  page: RefObject<HTMLElement | null>;
}) {
  const part = useRef<HTMLElement>(null);
  const id = useId();
  const { calls, failed } = usage.data ? totals(usage.data) : { calls: 0, failed: 0 };
  // An empty week is told in words.
  const filled = calls > 0 ? usage.data : undefined;
  if (quiet && !usage.failure && !filled) return null;
  const title = (
    <h2 id={id} className={PANEL_TITLE}>
      {t.title}
    </h2>
  );
  let content;
  if (filled) {
    const reason = reasonText(filled, knownServices, failed);
    content = (
      <div className="grid @min-[760px]:grid-cols-2 @min-[1020px]:grid-cols-[minmax(210px,.8fr)_minmax(300px,1.35fr)_minmax(250px,1.1fr)]">
        <div className={cn(CELL, 'flex flex-col gap-4')}>
          {title}
          <div className="flex flex-wrap gap-x-8.5 gap-y-2.5">
            <Figure value={calls} label={t.byAgents(calls)} />
            <Figure value={failed} label={t.didNotWork} />
          </div>
          {reason !== null && (
            <p className="text-[0.8125rem] text-muted-foreground">
              <VisibleText text={reason} />
            </p>
          )}
        </div>
        <Days days={filled.days} />
        {services && <MostUsed usage={filled} services={services} heir={part} />}
        {!services && servicesLoading && (
          <div role="status" className={CELL}>
            <span className="sr-only">{strings.common.loading}</span>
            <Skeleton className="h-28 w-full" />
          </div>
        )}
        {!services && !servicesLoading && (
          <div className={CELL}>
            <h3 className={USED_TITLE}>{t.mostUsed}</h3>
            <p className="text-[0.8125rem] text-muted-foreground">{t.mostUsedUnknown}</p>
          </div>
        )}
      </div>
    );
  } else if (usage.loading) {
    content = <PanelLoading />;
  } else if (usage.known) {
    content = <PanelEmpty title={t.empty} hint={t.emptyHint} />;
  }
  return (
    <Part ref={part} heir={page} aria-labelledby={id} className={CARD}>
      {!filled && <div className="px-4 py-5 md:px-6">{title}</div>}
      <PartAlert
        part={usage}
        failed={t.failed}
        stale={t.stale}
        heir={part}
        // Above the title of a filled card: beside it there is no room.
        className={filled ? 'mx-4 mt-4 w-auto md:mx-6 md:mt-6' : PANEL_ALERT}
      />
      {content}
    </Part>
  );
}
