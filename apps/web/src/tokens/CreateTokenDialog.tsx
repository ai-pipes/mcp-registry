import type { CreateTokenResponse } from '@mcp/contracts';
import type { QueryKey } from '@tanstack/react-query';
import { TriangleAlertIcon } from 'lucide-react';
import { useState } from 'react';
import { CopyField } from '@/components/CopyField.tsx';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { strings } from '@/strings.ts';
import { AgentChoice } from './AgentChoice.tsx';
import { AgentSetup } from './AgentSetup.tsx';
import { AGENTS, type AgentKind } from './connect.ts';
import { TokenForm, useCreateToken } from './TokenForm.tsx';

const t = strings.tokens;

/** The warning over a value that is shown only once. */
export function ShownOnce() {
  return (
    <div role="status" className="flex gap-2 rounded-lg border border-destructive/50 p-3">
      <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-destructive" />
      <div className="flex flex-col gap-1">
        <p className="font-medium">{t.shownOnce}</p>
        <p className="text-muted-foreground">{t.shownOnceHint}</p>
      </div>
    </div>
  );
}

/**
 * A new token's value and what to give the chosen agent, with the warning that it is shown only once.
 * Shared by "Create token" and "Rotate"; the caller forgets the value when its dialog closes.
 */
export function ShownToken({ token, onDone }: { token: string; onDone: () => void }) {
  const [agent, setAgent] = useState<AgentKind>('claude');
  return (
    <div className="flex flex-col gap-4">
      <ShownOnce />
      <CopyField label={t.token} value={token} />
      <AgentChoice agents={AGENTS} agent={agent} onChange={setAgent} />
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
 * "Create token": a name, then the token and how to connect an agent with it, shown only here and only
 * once. Closing the dialog forgets them. Shared by `/tokens` (`POST /api/tokens`) and a service
 * account's page (`POST /api/users/:id/tokens`); `listKey` is the token list to refresh.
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
  const create = useCreateToken(path, listKey, setCreated);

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
    <Dialog open={open} onOpenChange={change}>
      <DialogContent showCloseButton={false} className="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>{t.createTitle}</DialogTitle>
          {!created && <DialogDescription>{t.hint}</DialogDescription>}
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
