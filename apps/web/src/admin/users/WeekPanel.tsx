import type { UserSummary } from '@mcp/contracts';
import { useRef } from 'react';
import { useCallsSummary } from '@/api/queries.ts';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { NARROW_PANEL_ALERT, Panel, PanelLoading } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { buttonVariants } from '@/components/ui/button';
import { formatCount } from '@/lib/count.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';

const t = strings.users.week;
const w = strings.week;

/** The server names at most this many callers: past them, one who is not named may have called. */
const MOST_CALLERS = 5000;

function Figure({ value, label }: { value: number; label: string }) {
  return (
    <p>
      <span className="block text-[1.625rem] leading-tight tabular-nums">{formatCount(value)}</span>{' '}
      <span className="text-[0.8125rem] text-muted-foreground">{label}</span>
    </p>
  );
}

/** The calls of one person or service account in the last seven days, and the ways to its logs. */
export function WeekPanel({ user }: { user: UserSummary }) {
  const panel = useRef<HTMLElement>(null);
  const summary = useLoaded(useCallsSummary());
  const { data } = summary;
  const known = summary.known !== undefined;
  const caller = data?.callers.find(({ userId }) => userId === user.id);
  const cut = data !== undefined && data.callers.length >= MOST_CALLERS;
  const noCalls = known && !caller && !cut;
  // Undefined when that is not known. An earlier answer does not say that nothing failed since.
  let failed: number | undefined;
  if (noCalls) failed = 0;
  else if (caller && (known || caller.failed > 0)) ({ failed } = caller);

  const link = (to: string, text: string) => (
    <HandOverLink
      heir={panel}
      to={to}
      className={buttonVariants({ variant: 'outline', size: 'sm' })}
    >
      {text}
    </HandOverLink>
  );
  const calls = `/admin/calls?user=${encodeURIComponent(user.id)}&time=7d`;
  return (
    <Panel ref={panel} heir={panel} title={w.title}>
      <PartAlert
        part={summary}
        failed={strings.overview.week.failed}
        stale={strings.overview.week.stale}
        heir={panel}
        className={NARROW_PANEL_ALERT}
      />
      {summary.loading && <PanelLoading />}
      <div className="flex flex-col gap-3.5 px-4 pb-5 md:px-6">
        {caller && (
          <div className="flex flex-wrap gap-x-7 gap-y-2">
            <Figure value={caller.calls} label={w.calls(caller.calls)} />
            {failed !== undefined && <Figure value={failed} label={w.didNotWork} />}
          </div>
        )}
        {noCalls && <p className="text-muted-foreground">{t.none}</p>}
        <div className="flex flex-wrap gap-2.5">
          {link(calls, t.calls)}
          {!summary.loading && failed !== 0 && link(`${calls}&outcome=failed`, t.didNotWork)}
          {/* A service account never signs in, but its tokens can change skills. */}
          {link(
            `/admin/audit?actor=${encodeURIComponent(user.id)}&time=7d`,
            user.kind === 'service' ? t.changes : t.changesAndSignIns,
          )}
        </div>
      </div>
    </Panel>
  );
}
