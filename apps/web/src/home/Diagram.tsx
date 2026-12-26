import { BotIcon, PlusIcon } from 'lucide-react';
import type { ReactNode, RefObject } from 'react';
import { BrandMark } from '@/app/BrandMark.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { Monogram } from '@/components/Monogram.tsx';
import { Skeleton } from '@/components/ui/skeleton';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatShortDateTime } from '@/lib/format.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { signInTexts } from '@/tools/signIn.ts';
import type { Service, ServiceState } from '@/tools/services.ts';
import { StateLabel } from '@/tools/StateLabel.tsx';
import { daysLeft } from '@/tokens/lifetime.ts';
import type { Agent } from './overview.ts';

const t = strings.home;

/** The height of a row (`h-15`) and the gap under it (`gap-2`), in sixteenths of a rem. */
const ROW_HEIGHT = 60;
const GAP = 8;

/** Beside the lines every row is as high as the others, so that a line meets the middle of its row. */
const ROW =
  'flex min-h-15 w-full flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border border-foreground/20 bg-diagram-row py-2 pr-3.5 pl-[11px] text-left @min-[760px]:h-15 @min-[760px]:flex-nowrap @min-[760px]:py-0';
const COLUMN = 'flex min-w-0 flex-col gap-2';
/** As wide as the longest state: on a very narrow screen the button goes under it. */
const TEXTS = 'flex min-w-0 flex-[1_1_7.25rem] flex-col items-start';
const NAME = 'max-w-full leading-[1.3] font-medium wrap-anywhere @min-[760px]:truncate';
const TILE = 'grid size-9 shrink-0 place-items-center rounded-md bg-diagram-tile';

const SOLID = { className: 'stroke-foreground', strokeWidth: 1.8 };
const LINES: Record<
  ServiceState,
  { className: string; strokeWidth: number; strokeDasharray?: string } | null
> = {
  ready: SOLID,
  shared: SOLID,
  missing: { className: 'stroke-muted-foreground', strokeWidth: 1.8, strokeDasharray: '1 7' },
  expired: { className: 'stroke-warning', strokeWidth: 2, strokeDasharray: '8 7' },
  unknown: null,
};

/** From the middle of each row of a column to the middle of the drawing, where the gateway stands. */
function Lines({ rows, side }: { rows: ServiceState[]; side: 'left' | 'right' }) {
  const height = Math.max(rows.length, 1) * (ROW_HEIGHT + GAP) - GAP;
  const [row, hub] = side === 'left' ? [0, 100] : [100, 0];
  return (
    <svg
      aria-hidden
      data-slot="lines"
      viewBox={`0 0 100 ${height}`}
      preserveAspectRatio="none"
      height={`${height / 16}rem`}
      className="pointer-events-none hidden w-full fill-none @min-[760px]:block"
    >
      {rows.map((state, i) => {
        const y = i * (ROW_HEIGHT + GAP) + ROW_HEIGHT / 2;
        const line = LINES[state];
        return (
          line && (
            <path
              key={i}
              d={`M${row} ${y}C50 ${y} 50 ${height / 2} ${hub} ${height / 2}`}
              vectorEffect="non-scaling-stroke"
              strokeLinecap="round"
              {...line}
            />
          )
        );
      })}
    </svg>
  );
}

/** The name of a column in sight: with the lines the picture tells it. A list has it as its label. */
function Caption({ children }: { children: string }) {
  return (
    <p aria-hidden className="text-[0.8125rem] text-muted-foreground @min-[760px]:hidden">
      {children}
    </p>
  );
}

function RowsLoading() {
  return (
    <div role="status" className={COLUMN}>
      <span className="sr-only">{strings.common.loading}</span>
      <Skeleton className="h-15 bg-diagram-tile" />
      <Skeleton className="h-15 bg-diagram-tile" />
    </div>
  );
}

function agentDetail({ via, expiresAt, lastUsedAt }: Agent, now: Date): string {
  if (via === 'browser') return t.browserSignIn;
  if (expiresAt !== undefined) return t.tokenExpires(daysLeft(expiresAt, now));
  return lastUsedAt === null ? t.neverUsed : t.used(formatShortDateTime(lastUsedAt));
}

function AgentRow({ agent, now }: { agent: Agent; now: Date }) {
  return (
    <li className={ROW}>
      <span aria-hidden className={TILE}>
        <BotIcon className="size-4.5" />
      </span>
      <div className={TEXTS}>
        <span className={NAME} title={agent.name}>
          <VisibleText text={agent.name} />
        </span>
        <p className="text-[0.8125rem] leading-[1.3] text-muted-foreground @min-[760px]:line-clamp-2">
          {agentDetail(agent, now)}
        </p>
      </div>
    </li>
  );
}

function ServiceItem({
  service,
  heir,
  onSignIn,
}: {
  service: Service;
  heir: RefObject<HTMLElement | null>;
  onSignIn: (service: Service) => void;
}) {
  const { name, state, tools } = service;
  let end: ReactNode = null;
  if (service.authKind && (state === 'missing' || state === 'expired')) {
    const { label, aria } = signInTexts(service);
    end = (
      <HandOverButton
        className="ml-auto"
        heir={heir}
        aria-label={aria}
        onClick={() => onSignIn(service)}
      >
        {label}
      </HandOverButton>
    );
  } else if (tools?.length === 0) {
    end = <span className="text-[0.8125rem] text-muted-foreground">{strings.catalog.noTools}</span>;
  } else if (tools) {
    const count = strings.catalog.tools(tools.length);
    end = (
      <HandOverLink
        heir={heir}
        to="/catalog"
        aria-label={strings.catalog.toolsAria(count, name)}
        className="shrink-0 rounded-sm text-[0.8125rem] text-muted-foreground underline-offset-4 hover:text-foreground hover:underline"
      >
        {count}
      </HandOverLink>
    );
  }
  return (
    <li className={ROW}>
      <Monogram name={name} className="bg-diagram-tile" />
      <div className={TEXTS}>
        <span className={NAME} title={name}>
          {name}
        </span>
        <StateLabel state={state} />
      </div>
      {end}
    </li>
  );
}

/**
 * The person's agents, the gateway and their services. The lines between them say nothing that is
 * not in the rows as words, and are drawn only where the columns stand side by side.
 */
export function Diagram({
  agents,
  agentsLoading,
  services,
  servicesLoading,
  now,
  heir,
  onConnectAgent,
  onSignIn,
}: {
  agents: Agent[];
  agentsLoading: boolean;
  services: Service[];
  servicesLoading: boolean;
  now: Date;
  /** Takes the focus of what goes from the diagram. */
  heir: RefObject<HTMLElement | null>;
  onConnectAgent: () => void;
  onSignIn: (service: Service) => void;
}) {
  // The last row connects an agent that is not there yet.
  const agentLines = [...agents.map((): ServiceState => 'ready'), 'missing' as const];
  return (
    // `dark`: the colours of the kit on a background that is dark in both themes.
    <div className="dark flex flex-col gap-6 rounded-xl bg-linear-to-br from-diagram to-diagram-row p-4 text-foreground @min-[760px]:grid @min-[760px]:grid-cols-[minmax(170px,1fr)_minmax(30px,.55fr)_auto_minmax(50px,.8fr)_minmax(330px,1.7fr)] @min-[760px]:items-center @min-[760px]:gap-0 @min-[760px]:p-6 @min-[900px]:p-9">
      <div className={COLUMN}>
        <Caption>{t.agentList}</Caption>
        {agentsLoading && <RowsLoading />}
        <ul aria-label={t.agentList} className={COLUMN}>
          {!agentsLoading &&
            agents.map((agent) => <AgentRow key={agent.id} agent={agent} now={now} />)}
          <li key="connect">
            <button
              type="button"
              className={cn(ROW, 'font-medium hover:bg-diagram-tile')}
              onClick={onConnectAgent}
            >
              <span aria-hidden className={TILE}>
                <PlusIcon className="size-4.5" />
              </span>
              {strings.connectAgent.title}
            </button>
          </li>
        </ul>
      </div>
      <Lines side="left" rows={agentsLoading ? [] : agentLines} />
      <div
        aria-hidden
        className="hidden size-26 place-items-center rounded-full border border-foreground/50 bg-diagram-tile ring-8 ring-foreground/8 [--brand-text:var(--foreground)] @min-[760px]:grid"
      >
        <BrandMark className="size-12.5" />
      </div>
      <Lines side="right" rows={servicesLoading ? [] : services.map(({ state }) => state)} />
      <div className={COLUMN}>
        <Caption>{t.serviceList}</Caption>
        {servicesLoading && <RowsLoading />}
        {!servicesLoading && services.length === 0 && (
          <p className="text-muted-foreground">{t.noServicesLoaded}</p>
        )}
        {!servicesLoading && services.length > 0 && (
          <ul aria-label={t.serviceList} className={COLUMN}>
            {services.map((service) => (
              <ServiceItem key={service.slug} service={service} heir={heir} onSignIn={onSignIn} />
            ))}
          </ul>
        )}
      </div>
    </div>
  );
}
