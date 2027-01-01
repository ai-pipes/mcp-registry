import type { ExpiringServiceTokens, FailingServers, ServerView } from '@mcp/contracts';
import { TriangleAlertIcon, XIcon } from 'lucide-react';
import { useRef, useState, type ReactNode, type RefObject } from 'react';
import { serverPath } from '@/admin/servers/serverList.ts';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { CARD, PanelFoot, PanelTask, Part } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { buttonVariants } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatDay } from '@/lib/format.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import type { Loaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { daysLeft } from '@/tokens/lifetime.ts';
import type { Problem } from './problems.ts';

const t = strings.overview.problems;

/** The rest is a click away. */
const SHOWN = 5;

const BROKEN = <XIcon aria-hidden className="size-4.5 shrink-0 text-destructive" />;
const WARNING = <TriangleAlertIcon aria-hidden className="size-4.5 shrink-0 text-warning" />;

interface Texts {
  icon: ReactNode;
  title: string;
  hint: string;
  to: string;
  label: string;
  /** The label with what it is about: the page has several of them. */
  aria: string;
}

/** The server writes some of its texts to go on after a colon. */
const capitalised = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

const openServer = ({ slug, name }: ServerView) => ({
  to: `/admin/servers/${encodeURIComponent(slug)}`,
  label: t.openServer,
  aria: t.openServerAria(name),
});
const openAccount = (token: ExpiringServiceTokens[number]) => ({
  to: `/admin/service-accounts/${encodeURIComponent(token.userId)}`,
  label: t.openAccount,
  aria: t.openAccountAria(token.userName),
});
const cannotUpdate = (server: ServerView, why: string) => ({
  icon: BROKEN,
  title: t.cannotUpdate(server.name),
  hint: `${why} ${server.toolCount === 0 ? t.hasNoTools : t.keepsTools}`,
  ...openServer(server),
});

function textsOf(problem: Problem, now: Date): Texts {
  switch (problem.kind) {
    case 'key':
      return {
        icon: BROKEN,
        title: t.needsKey(problem.server.name),
        hint: t.needsKeyHint,
        ...openServer(problem.server),
        to: serverPath(problem.server.slug, 'settings'),
      };
    case 'sync':
      return cannotUpdate(problem.server, `${capitalised(problem.server.lastSyncError ?? '')}.`);
    case 'signIn':
      return cannotUpdate(problem.server, t.noAdministrator);
    case 'calls': {
      const { server, calls, failed, reason } = problem;
      return {
        icon: BROKEN,
        title: t.calls(server.name, failed, calls),
        hint: t.reasons[reason] ?? '',
        // Whatever the reason. Also what the gateway refused, which the title does not count.
        to: `/admin/calls?${new URLSearchParams({ server: server.slug, outcome: 'failed', time: '24h' })}`,
        label: t.seeCalls,
        aria: t.seeCallsAria(server.name),
      };
    }
    case 'tokenExpired': {
      const { token } = problem;
      return {
        icon: BROKEN,
        title: t.tokenExpired(token.name, token.userName),
        hint: t.tokenExpiredHint(formatDay(token.expiresAt)),
        ...openAccount(token),
      };
    }
    case 'tokenExpires': {
      const { token } = problem;
      const hint = token.lastUsedAt === null ? t.unusedTokenHint : t.tokenExpiresHint;
      return {
        icon: WARNING,
        title: t.tokenExpires(token.name, token.userName, daysLeft(token.expiresAt, now)),
        hint: hint(formatDay(token.expiresAt)),
        ...openAccount(token),
      };
    }
    case 'notUpdated':
    default:
      return {
        icon: WARNING,
        title: t.neverUpdated(problem.server.name),
        hint: t.neverUpdatedHint,
        ...openServer(problem.server),
      };
  }
}

const keyOf = (problem: Problem) =>
  'server' in problem ? `server:${problem.server.slug}` : `token:${problem.token.tokenId}`;

/** Without rows of its own an earlier answer shows nothing that could be out of date. */
const withRows = <T,>(part: Loaded<T>, rows: boolean) =>
  rows ? part : { ...part, data: undefined };

/** What is wrong with the gateway, and what of it could not be loaded. Nothing while there is nothing of both. */
export function ProblemList({
  problems,
  now,
  servers,
  failing,
  tokens,
  page,
}: {
  /** Of the answers there are, if need be earlier ones. */
  problems: Problem[];
  now: Date;
  servers: Loaded<ServerView[]>;
  failing: Loaded<FailingServers>;
  tokens: Loaded<ExpiringServiceTokens>;
  /** Takes the focus when this part goes. */
  page: RefObject<HTMLElement | null>;
}) {
  const part = useRef<HTMLElement>(null);
  const [all, setAll] = useState(false);
  const failed = servers.failure ?? failing.failure ?? tokens.failure;
  if (problems.length === 0 && !failed) return null;
  const shown = all ? problems : problems.slice(0, SHOWN);
  return (
    <Part ref={part} heir={page} aria-label={t.title} className="flex flex-col gap-4">
      <PartAlert part={servers} failed={t.serversFailed} stale={t.serversStale} heir={part} />
      <PartAlert
        part={withRows(
          failing,
          problems.some(({ kind }) => kind === 'calls'),
        )}
        failed={t.failingFailed}
        stale={t.failingStale}
        heir={part}
      />
      <PartAlert
        part={withRows(
          tokens,
          problems.some((problem) => 'token' in problem),
        )}
        failed={t.tokensFailed}
        stale={t.tokensStale}
        heir={part}
      />
      {problems.length > 0 && (
        <div className={CARD}>
          <ul role="list">
            {shown.map((problem) => {
              const { icon, title, hint, to, label, aria } = textsOf(problem, now);
              return (
                <PanelTask
                  key={keyOf(problem)}
                  icon={icon}
                  title={title}
                  hint={<VisibleText text={hint} />}
                  action={
                    <HandOverLink
                      heir={part}
                      to={to}
                      aria-label={visibleText(aria)}
                      className={buttonVariants({ variant: 'outline', size: 'sm' })}
                    >
                      {label}
                    </HandOverLink>
                  }
                />
              );
            })}
          </ul>
          {shown.length < problems.length && (
            <PanelFoot>
              <HandOverButton heir={part} variant="outline" onClick={() => setAll(true)}>
                {t.showAll(problems.length)}
              </HandOverButton>
            </PanelFoot>
          )}
        </div>
      )}
    </Part>
  );
}
