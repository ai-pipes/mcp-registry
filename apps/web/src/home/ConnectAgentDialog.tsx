import type { CreateTokenResponse } from '@mcp/contracts';
import { useId, useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from 'react';
import { queryKeys } from '@/api/queries.ts';
import { CopyField } from '@/components/CopyField.tsx';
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
import { Label } from '@/components/ui/label';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { useReturnFocus } from '@/lib/focus.ts';
import { strings } from '@/strings.ts';
import { authorizationHeader, connectCommand, gatewayAddress } from '@/tokens/connect.ts';
import { ShownOnce } from '@/tokens/CreateTokenDialog.tsx';
import { TokenForm, useCreateToken } from '@/tokens/TokenForm.tsx';

const t = strings.connectAgent;

const AGENTS = ['claude', 'cursor', 'other'] as const;
type AgentKind = (typeof AGENTS)[number];

/** What to give the agent: with `token`, or without it for a sign-in through the browser. */
function Setup({ agent, token }: { agent: AgentKind; token?: string }) {
  if (agent === 'claude') {
    return (
      <>
        <p>{token === undefined ? t.commandBrowser : t.commandToken}</p>
        <CopyField
          key="command"
          label={strings.tokens.connectCommand}
          value={connectCommand(token)}
        />
      </>
    );
  }
  const where = t.settingsOf[agent];
  return (
    <>
      <p>{token === undefined ? t.addressBrowser(where) : t.addressToken(where)}</p>
      <CopyField key="address" label={t.address} value={gatewayAddress()} />
      {token !== undefined && (
        <CopyField key="header" label={t.header} value={authorizationHeader(token)} />
      )}
    </>
  );
}

function Content({
  browser,
  creating,
  onClose,
}: {
  browser: boolean;
  /** Told whether a token is being created: the dialog does not close then. */
  creating: RefObject<boolean>;
  onClose: () => void;
}) {
  const [agent, setAgent] = useState<AgentKind>('claude');
  const [prefersToken, setPrefersToken] = useState(false);
  // Lives only here: gone with the dialog.
  const [created, setCreated] = useState<CreateTokenResponse | null>(null);
  const create = useCreateToken('/api/tokens', queryKeys.tokens, setCreated);
  const agents = useRef<HTMLFieldSetElement>(null);
  const agentsId = useId();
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

  let body;
  if (created) {
    body = (
      <>
        <ShownOnce />
        <Setup agent={agent} token={created.token} />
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
        <TokenForm create={create} onCancel={onClose} />
      </>
    );
  } else {
    body = (
      <>
        <Setup agent={agent} />
        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose}>
            {strings.common.close}
          </Button>
        </DialogFooter>
      </>
    );
  }

  return (
    <>
      <DialogHeader>
        <DialogTitle>{t.title}</DialogTitle>
        <DialogDescription>{t.hint}</DialogDescription>
      </DialogHeader>
      <fieldset ref={agents} className="flex flex-col gap-3">
        {/* The distance of a label to its field: the gap of the fieldset does not count for it. */}
        <legend id={agentsId} className="mb-1.5 text-sm font-medium">
          {t.agent}
        </legend>
        <RadioGroup aria-labelledby={agentsId} value={agent} onValueChange={setAgent}>
          {AGENTS.map((kind) => (
            <Label key={kind} className="font-normal">
              <RadioGroupItem value={kind} />
              {t.agents[kind]}
            </Label>
          ))}
        </RadioGroup>
      </fieldset>
      {browser && !created && (
        <HandOverButton
          type="button"
          variant="link"
          className="justify-self-start px-0"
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
}: {
  open: boolean;
  onClose: () => void;
  /** Whether sign-in through the browser is on; true also while that is not known. */
  browser: boolean;
  /** Takes the focus (`tabIndex={-1}`) when the button that opened the dialog is gone by its closing. */
  fallbackFocus?: RefObject<HTMLElement | null>;
}): ReactNode {
  // Counted, so that an opening right after a closing starts anew as well.
  const [shown, setShown] = useState({ open: false, opening: 0 });
  if (open !== shown.open) setShown({ open, opening: shown.opening + (open ? 1 : 0) });
  const finalFocus = useReturnFocus(open, fallbackFocus);
  const creating = useRef(false);

  function close() {
    if (!creating.current) onClose();
  }

  return (
    <Dialog open={open} onOpenChange={(next) => !next && close()}>
      <DialogContent showCloseButton={false} finalFocus={finalFocus}>
        <Content key={shown.opening} browser={browser} creating={creating} onClose={close} />
      </DialogContent>
    </Dialog>
  );
}
