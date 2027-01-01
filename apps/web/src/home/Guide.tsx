import type {
  CatalogServer,
  ConnectionSummary,
  CreateTokenResponse,
  UsageResponse,
} from '@mcp/contracts';
import { useQueryClient } from '@tanstack/react-query';
import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from 'react';
import { flushSync } from 'react-dom';
import { isAnswerLost } from '@/api/errors.ts';
import { queryKeys } from '@/api/queries.ts';
import { PageHeader } from '@/components/PageHeader.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { CARD, Part } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { IDLE_MINUTES } from '@/lib/useIdleStop.ts';
import type { Loaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { useCreateToken } from '@/tokens/TokenForm.tsx';
import type { Service } from '@/tools/services.ts';
import { GuideAgent } from './GuideAgent.tsx';
import { firstCall, GuideEnd } from './GuideEnd.tsx';
import { GuideQuestions } from './GuideQuestions.tsx';
import { serviceList, signInOrder } from './guideServiceList.ts';
import { GuideServices } from './GuideServices.tsx';
import { GuideStep } from './GuideStep.tsx';
import { guideSteps, type Agent } from './overview.ts';
import { questionsFor } from './questions.ts';

const t = strings.home.guide;

type Step = 'agent' | 'services' | 'questions';

/** What the guide waits for: the lists that show an agent, or the first call. */
export interface Watch {
  agent: boolean;
  call: boolean;
}
export const WATCH_NOTHING: Watch = { agent: false, call: false };

const label = ({ via, name }: Agent) => t.agentName[via](name);

/** "Anna" of "Anna Petrova"; "Petrova, Anna" stays whole. */
function shortName(name: string): string {
  const [first = ''] = name.trim().split(/\s+/);
  return first.endsWith(',') ? name.trim() : first;
}

/**
 * The person is at a control: types in it or came to it with the keyboard. A button that was only
 * clicked with the mouse keeps the focus long after, and is not in use.
 */
const inUse = (element: Element | null, body: HTMLElement | null) =>
  element !== null &&
  element !== body &&
  body?.contains(element) === true &&
  element.matches(':focus-visible');

/**
 * Three steps to the first call, for a person whose agents have never made one. It stays from the
 * moment it is shown until the person leaves it, whatever the requests answer: a token created in
 * it is shown only once.
 */
export function Guide({
  name,
  services,
  servicesKnown,
  agents,
  browser,
  agentsFailing,
  usage,
  catalog,
  connections,
  page,
  signInReturn,
  signInError,
  onWatch,
  stopped,
  onCheck,
  onSignIn,
  onConnectAgent,
  onSkip,
  onHome,
}: {
  name: string;
  /** Of the answers there are, if need be earlier ones; so are the agents. */
  services: Service[];
  servicesKnown: boolean;
  agents: Agent[];
  /** Whether sign-in through the browser is on. */
  browser: boolean;
  /** The last look for an agent failed. */
  agentsFailing: boolean;
  usage: Loaded<UsageResponse>;
  catalog: Loaded<CatalogServer[]>;
  connections: Loaded<ConnectionSummary[]>;
  /** Takes the focus of what goes. */
  page: RefObject<HTMLElement | null>;
  /** The person comes back from the page of a service, connected to it or not (null). */
  signInReturn: { slug: string | null } | undefined;
  signInError: ReactNode;
  onWatch: (watch: Watch) => void;
  /** Nobody uses the page, so it no longer looks for what it waits for; `onCheck` goes on. */
  stopped: boolean;
  onCheck: () => void;
  /** Both open a dialog outside of the guide. */
  onSignIn: (service: Service) => void;
  onConnectAgent: () => void;
  onSkip: () => void;
  onHome: () => void;
}) {
  const client = useQueryClient();
  const id = useId();
  const part = useRef<HTMLElement>(null);
  const headers = {
    agent: useRef<HTMLButtonElement>(null),
    services: useRef<HTMLButtonElement>(null),
    questions: useRef<HTMLButtonElement>(null),
  };
  const bodies = {
    agent: useRef<HTMLDivElement>(null),
    services: useRef<HTMLDivElement>(null),
    questions: useRef<HTMLDivElement>(null),
  };

  const connected = agents.filter(({ seen }) => seen).map(label);
  const hasAgent = connected.length > 0;
  const [leftServices, setLeftServices] = useState(false);
  const steps = guideSteps({ agents, services, skippedServices: leftServices });
  const servicesDone = services.length > 0 && steps.services;

  const [open, setOpen] = useState<readonly Step[]>(() => {
    if (signInReturn) return ['services'];
    if (!hasAgent) return ['agent'];
    return [servicesDone ? 'questions' : 'services'];
  });
  // The service of a sign-in that worked is still one of the list.
  const [order] = useState(() => {
    const slug = signInReturn?.slug;
    return typeof slug === 'string' ? [slug, ...signInOrder(services)] : signInOrder(services);
  });
  const [leftSetup, setLeftSetup] = useState(hasAgent);
  const [said, setSaid] = useState('');
  const [wasStopped, setWasStopped] = useState(stopped);
  if (stopped !== wasStopped) {
    setWasStopped(stopped);
    setSaid(stopped ? t.stopped(IDLE_MINUTES) : '');
  }
  const pause = stopped ? { onCheck } : null;

  // Lives only here: gone when the person dismisses it, or with the page.
  const [created, setCreated] = useState<CreateTokenResponse | null>(null);
  const [typing, setTyping] = useState(false);
  const create = useCreateToken(
    '/api/tokens',
    queryKeys.tokens,
    (answer) => {
      setCreated(answer);
      setTyping(false);
    },
    true, // no dialog that could close
  );
  const creating = create.isPending && created === null;
  // Step 1 tells it itself, when it is open. Once the person went on with an agent, the form is gone.
  const failedAway = create.isError && !open.includes('agent') && !(leftSetup && hasAgent);
  const tokenFailed = isAnswerLost(create.error) ? t.tokenUnsure : t.tokenFailed;
  const [wasFailedAway, setWasFailedAway] = useState(false);
  if (failedAway !== wasFailedAway) {
    setWasFailedAway(failedAway);
    setSaid(failedAway ? tokenFailed : '');
  }
  // The one condition for all that could take the token away: while it holds, nothing goes on by
  // itself, and nothing leads out of the guide. Only the person ends it, by a button of step 1 or by
  // "Finish", which warns. To copy is not enough: the token may be needed again, or in a second command.
  const holding = creating || created !== null;

  // The first call ends the guide, or lets the person end it when something would be lost.
  const called = usage.data?.hasCalls === true;
  const [call, setCall] = useState<'none' | 'held' | 'told'>('none');
  if (called && call === 'none') {
    setCall(holding || (typing && open.includes('agent')) ? 'held' : 'told');
  }
  const ended = call === 'told';
  // The call for which the lists of agents were asked again, with an answer.
  const [askedFor, setAskedFor] = useState<typeof call>('none');
  const end = firstCall(usage.data, askedFor === call ? connected : [], services);

  // Step 3 says that there is no agent, so it looks for one too. With an agent neither step waits
  // for one, and neither would show that the page has stopped looking.
  const watchAgent =
    call === 'none' && !hasAgent && (open.includes('agent') || open.includes('questions'));
  const watchCall = call === 'none' && open.includes('questions');
  useEffect(() => {
    onWatch({ agent: watchAgent, call: watchCall });
    return () => onWatch(WATCH_NOTHING);
  }, [onWatch, watchAgent, watchCall]);

  /** By a button of the step before, which goes: the focus is on the step then. */
  function goTo(step: Step) {
    flushSync(() => setOpen([step]));
    headers[step].current?.focus();
  }
  /** The form goes, and with it what it said. */
  function leaveSetup() {
    setLeftSetup(true);
    if (create.isError) create.reset();
  }
  function leaveAgent() {
    leaveSetup();
    setTyping(false);
    setCreated(null);
    if (call === 'held') setCall('told');
    else goTo(servicesDone ? 'questions' : 'services');
  }

  function agentCame() {
    const text = `${t.agent.connected(connected)}.`;
    if (!open.includes('agent')) {
      setSaid(text);
      return;
    }
    if (holding) {
      setSaid(creating ? text : `${text} ${t.pressNext}`);
      return;
    }
    const next = servicesDone ? 'questions' : 'services';
    const body = bodies.agent.current;
    const at = document.activeElement;
    if (typing || inUse(at, body)) {
      setOpen(['agent', next]);
    } else {
      if (body?.contains(at)) headers[next].current?.focus({ preventScroll: true });
      leaveSetup();
      setOpen([next]);
    }
    setSaid(`${text} ${t.nowOpen(t[next].title)}`);
  }
  const hadAgent = useRef(hasAgent);
  // Before the browser paints: the step that goes is never seen as done and open.
  useLayoutEffect(() => {
    if (hadAgent.current === hasAgent) return;
    hadAgent.current = hasAgent;
    if (hasAgent && call === 'none') agentCame();
  });

  useEffect(() => {
    let current = true;
    if (call !== 'none') {
      // Who called: the lists are not asked while the guide waits for a call. Programs that the
      // server does not have are never stale, so they are not asked again.
      const answered = { throwOnError: true };
      Promise.all([
        client.refetchQueries({ queryKey: queryKeys.tokens }, answered),
        client.refetchQueries({ queryKey: queryKeys.grants, stale: true }, answered),
      ]).then(
        () => current && setAskedFor(call),
        // Then no agent is named: another one may have made the call.
        () => {},
      );
    }
    return () => {
      current = false;
    };
  }, [call, client]);
  useEffect(() => {
    if (ended) page.current?.scrollIntoView({ block: 'start' });
  }, [ended, page]);

  let status = said;
  if (call === 'held') {
    let how: string = t.finishLater;
    if (open.includes('agent')) how = t.pressNext;
    else if (open.includes('questions')) how = t.pressFinish;
    // Neither button does anything yet.
    status = creating ? t.questions.called : `${t.questions.called} ${how}`;
  }
  // Without the name of the agent, which may come a moment later: it would be told twice.
  if (ended) status = `${end.title}. ${firstCall(usage.data, [], services).text}`;
  let note = null;
  if (created !== null) note = t.tokenKept;
  else if (creating && !open.includes('agent')) note = t.tokenComing;
  else if (failedAway) note = tokenFailed;
  const noteId = `${id}-note`;
  /** Of a button that does nothing for the sake of the token. */
  const why = holding && note !== null ? noteId : undefined;

  const list = serviceList(services, order);
  const own = services.filter(({ state }) => state === 'ready').map((s) => s.name);
  const questions = questionsFor(services);
  let nothing = null;
  if (servicesKnown) {
    if (services.length === 0) nothing = t.services.noServices;
    else nothing = list.waiting ? t.questions.noServices : t.questions.nothingToAsk;
  }

  const unused = agents.filter(({ seen }) => !seen).map(label);
  let agentSummary: string = t.agent.summary;
  if (hasAgent) agentSummary = t.agent.connected(connected);
  else if (unused.length > 0) agentSummary = t.agent.waitingFor(unused);
  let servicesSummary: string = t.services.summary;
  if (own.length > 0) servicesSummary = t.services.connected(own);
  else if (list.free.length > 0) servicesSummary = t.services.freeCount(list.free.length);

  const step = (which: Step) => ({
    id: `${id}-${which}`,
    title: t[which].title,
    open: open.includes(which),
    header: headers[which],
    body: bodies[which],
    onToggle: () => setOpen(open.includes(which) ? open.filter((s) => s !== which) : [which]),
  });
  const alerts = (heir: RefObject<HTMLElement | null>) => (
    <>
      <PartAlert
        part={catalog}
        failed={strings.home.needs.servicesFailed}
        stale={strings.home.needs.servicesStale}
        heir={heir}
      />
      <PartAlert
        part={connections}
        failed={strings.catalog.signInsFailed}
        stale={strings.catalog.signInsStale}
        heir={heir}
      />
    </>
  );

  return (
    <div className="mx-auto w-full max-w-[820px]">
      {/* There before its text, or a screen reader may not tell it. */}
      <p role="status" data-testid="guide-said" className="sr-only">
        <VisibleText text={status} />
      </p>
      {ended ? (
        <GuideEnd
          call={end}
          services={services}
          page={page}
          onSignIn={onSignIn}
          onConnectAgent={onConnectAgent}
          onHome={onHome}
        />
      ) : (
        <Part ref={part} heir={page} aria-label={t.title} className="flex flex-col gap-7">
          <PageHeader
            title={<VisibleText text={t.welcome(shortName(name))} />}
            description={t.hint}
            actions={
              <HandOverButton
                heir={page}
                variant="outline"
                disabled={holding}
                focusableWhenDisabled
                aria-describedby={why}
                onClick={onSkip}
              >
                {t.skip}
              </HandOverButton>
            }
          />
          {signInError}
          {note !== null && (
            <p id={noteId} className="max-w-[64ch] text-muted-foreground">
              {note}
            </p>
          )}
          <ol role="list" className={CARD}>
            <GuideStep
              {...step('agent')}
              number={1}
              summary={agentSummary}
              status={hasAgent ? 'done' : null}
            >
              <GuideAgent
                connected={connected}
                waitingFor={unused}
                leftSetup={leftSetup && !holding}
                creating={creating}
                called={call === 'held'}
                failing={agentsFailing}
                stopped={pause}
                browser={browser}
                token={created?.token ?? null}
                create={create}
                body={bodies.agent}
                onTokenDone={() => setCreated(null)}
                onTyping={setTyping}
                onNext={leaveAgent}
                onConnectAnother={onConnectAgent}
              />
            </GuideStep>
            <GuideStep
              {...step('services')}
              number={2}
              summary={servicesSummary}
              status={servicesDone ? (list.waiting && own.length === 0 ? 'skipped' : 'done') : null}
            >
              {open.includes('services') && (
                <>
                  {alerts(bodies.services)}
                  <GuideServices
                    list={list}
                    known={servicesKnown}
                    holding={holding}
                    why={why}
                    empty={services.length === 0}
                    signedIn={own.length > 0 || !list.waiting}
                    body={bodies.services}
                    onSignIn={onSignIn}
                    onNext={() => {
                      setLeftServices(true);
                      goTo('questions');
                    }}
                  />
                </>
              )}
            </GuideStep>
            <GuideStep
              {...step('questions')}
              number={3}
              summary={t.questions.summary}
              status={null}
            >
              {open.includes('questions') && (
                <>
                  {questions.length === 0 && alerts(bodies.questions)}
                  <GuideQuestions
                    questions={questions}
                    nothing={nothing}
                    hasAgent={hasAgent}
                    called={call === 'held'}
                    creating={creating}
                    why={why}
                    hasToken={created !== null}
                    failing={usage.failure !== null}
                    stopped={pause}
                    body={bodies.questions}
                    onFinish={() => setCall('told')}
                  />
                </>
              )}
            </GuideStep>
          </ol>
        </Part>
      )}
    </div>
  );
}
