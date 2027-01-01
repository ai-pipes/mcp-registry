import type { CreateTokenResponse } from '@mcp/contracts';
import { useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from 'react';
import { queryKeys } from '@/api/queries.ts';
import { AgentChoice } from '@/components/AgentChoice.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { useHandOverFocus, useReturnFocus } from '@/lib/focus.ts';
import type { AgentKind } from '@/lib/agents.ts';
import { strings } from '@/strings.ts';
import { AgentSetup } from '@/tokens/AgentSetup.tsx';
import { ShownOnce } from '@/tokens/CreateTokenDialog.tsx';
import { TokenForm, useCreateToken } from '@/tokens/TokenForm.tsx';

const t = strings.connectAgent;

/** The way through the browser. The server's answer may take it away while the focus is in it. */
function BrowserSetup({
  agent,
  heir,
  onClose,
}: {
  agent: AgentKind;
  heir: RefObject<HTMLElement | null>;
  onClose: () => void;
}) {
  const setup = useRef<HTMLDivElement>(null);
  useHandOverFocus(setup, heir);
  return (
    <div ref={setup} className="flex min-w-0 flex-col gap-4">
      <AgentSetup agent={agent} />
      <DialogFooter>
        <Button type="button" variant="outline" onClick={onClose}>
          {strings.common.close}
        </Button>
      </DialogFooter>
    </div>
  );
}

function Content({
  open,
  browser,
  creating,
  onHolding,
  onClose,
  maybeCreated,
}: {
  /** False while the dialog fades out. */
  open: boolean;
  browser: boolean;
  /** Told whether a token is being created: the dialog does not close then. */
  creating: RefObject<boolean>;
  /** Told whether a token is shown, which a press outside of the dialog must not take away. */
  onHolding: (holding: boolean) => void;
  onClose: () => void;
  maybeCreated: string | undefined;
}) {
  const [agent, setAgent] = useState<AgentKind>('claude');
  const [prefersToken, setPrefersToken] = useState(false);
  // Lives only here: gone with the dialog.
  const [created, setCreated] = useState<CreateTokenResponse | null>(null);
  const create = useCreateToken('/api/tokens', queryKeys.tokens, setCreated, open);
  const agents = useRef<HTMLFieldSetElement>(null);
  const steps = useRef<HTMLDivElement>(null);

  const waiting = create.isPending && created === null;
  useLayoutEffect(() => {
    creating.current = waiting;
    return () => {
      creating.current = false;
    };
  }, [creating, waiting]);

  // The form goes with the focus in it, unless the person went on to choose the agent.
  const shown = created !== null;
  useLayoutEffect(() => {
    if (shown && !agents.current?.contains(document.activeElement)) steps.current?.focus();
  }, [shown]);
  useLayoutEffect(() => {
    onHolding(shown);
    return () => onHolding(false);
  }, [onHolding, shown]);

  let body;
  if (created) {
    body = (
      <>
        <ShownOnce />
        <AgentSetup agent={agent} token={created.token} />
        <DialogFooter>
          <Button type="button" onClick={onClose}>
            {strings.tokens.done}
          </Button>
        </DialogFooter>
      </>
    );
  } else if (prefersToken || !browser || waiting) {
    body = (
      <>
        <p>{t.tokenHint}</p>
        <TokenForm create={create} onCancel={onClose} maybeCreated={maybeCreated} />
      </>
    );
  } else {
    body = <BrowserSetup agent={agent} heir={steps} onClose={onClose} />;
  }

  return (
    <>
      <DialogHeader>
        <DialogTitle>{t.title}</DialogTitle>
        <DialogDescription>{t.hint}</DialogDescription>
      </DialogHeader>
      <AgentChoice ref={agents} agent={agent} onChange={setAgent} />
      {browser && !created && (
        <HandOverButton
          type="button"
          variant="link"
          className="h-auto min-h-(--control-height) max-w-full px-0 text-left whitespace-normal justify-self-start"
          heir={steps}
          disabled={waiting}
          onClick={() => {
            create.reset();
            setPrefersToken(!prefersToken);
          }}
        >
          {prefersToken ? t.useBrowser : t.useToken}
        </HandOverButton>
      )}
      <div
        ref={steps}
        role="group"
        aria-label={t.steps}
        tabIndex={-1}
        // Not a control: it only takes the focus of what goes from the dialog.
        className="flex min-w-0 flex-col gap-4 outline-none"
      >
        {body}
      </div>
    </>
  );
}

/**
 * How to connect an agent to the gateway: with a sign-in through the browser or, for an agent
 * without one, with a new token, which is shown here and only once.
 */
export function ConnectAgentDialog({
  open,
  onClose,
  browser,
  fallbackFocus,
  maybeCreated,
}: {
  open: boolean;
  onClose: () => void;
  /**
   * Whether sign-in through the browser is on; undefined while that is not known, and it is offered
   * then. The first answer counts for the whole opening: a later one must not take a form away from
   * the person who fills it in.
   */
  browser: boolean | undefined;
  /** Takes the focus (`tabIndex={-1}`) when the button that opened the dialog is gone by its closing. */
  fallbackFocus?: RefObject<HTMLElement | null>;
  /** After a lost answer, on a page that has no list of tokens to check. */
  maybeCreated?: string;
}): ReactNode {
  // Counted, so that an opening right after a closing starts anew as well.
  const [shown, setShown] = useState({ open: false, opening: 0, browser });
  if (open !== shown.open) {
    setShown(open ? { open, opening: shown.opening + 1, browser } : { ...shown, open });
  } else if (open && shown.browser === undefined && browser !== undefined) {
    setShown({ ...shown, browser });
  }
  const finalFocus = useReturnFocus(open, fallbackFocus);
  const creating = useRef(false);
  const [holding, setHolding] = useState(false);

  function close() {
    if (!creating.current) onClose();
  }

  return (
    <Dialog open={open} onOpenChange={(next) => !next && close()} disablePointerDismissal={holding}>
      <DialogContent showCloseButton={false} finalFocus={finalFocus}>
        <Content
          key={shown.opening}
          open={open}
          browser={shown.browser ?? true}
          creating={creating}
          onHolding={setHolding}
          onClose={close}
          maybeCreated={maybeCreated}
        />
      </DialogContent>
    </Dialog>
  );
}
