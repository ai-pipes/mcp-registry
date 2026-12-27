import { useEffect, useRef, useState } from 'react';
import { useSearchParams } from 'react-router';
import {
  queryKeys,
  useCatalog,
  useConnections,
  useGrants,
  useTokens,
  useUsage,
} from '@/api/queries.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { ConnectDialog, type ConnectService } from '@/connections/ConnectDialog.tsx';
import { ownConnections } from '@/connections/mutations.ts';
import { notify } from '@/lib/notify.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { useTokenRotation } from '@/tokens/RotateTokenDialog.tsx';
import { toServices, type Service } from '@/tools/services.ts';
import { toConnect } from '@/tools/signIn.ts';
import { Agents } from './Agents.tsx';
import { AgentSkills } from './AgentSkills.tsx';
import { ConnectAgentDialog } from './ConnectAgentDialog.tsx';
import { HomeHeader } from './HomeHeader.tsx';
import { Needs } from './Needs.tsx';
import { toAgents, toNeeds, view } from './overview.ts';
import { Unconnected } from './Unconnected.tsx';
import { useWaitingReviews } from './useWaitingReviews.ts';
import { Week } from './Week.tsx';

const t = strings.home;

/**
 * The server answers a failed sign-in with `/?loginError=`, also in a browser that has a session.
 * Nothing is wrong for the person then, so it only leaves the address.
 */
function useDropLoginError() {
  const [params, setParams] = useSearchParams();
  const present = params.has('loginError');
  useEffect(() => {
    if (!present) return;
    setParams(
      (now) => {
        const rest = new URLSearchParams(now);
        rest.delete('loginError');
        return rest;
      },
      { replace: true, preventScrollReset: true },
    );
  }, [present, setParams]);
}

/** `/`: what waits for the person, what their agents did, who the agents are and what they get. */
export function HomePage() {
  const { me } = useAuth();
  useDropLoginError();
  const catalog = useLoaded(useCatalog());
  const connections = useLoaded(useConnections());
  const grants = useLoaded(useGrants());
  const tokens = useLoaded(useTokens());
  const usage = useLoaded(useUsage());
  const reviews = useWaitingReviews();
  const now = new Date();

  const page = useRef<HTMLDivElement>(null);
  // The dialogs are outside of the parts, which may go while one is open. They keep what they are about.
  const [connecting, setConnecting] = useState<ConnectService | null>(null);
  const [addingAgent, setAddingAgent] = useState(false);
  const rotation = useTokenRotation(queryKeys.tokens, () => true, page);
  const signIn = (service: Service) => setConnecting(toConnect(service));
  const connectAgent = () => setAddingAgent(true);

  // The parts show what there is. What the page claims rests on what is known, which is less.
  const services = toServices(catalog.data, connections.data);
  const knownServices =
    catalog.known && connections.known && toServices(catalog.known, connections.known);
  const knownAgents =
    grants.known !== undefined && tokens.known
      ? toAgents(grants.known ?? undefined, tokens.known, now)
      : undefined;
  const needs = toNeeds({
    services,
    tokens: tokens.data ?? [],
    reviews: reviews.data ?? [],
    now,
  });
  const knownNeeds = toNeeds({
    services: knownServices,
    tokens: tokens.known,
    reviews: reviews.known,
    now,
  });
  const claim = view({
    services: knownServices,
    agents: knownAgents,
    usage: usage.known,
    needs: knownNeeds,
    loading: [catalog, connections, grants, tokens, usage, reviews].some((part) => part.loading),
  });

  const coming: string[] = [];
  if (catalog.retrying) coming.push(t.needs.servicesComing);
  if (connections.retrying) coming.push(strings.catalog.signInsComing);
  if (reviews.retrying) coming.push(t.needs.reviewsComing);

  return (
    <div
      ref={page}
      role="group"
      aria-label={t.title}
      tabIndex={-1}
      // Not a control: it only takes the focus of what goes from the page.
      className="@container flex w-full flex-col gap-7 outline-none"
    >
      <HomeHeader
        view={claim}
        services={knownServices ?? []}
        needs={knownNeeds ?? []}
        hasAgent={knownAgents !== undefined && knownAgents.length > 0}
        admin={me?.role === 'admin'}
        page={page}
        onConnectAgent={connectAgent}
      />
      {/* There before its text, or a screen reader may not tell it. Empty, it takes no room. */}
      <p role="status" className="text-sm text-muted-foreground empty:absolute">
        {coming.join(' ')}
      </p>
      <Needs
        needs={needs}
        now={now}
        catalog={catalog}
        connections={connections}
        reviews={reviews}
        page={page}
        onSignIn={signIn}
        onRenew={rotation.rotate}
      />
      <Week
        usage={usage}
        services={catalog.data && services}
        knownServices={knownServices ?? []}
        servicesLoading={catalog.loading}
        quiet={claim.kind === 'noServices'}
        page={page}
      />
      <Unconnected
        services={toServices(catalog.data, connections.known).filter((s) => s.state === 'missing')}
        page={page}
        onSignIn={signIn}
      />
      <div className="grid gap-4 @min-[760px]:grid-cols-2">
        <Agents
          grants={grants}
          tokens={tokens}
          known={knownAgents}
          now={now}
          page={page}
          onConnect={connectAgent}
        />
        <AgentSkills page={page} />
      </div>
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
        browser={grants.data === undefined ? undefined : grants.data !== null}
        fallbackFocus={page}
      />
      {rotation.dialog}
    </div>
  );
}
