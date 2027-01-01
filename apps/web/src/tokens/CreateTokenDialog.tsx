import type { CreateTokenResponse } from '@mcp/contracts';
import type { QueryKey } from '@tanstack/react-query';
import { useLayoutEffect, useRef, useState } from 'react';
import { AgentChoice } from '@/components/AgentChoice.tsx';
import { Bar } from '@/components/Bar.tsx';
import { CopyField } from '@/components/CopyField.tsx';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import type { AgentKind } from '@/lib/agents.ts';
import { strings } from '@/strings.ts';
import { AgentSetup } from './AgentSetup.tsx';
import { TokenForm, useCreateToken } from './TokenForm.tsx';

const t = strings.tokens;

/** The warning over a value that is shown only once. */
export function ShownOnce() {
  return (
    <div role="status">
      <Bar title={t.shownOnce}>{t.shownOnceHint}</Bar>
    </div>
  );
}

/**
 * A new token's value and what to give the chosen agent, with the warning that it is shown only once.
 * Shared by "Create a token" and "Renew"; the caller forgets the value when its dialog closes.
 */
export function ShownToken({ token, onDone }: { token: string; onDone: () => void }) {
  const [agent, setAgent] = useState<AgentKind>('claude');
  const root = useRef<HTMLDivElement>(null);
  // The form that was here has gone with the focus in it.
  useLayoutEffect(() => root.current?.focus(), []);
  return (
    <div
      ref={root}
      role="group"
      aria-label={t.shownOnce}
      tabIndex={-1}
      className="flex min-w-0 flex-col gap-5 outline-none"
    >
      <ShownOnce />
      <CopyField label={t.token} value={token} />
      <div className="flex flex-col gap-1.5">
        <p className="leading-none font-medium">{t.whereUsed}</p>
        <AgentChoice agent={agent} onChange={setAgent} />
      </div>
      <AgentSetup agent={agent} token={token} />
      <DialogFooter>
        <Button type="button" onClick={onDone}>
          {t.done}
        </Button>
      </DialogFooter>
    </div>
  );
}

/**
 * "Create a token": a name, then the token and how to connect an agent with it, shown only here and
 * only once. Closing the dialog forgets them, and while they are shown a press outside does not
 * close it. Shared by `/tokens` (`POST /api/tokens`) and a service account's page
 * (`POST /api/users/:id/tokens`); `listKey` is the token list to refresh.
 */
export function CreateTokenDialog({
  open,
  onOpenChange,
  path,
  listKey,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  path: string;
  listKey: QueryKey;
}) {
  // A form of its own for each opening: closing forgets what was typed.
  const [opening, setOpening] = useState(0);
  // Lives only in this component: gone when the dialog closes or the page is left.
  const [created, setCreated] = useState<CreateTokenResponse | null>(null);
  const create = useCreateToken(path, listKey, setCreated, open);

  function change(next: boolean) {
    // Only the request itself blocks closing: once the token is shown, Done always closes.
    if (create.isPending && created === null) return;
    onOpenChange(next);
    if (!next) {
      // forget the plaintext token as soon as the dialog closes
      setOpening((n) => n + 1);
      setCreated(null);
      create.reset();
    }
  }

  return (
    <Dialog open={open} onOpenChange={change} disablePointerDismissal={created !== null}>
      <DialogContent showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>{t.createTitle}</DialogTitle>
        </DialogHeader>
        {created ? (
          <ShownToken token={created.token} onDone={() => change(false)} />
        ) : (
          <TokenForm key={opening} create={create} onCancel={() => change(false)} />
        )}
      </DialogContent>
    </Dialog>
  );
}
