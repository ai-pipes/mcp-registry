import type { OAuthGrantSummary, TokenSummary } from '@mcp/contracts';
import { BotIcon, PlusIcon } from 'lucide-react';
import { useRef, type RefObject } from 'react';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import {
  Panel,
  PANEL_ALERT,
  PANEL_ROW,
  PanelEmpty,
  PanelFoot,
  PanelLoading,
} from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { Button, buttonVariants } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatShortDateTime } from '@/lib/format.ts';
import type { Loaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { toAgents, type Agent } from './overview.ts';

const t = strings.home.agents;

const SHOWN = 5;

function detail({ via, lastUsedAt }: Agent): string {
  if (lastUsedAt === null) return t.neverUsed;
  const when = formatShortDateTime(lastUsedAt);
  return via === 'browser' ? t.browser(when) : t.used(when);
}

/** The person's agents, last used first within each kind. */
export function Agents({
  grants,
  tokens,
  known,
  now,
  page,
  onConnect,
}: {
  grants: Loaded<OAuthGrantSummary[] | null>;
  tokens: Loaded<TokenSummary[]>;
  /** All of them; undefined while that is not known. */
  known: Agent[] | undefined;
  now: Date;
  /** Takes the focus when this part goes. */
  page: RefObject<HTMLElement | null>;
  onConnect: () => void;
}) {
  const panel = useRef<HTMLElement>(null);
  const agents = toAgents(grants.data ?? undefined, tokens.data, now);
  // What one request brought does not wait for the attempts of the other.
  const loading = [grants, tokens].some(
    (part) => part.loading && !(part.retrying && agents.length > 0),
  );
  const coming = !loading && (grants.retrying || tokens.retrying);
  const alert = { heir: panel, className: PANEL_ALERT };
  return (
    <Panel
      ref={panel}
      heir={page}
      title={t.title}
      action={
        <Button variant="outline" size="sm" onClick={onConnect}>
          <PlusIcon aria-hidden />
          {strings.connectAgent.title}
        </Button>
      }
    >
      <PartAlert part={grants} failed={t.programsFailed} stale={t.programsStale} {...alert} />
      <PartAlert part={tokens} failed={t.tokensFailed} stale={t.tokensStale} {...alert} />
      {/* There before its text, or a screen reader may not tell it. */}
      <p
        role="status"
        className="px-4 pb-4 text-sm text-muted-foreground empty:absolute empty:p-0 md:px-6"
      >
        {coming && t.coming}
      </p>
      {loading && <PanelLoading />}
      {!loading && agents.length > 0 && (
        <ul role="list">
          {agents.slice(0, SHOWN).map((agent) => (
            <li key={agent.id} className={cn(PANEL_ROW, 'border-t')}>
              <span
                aria-hidden
                className="grid size-9 shrink-0 place-items-center rounded-md bg-muted"
              >
                <BotIcon className="size-4.5" />
              </span>
              <div className="min-w-0 flex-1 wrap-anywhere">
                <p className="font-semibold">
                  <VisibleText text={agent.name} />
                </p>
                <p className="text-[0.8125rem] text-muted-foreground">{detail(agent)}</p>
              </div>
            </li>
          ))}
        </ul>
      )}
      {!loading && agents.length > SHOWN && (
        <PanelFoot>
          <HandOverLink
            heir={panel}
            to="/tokens"
            className={buttonVariants({ variant: 'outline', size: 'sm' })}
          >
            {known ? t.all(known.length) : t.allUncounted}
          </HandOverLink>
        </PanelFoot>
      )}
      {known?.length === 0 && <PanelEmpty title={t.empty} hint={t.emptyHint} />}
    </Panel>
  );
}
