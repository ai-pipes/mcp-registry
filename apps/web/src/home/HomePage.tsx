import { PlusIcon } from 'lucide-react';
import { useId, useRef, useState, type ReactNode, type RefObject } from 'react';
import { Link } from 'react-router';
import { queryKeys, useCatalog, useConnections, useGrants, useTokens } from '@/api/queries.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { PageHeader, type PageHeaderProps } from '@/components/PageHeader.tsx';
import { buttonVariants } from '@/components/ui/button';
import { ConnectDialog, type ConnectService } from '@/connections/ConnectDialog.tsx';
import { ownConnections } from '@/connections/mutations.ts';
import { useHandOverFocus } from '@/lib/focus.ts';
import { notify } from '@/lib/notify.ts';
import { useLoaded, type Loaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { useTokenRotation } from '@/tokens/RotateTokenDialog.tsx';
import { toServices, type Service } from '@/tools/services.ts';
import { toConnect } from '@/tools/signIn.ts';
import { AgentSkills } from './AgentSkills.tsx';
import { ConnectAgentDialog } from './ConnectAgentDialog.tsx';
import { Diagram } from './Diagram.tsx';
import { headline, needsSignIn, pickServices, toAgents, type Headline } from './overview.ts';
import { PartAlert } from './PartAlert.tsx';
import { Waiting } from './Waiting.tsx';

const t = strings.home;
const h = t.headlines;

const AGENTS = 5;

function headerTexts(now: Headline, services: Service[], admin: boolean): PageHeaderProps {
  switch (now.kind) {
    case 'noServices':
      if (!admin) return { title: h.noServices, description: h.noServicesHint };
      return {
        title: h.noServer,
        description: h.noServerHint,
        actions: (
          <Link to="/admin/servers/new" className={buttonVariants()}>
            <PlusIcon aria-hidden />
            {h.addServer}
          </Link>
        ),
      };
    case 'firstAgent':
      return {
        title: h.firstAgent,
        description: services.some(needsSignIn)
          ? `${h.firstAgentHint} ${h.thenSignIn}`
          : h.firstAgentHint,
      };
    case 'signIn': {
      const { length } = now.services;
      const hint = h.signInHint(t.names(now.services.map(({ name }) => name)));
      return {
        title: h.signIn(length),
        description: length < services.length ? `${hint} ${h.restWorks}` : hint,
      };
    }
    case 'ready':
      return { title: h.ready, description: h.readyHint };
    case 'loading':
    case 'unknown':
    default:
      return { title: t.title };
  }
}

/** All parts of the page under its headline. They go together, when the last service does. */
function Parts({ heir, children }: { heir: RefObject<HTMLElement | null>; children: ReactNode }) {
  const root = useRef<HTMLDivElement>(null);
  useHandOverFocus(root, heir);
  return (
    <div ref={root} className="@container flex flex-col gap-7">
      {children}
    </div>
  );
}

/** The way to the whole of a list that is shown in part. */
function Rest({ text, to, label }: { text: string | null; to: string; label: string }) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-3.5 gap-y-2">
      {text !== null && <p className="text-[0.8125rem] text-muted-foreground">{text}</p>}
      <Link
        to={to}
        className={cn(buttonVariants({ variant: 'outline', size: 'sm' }), 'sm:ml-auto')}
      >
        {label}
      </Link>
    </div>
  );
}

/** Whether a list of two requests still loads. What one brought does not wait for the other's attempts. */
const isLoading = (parts: Loaded<unknown>[], known: number) =>
  parts.some((part) => part.loading && !(part.retrying && known > 0));

/** `/`: whether the person's agents can work, what each of them can use, and what waits for the person. */
export function HomePage() {
  const { me } = useAuth();
  const catalog = useLoaded(useCatalog());
  const connections = useLoaded(useConnections());
  const grants = useLoaded(useGrants());
  const tokens = useLoaded(useTokens());
  const now = new Date();

  const page = useRef<HTMLDivElement>(null);
  const picture = useRef<HTMLElement>(null);
  const pictureId = useId();
  // The dialogs are outside of the parts, which may go while one is open. They keep what they are about.
  const [connecting, setConnecting] = useState<ConnectService | null>(null);
  const [addingAgent, setAddingAgent] = useState(false);
  const rotation = useTokenRotation(queryKeys.tokens, () => true, page);

  const services = toServices(catalog.data, connections.data);
  const servicesLoading = isLoading([catalog, connections], services.length);
  // An empty list that may be out of date does not say that there are none.
  const servicesKnown =
    catalog.data !== undefined &&
    connections.data !== undefined &&
    (services.length > 0 || (catalog.failure ?? connections.failure) === null);

  const agents = toAgents(grants.data ?? undefined, tokens.data, now);
  const agentsLoading = isLoading([grants, tokens], agents.length);
  const agentsKnown = grants.data !== undefined && tokens.data !== undefined;

  const claim = headline({
    services: servicesKnown ? services : undefined,
    agents: agentsKnown ? agents : undefined,
    loading: servicesLoading || agentsLoading,
  });

  const coming: string[] = [];
  if (!servicesLoading && catalog.retrying) coming.push(strings.catalog.toolsComing);
  if (!servicesLoading && connections.retrying) coming.push(strings.catalog.signInsComing);
  if (!agentsLoading && (grants.retrying || tokens.retrying)) coming.push(t.agentsComing);

  const shownServices = pickServices(services);
  const shownAgents = agents.slice(0, AGENTS);
  let someServices = null;
  if (servicesKnown) {
    someServices = t.someServices(shownServices.length, services.length);
    if (services.some(needsSignIn)) someServices += ` ${t.signInFirst}`;
  }

  return (
    <div
      ref={page}
      role="group"
      aria-label={t.title}
      tabIndex={-1}
      // Not a control: it only takes the focus of what goes from the page.
      className="flex w-full flex-col gap-7 outline-none"
    >
      <PageHeader {...headerTexts(claim, services, me?.role === 'admin')} />
      {claim.kind !== 'noServices' && (
        <Parts heir={page}>
          <section
            ref={picture}
            aria-labelledby={pictureId}
            tabIndex={-1}
            className="flex flex-col gap-4 outline-none"
          >
            <h2 id={pictureId} className="text-lg leading-[1.3] font-semibold tracking-[-0.02em]">
              {t.services}
            </h2>
            <PartAlert
              part={catalog}
              failed={strings.catalog.toolsFailed}
              stale={strings.catalog.toolsStale}
              heir={picture}
            />
            <PartAlert
              part={connections}
              failed={strings.catalog.signInsFailed}
              stale={strings.catalog.signInsStale}
              heir={picture}
            />
            <PartAlert
              part={grants}
              failed={t.programsFailed}
              stale={t.programsStale}
              heir={picture}
            />
            <PartAlert part={tokens} failed={t.tokensFailed} stale={t.tokensStale} heir={picture} />
            {/* There before its text, or a screen reader may not tell it. Empty, it takes no room. */}
            <p role="status" className="text-sm text-muted-foreground empty:absolute">
              {coming.join(' ')}
            </p>
            <Diagram
              agents={shownAgents}
              agentsLoading={agentsLoading}
              services={shownServices}
              servicesLoading={servicesLoading}
              now={now}
              heir={picture}
              onConnectAgent={() => setAddingAgent(true)}
              onSignIn={(service) => setConnecting(toConnect(service))}
            />
            {!agentsLoading && agents.length > AGENTS && (
              <Rest
                text={agentsKnown ? t.someAgents(AGENTS, agents.length) : null}
                to="/tokens"
                label={t.allAgents}
              />
            )}
            {!servicesLoading && services.length > shownServices.length && (
              <Rest text={someServices} to="/catalog" label={t.allServices} />
            )}
          </section>
          <div className="grid gap-4 @min-[760px]:grid-cols-2">
            <AgentSkills />
            <Waiting tokens={tokens} now={now} onRenew={rotation.rotate} />
          </div>
        </Parts>
      )}
      <ConnectDialog
        service={connecting}
        target={ownConnections}
        fallbackFocus={page}
        onClose={() => setConnecting(null)}
        onSaved={(name) => notify.success(strings.connections.tokenSaved(name))}
      />
      <ConnectAgentDialog
        open={addingAgent}
        onClose={() => setAddingAgent(false)}
        browser={grants.data !== null}
        fallbackFocus={page}
      />
      {rotation.dialog}
    </div>
  );
}
