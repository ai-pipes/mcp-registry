import type { MeResponse } from '@mcp/contracts';
import { useQueryClient } from '@tanstack/react-query';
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
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { PanelLoading } from '@/components/Panel.tsx';
import { ConnectDialog, type ConnectService } from '@/connections/ConnectDialog.tsx';
import { useConnectCallback } from '@/connections/ConnectionsTable.tsx';
import { ownConnections } from '@/connections/mutations.ts';
import { forgetSignInPlace, signInPlace } from '@/connections/signInPlace.ts';
import { notify } from '@/lib/notify.ts';
import { callsSeen, guideSkipped } from '@/lib/personMark.ts';
import { useIdleStop } from '@/lib/useIdleStop.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { useTokenRotation } from '@/tokens/RotateTokenDialog.tsx';
import { toServices, type Service } from '@/tools/services.ts';
import { toConnect } from '@/tools/signIn.ts';
import { Agents } from './Agents.tsx';
import { AgentSkills } from './AgentSkills.tsx';
import { ConnectAgentDialog } from './ConnectAgentDialog.tsx';
import { Guide, WATCH_NOTHING } from './Guide.tsx';
import { HomeHeader } from './HomeHeader.tsx';
import { Needs } from './Needs.tsx';
import { toAgents, toNeeds, view } from './overview.ts';
import { Unconnected } from './Unconnected.tsx';
import { useGatewayProblems } from './useGatewayProblems.ts';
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

/**
 * The answer of a service to a sign-in that began here, if the page was opened with one. `guide`:
 * it began in the guide, with the service that is connected now, or null after a refusal.
 */
function useSignInReturn(connections: Parameters<typeof useConnectCallback>[0]) {
  const [params] = useSearchParams();
  const [guide] = useState(() => {
    const slug = params.get('connected');
    const answered = slug !== null || params.has('error');
    return answered && signInPlace() === 'guide' ? { slug } : undefined;
  });
  useEffect(forgetSignInPlace, []);
  const [seen, setSeen] = useState(false);
  const error = useConnectCallback(connections);
  return {
    guide,
    error: error !== null && !seen && (
      <ErrorAlert title={strings.connections.errorTitle} message={error} />
    ),
    /** The person went on: the error is no news on the next screen. */
    onSeen: () => setSeen(true),
  };
}

/**
 * `/`: what waits for the person, what their agents did, who the agents are and what they get. A
 * person whose agents have never made a call sees the guide first.
 */
export function HomePage() {
  const { me } = useAuth();
  useDropLoginError();
  // What a person has begun here, such as a new token, is never another person's.
  return me && <Home key={me.userId} me={me} />;
}

function Home({ me }: { me: MeResponse }) {
  const client = useQueryClient();
  const [watch, setWatch] = useState(WATCH_NOTHING);
  const looking = useIdleStop(watch.agent || watch.call, () => {
    const keys = [
      ...(watch.agent ? [queryKeys.tokens, queryKeys.grants] : []),
      ...(watch.call ? [queryKeys.anyUsage] : []),
    ];
    for (const queryKey of keys) {
      // Programs that the server does not have are never stale. The return to the tab asks as well.
      void client.refetchQueries({ queryKey, stale: true }, { cancelRefetch: false });
    }
  });
  const pollAgents = watch.agent && !looking.stopped;
  const catalog = useLoaded(useCatalog());
  const connectionsQuery = useConnections();
  const connections = useLoaded(connectionsQuery);
  const signInReturn = useSignInReturn(connectionsQuery);
  const grants = useLoaded(useGrants({ poll: pollAgents }));
  const tokens = useLoaded(useTokens({ poll: pollAgents }));
  const usageQuery = useUsage({ poll: watch.call && !looking.stopped });
  const usage = useLoaded(usageQuery);
  const reviews = useWaitingReviews();
  const now = new Date();

  const page = useRef<HTMLDivElement>(null);
  // The dialogs are outside of the parts, which may go while one is open. They keep what they are about.
  const [connecting, setConnecting] = useState<ConnectService | null>(null);
  const [addingAgent, setAddingAgent] = useState(false);
  const rotation = useTokenRotation(
    queryKeys.tokens,
    () => true,
    page,
    tokens.known,
    t.maybeCreated,
  );
  const signIn = (service: Service) => setConnecting(toConnect(service));
  const connectAgent = () => setAddingAgent(true);

  const [skipped, setSkipped] = useState(() => guideSkipped.has(me.userId));
  const [guide, setGuide] = useState<'waits' | 'open' | 'left'>('waits');
  const skip = (next: boolean) => {
    guideSkipped.set(me.userId, next);
    setSkipped(next);
    setGuide(next ? 'left' : 'open');
    signInReturn.onSeen();
  };
  const [hadCalls] = useState(() => callsSeen.has(me.userId));
  const hasCalls = usage.known?.hasCalls;
  useEffect(() => {
    if (hasCalls) callsSeen.set(me.userId, true);
  }, [hasCalls, me.userId]);
  // Calls may have come since the answer of an earlier visit, so a new one decides.
  const newcomer = hasCalls === false && !hadCalls;
  const unsure = newcomer && !usageQuery.isFetchedAfterMount;

  // The parts show what there is. What the page claims rests on what is known, which is less.
  const services = toServices(catalog.data, connections.data);
  const knownServices =
    catalog.known && connections.known && toServices(catalog.known, connections.known);
  const knownAgents =
    grants.known !== undefined && tokens.known
      ? toAgents(grants.known ?? undefined, tokens.known, now)
      : undefined;
  const others = [catalog, connections, grants, tokens, usage, reviews];
  const loading = unsure || others.some((part) => part.loading);
  // The guide neither tells of the gateway nor asks for it. Whether it comes is known with the other
  // parts, unless this browser knows the person: it does not come when one it rests on has failed.
  const mayBeNew =
    guide === 'waits' &&
    !skipped &&
    !hadCalls &&
    (usage.loading || hasCalls === false) &&
    knownServices?.length !== 0 &&
    (loading || (knownServices !== undefined && knownAgents !== undefined));
  const gateway = useGatewayProblems({
    admin: me.role === 'admin',
    enabled: guide !== 'open' && !mayBeNew,
  });
  const needs = toNeeds({
    services,
    tokens: tokens.data ?? [],
    reviews: reviews.data ?? [],
    problems: gateway.data ?? 0,
    now,
  });
  const knownNeeds = toNeeds({
    services: knownServices,
    tokens: tokens.known,
    reviews: reviews.known,
    problems: gateway.known,
    now,
  });
  const claim = view({
    services: knownServices,
    agents: knownAgents,
    usage: usage.known && { ...usage.known, hasCalls: !newcomer },
    needs: knownNeeds,
    loading: loading || gateway.loading,
  });
  if (guide === 'waits' && !skipped && claim.kind === 'guide') setGuide('open');

  const coming: string[] = [];
  if (gateway.retrying) coming.push(t.needs.gatewayComing);
  if (catalog.retrying) coming.push(t.needs.servicesComing);
  if (connections.retrying) coming.push(strings.catalog.signInsComing);
  if (reviews.retrying) coming.push(t.needs.reviewsComing);

  let content;
  if (guide === 'open') {
    content = (
      <Guide
        name={me.name}
        services={services}
        servicesKnown={knownServices !== undefined}
        agents={toAgents(grants.data ?? undefined, tokens.data, now)}
        browser={grants.data !== null}
        agentsFailing={(grants.failure ?? tokens.failure) !== null}
        usage={usage}
        catalog={catalog}
        connections={connections}
        page={page}
        signInReturn={signInReturn.guide}
        signInError={signInReturn.error}
        onWatch={setWatch}
        stopped={looking.stopped}
        onCheck={looking.resume}
        onSignIn={signIn}
        onConnectAgent={connectAgent}
        onSkip={() => skip(true)}
        onHome={() => {
          setGuide('left');
          signInReturn.onSeen();
        }}
      />
    );
  } else if (unsure && !skipped && usageQuery.failureCount === 0) {
    // Most likely the guide comes back: the other parts would only flash.
    content = (
      <>
        <PageHeader title={t.title} />
        <PanelLoading />
      </>
    );
  } else {
    content = (
      <>
        <HomeHeader
          view={claim}
          services={knownServices ?? []}
          needs={knownNeeds ?? []}
          problems={gateway.known}
          agents={knownAgents?.filter(({ seen }) => seen).length ?? 0}
          admin={me.role === 'admin'}
          page={page}
          onConnectAgent={connectAgent}
          onGuide={() => skip(false)}
        />
        {signInReturn.error}
        {/* There before its text, or a screen reader may not tell it. Empty, it takes no room. */}
        <p role="status" className="text-sm text-muted-foreground empty:absolute">
          {coming.join(' ')}
        </p>
        <Needs
          needs={needs}
          now={now}
          gateway={gateway}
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
          quiet={claim.kind === 'noServices' || claim.kind === 'guide'}
          page={page}
        />
        <Unconnected
          services={toServices(catalog.data, connections.known).filter(
            (s) => s.state === 'missing',
          )}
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
      </>
    );
  }

  return (
    <div
      ref={page}
      role="group"
      aria-label={t.title}
      tabIndex={-1}
      // Not a control: it only takes the focus of what goes from the page.
      className="@container flex w-full flex-col gap-7 outline-none"
    >
      {content}
      <ConnectDialog
        service={connecting}
        target={ownConnections}
        place={guide === 'open' ? 'guide' : 'home'}
        fallbackFocus={page}
        onClose={() => setConnecting(null)}
        onSaved={(name) => notify.success(strings.connections.tokenSaved(name))}
      />
      <ConnectAgentDialog
        open={addingAgent}
        onClose={() => setAddingAgent(false)}
        browser={grants.data === undefined ? undefined : grants.data !== null}
        fallbackFocus={page}
        maybeCreated={t.maybeCreated}
      />
      {rotation.dialog}
    </div>
  );
}
