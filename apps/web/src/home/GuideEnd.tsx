import type { UsageResponse } from '@mcp/contracts';
import { BotIcon, CheckIcon, LibraryIcon, WrenchIcon } from 'lucide-react';
import { useId, useRef, type ReactNode, type RefObject } from 'react';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { Button, buttonVariants } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import type { Service } from '@/tools/services.ts';
import { mainReason } from './overview.ts';
import { CARD, PANEL_ROW, PANEL_TITLE, Part } from './Panel.tsx';
import { totals } from './usage.ts';

const t = strings.home.guide.end;
const SMALL = { variant: 'outline', size: 'sm' } as const;

/** Why the calls failed, when it is the same for all of them. */
function whyFailed(usage: UsageResponse, services: Service[]): string | undefined {
  const reason = mainReason(usage, services);
  if (reason?.count !== totals(usage).failed) return undefined;
  if (reason.kind === 'timeout') return t.why.timeout;
  const { name, state } = reason.service;
  return state === 'expired' ? t.why.expired(name) : t.why.missing(name);
}

/**
 * What is known of the first call. The statistics do not say which agent made it, so one is named
 * only when there is no other; the same goes for the service.
 */
export function firstCall(
  usage: UsageResponse | undefined,
  agents: string[],
  services: Service[],
): { title: string; text: string } {
  const agent = agents.length === 1 ? agents[0]! : t.yourAgent;
  const { calls, failed } = usage ? totals(usage) : { calls: 0, failed: 0 };
  const called = usage?.servers.filter((s) => s.calls > 0) ?? [];
  const service =
    called.length === 1 ? services.find(({ slug }) => slug === called[0]!.server) : undefined;
  const first = t.firstCall(agent, service?.name);
  if (usage && calls > 0 && failed === calls) {
    return {
      title: t.connected,
      text: `${first} ${t.failed(calls, whyFailed(usage, services))}`,
    };
  }
  return { title: calls > failed ? t.works : t.connected, text: first };
}

function Tip({
  icon,
  title,
  hint,
  action,
}: {
  icon: ReactNode;
  title: string;
  hint: string;
  action: ReactNode;
}) {
  return (
    <li className={cn(PANEL_ROW, 'border-t max-md:flex-wrap')}>
      <span aria-hidden className="text-muted-foreground [&_svg]:size-4.5">
        {icon}
      </span>
      <div className="min-w-0 flex-1 wrap-anywhere max-md:basis-[calc(100%-3.75rem)]">
        <p className="font-semibold">{title}</p>
        <p className="text-[0.8125rem] text-muted-foreground">
          <VisibleText text={hint} />
        </p>
      </div>
      {action}
    </li>
  );
}

/** The guide after the first call, and what a person can do next. */
export function GuideEnd({
  title,
  text,
  waiting,
  page,
  onConnectAgent,
  onHome,
}: {
  title: string;
  text: string;
  /** The services that need a sign-in. */
  waiting: Service[];
  /** Takes the focus when this screen goes. */
  page: RefObject<HTMLElement | null>;
  onConnectAgent: () => void;
  onHome: () => void;
}) {
  const part = useRef<HTMLElement>(null);
  const id = useId();
  return (
    <Part ref={part} heir={page} aria-label={title} className="flex flex-col gap-7">
      <div className="flex flex-col gap-5">
        <span
          aria-hidden
          className="grid size-14 place-items-center rounded-full bg-success-muted text-success"
        >
          <CheckIcon className="size-7" />
        </span>
        <PageHeader title={title} description={<VisibleText text={text} />} />
      </div>
      <section aria-labelledby={id} className={CARD}>
        <h2 id={id} className={cn(PANEL_TITLE, 'px-4 py-5 md:px-6')}>
          {t.next}
        </h2>
        <ul role="list">
          {waiting.length > 0 && (
            <Tip
              icon={<WrenchIcon />}
              title={t.services}
              hint={t.servicesHint(waiting.map(({ name }) => name))}
              action={
                <HandOverLink heir={part} to="/catalog?show=need" className={buttonVariants(SMALL)}>
                  {t.openTools}
                </HandOverLink>
              }
            />
          )}
          <Tip
            icon={<LibraryIcon />}
            title={t.skills}
            hint={t.skillsHint}
            action={
              <HandOverLink heir={part} to="/skills" className={buttonVariants(SMALL)}>
                {t.openLibrary}
              </HandOverLink>
            }
          />
          <Tip
            icon={<BotIcon />}
            title={t.agent}
            hint={t.agentHint}
            action={
              <Button {...SMALL} onClick={onConnectAgent}>
                {strings.connectAgent.title}
              </Button>
            }
          />
        </ul>
      </section>
      <div>
        <Button onClick={onHome}>{t.home}</Button>
      </div>
    </Part>
  );
}
