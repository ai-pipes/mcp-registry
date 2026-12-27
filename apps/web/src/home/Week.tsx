import type { UsageResponse } from '@mcp/contracts';
import { useId, useRef, type RefObject } from 'react';
import { totals } from '@/components/calls/bar.ts';
import { CELL, Days, GRID } from '@/components/calls/Days.tsx';
import { Figure } from '@/components/calls/Figure.tsx';
import { Share } from '@/components/calls/Share.tsx';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import {
  CARD,
  PANEL_ALERT,
  PANEL_TITLE,
  PanelEmpty,
  PanelLoading,
  Part,
} from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { Skeleton } from '@/components/ui/skeleton';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatCount } from '@/lib/count.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import type { Loaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import type { Service } from '@/tools/services.ts';
import { mainReason } from './overview.ts';
import { mostUsed } from './usage.ts';

const t = strings.home.week;
const w = strings.week;

function reasonText(usage: UsageResponse, services: Service[], failed: number): string | null {
  const reason = mainReason(usage, services);
  if (!reason) return null;
  if (reason.kind === 'timeout') return t.timeout(reason.count, failed);
  const { service, count } = reason;
  const text = service.state === 'expired' ? t.signInExpired : t.signInMissing;
  return text(count, failed, service.name);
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
              aria-label={t.usedAria(visibleText(name), calls)}
              className={cn(USED_ROW, 'group rounded-sm py-1.5')}
            >
              <span title={visibleText(name)} className="truncate group-hover:underline">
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
              <span className="sr-only"> {w.calls(others)}</span>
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
      {w.title}
    </h2>
  );
  let content;
  if (filled) {
    const reason = reasonText(filled, knownServices, failed);
    content = (
      <div className={GRID}>
        <div className={cn(CELL, 'flex flex-col gap-4')}>
          {title}
          <div className="flex flex-wrap gap-x-8.5 gap-y-2.5">
            <Figure value={calls} label={t.byAgents(calls)} />
            <Figure value={failed} label={w.didNotWork} />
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
