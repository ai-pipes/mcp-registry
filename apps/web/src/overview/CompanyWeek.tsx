import type { CallsSummary } from '@mcp/contracts';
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
import { formatCount } from '@/lib/count.ts';
import type { Loaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const t = strings.overview.week;
const w = strings.week;

/** Reasons that are named; the rest is one number. */
const NAMED = 5;

const REASON = 'grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-0.75 py-1.5';

function Reason({ name, calls, most }: { name: string; calls: number; most: number }) {
  return (
    <>
      <span className="group-hover:underline">{name}</span>
      <span className="text-right tabular-nums">{formatCount(calls)}</span>
      <span className="col-span-full flex">
        <Share calls={calls} failed={calls} most={most} />
      </span>
    </>
  );
}

function Reasons({
  outcomes,
  heir,
}: {
  outcomes: CallsSummary['outcomes'];
  heir: RefObject<HTMLElement | null>;
}) {
  const id = useId();
  const named = outcomes.slice(0, NAMED);
  const others = outcomes.slice(NAMED).reduce((sum, { calls }) => sum + calls, 0);
  const most = Math.max(others, ...named.map(({ calls }) => calls));
  return (
    <div className={CELL}>
      <h3 id={id} className="mb-2.5 font-semibold">
        {t.why}
      </h3>
      {outcomes.length === 0 ? (
        <p className="text-muted-foreground">{t.allWorked}</p>
      ) : (
        <ul role="list" aria-labelledby={id}>
          {named.map(({ outcome, calls }) => {
            const name = strings.calls.outcome[outcome] ?? outcome;
            return (
              <li key={outcome}>
                <HandOverLink
                  heir={heir}
                  to={`/admin/calls?${new URLSearchParams({ outcome, time: '7d' })}`}
                  aria-label={t.whyAria(name, calls)}
                  className={cn(REASON, 'group rounded-sm')}
                >
                  <Reason name={name} calls={calls} most={most} />
                </HandOverLink>
              </li>
            );
          })}
          {others > 0 && (
            <li className={cn(REASON, 'text-muted-foreground')}>
              <Reason name={t.otherReasons} calls={others} most={most} />
            </li>
          )}
        </ul>
      )}
    </div>
  );
}

/** What everybody's agents did in the last seven days. */
export function CompanyWeek({
  summary,
  people,
  page,
}: {
  summary: Loaded<CallsSummary>;
  /** Undefined while it is not known who there is. */
  people: { using: number; of: number } | undefined;
  /** Takes the focus when this part goes. */
  page: RefObject<HTMLElement | null>;
}) {
  const part = useRef<HTMLElement>(null);
  const id = useId();
  const { calls, failed } = summary.data ? totals(summary.data) : { calls: 0, failed: 0 };
  // An empty week is told in words.
  const filled = calls > 0 ? summary.data : undefined;
  const title = (
    <h2 id={id} className={PANEL_TITLE}>
      {w.title}
    </h2>
  );
  let content;
  if (filled) {
    content = (
      <div className={GRID}>
        <div className={cn(CELL, 'flex flex-col gap-4')}>
          {title}
          <div className="flex flex-wrap gap-x-8.5 gap-y-2.5">
            <Figure value={calls} label={w.calls(calls)} />
            <Figure value={failed} label={w.didNotWork} />
            {people && <Figure value={people.using} label={t.ofPeople(people.of)} />}
          </div>
        </div>
        <Days days={filled.days} />
        <Reasons outcomes={filled.outcomes} heir={part} />
      </div>
    );
  } else if (summary.loading) {
    content = <PanelLoading />;
  } else if (summary.known) {
    content = <PanelEmpty title={t.empty} hint={t.emptyHint} />;
  }
  return (
    <Part ref={part} heir={page} aria-labelledby={id} className={CARD}>
      {!filled && <div className="px-4 py-5 md:px-6">{title}</div>}
      <PartAlert
        part={summary}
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
