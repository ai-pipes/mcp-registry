import { useLayoutEffect, useRef, useState, type RefObject } from 'react';
import { AgentChoice } from '@/components/AgentChoice.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { Button } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import type { AgentKind } from '@/lib/agents.ts';
import { strings } from '@/strings.ts';
import { AgentSetup } from '@/tokens/AgentSetup.tsx';
import { ShownOnce } from '@/tokens/CreateTokenDialog.tsx';
import { TokenForm, type useCreateToken } from '@/tokens/TokenForm.tsx';
import { CopyBlock, CopyGroup } from './CopyBlock.tsx';
import { Waiting, type Stopped } from './GuideStep.tsx';

const g = strings.home.guide;
const t = g.agent;
const c = strings.connectAgent;

/** Step 1: how to connect an agent, until the person goes on; then only what is connected. */
export function GuideAgent({
  connected,
  waitingFor,
  leftSetup,
  creating,
  called,
  failing,
  stopped,
  browser,
  token,
  create,
  body,
  onTokenDone,
  onTyping,
  onNext,
  onConnectAnother,
}: {
  /** The names of the agents the server has seen, and of the tokens that nobody has used. */
  connected: string[];
  waitingFor: string[];
  /** The person went on from here, or came with an agent. */
  leftSetup: boolean;
  /** A token is on its way: to go on would lose it. */
  creating: boolean;
  /** An agent has made a call. */
  called: boolean;
  /** The last look for an agent failed. */
  failing: boolean;
  stopped: Stopped;
  /** Whether sign-in through the browser is on. */
  browser: boolean;
  /** Shown only here and only once; null before it is created and after it is dismissed. */
  token: string | null;
  create: ReturnType<typeof useCreateToken>;
  /** Takes the focus of what goes from the step. */
  body: RefObject<HTMLDivElement | null>;
  onTokenDone: () => void;
  onTyping: (typing: boolean) => void;
  onNext: () => void;
  onConnectAnother: () => void;
}) {
  const [agent, setAgent] = useState<AgentKind>('claude');
  const [prefersToken, setPrefersToken] = useState(false);
  /** The token was given to an agent, which has not come yet. */
  const [given, setGiven] = useState(false);
  const [copied, setCopied] = useState(false);
  const agents = useRef<HTMLFieldSetElement>(null);

  // The form goes with the focus in it, unless the person went on to choose the agent.
  const shown = token !== null;
  useLayoutEffect(() => {
    if (!shown) return;
    const at = document.activeElement;
    if (at === document.body || body.current?.contains(at)) {
      if (!agents.current?.contains(at)) body.current?.focus({ preventScroll: true });
    }
  }, [shown, body]);

  const next = (
    <HandOverButton
      size="default"
      heir={body}
      disabled={creating}
      focusableWhenDisabled
      onClick={onNext}
    >
      {g.next}
    </HandOverButton>
  );

  if (leftSetup && connected.length > 0) {
    return (
      <>
        <p className="wrap-anywhere">
          <VisibleText text={`${t.connected(connected)}.`} />
        </p>
        <div className="flex flex-wrap gap-2.5">
          {next}
          <Button variant="outline" onClick={onConnectAnother}>
            {t.another}
          </Button>
        </div>
      </>
    );
  }

  const goesOn = connected.length > 0 || called;
  let state;
  if (called) state = <p>{g.questions.called}</p>;
  else if (connected.length > 0) {
    state = (
      <p className="wrap-anywhere">
        <VisibleText text={`${t.connected(connected)}.`} />
      </p>
    );
  } else {
    let text: string = t.notices;
    if (copied) text = creating || token !== null ? t.waitingOnly : t.waiting;
    if (waitingFor.length > 0) text = t.waitingFor(waitingFor);
    if (failing) text = t.notAnswering;
    state = <Waiting text={text} stopped={stopped} heir={body} />;
  }

  if (given && !goesOn && token === null) {
    return (
      <>
        {state}
        <HandOverButton
          size="default"
          variant="outline"
          heir={body}
          onClick={() => {
            setGiven(false);
            setPrefersToken(false);
            setCopied(false);
          }}
        >
          {t.otherWay}
        </HandOverButton>
      </>
    );
  }

  const form = token === null && (prefersToken || !browser || creating);
  return (
    <CopyGroup>
      <AgentChoice ref={agents} agent={agent} onChange={setAgent} />
      {token !== null && (
        <>
          <ShownOnce />
          <AgentSetup agent={agent} token={token} field={CopyBlock} />
        </>
      )}
      {form && (
        <>
          <p>{c.tokenHint}</p>
          <div
            className="w-full max-w-md"
            onInput={({ currentTarget }) =>
              onTyping([...currentTarget.querySelectorAll('input')].some((i) => i.value !== ''))
            }
          >
            <TokenForm create={create} maybeCreated={strings.home.maybeCreated} />
          </div>
        </>
      )}
      {token === null && !form && (
        <AgentSetup agent={agent} field={CopyBlock} onCopied={() => setCopied(true)} />
      )}
      {state}
      {goesOn && next}
      {token !== null && !goesOn && (
        <HandOverButton
          size="default"
          variant="outline"
          heir={body}
          onClick={() => {
            setGiven(true);
            onTokenDone();
          }}
        >
          {strings.tokens.done}
        </HandOverButton>
      )}
      {browser && token === null && (
        <HandOverButton
          variant="link"
          // At 320 px the text is wider than the step.
          className="h-auto min-h-(--control-height) max-w-full px-0 text-left whitespace-normal"
          heir={body}
          disabled={create.isPending}
          onClick={() => {
            create.reset();
            onTyping(false);
            setPrefersToken(!prefersToken);
          }}
        >
          {prefersToken ? c.useBrowser : c.useToken}
        </HandOverButton>
      )}
    </CopyGroup>
  );
}
